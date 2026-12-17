package integration

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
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
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/replica"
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
}

func (j *joinedHub) now() time.Time { return time.Now().Add(time.Duration(j.skew.Load())) }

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
	x := driverRepo(t, false)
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
	srv  *httptest.Server
	down atomic.Bool
}

type machine struct {
	name, principal, dir, token string
	front                       *front
	store                       *replica.Store
	d                           *driver.Driver
	log                         *syncBuffer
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
		if m.front.down.Load() {
			if conn, _, err := w.(http.Hijacker).Hijack(); err == nil {
				_ = conn.Close()
			}
			return
		}
		j.h.ServeHTTP(w, r)
	}))
	t.Cleanup(m.front.srv.Close)
	runtime := filepath.Join(m.dir, ".satelle", "runtime")
	if err := replica.Join(t.Context(), runtime, m.front.srv.URL, token); err != nil {
		t.Fatal(err)
	}
	m.store, err = replica.Open(runtime)
	if err != nil {
		t.Fatal(err)
	}
	m.store.Origin, m.store.Clock = factory.Origin{Host: name}, j.now
	m.d = j.driverOn(m)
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

func (m *machine) sessionLogs() string {
	var out strings.Builder
	logs, _ := filepath.Glob(filepath.Join(m.dir, ".satelle", "runtime", "logs", "*.log"))
	for _, p := range logs {
		b, _ := os.ReadFile(p)
		fmt.Fprintf(&out, "--- %s\n%s", filepath.Base(p), b)
	}
	return out.String()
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
		cmd.Dir, cmd.Env = m.dir, cleanEnv(j.x.c.env...)
		p := &serveProc{cmd: cmd, out: &syncBuffer{}, done: make(chan struct{})}
		cmd.Stdout, cmd.Stderr = p.out, p.out
		serves = append(serves, p)
	}
	for _, p := range serves {
		if err := p.cmd.Start(); err != nil {
			t.Fatal(err)
		}
		go func() { p.err = p.cmd.Wait(); close(p.done) }()
		t.Cleanup(func() {
			if !ended(p.done) {
				_ = p.cmd.Process.Kill()
				<-p.done
			}
		})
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
		cmd.Dir, cmd.Env = a.dir, cleanEnv(j.x.c.env...)
		p := &serveProc{cmd: cmd, out: &syncBuffer{}, done: make(chan struct{})}
		cmd.Stdout, cmd.Stderr = p.out, p.out
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		go func() { p.err = cmd.Wait(); close(p.done) }()
		t.Cleanup(func() {
			if !ended(p.done) {
				_ = cmd.Process.Kill()
				<-p.done
			}
		})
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
	handed := len(j.state(t).Events)
	second := start()
	within(t, 60*time.Second, "the adoption", second.out.String, func() bool { return strings.Contains(second.out.String(), "adopted session") })
	within(t, 60*time.Second, "a renewal at the hub after the adoption", second.out.String, func() bool {
		renewed := false
		for _, e := range j.state(t).Events[handed:] {
			if e.Subject == id && e.Operation == factory.OpRenew && e.Actor == a.principal && e.Epoch == 1 {
				renewed = true
			}
		}
		return renewed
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
	id      string
	pid     int
	unpushd string
}

func (j *joinedHub) supersededByB(t *testing.T, ctxA context.Context) *fencedRun {
	t.Helper()
	r := &fencedRun{j: j, a: j.machine(t, "machine-a"), b: j.machine(t, "machine-b")}
	r.id = j.x.story(t, "fenced", "unpushed-hang")
	pidFile := filepath.Join(j.x.agentDir, "pid-"+r.id+"-1")
	for deadline := time.Now().Add(90 * time.Second); ; time.Sleep(sweepInterval) {
		r.a.sweep(t, ctxA)
		if _, err := os.Stat(pidFile); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("machine A's session never started\n%s", r.a.log.String())
		}
	}
	r.pid = pidOf(t, pidFile)
	tree := filepath.Join(r.a.dir+"-wt", r.id)
	head, err := gitx.Commit(tree, "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	r.unpushd = head
	r.a.front.down.Store(true)
	j.lapseEveryLease()
	s := j.sweepUntil(t, r.b, "machine B's claim at epoch 2", func(s *factory.State) bool {
		it := s.Items[r.id]
		return it.Lease != nil && it.Lease.Epoch == 2 || len(hubEvents(s, r.id, factory.OpClaim)) == 2
	})
	lapses := hubEvents(s, r.id, factory.OpLapse)
	if len(lapses) != 1 || lapses[0].Epoch != 1 || lapses[0].Host != r.b.name {
		t.Fatalf("AC6: lapses %+v, want epoch 1's recorded from machine B", lapses)
	}
	superseded := hubEvents(s, r.id, factory.OpSuperseded)
	if len(superseded) != 1 || superseded[0].Epoch != 1 || evidenceMap(t, superseded[0])["host"] != r.a.name {
		t.Fatalf("AC6: session.superseded %+v", superseded)
	}
	claims := hubEvents(s, r.id, factory.OpClaim)
	if c := evidenceMap(t, claims[len(claims)-1]); claims[len(claims)-1].Actor != r.b.principal || c["epoch"] != float64(2) || c["host"] != r.b.name {
		t.Fatalf("AC6: the second claim is not machine B's at epoch 2: %+v", claims)
	}
	if !running(r.pid) {
		t.Fatal("AC6: machine A's session ended before machine A returned")
	}
	j.sweepUntil(t, r.b, "machine B's session to present at epoch 2", presentedAt(r.id, 2))
	return r
}

func (r *fencedRun) settledOnA(t *testing.T) {
	t.Helper()
	within(t, 30*time.Second, "machine A to stop its superseded session", r.a.log.String, func() bool { return !running(r.pid) })
	within(t, 30*time.Second, "machine A to confirm the superseded run stopped", r.a.log.String, func() bool {
		return len(r.j.state(t).Items[r.id].Superseded) == 0 && strings.Contains(r.a.log.String(), "never reuses it")
	})
	s := r.j.state(t)
	stopped := false
	for _, e := range hubEvents(s, r.id, factory.OpRunState) {
		if ev := evidenceMap(t, e); e.Epoch == 1 && ev["state"] == factory.RunStopped && ev["superseded"] == true {
			stopped = true
		}
	}
	if !stopped {
		t.Fatalf("AC6: no stop of the superseded run of epoch 1 recorded\n%s", r.a.log.String())
	}
	orphans := hubEvents(s, r.id, "lease.orphan")
	if len(orphans) != 1 || orphans[0].Epoch != 1 || orphans[0].Actor != r.a.principal {
		t.Fatalf("AC6: lease.orphan %+v\n%s", orphans, r.a.log.String())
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
}

func TestAC6AMachineThatReturnsAfterAnotherClaimedItsStoryStopsItsSessionAndKeepsItsCommits(t *testing.T) {
	t.Parallel()
	j := newJoinedHub(t)
	r := j.supersededByB(t, t.Context())
	r.a.front.down.Store(false)
	within(t, 30*time.Second, "machine A's renewal to be refused as fenced", r.a.log.String, func() bool {
		return strings.Contains(r.a.log.String(), "was settled elsewhere")
	})
	r.settledOnA(t)
}

func TestAC6AMachineThatCrashedPastTheLeaseConfirmsItsSupersededRunBeforeItClaimsAgain(t *testing.T) {
	t.Parallel()
	j := newJoinedHub(t)
	crashed, crash := context.WithCancel(t.Context())
	r := j.supersededByB(t, crashed)
	crash()
	r.a.d.Stop(10 * time.Second)
	r.a.front.down.Store(false)
	_, err := r.a.store.Claim("claude", factory.Claim{Item: r.id, Selection: `{"chosen":"claude"}`})
	if err == nil || !strings.Contains(err.Error(), "superseded") || !strings.Contains(err.Error(), r.a.name) {
		t.Fatalf("AC6: machine A claimed while its own superseded run is unconfirmed: %v", err)
	}
	if !running(r.pid) {
		t.Fatal("AC6: the crashed machine's session ended on its own")
	}
	r.a.d = j.driverOn(r.a)
	r.a.sweep(t, t.Context())
	r.settledOnA(t)
}
