//go:build perf

package web_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/cloud/githubtest"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/internal/realsize"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/ledger"
)

const (
	exitFailed = 1
	exitLacks  = 69
)

func says(t *testing.T, code int, line string) {
	t.Helper()
	t.Log(line)
	if at := os.Getenv("REAL_SIZE_SAYS"); at != "" {
		if err := os.WriteFile(at, fmt.Appendf(nil, "%d %s\n", code, line), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if code != 0 {
		t.FailNow()
	}
}

func bounded() []string {
	bounds := []string{fmt.Sprintf("MemoryMax=%d", realsize.Memory), "MemorySwapMax=0", "CPUQuotaPeriodSec=80ms", "CPUQuota=" + realsize.Share}
	if !scopes() {
		return nil
	}
	line := append(scope(bounds...), "sh", "-c", `cd "/sys/fs/cgroup$(sed -n s/^0:://p /proc/self/cgroup)" && cat memory.max memory.swap.max cpu.max`)
	held, err := exec.Command(line[0], line[1:]...).Output()
	if err != nil || strings.Join(strings.Fields(string(held)), " ") != fmt.Sprintf("%d 0 20000 80000", realsize.Memory) {
		return nil
	}
	return bounds
}

func sixSteps(set *engine.Set) {
	everyPage(set)
	steps := map[string]engine.Step{"processed": {Park: true}, "granted": {End: true}, "denied": {End: true}}
	name := func(i int) string { return fmt.Sprintf("heard-%d", i) }
	for i := range realsize.StepsOfARequest {
		steps[name(i)] = engine.Step{Agent: "scribe", Skill: "hear", Pass: name(i + 1)}
	}
	last := steps[name(realsize.StepsOfARequest-1)]
	last.Pass = "processed"
	steps[name(realsize.StepsOfARequest-1)] = last
	set.Workflows["wish"] = engine.Workflow{Name: "wish", Start: name(0), Steps: steps, Routes: []engine.Route{{From: []string{"processed"}, To: "granted"}}}
	set.Rules.Rule = append(set.Rules.Rule, engine.Rule{Category: "wish", Workflow: "wish"})
}

func manyFiles(step int) *engine.Revision {
	digest := func(what string, n int) string {
		sum := sha256.Sum256(fmt.Appendf(nil, "%s %d", what, n))
		return hex.EncodeToString(sum[:20])
	}
	r := &engine.Revision{ID: digest("revision", step)}
	for i := range realsize.FilesOfAStep {
		of := i
		if i == 0 {
			of = -step
		}
		to := digest("file", of)
		r.Paths = append(r.Paths, fmt.Sprintf("shelf-%02d/volume-%02d/chapter-%02d/a-page-of-the-book-%04d.txt", i/400, i/40, i/8, i))
		r.Files = append(r.Files, engine.FileChange{To: to, Patch: "100644 " + to})
	}
	return r
}

func wished(t *testing.T) []ledger.Event {
	t.Helper()
	f := &factory{t: t, kept: lived(t, 0, 0, 3, sixSteps)[:1]}
	var err error
	f.book, err = engine.Open(&f.kept, "nut", time.Now)
	f.must(err)
	f.must(f.book.Create("sto_1", engine.Created{Title: "The title of a request", Text: strings.Repeat("The text of a request. ", 70), Category: "wish", Revision: engine.Revision{ID: "rev"}}, patron))
	for step := range realsize.StepsOfARequest {
		r := f.next().Answer(engine.Passed, strings.Repeat("What a scribe said. ", realsize.WordsOfAGate/20))
		r.After, r.Session = manyFiles(step), fmt.Sprintf("ses-%d", step)
		f.must(f.book.Finish(r, machine))
		f.next()
	}
	waits := false
	f.book.View(func(_ engine.Applied, state engine.State) {
		it := state.Items["sto_1"]
		waits = it.Step == "processed" && !it.Ended
	})
	if !waits {
		t.Fatal("the request does not wait for its stories")
	}
	step := 0
	for i, e := range f.kept {
		if e.Operation != engine.OpFinished {
			continue
		}
		var r engine.Result
		f.must(json.Unmarshal([]byte(e.Evidence), &r))
		r.After = manyFiles(step)
		evidence, err := json.Marshal(r)
		f.must(err)
		f.kept[i].Evidence = string(evidence)
		step++
	}
	return f.kept
}

type shelf struct {
	t          *testing.T
	open, past [][]ledger.Event
	request    []ledger.Event
	first      ledger.Event
	last       ledger.Event
	events     int
	large      int
}

func newShelf(t *testing.T) *shelf {
	t.Helper()
	s := &shelf{t: t, request: wished(t)}
	for end := range 4 {
		life := lived(t, realsize.EventsOfAStory, realsize.WordsOfAGate, end, sixSteps)
		s.open, s.past = append(s.open, life), append(s.past, over(t, life, end%2 == 1))
	}
	s.first = ledger.Append(nil, s.open[0][0])[0]
	return s
}

func openID(i int) string { return fmt.Sprintf("sto_%08x", i) }

func (s *shelf) lives(hold func([]ledger.Event)) {
	const day = 24 * time.Hour
	now, part, size := time.Now(), []ledger.Event(nil), 0
	s.last, s.events = s.first, 1
	flush := func() {
		hold(part)
		part, size = nil, 0
	}
	add := func(id string, life []ledger.Event, from time.Time, span time.Duration) {
		for i, e := range life[1:] {
			e.At, e.Subject = from.Add(span*time.Duration(i)/time.Duration(len(life))).UTC().Format(time.RFC3339Nano), id
			s.last = ledger.Append([]ledger.Event{s.last}, e)[1]
			part, size, s.events = append(part, s.last), size+len(e.Evidence), s.events+1
			if len(e.Evidence) > realsize.LargeEvent {
				s.large++
			}
			if len(part) == 1000 || size > 8<<20 {
				flush()
			}
		}
	}
	each := len(s.past[0]) - 1
	stories := (realsize.Events-realsize.OpenItems*(len(s.open[0])-1)-realsize.Requests*(len(s.request)-1))/each + 1
	ends := func(before, each int) time.Time {
		return now.Add(-2*time.Hour - day*time.Duration(before)/time.Duration(each))
	}
	requests := realsize.Requests
	for i := range stories {
		from := ends(stories-i, realsize.EndedEachDay)
		for requests > 0 && ends(requests, realsize.RequestsEachDay).Before(from) {
			add(fmt.Sprintf("sto_a%07x", requests), s.request, ends(requests, realsize.RequestsEachDay), time.Hour)
			requests--
		}
		add(fmt.Sprintf("sto_e%07x", i), s.past[i%4], from, day/realsize.EndedEachDay)
	}
	for ; requests > 0; requests-- {
		add(fmt.Sprintf("sto_a%07x", requests), s.request, ends(requests, realsize.RequestsEachDay), time.Hour)
	}
	for i := range realsize.OpenItems {
		add(openID(i), s.open[i%4], now.Add(-time.Hour+time.Hour*time.Duration(i)/realsize.OpenItems), time.Hour/realsize.OpenItems)
	}
	flush()
}

func (s *shelf) goesOn() func(int) (ledger.Event, error) {
	lives, at, item := [][]ledger.Event{s.request, s.past[0], s.past[1]}, 1, 0
	return func(int) (ledger.Event, error) {
		life := lives[item%len(lives)]
		e := life[at]
		e.Subject = fmt.Sprintf("sto_f%07x", item)
		if at++; at == len(life) {
			at, item = 1, item+1
		}
		return e, nil
	}
}

func (l *large) tiesGitHub() (settings []string) {
	l.t.Helper()
	g := githubtest.New(l.t)
	g.Installs(7, "acme", []string{"ann-at-github"}, githubtest.Repository{ID: 71, Name: "acme/north"})
	cloudtest.Exec(l.t, l.Owner, fmt.Sprintf("INSERT INTO cloud.github (factory, installation, owner) VALUES (%d, 7, 'acme')", l.id),
		fmt.Sprintf("INSERT INTO cloud.github_repositories (repository, factory, name) VALUES (71, %d, 'acme/north')", l.id))
	return []string{"SATELLE_SERVER_GITHUB_URL=" + g.URL, "SATELLE_SERVER_GITHUB_API_URL=" + g.URL, "SATELLE_SERVER_GITHUB_APP_ID=" + githubtest.ID,
		"SATELLE_SERVER_GITHUB_APP_SLUG=" + githubtest.Slug, "SATELLE_SERVER_GITHUB_APP_CLIENT_ID=" + githubtest.ClientID,
		"SATELLE_SERVER_GITHUB_APP_CLIENT_SECRET=" + githubtest.ClientSecret, "SATELLE_SERVER_GITHUB_APP_PRIVATE_KEY=" + g.PrivateKey, "SATELLE_SERVER_GITHUB_WEBHOOK_SECRET=" + g.WebhookSecret}
}

func (c *crowd) takesTokens(ctx context.Context, given *atomic.Int64) {
	for i, m := range c.all {
		c.running.Go(func() {
			next := time.NewTimer(time.Duration(i) * realsize.EachGitToken / time.Duration(len(c.all)))
			defer next.Stop()
			for {
				select {
				case <-next.C:
				case <-ctx.Done():
					return
				}
				next.Reset(realsize.EachGitToken)
				if c.call("a git token", func(ctx context.Context) error {
					_, err := m.GitToken(ctx, "north")
					return err
				}) == nil {
					given.Add(1)
				}
			}
		})
	}
}

func (l *large) opensAs(who cloudtest.Person, pages map[string]string) (all map[string]*http.Request) {
	l.t.Helper()
	session := l.SignIn(l.server, who).Cookie(l.server, "satelle-session")
	all = map[string]*http.Request{}
	for name, path := range pages {
		page, err := http.NewRequest(http.MethodGet, l.server+path, nil)
		if err != nil {
			l.t.Fatal(err)
		}
		page.AddCookie(session)
		page.Header.Set("Satelle-Sections", "content,menu")
		all[name] = page
	}
	return all
}

func (l *large) awaitsRows(last uint64, server *pinned) {
	l.t.Helper()
	conn := cloudtest.Connect(l.t, l.Owner)
	defer conn.Close(context.Background())
	for end := time.Now().Add(theStateIsMade); ; time.Sleep(500 * time.Millisecond) {
		var filled bool
		var open int
		if err := conn.QueryRow(l.t.Context(), "SELECT EXISTS (SELECT FROM cloud.live WHERE filled IS NOT NULL AND sequence = $1), (SELECT count(*) FROM cloud.live_items WHERE open)", int64(last)).Scan(&filled, &open); err != nil {
			l.t.Fatal(err)
		}
		if filled {
			if open != realsize.OpenItems+realsize.Requests {
				l.t.Fatalf("the factory has %d open items", open)
			}
			return
		}
		if server.isGone() || time.Now().After(end) {
			l.t.Fatalf("the release before does not prepare the factory:\n%s", server.said())
		}
	}
}

func TestTheBuiltServerBearsAFactoryOfRealSizeWithinItsLiveLimits(t *testing.T) {
	folder, before, chosen := os.Getenv("REAL_SIZE_BUILT"), os.Getenv("REAL_SIZE_BEFORE"), os.Getenv("REAL_SIZE_PAGE")
	if folder == "" || before == "" {
		t.Fatal("scripts/real-size.sh builds the programs that this test runs")
	}
	if runtime.NumCPU() < realsize.Processors {
		says(t, exitLacks, fmt.Sprintf("neither passed nor failed: this machine lacks processors, for it has %d and satelle-server runs on %d", runtime.NumCPU(), realsize.Processors))
	}
	const home = "/f/north/"
	pages, lasts := map[string]string{"Active": home, "Stories": home + "stories", "Machines": home + "machines", "Status": home + "status",
		"an open story": home + "stories/" + openID(3), "a finished request": home + "stories/sto_a0000001"}, realsize.Lasts
	if chosen != "" {
		if pages[chosen] == "" {
			t.Fatalf("there is no page %q", chosen)
		}
		pages, lasts = map[string]string{chosen: pages[chosen]}, realsize.LastsForOnePage
	}
	began := time.Now()
	stage := func(what string) { t.Logf("after %s %s", time.Since(began).Round(time.Second), what) }

	s := newShelf(t)
	l := &large{Stage: cloudtest.On(t, cloudtest.Empty(t)), t: t, id: 1, events: []ledger.Event{s.first}}
	atServer, atHub := testutil.Hold(t), testutil.Hold(t)
	l.server = atServer.URL
	every := fmt.Sprintf("0-%d", runtime.NumCPU()-1)
	settings := append(l.settings(l.Server), "SATELLE_SERVER_HUB_URL="+atHub.URL, "SATELLE_SERVER_HUB_LOGIN="+l.HubRole, "SATELLE_SERVER_HUB_PASSWORD="+cloudtest.Password)
	startsServer := func() *pinned {
		server := &pinned{t: t, name: cloud.ServerName}
		server.starts(before, every, settings...)
		server.awaits()
		atServer.PassTo(strings.TrimPrefix(server.address, "http://"))
		return server
	}
	startsHub := func(folder string) *pinned {
		hub := &pinned{t: t, name: cloud.HubName}
		hub.starts(folder, every, "SATELLE_HUB_BASE_URL="+atHub.URL, "SATELLE_HUB_DATABASE_URL="+l.Hub)
		hub.awaits()
		atHub.PassTo(strings.TrimPrefix(hub.address, "http://"))
		return hub
	}
	oldServer := startsServer()
	l.browser = l.SignIn(l.server, cloudtest.Ann)
	bo := cloudtest.Person{Subject: "sub-bo", Email: "bo@example.com", Principal: "bo@example.com"}
	cloudtest.Exec(t, l.Server, "INSERT INTO cloud.factories (account, name) SELECT id, 'north' FROM cloud.accounts",
		"INSERT INTO cloud.accounts (namespace, subject, email, principal) VALUES ('stand-in', 'sub-bo', 'bo@example.com', 'bo@example.com')",
		"INSERT INTO cloud.members (factory, account, name, role) SELECT f.id, a.id, 'bo', 'patron' FROM cloud.factories f, cloud.accounts a WHERE a.subject = 'sub-bo'")
	people := []map[string]*http.Request{l.opensAs(cloudtest.Ann, pages), l.opensAs(bo, pages)}
	github := l.tiesGitHub()
	oldServer.ends()
	cloudtest.Hold(t, l.Server, l.id, l.events)
	cloudtest.Exec(t, l.Server, "INSERT INTO cloud.described (factory, sequence, roles, people) SELECT factory, sequence, set->'Roles', set->'People' FROM (SELECT factory, sequence, (event::json->>'Evidence')::json->'Set' AS set FROM cloud.events) first")
	s.lives(func(part []ledger.Event) { cloudtest.Hold(t, l.Server, l.id, part) })
	if s.events < realsize.Events || s.large < realsize.Requests*realsize.StepsOfARequest {
		t.Fatalf("the factory has %d events, and %d of them are large", s.events, s.large)
	}
	cloudtest.Exec(t, l.Owner, "VACUUM ANALYZE")
	stage(fmt.Sprintf("the database has the factory with %d events", s.events))
	oldServer = startsServer()
	l.awaitsRows(s.last.Sequence, oldServer)
	cloudtest.Exec(t, l.Owner, "VACUUM ANALYZE")
	for _, person := range people {
		for name, page := range person {
			testutil.Until(t, 500*time.Millisecond, "the release before shows "+name, func() bool {
				_, whole := realsize.Shown(t.Context(), page)
				return whole
			}, oldServer.said)
		}
	}
	stage("the release before has prepared the pages of the factory")
	oldHub := startsHub(before)
	c := &crowd{large: l, server: oldServer, hub: oldHub, size: realsize.Machines, atWork: realsize.MachinesAtWork, each: realsize.EachEvent, makes: s.goesOn(), last: s.last}
	c.joins()
	oldServer.ends()
	oldHub.ends()
	stage("the machines have joined, and the release before has ended")

	server := &pinned{t: t, name: cloud.ServerName, bounds: bounded()}
	run := realsize.Begin(realsize.Most)
	server.starts(folder, fmt.Sprintf("0-%d", realsize.Processors-1), append(append(settings, github...), fmt.Sprintf("GOMAXPROCS=%d", realsize.Processors))...)
	if server.bounds == nil {
		server.pauses(realsize.Share)
		t.Log("systemd does not hold satelle-server, so this test does")
	}
	ctx, over := context.WithCancel(t.Context())
	defer over()
	stop := run.Watch(server.name, server.pid, server.gone, realsize.Memory, over)
	ends := func() {
		stop()
		line, within := run.Line()
		if !within {
			t.Logf("satelle-server said:\n%s", server.said())
			says(t, exitFailed, line)
		}
		server.ends()
		says(t, 0, line)
	}
	testutil.Until(t, 10*time.Millisecond, "satelle-server listens", func() bool { return server.hears() || ctx.Err() != nil }, server.said)
	if ctx.Err() != nil {
		ends()
	}
	atServer.PassTo(strings.TrimPrefix(server.address, "http://"))
	loaded, rests := context.WithTimeout(ctx, lasts)
	defer rests()
	for _, person := range people {
		for name, page := range person {
			c.running.Go(func() { run.Opens(loaded, name, page, realsize.EachOpening) })
		}
	}
	c.server, c.hub = server, startsHub(folder)
	for _, m := range c.all {
		m.Server, m.Hub = c.server.address, c.hub.address
	}
	c.callsOn()
	var tokens atomic.Int64
	c.takesTokens(loaded, &tokens)
	stage("the load has begun")
	for loaded.Err() == nil {
		if _, within := run.Line(); chosen != "" && !within {
			rests()
		}
		select {
		case <-loaded.Done():
		case <-time.After(100 * time.Millisecond):
		}
	}
	c.ends()
	stage(fmt.Sprintf("the load is over: %d calls of machines, %d without an answer in time, %d git tokens, %d new events", c.calls.Load(), c.late.Load(), tokens.Load(), c.sent.Load()))
	if line, within := run.Line(); within && ctx.Err() == nil {
		for name := range pages {
			if run.Opened(name) < len(people) {
				t.Fatalf("%s was not shown to each person", name)
			}
		}
		if tokens.Load() == 0 || c.sent.Load() == 0 {
			t.Fatalf("the machines did not work, and the first fault was %v: %s", c.firstFault.Load(), line)
		}
	}
	ends()
}
