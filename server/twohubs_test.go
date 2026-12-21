package server_test

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/hub"
	"github.com/orbelle/satelle/v2/internal/pgtest"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/server"
	"github.com/orbelle/satelle/v2/server/auth"
	"github.com/orbelle/satelle/v2/server/ledgerpg"
)

type twoHubs struct {
	e      *env
	u      string
	a, b   *server.Server
	ta, tb *httptest.Server
	token  string
}

func newTwoHubs(t *testing.T, more ...func(*server.Config)) *twoHubs {
	t.Helper()
	u := pgtest.Schema(t)
	e := newEnv(t, emptyVolume(t), withDatabase(u, append([]func(*server.Config){namedPress}, more...)...))
	h := &twoHubs{e: e, u: u, a: e.srv}
	t.Cleanup(func() { h.a.Close() })
	h.token, _ = e.accessToken(bob)
	if _, err := e.client(h.token).Init(t.Context(), "press"); err != nil {
		t.Fatalf("init: %v\n%s", err, e.logs.String())
	}
	grant := hub.Command{Op: "principal.add", Item: "worker", Grant: &kernel.Principal{Roles: []string{"worker"}}}
	if _, err := e.client(h.token).Command(t.Context(), grant); err != nil {
		t.Fatalf("grant worker: %v", err)
	}
	other := emptyVolume(t)
	b, err := e.start(withDatabase(u, append([]func(*server.Config){namedPress, func(c *server.Config) { c.Data = other }}, more...)...))
	if err != nil {
		t.Fatalf("a second hub on the same database: %v\n%s", err, e.logs.String())
	}
	h.b = b
	t.Cleanup(func() { b.Close() })
	b.Store.Now, b.SignIn.Now = h.a.Store.Now, h.a.SignIn.Now
	h.ta, h.tb = httptest.NewServer(h.a), httptest.NewServer(h.b)
	t.Cleanup(h.ta.Close)
	t.Cleanup(h.tb.Close)
	return h
}

const pressSlug = "press"

func namedPress(c *server.Config) { c.Factory = pressSlug }

func (h *twoHubs) on(srv *server.Server) *env {
	var handler http.Handler = srv
	h.e.srv = srv
	h.e.handler.Store(&handler)
	return h.e
}

func (h *twoHubs) client(ts *httptest.Server) *hub.Client {
	h.e.t.Helper()
	c, err := hub.NewClient(ts.URL, h.token)
	if err != nil {
		h.e.t.Fatal(err)
	}
	return c
}

func (h *twoHubs) headRow(t *testing.T) (events, head uint64) {
	t.Helper()
	query(t, h.u, `SELECT (SELECT count(*) FROM hub_events), (SELECT seq FROM hub_heads)`, &events, &head)
	return events, head
}

func addPrincipal(name string) hub.Command {
	return hub.Command{Op: "principal.add", Item: name, Grant: &kernel.Principal{Roles: []string{"worker"}}}
}

func TestTwoHubsCommitAlternatelyAC1(t *testing.T) {
	h := newTwoHubs(t)
	snap, err := h.client(h.ta).Snapshot(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	seq := snap.Position.Head.Seq
	hubs := []*httptest.Server{h.ta, h.tb}
	for i := range 6 {
		on, other := hubs[i%2], hubs[(i+1)%2]
		name := fmt.Sprintf("agent%d", i)
		rep, err := h.client(on).Command(t.Context(), addPrincipal(name))
		if err != nil {
			t.Fatalf("AC1: command %d on hub %d: %v", i, i%2, err)
		}
		if rep.Position.Head.Seq != seq+1 {
			t.Fatalf("AC1: command %d committed at %d, want %d", i, rep.Position.Head.Seq, seq+1)
		}
		seq = rep.Position.Head.Seq
		read, err := h.client(other).Snapshot(t.Context())
		if err != nil {
			t.Fatalf("AC1: read on the other hub after command %d: %v", i, err)
		}
		if read.Position != rep.Position {
			t.Fatalf("AC1: the other hub serves %+v after command %d, want %+v", read.Position, i, rep.Position)
		}
		if _, ok := read.State.Authority[name]; !ok {
			t.Fatalf("AC1: the other hub does not serve %s", name)
		}
	}
	events, head := h.headRow(t)
	if events != seq || head != seq {
		t.Fatalf("AC1: %d events, head %d, last command at %d", events, head, seq)
	}
	for i := range 6 {
		var n int
		query(t, h.u, fmt.Sprintf(`SELECT count(*) FROM hub_events WHERE item = 'agent%d'`, i), &n)
		if n != 1 {
			t.Errorf("AC1: agent%d committed %d times", i, n)
		}
	}
}

func TestTwoHubsWakeTheOthersWatcherAC2(t *testing.T) {
	h := newTwoHubs(t, func(c *server.Config) { c.HeadProbe = time.Hour })
	snap, err := h.client(h.ta).Snapshot(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	after := snap.Position.Head.Seq
	type woken struct {
		rep hub.Reply
		err error
	}
	arrived := make(chan struct{})
	var once sync.Once
	watched := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/events" {
			once.Do(func() { close(arrived) })
		}
		h.a.ServeHTTP(w, r)
	}))
	t.Cleanup(watched.Close)
	done := make(chan woken, 1)
	go func() {
		rep, err := h.client(watched).Events(t.Context(), after, 30)
		done <- woken{rep, err}
	}()
	<-arrived
	rep, err := h.client(h.tb).Command(t.Context(), addPrincipal("watched"))
	if err != nil {
		t.Fatalf("AC2: command on the other hub: %v", err)
	}
	select {
	case w := <-done:
		if w.err != nil {
			t.Fatalf("AC2: the watcher: %v", w.err)
		}
		if w.rep.Position.Head.Seq != rep.Position.Head.Seq {
			t.Fatalf("AC2: the watcher woke at %d, the commit is at %d", w.rep.Position.Head.Seq, rep.Position.Head.Seq)
		}
	case <-time.After(25 * time.Second):
		t.Fatal("AC2: the watcher on one hub, probing hourly, was not woken by the notification of a commit through the other")
	}
}

func TestTwoHubsDeviceSignInAC3(t *testing.T) {
	h := newTwoHubs(t)
	session := h.on(h.a).session(bob)
	device, code := h.on(h.a).deviceRequest("worker", "nuc-agents")
	if status, body := h.on(h.b).decide(session, code, "approve"); status != 200 || !strings.Contains(body, "Approved") {
		t.Fatalf("AC3: approve on the other hub: %d %s", status, body)
	}
	status, out := h.on(h.b).poll(device)
	token, _ := out["access_token"].(string)
	if status != 200 || token == "" {
		t.Fatalf("AC3: poll on the other hub: %d %v", status, out)
	}
	for _, ts := range []*httptest.Server{h.ta, h.tb} {
		c, err := hub.NewClient(ts.URL, token)
		if err != nil {
			t.Fatal(err)
		}
		if rep, err := c.Snapshot(t.Context()); err != nil || rep.Principal != "worker" {
			t.Errorf("AC3: the issued token on %s: %v %q", ts.URL, err, rep.Principal)
		}
	}
}

func TestTwoHubsCommitAtOnceAC4(t *testing.T) {
	h := newTwoHubs(t)
	ca, cb := h.client(h.ta), h.client(h.tb)
	_, base := h.headRow(t)
	for round := range 5 {
		names := []string{fmt.Sprintf("a%d", round), fmt.Sprintf("b%d", round)}
		reps := make([]hub.Reply, 2)
		errs := make([]error, 2)
		start := make(chan struct{})
		var wg sync.WaitGroup
		for i, c := range []*hub.Client{ca, cb} {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				reps[i], errs[i] = c.Command(t.Context(), addPrincipal(names[i]))
			}()
		}
		close(start)
		wg.Wait()
		for i := range errs {
			if errs[i] != nil {
				t.Fatalf("AC4: round %d, hub %d: %v", round, i, errs[i])
			}
		}
		events, head := h.headRow(t)
		if events != head || head != base+2 {
			t.Fatalf("AC4: round %d: %d events, head %d, want %d", round, events, head, base+2)
		}
		for i, rep := range reps {
			at := rep.Position.Head
			var hash string
			query(t, h.u, fmt.Sprintf(`SELECT hash FROM hub_events WHERE seq = %d`, at.Seq), &hash)
			if at.Seq <= base || hash != at.Hash {
				t.Fatalf("AC4: round %d: hub %d replied at %d %s, the chain holds %s there", round, i, at.Seq, at.Hash, hash)
			}
		}
		base = head
		for _, name := range names {
			var n int
			query(t, h.u, fmt.Sprintf(`SELECT count(*) FROM hub_events WHERE item = '%s'`, name), &n)
			if n != 1 {
				t.Fatalf("AC4: %s is %d times in the chain", name, n)
			}
		}
		var hash string
		query(t, h.u, `SELECT hash FROM hub_heads`, &hash)
		for i, c := range []*hub.Client{ca, cb} {
			snap, err := c.Snapshot(t.Context())
			if err != nil {
				t.Fatalf("AC4: hub %d read: %v", i, err)
			}
			if snap.Position.Head.Seq != head || snap.Position.Head.Hash != hash {
				t.Fatalf("AC4: hub %d serves %+v, the chain's head is %d %s", i, snap.Position.Head, head, hash)
			}
			for _, name := range names {
				if _, ok := snap.State.Authority[name]; !ok {
					t.Fatalf("AC4: hub %d does not serve %s", i, name)
				}
			}
		}
	}
	h.e.restart(withDatabase(h.u, namedPress))
	if _, err := h.e.client(h.token).Snapshot(t.Context()); err != nil {
		t.Fatalf("AC4: a fresh hub does not verify the chain both wrote: %v\n%s", err, h.e.logs.String())
	}
}

func TestTwoHubsKeepNoStateInMemoryAC5(t *testing.T) {
	h := newTwoHubs(t)
	e := h.on(h.a)

	callback, flow := e.begin(bob)
	resp, _ := h.on(h.b).get(callback, nil, flow)
	if cookie(resp, auth.SessionCookie) == nil {
		t.Fatalf("AC5: a sign-in started on one hub does not finish on the other: %s\n%s", resp.Status, e.logs.String())
	}

	client := h.on(h.a).registered("Claude")
	q := e.mcpQuery(client)
	page, session := h.on(h.a).toConsent(bob, q)
	form, _ := h.on(h.b).consentForm(page, session, "deny")
	resp, body := h.on(h.b).submit(session, page, auth.ConsentPath, form)
	if resp.StatusCode != http.StatusSeeOther || !strings.Contains(resp.Header.Get("Location"), "state="+q.Get("state")) {
		t.Fatalf("AC5: a consent pending on one hub is not answered on the other: %s %q %s", resp.Status, resp.Header.Get("Location"), body)
	}
	if resp, _ := h.on(h.a).get(page, nil, session); resp.StatusCode == http.StatusOK {
		t.Fatal("AC5: a consent answered on one hub is still pending on the other")
	}

	source := "203.0.113.9"
	for i := range auth.RegistrationsPerSource {
		on := []*server.Server{h.a, h.b}[i%2]
		if status, out := h.on(on).register(source, registration("limited")); status != http.StatusCreated {
			t.Fatalf("AC5: registration %d: %d %v", i, status, out)
		}
	}
	if status, _ := h.on(h.b).register(source, registration("limited")); status != http.StatusTooManyRequests {
		t.Fatalf("AC5: registrations counted per hub, not together: %d", status)
	}

	owner := h.on(h.a).session(bob)
	slug := pressSlug
	ledgerPath := "/f/" + slug + "/ledger"
	rep, err := h.client(h.ta).Command(t.Context(), addPrincipal("checked"))
	if err != nil {
		t.Fatal(err)
	}
	if resp, body := h.on(h.a).get(ledgerPath+"/verify", nil, owner); resp.StatusCode != http.StatusOK || !strings.Contains(body, "chain verified") {
		t.Fatalf("AC5: verify now: %s %s", resp.Status, body)
	}
	if resp, _ := h.on(h.b).get(ledgerPath+"/verify", nil, owner); resp.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("AC5: verify now is limited per hub, not per session: %s", resp.Status)
	}
	checked := fmt.Sprintf("(from 1 to %d)", rep.Position.Head.Seq)
	resp, body = h.on(h.b).get(ledgerPath, nil, owner)
	if resp.StatusCode != http.StatusOK || !strings.Contains(checkedLine(body), checked) {
		t.Fatalf("AC5: the other hub does not show the check one ran, %s: %q", checked, checkedLine(body))
	}

	snapBefore, err := h.client(h.ta).Snapshot(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	h.e.restart(withDatabase(h.u, namedPress))
	if resp, _ := h.e.get(ledgerPath+"/verify", nil, owner); resp.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("AC5: a restarted hub forgot the session's last verify: %s", resp.Status)
	}
	resp, body = h.e.get(ledgerPath, nil, owner)
	if resp.StatusCode != http.StatusOK || !strings.Contains(checkedLine(body), checked) {
		t.Fatalf("AC5: a restarted hub does not serve the session or the check, %s: %s %q", checked, resp.Status, checkedLine(body))
	}
	snapAfter, err := h.e.client(h.token).Snapshot(t.Context())
	if err != nil || snapAfter.Position != snapBefore.Position || snapAfter.Principal != snapBefore.Principal {
		t.Fatalf("AC5: a restarted hub serves %+v %q, before %+v %q: %v", snapAfter.Position, snapAfter.Principal, snapBefore.Position, snapBefore.Principal, err)
	}
}

func registration(name string) map[string]any {
	return map[string]any{
		"client_name": name, "redirect_uris": []string{mcpRedirect},
		"grant_types": []string{"authorization_code", "refresh_token"}, "token_endpoint_auth_method": "none",
	}
}

func checkedLine(body string) string {
	_, rest, ok := strings.Cut(body, "Last full check that passed")
	if !ok {
		return ""
	}
	line, _, _ := strings.Cut(rest, "</p>")
	return line
}

// A machine behind the head, because the other machine committed, catches
// up from the events and the item rows changed since its head, for reads
// (the view) and for commands (the command cache), and never loads the
// state whole to do it (sto_c1a132a7 AC2).
func TestTwoHubsCatchUpFromChangedRows(t *testing.T) {
	h := newTwoHubs(t)
	ca, cb := h.client(h.ta), h.client(h.tb)
	// Warm both machines: each has run a command and served a read.
	for i, c := range []*hub.Client{ca, cb, ca} {
		if _, err := c.Command(t.Context(), addPrincipal(fmt.Sprintf("warm%d", i))); err != nil {
			t.Fatalf("warm %d: %v", i, err)
		}
		if _, err := c.Snapshot(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := cb.Snapshot(t.Context()); err != nil {
		t.Fatal(err)
	}
	view := factory.View(h.a.Factory)
	cache := h.a.Factory.Store.(*factory.CachedLedger)
	loads, viewUps, cacheUps := view.Loads(), view.CatchUps(), cache.CatchUps()
	for round := range 3 {
		name := fmt.Sprintf("other%d", round)
		rep, err := cb.Command(t.Context(), addPrincipal(name))
		if err != nil {
			t.Fatalf("round %d: command on the other hub: %v", round, err)
		}
		snap, err := ca.Snapshot(t.Context())
		if err != nil {
			t.Fatalf("round %d: read: %v", round, err)
		}
		if snap.Position != rep.Position {
			t.Fatalf("round %d: the hub behind serves %+v, the commit is at %+v", round, snap.Position, rep.Position)
		}
		if _, ok := snap.State.Authority[name]; !ok {
			t.Fatalf("round %d: the hub behind does not serve %s", round, name)
		}
		mine, err := cb.Command(t.Context(), addPrincipal("b"+name))
		if err != nil {
			t.Fatal(err)
		}
		own, err := ca.Command(t.Context(), addPrincipal("a"+name))
		if err != nil {
			t.Fatalf("round %d: command on the hub behind: %v", round, err)
		}
		if own.Position.Head.Seq != mine.Position.Head.Seq+1 {
			t.Fatalf("round %d: the hub behind committed at %d after %d", round, own.Position.Head.Seq, mine.Position.Head.Seq)
		}
	}
	if got := view.CatchUps() - viewUps; got < 3 {
		t.Errorf("the view caught up %d times from changed rows, want at least 3", got)
	}
	if got := view.Loads() - loads; got != 0 {
		t.Errorf("the view loaded the state whole %d times to catch up", got)
	}
	if got := cache.CatchUps() - cacheUps; got < 3 {
		t.Errorf("the command cache caught up %d times from changed rows, want at least 3", got)
	}
	var changes, commits uint64
	query(t, h.u, `SELECT (SELECT count(*) FROM hub_changes), (SELECT count(DISTINCT seq) FROM hub_changes)`, &changes, &commits)
	if changes == 0 || changes != commits {
		t.Fatalf("hub_changes holds %d rows for %d commits", changes, commits)
	}
	h.e.restart(withDatabase(h.u, namedPress))
	if _, err := h.e.client(h.token).Snapshot(t.Context()); err != nil {
		t.Fatalf("a fresh hub does not verify the chain both wrote: %v\n%s", err, h.e.logs.String())
	}
}

// A machine started before its factory exists (an app scaled out before the
// owner's init) serves the factory once another machine creates it, without
// a restart: on the append's notice, or at its next request (sto_c1a132a7).
func TestTwoHubsAdoptAFactoryTheOtherCreated(t *testing.T) {
	u := pgtest.Schema(t)
	e := newEnv(t, emptyVolume(t), withDatabase(u, namedPress))
	a := e.srv
	t.Cleanup(func() { a.Close() })
	other := emptyVolume(t)
	b, err := e.start(withDatabase(u, namedPress, func(c *server.Config) { c.Data = other }))
	if err != nil {
		t.Fatalf("a second hub on the empty database: %v\n%s", err, e.logs.String())
	}
	t.Cleanup(func() { b.Close() })
	b.Store.Now, b.SignIn.Now = a.Store.Now, a.SignIn.Now
	if !b.AwaitingOwner() {
		t.Fatal("the second hub does not await its owner on an empty database")
	}
	token, _ := e.accessToken(bob)
	if _, err := e.client(token).Init(t.Context(), "press"); err != nil {
		t.Fatalf("init: %v\n%s", err, e.logs.String())
	}
	deadline := time.Now().Add(10 * time.Second)
	for b.AwaitingOwner() && time.Now().Before(deadline) {
		time.Sleep(50 * time.Millisecond)
	}
	if b.AwaitingOwner() {
		t.Fatal("the second hub still awaits its owner after the first created the factory")
	}
	tb := httptest.NewServer(b)
	t.Cleanup(tb.Close)
	c, err := hub.NewClient(tb.URL, token)
	if err != nil {
		t.Fatal(err)
	}
	rep, err := c.Command(t.Context(), addPrincipal("late"))
	if err != nil {
		t.Fatalf("a command on the second hub: %v\n%s", err, e.logs.String())
	}
	snap, err := e.client(token).Snapshot(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if snap.Position != rep.Position {
		t.Fatalf("the first hub serves %+v, the second committed at %+v", snap.Position, rep.Position)
	}
}

// A seed that replaces the blank factory through one machine is served by
// every other machine without a restart: each rebinds to the seeded factory
// on the notice of its first append, and drops what it cached of the
// archived one (sto_c1a132a7).
func TestTwoHubsServeTheSeedTheOtherTook(t *testing.T) {
	u := pgtest.Schema(t)
	e := newEnv(t, emptyVolume(t), withDatabase(u))
	m1 := e.srv
	t.Cleanup(func() { m1.Close() })
	token, blank := blankHub(t, e)
	other := emptyVolume(t)
	m2, err := e.start(withDatabase(u, func(c *server.Config) { c.Data = other }))
	if err != nil {
		t.Fatalf("a second hub on the blank factory: %v\n%s", err, e.logs.String())
	}
	t.Cleanup(func() { m2.Close() })
	m2.Store.Now, m2.SignIn.Now = m1.Store.Now, m1.SignIn.Now
	t2 := httptest.NewServer(m2)
	t.Cleanup(t2.Close)
	c2, err := hub.NewClient(t2.URL, token)
	if err != nil {
		t.Fatal(err)
	}
	if snap, err := c2.Snapshot(t.Context()); err != nil || snap.Position != blank {
		t.Fatalf("the second hub serves %+v before the seed, want the blank %+v: %v", snap.Position, blank, err)
	}
	local, backup := localLedger(t)
	out, err := e.client(token).SeedWith(t.Context(), local, "bob", hub.SeedOptions{SignIn: true, ReplaceBlank: true, Backup: backup})
	if err != nil {
		t.Fatalf("replace-blank through the first hub: %v\n%s", err, e.logs.String())
	}
	deadline := time.Now().Add(10 * time.Second)
	var snap hub.Reply
	for {
		snap, err = c2.Snapshot(t.Context())
		if err == nil && snap.Position == out.Hosted || time.Now().After(deadline) {
			break
		}
		// A poll: the second hub rebinds on the notice of the seeded
		// factory's first append, which arrives asynchronously.
		time.Sleep(100 * time.Millisecond)
	}
	if err != nil || snap.Position != out.Hosted {
		t.Fatalf("the second hub serves %+v after the seed through the first, want %+v without a restart: %v\n%s", snap.Position, out.Hosted, err, e.logs.String())
	}
	if m2.Ledger.ID() != out.Seeded.Hub {
		t.Fatalf("the second hub's store is bound to %s, want %s", m2.Ledger.ID(), out.Seeded.Hub)
	}
	rep, err := c2.Command(t.Context(), addPrincipal("after-seed"))
	if err != nil {
		t.Fatalf("a command on the second hub after the seed: %v\n%s", err, e.logs.String())
	}
	if rep.Position.Hub != out.Seeded.Hub || rep.Position.Head.Seq != out.Hosted.Head.Seq+1 {
		t.Fatalf("the second hub committed at %+v, want the next event of %+v", rep.Position, out.Hosted)
	}
	if first, err := e.client(token).Snapshot(t.Context()); err != nil || first.Position != rep.Position {
		t.Fatalf("the first hub serves %+v, the second committed at %+v: %v", first.Position, rep.Position, err)
	}
}

// secondMachine starts another server on the database of e, serving the
// same default factory, with a client for the factory at name ("" for the
// default).
func secondMachine(t *testing.T, e *env, u string, edit ...func(*server.Config)) (*server.Server, func(name, token string) *hub.Client) {
	t.Helper()
	other := emptyVolume(t)
	srv, err := e.start(withDatabase(u, append(edit, func(c *server.Config) { c.Data = other })...))
	if err != nil {
		t.Fatalf("a second machine: %v\n%s", err, e.logs.String())
	}
	t.Cleanup(func() { srv.Close() })
	srv.Store.Now, srv.SignIn.Now = e.srv.Store.Now, e.srv.SignIn.Now
	ts := httptest.NewServer(srv)
	t.Cleanup(ts.Close)
	return srv, func(name, token string) *hub.Client {
		endpoint := ts.URL
		if name != "" {
			endpoint += server.HubPrefix + name
		}
		c, err := hub.NewClient(endpoint, token)
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
}

// Fable N1 and N4 (sto_c1a132a7): with several factories in the database,
// two machines take commands for each; each factory's caches on a machine
// follow that factory's own commits through the other machine, catching up
// from the changed rows, and the catch-ups are counted per factory in the
// metrics.
func TestTwoMachinesServeSeveralFactories(t *testing.T) {
	m := newManyFactories(t)
	m2, on2 := secondMachine(t, m.e, m.u, namedPress)
	machines := []func(name, token string) *hub.Client{m.client, on2}
	for _, name := range []string{"mill", ""} {
		token := m.tokens[m.mill]
		if name == "" {
			token = m.token
		}
		var last hub.Position
		for i := range 4 {
			c := machines[i%2](name, token)
			rep, err := c.Command(t.Context(), addPrincipal(fmt.Sprintf("p%d", i)))
			if err != nil {
				t.Fatalf("factory %q, command %d on machine %d: %v\n%s", name, i, i%2+1, err, m.e.logs.String())
			}
			if i > 0 && (rep.Position.Hub != last.Hub || rep.Position.Head.Seq != last.Head.Seq+1) {
				t.Fatalf("factory %q, command %d on machine %d committed at %+v after %+v", name, i, i%2+1, rep.Position, last)
			}
			last = rep.Position
		}
		for i, on := range machines {
			snap, err := on(name, token).Snapshot(t.Context())
			if err != nil || snap.Position != last {
				t.Fatalf("factory %q: machine %d serves %+v, want %+v: %v", name, i+1, snap.Position, last, err)
			}
		}
	}
	var metrics strings.Builder
	m2.Metrics.Write(&metrics)
	for _, id := range []string{m.mill, m.press} {
		want := `satelle_ledger_catchups_total{factory="` + id + `",cache="command"} `
		at := strings.Index(metrics.String(), want)
		if at < 0 {
			t.Fatalf("N4: machine 2 reports no command catch-ups for %s:\n%s", id, metrics.String())
		}
		if n := strings.Fields(metrics.String()[at+len(want):])[0]; n == "0" {
			t.Errorf("N4: machine 2's command cache of %s never caught up from the changed rows", id)
		}
	}
}

// Fable N1: a seed replacing the blank default factory through one machine
// is served by the other without a restart while the database holds
// another factory, which neither machine moves off.
func TestTwoMachinesServeTheSeedBesideAnotherFactory(t *testing.T) {
	u := pgtest.Schema(t)
	e := newEnv(t, emptyVolume(t), withDatabase(u))
	m1 := e.srv
	t.Cleanup(func() { m1.Close() })
	token, blank := blankHub(t, e)
	db, err := ledgerpg.Open(t.Context(), u, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	mill := initIn(t, db, "mill", "bob")
	_, on2 := secondMachine(t, e, u)
	if snap, err := on2("", token).Snapshot(t.Context()); err != nil || snap.Position != blank {
		t.Fatalf("machine 2 serves %+v before the seed, want the blank %+v: %v", snap.Position, blank, err)
	}
	local, backup := localLedger(t)
	out, err := e.client(token).SeedWith(t.Context(), local, "bob", hub.SeedOptions{SignIn: true, ReplaceBlank: true, Backup: backup})
	if err != nil {
		t.Fatalf("replace-blank through machine 1: %v\n%s", err, e.logs.String())
	}
	deadline := time.Now().Add(10 * time.Second)
	var snap hub.Reply
	for {
		snap, err = on2("", token).Snapshot(t.Context())
		if err == nil && snap.Position == out.Hosted || time.Now().After(deadline) {
			break
		}
		// A poll: machine 2 rebinds on the notice of the seeded factory's
		// first append, which arrives asynchronously.
		time.Sleep(100 * time.Millisecond)
	}
	if err != nil || snap.Position != out.Hosted {
		t.Fatalf("machine 2 serves %+v after the seed, want %+v without a restart: %v\n%s", snap.Position, out.Hosted, err, e.logs.String())
	}
	if rep, err := on2("", token).Command(t.Context(), addPrincipal("after-seed")); err != nil || rep.Position.Hub != out.Seeded.Hub {
		t.Fatalf("a command on machine 2 after the seed: %+v %v\n%s", rep.Position, err, e.logs.String())
	}
	live, err := db.Factories(t.Context())
	if err != nil || !slices.ContainsFunc(live, func(f ledgerpg.Factory) bool { return f.ID == mill }) {
		t.Fatalf("the other factory %s is no longer live: %+v %v", mill, live, err)
	}
}
