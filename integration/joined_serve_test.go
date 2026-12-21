package integration

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/driver"
	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/gitx"
	"github.com/orbelle/satelle/v2/hub"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/replica"
	"github.com/pelletier/go-toml/v2"
)

const sweepInterval = 300 * time.Millisecond

type leaseBearer struct {
	principal string
	scope     hub.Scope
}

type leaseBearers struct {
	f      *factory.Factory
	mu     sync.Mutex
	issued map[string]leaseBearer
	minted []string
}

func (l *leaseBearers) Authenticate(bearer string) (string, error) {
	principal, _, scope, err := l.AuthenticateKind(bearer)
	if scope != nil {
		return "", hub.ErrScoped
	}
	return principal, err
}

func (l *leaseBearers) AuthenticateKind(bearer string) (string, string, *hub.Scope, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	b, ok := l.issued[bearer]
	if !ok {
		return "", "", nil, hub.ErrUnauthenticated
	}
	scope := b.scope
	return b.principal, hub.KindLease, &scope, nil
}

func (l *leaseBearers) requests() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return slices.Clone(l.minted)
}

type exchange struct {
	l      *leaseBearers
	driver string
}

func (x exchange) LeaseCredential(_ context.Context, principal, item string, epoch uint64) (string, error) {
	s, err := x.l.f.Snapshot()
	if err != nil {
		return "", err
	}
	it := s.Items[item]
	if it == nil || it.Lease == nil || it.Lease.Owner != principal || it.Lease.Epoch != epoch || it.Lease.Dispatcher != x.driver ||
		it.Lease.Until <= x.l.f.Now().UnixMilli() {
		return "", fmt.Errorf("403: no live lease of %s epoch %d owned by %s and dispatched by %s", item, epoch, principal, x.driver)
	}
	token := "lease_" + rand.Text()
	x.l.mu.Lock()
	defer x.l.mu.Unlock()
	x.l.issued[token] = leaseBearer{principal: principal, scope: hub.Scope{Item: item, Epoch: epoch}}
	x.l.minted = append(x.l.minted, fmt.Sprintf("%s %s %s %d", x.driver, principal, item, epoch))
	return token, nil
}

type joinedHub struct {
	x      *driverFixture
	f      *factory.Factory
	leases *leaseBearers
	h      http.Handler
	owner  string
	skew   atomic.Int64
	pinned atomic.Int64
}

func (j *joinedHub) now() time.Time {
	base := time.Now()
	if at := j.pinned.Load(); at != 0 {
		base = time.Unix(0, at)
	}
	return base.Add(time.Duration(j.skew.Load()))
}

func (j *joinedHub) pin(ahead time.Duration) { j.pinned.Store(time.Now().Add(ahead).UnixNano()) }

func (j *joinedHub) lapseEveryLease() {
	j.skew.Add(int64(factory.LeaseSeconds*time.Second + 2*time.Second))
}

func (j *joinedHub) state(t *testing.T) *factory.State {
	t.Helper()
	s, err := j.f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func newJoinedHub(t *testing.T) *joinedHub {
	t.Helper()
	return joinedHubOver(t, driverRepo(t, false))
}

func joinedHubOver(t *testing.T, x *driverFixture) *joinedHub {
	t.Helper()
	f, err := factory.Open(filepath.Join(x.project, "runtime"))
	if err != nil {
		t.Fatal(err)
	}
	j := &joinedHub{x: x, f: f, leases: &leaseBearers{f: f, issued: map[string]leaseBearer{}}}
	f.Clock = j.now
	j.h = hub.Server{Factory: f, Auth: hub.Chain{j.leases, hub.TokenFiles{Dir: f.Dir}}}
	for name, p := range j.state(t).Authority {
		if p.Person && slices.Contains(p.Roles, "owner") {
			j.owner = name
		}
	}
	if j.owner == "" {
		t.Fatal("the fixture ledger has no owner")
	}
	return j
}

type front struct {
	srv   *httptest.Server
	down  atomic.Bool
	fault atomic.Pointer[fault]
}

type fault func(r *http.Request, body []byte) (int, string)

type machine struct {
	name, principal, dir, token string
	bin                         string
	env                         []string
	front                       *front
	store                       *replica.Store
	d                           *driver.Driver
	log                         *syncBuffer
}

func replyJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func (j *joinedHub) exchangeAt(m *machine, w http.ResponseWriter, r *http.Request) bool {
	base := m.front.srv.URL
	switch r.URL.Path {
	case "/.well-known/oauth-protected-resource/v1":
		replyJSON(w, 200, map[string]any{"resource": base + "/v1", "authorization_servers": []string{base}, "satelle_client_id": "satelle"})
	case "/.well-known/oauth-authorization-server":
		replyJSON(w, 200, map[string]any{"issuer": base, "authorization_endpoint": base + "/authorize", "token_endpoint": base + "/token",
			"code_challenge_methods_supported": []string{"S256"}})
	case "/token":
		if err := r.ParseForm(); err != nil || r.PostForm.Get("grant_type") != hub.TokenExchangeGrantType || r.PostForm.Get("subject_token") != m.token {
			replyJSON(w, 400, map[string]string{"error": "invalid_grant"})
			return true
		}
		principal := r.PostForm.Get("principal")
		epoch, _ := strconv.ParseUint(r.PostForm.Get("epoch"), 10, 64)
		token, err := exchange{l: j.leases, driver: m.principal}.LeaseCredential(r.Context(), principal, r.PostForm.Get("item"), epoch)
		if err != nil {
			replyJSON(w, 403, map[string]string{"error": "access_denied", "error_description": err.Error()})
			return true
		}
		replyJSON(w, 200, map[string]any{"access_token": token, "token_type": "Bearer", "principal": principal, "kind": hub.KindLease})
	default:
		return false
	}
	return true
}

func (m *machine) serve(t *testing.T, args ...string) *serveProc {
	t.Helper()
	cmd := exec.Command(m.bin, append([]string{"serve", "--tick", "1s"}, args...)...)
	cmd.Dir, cmd.Env = m.dir, commandEnv(t, m.env...)
	p := &serveProc{cmd: cmd, out: &syncBuffer{}, done: make(chan struct{})}
	cmd.Stdout, cmd.Stderr = p.out, p.out
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	go func() { p.err = cmd.Wait(); close(p.done) }()
	t.Cleanup(p.stop)
	return p
}

func (j *joinedHub) machine(t *testing.T, name string) *machine {
	t.Helper()
	m := &machine{name: name, principal: "driver-" + name, dir: filepath.Join(filepath.Dir(j.x.repo), name), log: &syncBuffer{}}
	git(t, filepath.Dir(m.dir), "clone", "-q", filepath.Join(filepath.Dir(j.x.repo), "origin.git"), m.dir)
	writeFile(t, filepath.Join(m.dir, ".satelle", "members.local.toml"),
		fmt.Sprintf("[members.self]\ncheckout = %q\nworktrees = %q\n", m.dir, m.dir+"-wt"))
	if err := j.f.AddPrincipal(j.owner, m.principal, kernel.Principal{Roles: []string{factory.DriverRole}}); err != nil {
		t.Fatal(err)
	}
	token, err := hub.AddToken(j.f, j.owner, m.principal)
	if err != nil {
		t.Fatal(err)
	}
	m.token = token
	m.front = &front{}
	m.front.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cut := func() {
			if conn, _, err := w.(http.Hijacker).Hijack(); err == nil {
				_ = conn.Close()
			}
		}
		if m.front.down.Load() {
			cut()
			return
		}
		if f := m.front.fault.Load(); f != nil {
			body, _ := io.ReadAll(r.Body)
			r.Body = io.NopCloser(bytes.NewReader(body))
			if status, refusal := (*f)(r, body); status != 0 {
				replyJSON(w, status, hub.Reply{Protocol: hub.Protocol, Error: refusal})
				return
			}
		}
		rec := httptest.NewRecorder()
		if !j.exchangeAt(m, rec, r) {
			j.h.ServeHTTP(rec, r)
		}
		if m.front.down.Load() {
			cut()
			return
		}
		maps.Copy(w.Header(), rec.Header())
		w.WriteHeader(rec.Code)
		_, _ = w.Write(rec.Body.Bytes())
	}))
	t.Cleanup(m.front.srv.Close)
	runtime := filepath.Join(m.dir, ".satelle", "runtime")
	if err := replica.Join(t.Context(), runtime, m.front.srv.URL, token); err != nil {
		t.Fatal(err)
	}
	settings := filepath.Join(m.dir, ".satelle", "hub.local.toml")
	b, err := os.ReadFile(settings)
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, settings, string(b)+fmt.Sprintf("host = %q\n", name))
	config := testutil.TempDir(t)
	grant, err := toml.Marshal(map[string]any{"hub": []hub.Credential{{Resource: hub.ResourceOf(m.front.srv.URL), Principal: m.principal,
		Kind: hub.KindDevice, Host: name, AccessToken: token}}})
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(config, "satelle", "hubs.toml"), string(grant))
	m.bin, m.env = j.x.c.bin, append(slices.Clone(j.x.c.env), "XDG_CONFIG_HOME="+config)
	m.store, err = replica.Open(runtime)
	if err != nil {
		t.Fatal(err)
	}
	m.store.Origin, m.store.Clock = factory.Origin{Host: name}, j.now
	m.store.SetBatchEvery(time.Nanosecond)
	m.d = j.driverOn(m)
	t.Cleanup(func() { m.d.Stop(time.Minute) })
	return m
}

func (j *joinedHub) driverOn(m *machine) *driver.Driver {
	return &driver.Driver{Factory: m.store, Control: m.dir, Bin: j.x.c.bin, Log: m.log, Tick: time.Second, SlotDir: j.x.c.slots,
		Host: m.name, Credentials: exchange{l: j.leases, driver: m.principal}, Pull: func(ctx context.Context) error { return m.store.Sync(ctx, false) }}
}

func (m *machine) sweep(t *testing.T, ctx context.Context) {
	t.Helper()
	if err := m.store.Sync(ctx, false); err != nil {
		t.Fatalf("%s: sync: %v\n%s", m.name, err, m.log.String())
	}
	if err := m.d.Sweep(ctx); err != nil && ctx.Err() == nil {
		t.Fatalf("%s: sweep: %v\n%s", m.name, err, m.log.String())
	}
	if err := m.store.Sync(ctx, false); err != nil && ctx.Err() == nil {
		t.Fatalf("%s: sync after the sweep: %v\n%s", m.name, err, m.log.String())
	}
}

func (j *joinedHub) sweepUntil(t *testing.T, m *machine, what string, cond func(*factory.State) bool) *factory.State {
	t.Helper()
	for deadline := time.Now().Add(90 * time.Second); time.Now().Before(deadline); time.Sleep(sweepInterval) {
		m.sweep(t, t.Context())
		if s := j.state(t); cond(s) {
			return s
		}
	}
	t.Fatalf("timed out waiting for %s\n%s%s", what, m.log.String(), m.sessionLogs())
	return nil
}

func (j *joinedHub) storedLog(t *testing.T, id string, epoch uint64) string {
	t.Helper()
	out, _ := sessionLogText(t, j.x.project, id, epoch)
	return out
}

func (m *machine) sessionLogs() string {
	return sessionLogsText(filepath.Join(m.dir, ".satelle", "runtime"))
}

func hubEvents(s *factory.State, id, op string) []factory.Event {
	var out []factory.Event
	for _, e := range s.Events {
		if e.Subject == id && e.Operation == op {
			out = append(out, e)
		}
	}
	return out
}

func evidenceMap(t *testing.T, e factory.Event) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(e.Evidence), &m); err != nil {
		t.Fatalf("%s: %v", e.Operation, err)
	}
	return m
}

func presentedAt(id string, epoch uint64) func(*factory.State) bool {
	return func(s *factory.State) bool {
		for _, e := range hubEvents(s, id, factory.OpPresent) {
			if e.Epoch == epoch {
				return true
			}
		}
		return false
	}
}

func TestAC1AC3AC4AJoinedServeDispatchesAStoryWithItsLeaseHeldAtTheHub(t *testing.T) {
	t.Parallel()
	j := newJoinedHub(t)
	m := j.machine(t, "machine-a")
	id := j.x.story(t, "joined dispatch", "work")
	s := j.sweepUntil(t, m, id+" presented", presentedAt(id, 1))
	waitFor(t, "the session's end", m.log.String, func() bool { return strings.Contains(m.log.String(), "session "+id+"-1 ended") })
	if logs := m.sessionLogs() + j.storedLog(t, id, 1); !strings.Contains(logs, "presented "+id+" at") || strings.Contains(logs, "holds no lease") {
		t.Fatalf("AC4: satelle done with the lease credential did not present and exit cleanly:\n%s", logs)
	}

	if len(hubEvents(s, id, factory.OpSelected)) != 1 || len(hubEvents(s, id, factory.OpLaunch)) != 1 {
		t.Fatalf("AC1: the hub recorded %d agent.selected and %d session.launch", len(hubEvents(s, id, factory.OpSelected)), len(hubEvents(s, id, factory.OpLaunch)))
	}
	claims := hubEvents(s, id, factory.OpClaim)
	if len(claims) != 1 || claims[0].Actor != m.principal {
		t.Fatalf("AC1/AC3: claims %+v, want one by the driver principal %s", claims, m.principal)
	}
	claim := evidenceMap(t, claims[0])
	if claim["for"] != "claude" || claim["dispatcher"] != m.principal || claim["host"] != m.name {
		t.Fatalf("AC3: the claim is not the driver's for agent claude from %s: %v", m.name, claim)
	}
	launch := evidenceMap(t, hubEvents(s, id, factory.OpLaunch)[0])
	if wt, _ := launch["worktree"].(string); !strings.HasPrefix(wt, m.dir+"-wt") {
		t.Fatalf("AC1: the worktree %q is not prepared from the member's checkout on %s", wt, m.name)
	}
	if got := j.leases.requests(); len(got) != 1 || got[0] != fmt.Sprintf("%s claude %s 1", m.principal, id) {
		t.Fatalf("AC3: lease credentials minted %v, want one for (claude, %s, 1) by %s", got, id, m.principal)
	}
	env, args := j.x.given(t, "env", id), j.x.given(t, "args", id)
	if v, _ := envValue(env, "SATELLE_TOKEN_FILE"); v != filepath.Join(m.dir, ".satelle", "runtime", "credentials", id+"-1") {
		t.Errorf("AC3: SATELLE_TOKEN_FILE=%q", v)
	}
	if tok := strings.TrimSpace(j.x.given(t, "token", id)); !strings.HasPrefix(tok, "lease_") {
		t.Errorf("AC3: the session's credential is %q, not its lease credential", tok)
	}
	if strings.Contains(env, m.token) || strings.Contains(args, m.token) || strings.Contains(env, "hubs.toml") {
		t.Error("AC3: the session's environment or arguments hold the driver's grant")
	}
	for _, op := range []string{factory.OpPush, factory.OpPushed, factory.OpPresent} {
		if es := hubEvents(s, id, op); len(es) != 1 || es[0].Actor != "claude" || es[0].Epoch != 1 {
			t.Fatalf("AC4: %s at the hub: %+v", op, es)
		}
	}
	if p, ok := s.PresentedRevision(id); !ok || p.Station != "code" || p.By != "claude" {
		if it := s.Items[id]; it.Station == "code" {
			t.Fatalf("AC4: the station did not present: %+v", p)
		}
	}
}

func TestAC2TwoJoinedServesRaceForOneStoryAndOneClaimWins(t *testing.T) {
	t.Parallel()
	j := newJoinedHub(t)
	a, b := j.machine(t, "machine-a"), j.machine(t, "machine-b")
	id := j.x.story(t, "raced", "await")
	a.d.Installed = func([]string) bool { return false }
	j.sweepUntil(t, a, id+" at code", func(s *factory.State) bool { return s.Items[id].Station == "code" })

	serves := []*serveProc{}
	for _, m := range []*machine{a, b} {
		cmd := exec.Command(j.x.c.bin, "serve", "--once")
		cmd.Dir, cmd.Env = m.dir, commandEnv(t, j.x.c.env...)
		p := &serveProc{cmd: cmd, out: &syncBuffer{}, done: make(chan struct{})}
		cmd.Stdout, cmd.Stderr = p.out, p.out
		serves = append(serves, p)
	}
	for _, p := range serves {
		if err := p.cmd.Start(); err != nil {
			t.Fatal(err)
		}
		go func() { p.err = p.cmd.Wait(); close(p.done) }()
		t.Cleanup(p.stop)
	}
	logs := func() string { return serves[0].out.String() + "\n---\n" + serves[1].out.String() }
	pidFile := filepath.Join(j.x.agentDir, "pid-"+id+"-1")
	within(t, 60*time.Second, "one session", logs, func() bool { _, err := os.Stat(pidFile); return err == nil })
	pid := pidOf(t, pidFile)
	within(t, 60*time.Second, "the serve that did not win to finish its sweep", logs, func() bool { return ended(serves[0].done) || ended(serves[1].done) })
	s := j.state(t)
	if c, l := claimsOf(s, id), len(hubEvents(s, id, factory.OpLaunch)); c != 1 || l != 1 {
		t.Fatalf("AC2: %d claims and %d launches at the hub\n%s", c, l, logs())
	}
	loser, winner := serves[0], serves[1]
	if !ended(loser.done) {
		loser, winner = winner, loser
	}
	if err := loser.err; err != nil {
		t.Fatalf("AC2: the serve that lost exited %v\n%s", err, logs())
	}
	if out := loser.out.String(); strings.Contains(out, "launched") || strings.Contains(out, "claimed epoch") {
		t.Fatalf("AC2: the serve that lost started a session:\n%s", out)
	}
	if out := loser.out.String(); strings.Contains(out, "selected") && !strings.Contains(out, "leased elsewhere") {
		t.Fatalf("AC2: the serve that lost selected %s but did not record it as leased:\n%s", id, out)
	}
	if !strings.Contains(winner.out.String(), "claimed epoch 1") || len(hubEvents(j.state(t), id, factory.OpClaim)) != 1 {
		t.Fatalf("AC2: the claim at the hub is not the winner's\n%s", logs())
	}
	_ = syscall.Kill(-pid, syscall.SIGKILL)
	if err := winner.exit(t, 60*time.Second); err != nil {
		t.Fatalf("AC2: the winning serve: %v\n%s", err, winner.out.String())
	}
}

func TestAC5ARestartedJoinedServeAdoptsItsLiveSessionRenewingItsLeaseAtTheHub(t *testing.T) {
	t.Parallel()
	j := newJoinedHub(t)
	a := j.machine(t, "machine-a")
	id := j.x.story(t, "adopted", "await")
	start := func() *serveProc {
		cmd := exec.Command(j.x.c.bin, "serve")
		cmd.Dir, cmd.Env = a.dir, commandEnv(t, j.x.c.env...)
		p := &serveProc{cmd: cmd, out: &syncBuffer{}, done: make(chan struct{})}
		cmd.Stdout, cmd.Stderr = p.out, p.out
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		go func() { p.err = cmd.Wait(); close(p.done) }()
		t.Cleanup(p.stop)
		return p
	}
	first := start()
	pidFile := filepath.Join(j.x.agentDir, "pid-"+id+"-1")
	within(t, 60*time.Second, id+"'s session", first.out.String, func() bool {
		r := j.state(t).Items[id].Run
		_, err := os.Stat(pidFile)
		return err == nil && r != nil && r.State == factory.RunLive
	})
	pid := pidOf(t, pidFile)
	if err := first.cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	if err := first.exit(t, 60*time.Second); err != nil {
		t.Fatalf("AC5: the stopped serve: %v\n%s", err, first.out.String())
	}
	if !running(pid) {
		t.Fatalf("AC5: the session did not outlive its serve\n%s", first.out.String())
	}
	handed := renewedAt(j.state(t), id)
	second := start()
	within(t, 60*time.Second, "the adoption", second.out.String, func() bool { return strings.Contains(second.out.String(), "adopted session") })
	within(t, 60*time.Second, "a renewal at the hub after the adoption", second.out.String, func() bool {
		s := j.state(t)
		return renewedAt(s, id) > handed && s.Items[id].Lease.Epoch == 1
	})
	s := j.state(t)
	adopted := false
	for _, e := range hubEvents(s, id, factory.OpRunState) {
		if ev := evidenceMap(t, e); ev["adopted"] == true && e.Epoch == 1 {
			adopted = true
		}
	}
	if !adopted || claimsOf(s, id) != 1 || len(hubEvents(s, id, factory.OpLapse)) != 0 {
		t.Fatalf("AC5: adopted %v, claims %d, lapses %d\n%s", adopted, claimsOf(s, id), len(hubEvents(s, id, factory.OpLapse)), second.out.String())
	}
	_ = syscall.Kill(-pid, syscall.SIGKILL)
	if err := second.cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	_ = second.exit(t, 60*time.Second)
}

type fencedRun struct {
	j       *joinedHub
	a, b    *machine
	serveA  *serveProc
	serveB  *serveProc
	id      string
	pid     int
	unpushd string
}

func (r *fencedRun) logs() string {
	out := "--- machine A\n" + r.serveA.out.String()
	if r.serveB != nil {
		out += "--- machine B\n" + r.serveB.out.String()
	}
	return out + r.a.sessionLogs() + r.b.sessionLogs()
}

func (j *joinedHub) launchedOnA(t *testing.T, args ...string) *fencedRun {
	t.Helper()
	r := &fencedRun{j: j, a: j.machine(t, "machine-a"), b: j.machine(t, "machine-b")}
	r.id = j.x.story(t, "fenced", "unpushed-hang")
	r.serveA = r.a.serve(t, args...)
	pidFile := filepath.Join(j.x.agentDir, "pid-"+r.id+"-1")
	within(t, 90*time.Second, "machine A's session", r.logs, func() bool { _, err := os.Stat(pidFile); return err == nil })
	r.pid = pidOf(t, pidFile)
	head, err := gitx.Commit(filepath.Join(r.a.dir+"-wt", r.id), "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	r.unpushd = head
	return r
}

func (r *fencedRun) supersededByB(t *testing.T) {
	t.Helper()
	r.j.lapseEveryLease()
	r.serveB = r.b.serve(t)
	var s *factory.State
	within(t, 90*time.Second, "machine B's claim at epoch 2", r.logs, func() bool {
		s = r.j.state(t)
		return len(hubEvents(s, r.id, factory.OpClaim)) == 2
	})
	lapses := hubEvents(s, r.id, factory.OpLapse)
	if len(lapses) != 1 || lapses[0].Epoch != 1 || lapses[0].Host != r.b.name {
		t.Fatalf("AC6: lapses %+v, want epoch 1's recorded from machine B\n%s", lapses, r.logs())
	}
	superseded := hubEvents(s, r.id, factory.OpSuperseded)
	if len(superseded) != 1 || superseded[0].Epoch != 1 || evidenceMap(t, superseded[0])["host"] != r.a.name {
		t.Fatalf("AC6: session.superseded %+v", superseded)
	}
	claims := hubEvents(s, r.id, factory.OpClaim)
	if c := evidenceMap(t, claims[1]); claims[1].Actor != r.b.principal || c["epoch"] != float64(2) || c["host"] != r.b.name {
		t.Fatalf("AC6: the second claim is not machine B's at epoch 2: %+v", claims)
	}
	if !running(r.pid) {
		t.Fatalf("AC6: machine A's session ended before machine A returned\n%s", r.logs())
	}
	within(t, 90*time.Second, "machine B's session to present at epoch 2", r.logs, func() bool { return presentedAt(r.id, 2)(r.j.state(t)) })
	if err := r.serveB.cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	if err := r.serveB.exit(t, 60*time.Second); err != nil {
		t.Fatalf("machine B's serve: %v\n%s", err, r.logs())
	}
}

func (r *fencedRun) settledOnA(t *testing.T, serve *serveProc) {
	t.Helper()
	log := serve.out.String
	within(t, 60*time.Second, "machine A to stop its superseded session", r.logs, func() bool { return !running(r.pid) })
	within(t, 60*time.Second, "machine A to confirm the superseded run stopped", r.logs, func() bool {
		return len(r.j.state(t).Items[r.id].Superseded) == 0 && strings.Contains(log(), "never reuses it")
	})
	s := r.j.state(t)
	stopped := false
	for _, e := range hubEvents(s, r.id, factory.OpRunState) {
		if ev := evidenceMap(t, e); e.Epoch == 1 && ev["state"] == factory.RunStopped && ev["superseded"] == true {
			stopped = true
		}
	}
	if !stopped {
		t.Fatalf("AC6: no stop of the superseded run of epoch 1 recorded\n%s", r.logs())
	}
	orphans := hubEvents(s, r.id, "lease.orphan")
	if len(orphans) != 1 || orphans[0].Epoch != 1 || orphans[0].Actor != r.a.principal {
		t.Fatalf("AC6: lease.orphan %+v\n%s", orphans, r.logs())
	}
	branch := fmt.Sprintf("orphan/%s-1", r.id)
	if ev := evidenceMap(t, orphans[0]); ev["branch"] != branch || ev["revision"] != r.unpushd {
		t.Fatalf("AC6: the orphan names %v", ev)
	}
	if tip, err := gitx.Commit(r.a.dir, "refs/heads/"+branch); err != nil || tip != r.unpushd {
		t.Fatalf("AC6: %s on machine A is %q (%v), not the unpushed commit %s", branch, tip, err, r.unpushd)
	}
	if _, err := os.Stat(filepath.Join(r.a.dir+"-wt", r.id)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("AC6: machine A kept the fenced tree: %v", err)
	}
	if gitx.HasCommit(r.a.dir, "refs/heads/"+gitx.StoryBranch(r.id)) {
		t.Fatal("AC6: machine A kept the story branch holding the unpushed commit")
	}
	for _, e := range hubEvents(s, r.id, factory.OpLaunch) {
		if wt, _ := evidenceMap(t, e)["worktree"].(string); e.Epoch > 1 && strings.HasPrefix(wt, r.a.dir+"-wt") {
			t.Fatalf("AC6: machine A reused its tree for epoch %d", e.Epoch)
		}
	}
}

func TestAC6AMachineThatReturnsAfterAnotherClaimedItsStoryStopsItsSessionAndKeepsItsCommits(t *testing.T) {
	t.Parallel()
	j := newJoinedHub(t)
	r := j.launchedOnA(t)
	r.a.front.down.Store(true)
	r.supersededByB(t)
	r.a.front.down.Store(false)
	within(t, 60*time.Second, "machine A's renewal to be refused as fenced", r.logs, func() bool {
		return strings.Contains(r.serveA.out.String(), "was settled elsewhere")
	})
	r.settledOnA(t, r.serveA)
}

func TestAC6ASupersededSessionThatEndsOnItsOwnAfterItsMachineReturnsIsKeptAsAnOrphan(t *testing.T) {
	t.Parallel()
	j := newJoinedHub(t)
	r := j.launchedOnA(t, "--tick", "140s")
	r.a.front.down.Store(true)
	r.supersededByB(t)
	r.a.front.down.Store(false)
	within(t, 60*time.Second, "machine A to learn its run was superseded", r.logs, func() bool {
		s, err := r.a.store.Snapshot()
		return err == nil && len(s.Items[r.id].Superseded) == 1
	})
	if err := syscall.Kill(-r.pid, syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	r.settledOnA(t, r.serveA)
	if strings.Contains(r.serveA.out.String(), "was settled elsewhere") {
		t.Fatalf("AC6: machine A's renewal ran before its session ended on its own\n%s", r.logs())
	}
}

func TestAC6AMachineThatCrashedPastTheLeaseConfirmsItsSupersededRunBeforeItClaimsAgain(t *testing.T) {
	t.Parallel()
	j := newJoinedHub(t)
	r := j.launchedOnA(t)
	if err := r.serveA.cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	<-r.serveA.done
	r.supersededByB(t)
	_, err := r.a.store.Claim("claude", factory.Claim{Item: r.id, Selection: `{"chosen":"claude"}`})
	if err == nil || !strings.Contains(err.Error(), "superseded") || !strings.Contains(err.Error(), r.a.name) {
		t.Fatalf("AC6: machine A claimed while its own superseded run is unconfirmed: %v\n%s", err, r.logs())
	}
	if !running(r.pid) {
		t.Fatal("AC6: the crashed machine's session ended on its own")
	}
	restarted := r.a.serve(t)
	r.serveA = restarted
	r.settledOnA(t, restarted)
}
