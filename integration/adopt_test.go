package integration

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
)

// sto_115d1d2e: a restarted satelle serve adopts the live sessions an
// earlier serve on this host left running, settles at once the ones that
// died meanwhile, leaves alone what is not its own, hands its sessions
// over when interrupted or terminated, and drains on satelle serve --drain.

// goneDriver names a driver process on this host that has exited.
func goneDriver(t *testing.T) string {
	t.Helper()
	cmd := fixtureCommand(t, "true")
	if err := cmd.Run(); err != nil {
		t.Fatal(err)
	}
	host, _ := os.Hostname()
	return fmt.Sprintf("%s:%d:gonegone", host, cmd.ProcessState.Pid())
}

// liveDriver names a driver process on this host that still runs.
func liveDriver(t *testing.T) string {
	t.Helper()
	pid, _ := lingering(t)
	host, _ := os.Hostname()
	return fmt.Sprintf("%s:%d:livelive", host, pid)
}

// adopter is an in-process driver over the fixture's ledger that, while
// launch is false, can launch no agent (so nothing it sweeps is
// dispatched).
func (x *driverFixture) adopter(t *testing.T) (*inProcess, *atomic.Bool) {
	t.Helper()
	p := x.inProcess(t, nil)
	launch := &atomic.Bool{}
	p.d.Installed = func(argv []string) bool {
		if !launch.Load() {
			return false
		}
		_, err := exec.LookPath(argv[0])
		return err == nil
	}
	return p, launch
}

// atCode raises a story per title and sweeps them to the code station.
func (x *driverFixture) atCode(t *testing.T, p *inProcess, behaviour string, titles ...string) []string {
	t.Helper()
	var ids []string
	for _, title := range titles {
		ids = append(ids, x.story(t, title, behaviour))
	}
	if err := p.d.Sweep(t.Context()); err != nil {
		t.Fatal(err)
	}
	s, _ := p.f.Snapshot()
	for _, id := range ids {
		if it := s.Items[id]; it.Station != "code" || it.Lease != nil {
			t.Fatalf("%s at %s, lease %+v\n%s", id, it.Station, it.Lease, p.log.String())
		}
	}
	return ids
}

// leaveSession claims id as the driver does (a dispatched lease held by
// agent claude) and records run as its session, live, as a driver that
// then stopped leaves it.
func leaveSession(t *testing.T, f *factory.Factory, id string, run factory.Run) uint64 {
	t.Helper()
	it, err := f.Claim("claude", factory.Claim{Item: id, Selection: `{"chosen":"claude"}`})
	if err != nil {
		t.Fatal(err)
	}
	epoch := it.Lease.Epoch
	run.Session = fmt.Sprintf("%s-%d", id, epoch)
	run.Launcher = cmpOr(run.Launcher, "headless")
	if err := f.RecordLaunch(id, epoch, run, map[string]string{"agent": "claude", "session": run.Session, "launcher": run.Launcher}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.SetRunState(id, epoch, factory.RunLive, run.Group, "launched"); err != nil {
		t.Fatal(err)
	}
	return epoch
}

func cmpOr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// pastFactory is the fixture's ledger with a clock a lease ago, so what it
// claims has expired now.
func (x *driverFixture) pastFactory(t *testing.T) *factory.Factory {
	t.Helper()
	f, err := factory.Open(filepath.Join(x.project, "runtime"))
	if err != nil {
		t.Fatal(err)
	}
	f.Clock = func() time.Time { return time.Now().Add(-2 * factory.LeaseSeconds * time.Second) }
	return f
}

func renewsOf(s *factory.State, id string) int {
	n := 0
	for _, e := range s.Events {
		if e.Subject == id && e.Operation == "renew" {
			n++
		}
	}
	return n
}

func opsOf(s *factory.State, id, op string) int {
	n := 0
	for _, e := range s.Events {
		if e.Subject == id && e.Operation == op {
			n++
		}
	}
	return n
}

func lapseCauses(t *testing.T, s *factory.State, id string) []string {
	t.Helper()
	var out []string
	for _, l := range evidenceOf[struct{ Cause string }](t, s, factory.OpLapse, id) {
		out = append(out, l.Cause)
	}
	return out
}

func ended(ch <-chan struct{}) bool {
	select {
	case <-ch:
		return true
	default:
		return false
	}
}

// within polls cond for up to d.
func within(t *testing.T, d time.Duration, what string, log func() string, cond func() bool) {
	t.Helper()
	for deadline := time.Now().Add(d); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if cond() {
			return
		}
	}
	t.Fatalf("timed out after %s waiting for %s\n%s", d, what, log())
}

// AC1, AC2: a live dispatched lease whose session is still alive on this
// host, and whose driver is gone, is adopted by the restarted driver's
// sweep, whether a headless session (its process group) or a
// launcher-held one (its recorded alive probe, stop command and
// directory): it is supervised, and so counts against max_parallel, its
// lease is renewed at once under the recorded holder and epoch, the
// adoption is logged and recorded, nothing lapses or is dispatched again,
// and the session is followed until it ends.
func TestRestartedDriverAdoptsLiveSessions(t *testing.T) {
	t.Parallel()
	x := driverRepo(t, false) // [driver] max_parallel = 2
	p, launch := x.adopter(t)
	// The first renewal must not wait for a tick: the tick is long, and the
	// renewals are awaited for half of it (room for a loaded -race run).
	p.d.Tick = 10 * time.Second
	ids := x.atCode(t, p, "", "headless", "held by a launcher", "queued")
	headless, held, queued := ids[0], ids[1], ids[2]
	pid, gone := lingering(t)
	from := goneDriver(t)
	leaveSession(t, p.f, headless, factory.Run{Group: pid, Dir: x.repo, Driver: from})
	dir := t.TempDir()
	mark := filepath.Join(dir, "running")
	writeFile(t, mark, "")
	leaveSession(t, p.f, held, factory.Run{Launcher: "hc", Alive: []string{"test", "-e", "running"},
		Stop: []string{"rm", "-f", "running"}, Dir: dir, Driver: goneDriver(t)})
	before, _ := p.f.Snapshot()

	ctx, cancel := context.WithCancel(t.Context())
	defer func() { cancel(); p.d.Wait() }()
	launch.Store(true) // the queued story could be launched, but for the slots
	if err := p.d.Sweep(ctx); err != nil {
		t.Fatal(err)
	}
	if got := p.d.Supervised(); !slices.Equal(got, []string{headless, held}) && !slices.Equal(got, []string{held, headless}) {
		t.Fatalf("supervised %v, want %s and %s\n%s", got, headless, held, p.log.String())
	}
	within(t, p.d.Tick/2, "the immediate renewals", p.log.String, func() bool {
		s, _ := p.f.Snapshot()
		for _, id := range []string{headless, held} {
			if renewsOf(s, id) <= renewsOf(before, id) || s.Items[id].Lease.Until <= before.Items[id].Lease.Until {
				return false
			}
		}
		return true
	})
	s, _ := p.f.Snapshot()
	host, _ := os.Hostname()
	for _, id := range []string{headless, held} {
		it, was := s.Items[id], before.Items[id]
		if it.Lease.Epoch != was.Lease.Epoch || it.Lease.Owner != "claude" || it.Run.State != factory.RunLive || it.Run.Driver == was.Run.Driver ||
			!strings.HasPrefix(it.Run.Driver, host+":") || len(lapsesOf(s, id)) != 0 || claimsOf(s, id) != 1 {
			t.Fatalf("%s: lease %+v run %+v lapses %v claims %d\n%s", id, it.Lease, it.Run, lapsesOf(s, id), claimsOf(s, id), p.log.String())
		}
		if !strings.Contains(p.log.String(), id+": adopted session "+it.Run.Session) {
			t.Fatalf("the adoption of %s was not logged:\n%s", id, p.log.String())
		}
		adoptions := evidenceOf[struct {
			Adopted      bool
			Driver, From string
		}](t, s, factory.OpRunState, id)
		if last := adoptions[len(adoptions)-1]; !last.Adopted || last.From != was.Run.Driver || last.Driver != it.Run.Driver {
			t.Fatalf("%s: adoption evidence %+v", id, last)
		}
	}
	if !strings.Contains(p.log.String(), "by its process group") || !strings.Contains(p.log.String(), "launcher hc's probe") {
		t.Fatalf("the adoptions do not say how the sessions are supervised:\n%s", p.log.String())
	}
	// max_parallel = 2: the adopted sessions take both slots.
	if claimsOf(s, queued) != 0 {
		t.Fatalf("%s was dispatched beside the adopted sessions\n%s", queued, p.log.String())
	}
	if ended(gone) {
		t.Fatal("adoption stopped the session")
	}

	// The sessions end without satelle done: their supervisor settles them.
	_ = syscall.Kill(-pid, syscall.SIGKILL)
	if err := os.Remove(mark); err != nil {
		t.Fatal(err)
	}
	within(t, 3*p.d.Tick, "the ended sessions to be settled", p.log.String, func() bool {
		s, _ := p.f.Snapshot()
		return len(lapsesOf(s, headless)) == 1 && len(lapsesOf(s, held)) == 1
	})
	s, _ = p.f.Snapshot()
	for _, id := range []string{headless, held} {
		if c := lapseCauses(t, s, id); !slices.Equal(c, []string{factory.LapseEnded}) || s.Items[id].Run.State != factory.RunStopped {
			t.Fatalf("%s: lapses %v, run %+v\n%s", id, c, s.Items[id].Run, p.log.String())
		}
	}
}

// AC3, AC4: a restarted driver adopts only what it may.
//
// AC3: a session that died while serve was down (its process group, or its
// launcher's probe, reports absent) is not adopted: it is recorded stopped
// and its live lease is settled at once (lapse, cause ended), long before
// the lease would expire, and a later sweep dispatches the story again.
//
// AC4: nothing that is not this host's, whose driver still runs, whose
// probe cannot tell, or whose lease has expired is adopted. Live leases of
// the first three are left alone (no lapse, no stop, no second session);
// expired leases are settled by the lapse and reconcile path, which stops
// this host's session but never another host's.
func TestRestartedDriverSettlesTheDeadAndLeavesAloneWhatItCannotAdopt(t *testing.T) {
	t.Parallel()
	x := driverRepo(t, false)
	x.setParallel(t, 8) // the live leases left alone must not hold up the others' reconcile
	p, launch := x.adopter(t)
	ids := x.atCode(t, p, "work", "died headless", "died under a launcher",
		"foreign", "driver alive", "unknown", "expired", "foreign expired")
	deadGroup, deadHeld := ids[0], ids[1]
	foreign, alive, unknown, expired, foreignExpired := ids[2], ids[3], ids[4], ids[5], ids[6]
	dead := fixtureCommand(t, "true")
	if err := dead.Run(); err != nil {
		t.Fatal(err)
	}
	leaveSession(t, p.f, deadGroup, factory.Run{Group: dead.ProcessState.Pid(), Dir: x.repo, Driver: goneDriver(t)})
	leaveSession(t, p.f, deadHeld, factory.Run{Launcher: "hc", Alive: []string{"sh", "-c", "exit 1"}, Dir: t.TempDir(), Driver: goneDriver(t)})
	g1, e1 := lingering(t)
	g2, e2 := lingering(t)
	g4, e4 := lingering(t)
	g5, e5 := lingering(t)
	leaveSession(t, p.f, foreign, factory.Run{Group: g1, Dir: x.repo, Driver: "elsewhere.invalid:4242:foreign0"})
	leaveSession(t, p.f, alive, factory.Run{Group: g2, Dir: x.repo, Driver: liveDriver(t)})
	leaveSession(t, p.f, unknown, factory.Run{Launcher: "hc", Alive: []string{"sh", "-c", "exit 2"}, Dir: t.TempDir(), Driver: goneDriver(t)})
	past := x.pastFactory(t)
	leaveSession(t, past, expired, factory.Run{Group: g4, Dir: x.repo, Driver: goneDriver(t)})
	leaveSession(t, past, foreignExpired, factory.Run{Group: g5, Dir: x.repo, Driver: "elsewhere.invalid:4242:foreign1"})
	s, _ := p.f.Snapshot()
	now := time.Now().UnixMilli()
	for _, id := range []string{deadGroup, deadHeld} {
		if s.Items[id].Lease.Until-now < (factory.LeaseSeconds-30)*1000 {
			t.Fatalf("%s's lease is not fresh: %+v", id, s.Items[id].Lease)
		}
	}

	if err := p.d.Sweep(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := p.d.Supervised(); len(got) != 0 {
		t.Fatalf("adopted %v\n%s", got, p.log.String())
	}
	s, _ = p.f.Snapshot()
	// AC3: settled at once.
	for _, id := range []string{deadGroup, deadHeld} {
		it := s.Items[id]
		if c := lapseCauses(t, s, id); !slices.Equal(c, []string{factory.LapseEnded}) || it.Lease != nil || it.Run.State != factory.RunStopped || it.Hold != nil {
			t.Fatalf("%s: lapses %v lease %+v run %+v hold %+v\n%s", id, c, it.Lease, it.Run, it.Hold, p.log.String())
		}
	}
	// AC4: left alone.
	for _, id := range []string{foreign, alive, unknown} {
		it := s.Items[id]
		if it.Lease == nil || it.Lease.Epoch != 1 || len(lapsesOf(s, id)) != 0 || claimsOf(s, id) != 1 || it.Run.State != factory.RunLive {
			t.Fatalf("%s: lease %+v run %+v lapses %v claims %d\n%s", id, it.Lease, it.Run, lapsesOf(s, id), claimsOf(s, id), p.log.String())
		}
	}
	for _, id := range []string{expired, foreignExpired} {
		if c := lapseCauses(t, s, id); !slices.Equal(c, []string{factory.LapseExpired}) || claimsOf(s, id) != 1 {
			t.Fatalf("%s: lapses %v claims %d\n%s", id, c, claimsOf(s, id), p.log.String())
		}
	}
	// This host's expired session is reconciled (stopped); another host's
	// is left as recorded, for its own host to settle once this host's
	// claim supersedes it (SPEC 22.1 decision 2), and is never stopped.
	if !endedWithin(e4, 10*time.Second) || s.Items[expired].Run.State != factory.RunStopped {
		t.Fatalf("the expired session on this host was not reconciled: %+v\n%s", s.Items[expired].Run, p.log.String())
	}
	if it := s.Items[foreignExpired]; it.Run.State != factory.RunLive || len(it.Superseded) != 0 {
		t.Fatalf("another host's session: %+v\n%s", it.Run, p.log.String())
	}
	for name, e := range map[string]<-chan struct{}{"foreign": e1, "driver alive": e2, "foreign expired": e5} {
		if ended(e) {
			t.Fatalf("the %s session was stopped\n%s", name, p.log.String())
		}
	}

	// AC3: a later sweep dispatches the settled stories again. The leases
	// left alone are released first: they hold both of agent claude's own
	// max_parallel slots.
	for _, id := range []string{foreign, alive, unknown} {
		if err := p.f.Release("claude", id, 1); err != nil {
			t.Fatal(err)
		}
	}
	launch.Store(true)
	if err := p.d.Sweep(t.Context()); err != nil {
		t.Fatal(err)
	}
	p.d.Wait()
	s, _ = p.f.Snapshot()
	for _, id := range []string{deadGroup, deadHeld} {
		if claimsOf(s, id) != 2 || opsOf(s, id, factory.OpLaunch) != 2 {
			t.Fatalf("%s was not dispatched again: %d claims\n%s", id, claimsOf(s, id), p.log.String())
		}
	}
}

// serveProc is a satelle serve running in the background.
type serveProc struct {
	cmd  *exec.Cmd
	out  *syncBuffer
	done chan struct{}
	err  error
}

func (x *driverFixture) startServe(t *testing.T, args ...string) *serveProc {
	t.Helper()
	cmd := exec.Command(x.c.bin, append([]string{"serve"}, args...)...)
	cmd.Dir, cmd.Env = x.repo, commandEnv(t, x.c.env...)
	p := &serveProc{cmd: cmd, out: &syncBuffer{}, done: make(chan struct{})}
	cmd.Stdout, cmd.Stderr = p.out, p.out
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	go func() { p.err = cmd.Wait(); close(p.done) }()
	t.Cleanup(p.stop)
	return p
}

func (p *serveProc) stop() {
	if ended(p.done) {
		return
	}
	_ = p.cmd.Process.Signal(syscall.SIGTERM)
	select {
	case <-p.done:
	case <-time.After(30 * time.Second):
		_ = p.cmd.Process.Kill()
		<-p.done
	}
}

// exit waits up to d for serve to exit and returns its error.
func (p *serveProc) exit(t *testing.T, d time.Duration) error {
	t.Helper()
	select {
	case <-p.done:
		return p.err
	case <-time.After(d):
		t.Fatalf("serve still runs after %s\n%s", d, p.out.String())
		return nil
	}
}

func (p *serveProc) running() bool { return !ended(p.done) }

// launchedAwait waits until serve has launched id's session (an await
// agent) and returns the session's pid.
func (x *driverFixture) launchedAwait(t *testing.T, srv *serveProc, id string) int {
	t.Helper()
	pidFile := filepath.Join(x.agentDir, "pid-"+id+"-1")
	within(t, 60*time.Second, id+"'s session", srv.out.String, func() bool {
		r := snapshotOf(t, x.project).Items[id].Run
		_, err := os.Stat(pidFile)
		return err == nil && r != nil && r.State == factory.RunLive
	})
	return pidOf(t, pidFile)
}

// presentedOnce checks that id's one session presented its work under
// epoch 1: one claim, one launch, no lapse.
func (x *driverFixture) presentedOnce(t *testing.T, id, log string) {
	t.Helper()
	s := snapshotOf(t, x.project)
	it := s.Items[id]
	if claimsOf(s, id) != 1 || opsOf(s, id, factory.OpLaunch) != 1 || len(lapsesOf(s, id)) != 0 || opsOf(s, id, "present") != 1 ||
		it.Run.State != factory.RunStopped {
		t.Fatalf("%s: claims %d launches %d lapses %v presents %d run %+v\n%s", id, claimsOf(s, id), opsOf(s, id, factory.OpLaunch),
			lapsesOf(s, id), opsOf(s, id, "present"), it.Run, log)
	}
}

// AC5, AC1, AC6 end to end (headless): satelle serve, terminated while a
// performer session works, starts nothing more, renews the session's lease
// once, leaves the session running and exits 0. The next serve adopts the
// session (its process group). satelle serve --drain then makes that serve
// start no new work and keep renewing the live lease until the session has
// presented and exited, and exit 0; with no serve running, --drain fails.
func TestServeHandsOverAdoptsAndDrains(t *testing.T) {
	t.Parallel()
	x := driverRepo(t, false)
	id := x.story(t, "handed over", "await")
	srv := x.startServe(t, "--adopt-existing", "--interval", "100ms", "--tick", "200ms")
	pid := x.launchedAwait(t, srv, id)
	if strings.Contains(srv.out.String(), "leases lapse") || !strings.Contains(srv.out.String(), "hand live sessions over") {
		t.Fatalf("banner:\n%s", srv.out.String())
	}
	// AC5: a SIGTERM hands the session over.
	sent := time.Now()
	if err := srv.cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	if err := srv.exit(t, 30*time.Second); err != nil {
		t.Fatalf("serve exited %v\n%s", err, srv.out.String())
	}
	if !running(pid) {
		t.Fatalf("serve stopped its session on SIGTERM\n%s", srv.out.String())
	}
	s := snapshotOf(t, x.project)
	it := s.Items[id]
	if it.Lease == nil || it.Lease.Epoch != 1 || it.Lease.Until < sent.UnixMilli()+factory.LeaseSeconds*1000-50 ||
		len(lapsesOf(s, id)) != 0 || !strings.Contains(srv.out.String(), id+": handed over session "+id+"-1") {
		t.Fatalf("after hand-over: lease %+v lapses %v\n%s", it.Lease, lapsesOf(s, id), srv.out.String())
	}
	if _, err := os.Stat(filepath.Join(x.project, "runtime", "serve.pid")); !os.IsNotExist(err) {
		t.Fatalf("serve.pid left behind: %v", err)
	}

	// AC1: the next serve adopts it.
	next := x.startServe(t, "--interval", "100ms", "--tick", "200ms")
	within(t, 30*time.Second, "the adoption", next.out.String, func() bool {
		return strings.Contains(next.out.String(), id+": adopted session "+id+"-1")
	})
	// AC6: drained, it starts nothing new and keeps the lease renewed.
	if out := x.c.expect(0, x.repo, "serve", "--drain"); !strings.Contains(out, "is draining") {
		t.Fatalf("drain: %s", out)
	}
	within(t, 10*time.Second, "the drain", next.out.String, func() bool { return strings.Contains(next.out.String(), "draining:") })
	later := x.story(t, "raised while draining", "work")
	renews := renewsOf(snapshotOf(t, x.project), id)
	within(t, 10*time.Second, "renewals while draining", next.out.String, func() bool {
		return renewsOf(snapshotOf(t, x.project), id) >= renews+2
	})
	if !next.running() || !running(pid) {
		t.Fatalf("serve stopped before its session finished\n%s", next.out.String())
	}
	writeFile(t, filepath.Join(x.agentDir, "go-"+id), "")
	if err := next.exit(t, 60*time.Second); err != nil {
		t.Fatalf("serve exited %v\n%s", err, next.out.String())
	}
	x.presentedOnce(t, id, next.out.String())
	s = snapshotOf(t, x.project)
	if it := s.Items[later]; claimsOf(s, later) != 0 || it.Lease != nil {
		t.Fatalf("%s was dispatched while draining: %d claims\n%s", later, claimsOf(s, later), next.out.String())
	}
	if !strings.Contains(next.out.String(), "drained") {
		t.Fatalf("serve did not report the drain:\n%s", next.out.String())
	}
	code, _, stderr := x.c.exec(x.repo, "", nil, "serve", "--drain")
	if code == 0 || !strings.Contains(stderr, "no satelle serve is running") {
		t.Fatalf("drain with no serve: exit %d: %s", code, stderr)
	}
}

// AC6, AC5, AC2 end to end (a terminal manager): a SIGTERM while serve
// drains falls back to the immediate hand-over (exit 0, the session left
// running), and the next serve adopts the manager's session by its probe;
// it presents under the same epoch with no lapse.
func TestServeTerminatedWhileDrainingHandsOverAndTheNextServeAdopts(t *testing.T) {
	t.Parallel()
	x := driverRepo(t, true)
	id := x.story(t, "drain then stop", "await")
	srv := x.startServe(t, "--adopt-existing", "--interval", "100ms", "--tick", "200ms")
	pid := x.launchedAwait(t, srv, id)
	x.c.expect(0, x.repo, "serve", "--drain")
	within(t, 10*time.Second, "the drain", srv.out.String, func() bool { return strings.Contains(srv.out.String(), "draining:") })
	if err := srv.cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	if err := srv.exit(t, 30*time.Second); err != nil {
		t.Fatalf("serve exited %v\n%s", err, srv.out.String())
	}
	if !running(pid) || !strings.Contains(srv.out.String(), id+": handed over session "+id+"-1") {
		t.Fatalf("the session was not handed over\n%s", srv.out.String())
	}
	s := snapshotOf(t, x.project)
	if len(lapsesOf(s, id)) != 0 || s.Items[id].Lease == nil {
		t.Fatalf("lapses %v lease %+v", lapsesOf(s, id), s.Items[id].Lease)
	}
	if left := time.Until(time.UnixMilli(s.Items[id].Lease.Until)); left < adoptStartDelay {
		t.Fatalf("the handed-over lease has %s left, under the %s a loaded host may take to start the next serve", left, adoptStartDelay)
	}
	next := x.startServe(t, "--once", "--adopt-existing", "--tick", "100ms")
	adopted := id + ": adopted session " + id + "-1"
	within(t, 60*time.Second, "the adoption", next.out.String, func() bool { return strings.Contains(next.out.String(), adopted) })
	if !next.running() || !running(pid) || !strings.Contains(next.out.String(), "launcher hc's probe") {
		t.Fatalf("the session was not adopted by its launcher's probe while it ran\n%s", next.out.String())
	}
	writeFile(t, filepath.Join(x.agentDir, "go-"+id), "")
	if err := next.exit(t, 60*time.Second); err != nil {
		t.Fatalf("serve exited %v\n%s", err, next.out.String())
	}
	x.presentedOnce(t, id, next.out.String())
}

const adoptStartDelay = 10 * time.Second

func TestHandedOverLeaseOutlastsTheNextServesStartDelayAC2(t *testing.T) {
	if factory.LeaseSeconds*time.Second <= 2*adoptStartDelay {
		t.Fatalf("a lease of %ds lapses within two start delays of %s", factory.LeaseSeconds, adoptStartDelay)
	}
}

// AC6: a drain that comes while a review runs (max_reviewers = 1, a second
// story queued for review) starts no new review: Serve keeps going until
// the running review has ended, then returns; the queued story is never
// reviewed.
func TestDrainWaitsForTheRunningReviewAndStartsNoOther(t *testing.T) {
	t.Parallel()
	x := driverRepo(t, false)
	x.setReviewers(t, 1)
	a := x.story(t, "in review when drained", "")
	b := x.story(t, "queued for review", "")
	x.toApproval(t, a, b)

	p := x.inProcess(t, nil)
	p.d.Judge = nil
	p.d.RetryWait = 100 * time.Millisecond
	ctx, cancel := context.WithCancel(context.Background())
	defer func() { x.release(t, a, b); cancel(); p.d.Wait() }()
	reviewing := func(id string) bool { return strings.Contains(p.log.String(), id+": reviewing at approval") }
	served := make(chan error, 1)
	go func() { served <- p.d.Serve(ctx, 50*time.Millisecond) }()
	first, queued := a, b
	within(t, 30*time.Second, "the first review", p.log.String, func() bool { return reviewing(a) || reviewing(b) })
	if reviewing(b) {
		first, queued = b, a
	}
	waitFor(t, "the first review session", p.log.String, func() bool { return len(reviewCalls(x, first)) >= 1 })
	p.d.Drain()
	// A fixed window, not a poll: the assertion is that serve does NOT
	// return while the review runs, which no condition can signal. It spans
	// ten of serve's 50ms sweeps.
	time.Sleep(500 * time.Millisecond)
	select {
	case err := <-served:
		t.Fatalf("serve returned (%v) while the review ran\n%s", err, p.log.String())
	default:
	}
	x.release(t, first, queued)
	select {
	case err := <-served:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(60 * time.Second):
		t.Fatalf("serve did not return once the review ended\n%s", p.log.String())
	}
	if log := p.log.String(); !strings.Contains(log, first+": reviewed at approval") || reviewing(queued) || !strings.Contains(log, "drained") {
		t.Fatalf("drain: the running review did not finish, or the queued one started\n%s", log)
	}
}

// AC6: satelle serve --drain fails cleanly when serve.pid names a process
// that has gone (a serve that died without removing it).
func TestServeDrainWithAStaleServePidFails(t *testing.T) {
	t.Parallel()
	x := driverRepo(t, false)
	gone := fixtureCommand(t, "true")
	if err := gone.Run(); err != nil {
		t.Fatal(err)
	}
	pid := gone.ProcessState.Pid()
	writeFile(t, filepath.Join(x.project, "runtime", "serve.pid"), fmt.Sprintf("%d\n", pid))
	code, _, stderr := x.c.exec(x.repo, "", nil, "serve", "--drain")
	if code == 0 || !strings.Contains(stderr, "no satelle serve is running") || !strings.Contains(stderr, fmt.Sprintf("process %d", pid)) {
		t.Fatalf("drain with a stale serve.pid: exit %d: %s", code, stderr)
	}
}
