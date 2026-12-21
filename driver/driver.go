// Package driver is satelle serve's driver (SPEC 8.1): it watches the
// ledger and works every placed item whose station is ready. At an agent
// station it selects an agent from the pool, claims the lease, prepares the
// worktree, builds the session's context and launches the session through
// a launcher declared in substrate. It runs a presented station's check
// gates (package gate), hands judge and approval stations to a Judge,
// notices lapsed leases and sessions that ended without satelle done, and
// keeps at most the substrate's number of performer sessions running at
// once ([driver] max_parallel) and, apart from them, at most its number of
// reviewer sessions ([driver] max_reviewers). Restarted, it adopts the live
// sessions an earlier driver on this host left running (adopt.go); stopped,
// it hands its live sessions over to the next driver, or, drained, it
// starts no new work and stops once what runs has finished.
//
// Its own acts (agent.selected, the claim, session.launch, gate results,
// item.advance, item.return, lease.lapse, hold, driver.wait, driver.rebase)
// are real in every mode; what it would refuse in observe mode is recorded
// as such by the gates (SPEC 10.1).
package driver

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/gate"
	"github.com/orbelle/satelle/v2/gitx"
	"github.com/orbelle/satelle/v2/hook"
	"github.com/orbelle/satelle/v2/hub"
	"github.com/orbelle/satelle/v2/judge"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/policy"
	"github.com/orbelle/satelle/v2/worktree"
)

// Driver is one host's driver over one factory's ledger.
type Driver struct {
	Factory Ledger
	// Control is the control repository's root (its .satelle/ holds the
	// policy and runtime/).
	Control string
	// Judge, when set, replaces the judge runner at judge and approval
	// stations (see Judge); nil runs judge.Runner off the sweep.
	Judge Judge
	// Bin is the satelle binary sessions run (SATELLE_BIN).
	Bin string
	// Origin is the control repository's origin URL (for the generated
	// harness settings).
	Origin string
	// Log receives one line per act; nil discards.
	Log io.Writer
	// Installed reports whether a command's program can run here
	// (default Installed).
	Installed func([]string) bool
	// Tick is how often a session's lease is renewed and a launcher's
	// session probed (default a third of the lease; below half of it).
	Tick time.Duration
	// RetryWait is how long a check suite that waited is left before it
	// runs again (default one minute).
	RetryWait time.Duration
	// Train, when set, drives the trains (train.go) beside the
	// sweep: it runs in the background, one pass at a time, so a long
	// integration run never holds up dispatch.
	Train *Train
	// Reload, when set, re-executes satelle serve in place between sweeps
	// when the applied [driver] reload asks (reload.go).
	Reload     *Reloader
	SelfUpdate *SelfUpdate
	Hooks      *HookPins
	// Build is the build this process runs, recorded for satelle status.
	Build Build
	// Hub reports whether the hub can be reached (default: the local
	// ledger can be read, this host being the hub). A health window counts
	// only sweeps that reach it, and a re-execution waits for it.
	Hub func() error
	// Notify sends a state to the service manager (default sd_notify on
	// NOTIFY_SOCKET): WATCHDOG=1 once per completed sweep.
	Notify func(state string) error
	// Exit ends the process (default os.Exit): ExitUnhealthy when a new
	// build's health window ends unproven.
	Exit func(code int)
	// Clock is the health window's clock (default time.Now), and
	// HealthTick how often its deadline is checked (default 1s).
	Clock      func() time.Time
	HealthTick time.Duration
	// SlotDir, when set, holds this driver's check and review slots
	// (gate.WithSlotDir) instead of the process's scope, so an embedded
	// driver (a test's) shares them with no other driver in the process.
	SlotDir string
	// Credentials, when set, mints each dispatched session's lease
	// credential (a driver joined to a sign-in hub with its device grant):
	// the session gets it as SATELLE_TOKEN_FILE, written to
	// runtime/credentials/<item>-<epoch>, and never the driver's grant or a
	// person's sign-in. Nil (a local ledger, or token-file mode) leaves the
	// session's environment as it always was.
	Credentials LeaseMinter
	ApplySource func(rev string) factory.PolicySource
	Applied     func(factory.ApplyReport)
	// ProbeTimeout bounds one run of an agent's probe (default
	// DefaultProbeTimeout, recover.go).
	ProbeTimeout   time.Duration
	Host           string
	Path           string
	Pull           func(context.Context) error
	AtEpoch        func(epoch uint64) Ledger
	Once           bool
	Scratch        string
	TrimEvery      time.Duration
	GH             string
	ActionsEvery   time.Duration
	DispatchWindow time.Duration
	MainTip        func(member string) (string, error)
	CheckEvery     time.Duration
	HostDriver     policy.HostDriver
	Actor          string

	LaunchOrchestrator   OrchestratorLauncher
	AllocateOrchestrator bool
	orch                 *orchestratorRun

	mu            sync.Mutex
	probes        map[string]*probeRun // agent -> its probe for its latest cooling period
	settings      kernel.Driver        // the [driver] table the last sweep applied
	settingsKnown bool
	revision      string
	own           map[string]*owned // item -> the session this driver supervises
	reviewing     map[string]bool   // items whose judge station is being reviewed
	sessions      judge.Sessions    // the reviewer sessions of every review, under max_reviewers
	tried         map[string]time.Time
	opening       map[string]bool
	priors        map[string]factory.PolicyDefs // earlier policy revisions read for reconciliation
	training      bool
	checking      map[string]bool
	stalls        map[uint64]ApplyStall
	hubProbe      hubProbe
	fellBack      map[string]string
	improving     map[string]bool
	improveTried  map[string]time.Time
	// improveRecords holds finished reviews whose record waits to be retried.
	improveRecords map[string]*improvementRecord
	token          string
	checkRuns      checkWatch
	actions        actionsWatch
	wg             sync.WaitGroup
	// draining is set by Drain: no new work is started, and Serve returns
	// once what runs has finished; wake ends Serve's wait between sweeps.
	draining bool
	wake     chan struct{}
	// health is a new build's health window in progress (upgrade.go);
	// unrecorded marks a rollback not yet recorded at the hub.
	health     *health
	unrecorded bool
	deferred   string // why the last due re-execution waited, logged once
	lease      *factory.DriverLease
	renewed    time.Time
	reported   time.Time
	declared   map[string]kernel.Agent
	leading    Ledger
	lastEpoch  uint64
	standing   string
	trimmed    time.Time
	outage     *outage
	busyUntil  time.Time // a busy hub's Retry-After: no command starts before it
	revoked    error
	stranded   map[string]uint64
	held       map[string]heldResults

	heldBack      bool
	balancing     string
	deferredLast  map[string]string
	programs      map[string]bool
	pressured     string
	pressureHeld  map[string]*pressureHold // item@station: its gate run's wait for the host's pressure
	gateLogged    map[string]string        // item@station: the gate wait last logged on a host that is not the primary
	hostRefused   string
	reportRefused string
	reportedAt    time.Time
	limitRefused  string
	alarm         alarm
	policyWaiting string
	passesOnce    sync.Once
	passes        []func(context.Context, sweepStep)
}

func (d *Driver) logf(format string, a ...any) {
	if d.Log != nil {
		d.mu.Lock()
		fmt.Fprintf(d.Log, format+"\n", a...)
		d.mu.Unlock()
	}
}

func (d *Driver) installed(argv []string) bool {
	if d.Installed != nil {
		return d.Installed(argv)
	}
	return Installed(argv)
}

func (d *Driver) tick() time.Duration { return cmp.Or(d.Tick, factory.LeaseSeconds*time.Second/3) }

func (d *Driver) runtime() string { return filepath.Join(d.Control, ".satelle", "runtime") }

func (d *Driver) pidfile(session string) string {
	return filepath.Join(d.runtime(), "sessions", session+".pid")
}

// Serve sweeps every interval until ctx ends, or, once Drain was called,
// until every session it supervises, every review and any train pass has
// finished. When ctx ends the sessions it supervises are handed over: each
// keeps running, its lease renewed once (supervise), so the next driver on
// this host adopts it (adoptLeft) instead of letting it lapse. Call Stop
// after Serve returns so the hand-over and any ledger write in flight
// finish. Between sweeps, and only there, it re-executes itself when the
// applied [driver] reload asks (Reload, reload.go) and it is not draining;
// a process that is such a re-execution first adopts the sessions its
// earlier image handed over.
func (d *Driver) Serve(ctx context.Context, every time.Duration) error {
	s := d.Begin(ctx)
	defer s.End()
	for {
		err := s.Sweep()
		if errors.Is(err, ErrRevoked) {
			return err
		}
		if err != nil && s.run.Err() == nil {
			d.logf("sweep: %v", err)
		}
		s.After(err)
		if s.ctx.Err() == nil && d.drained() {
			d.logf("drained: no session, check, review or train pass is left running")
			return nil
		}
		if s.Between() {
			return nil
		}
		wait := every
		if d.HeldBack() {
			wait = balanceWait(every)
		}
		if at, ok := d.proving(); ok {
			wait = min(wait, time.Until(at))
		}
		select {
		case <-s.ctx.Done():
			return nil
		case <-s.wake:
		case <-time.After(wait):
		}
	}
}

type Sweeps struct {
	d         *Driver
	ctx, base context.Context
	end       context.CancelFunc
	run       context.Context
	stop      context.CancelFunc
	wake      chan struct{}
}

func (d *Driver) Begin(ctx context.Context) *Sweeps {
	ctx = gate.WithSlotDir(ctx, d.SlotDir)
	s := &Sweeps{d: d, ctx: ctx, wake: d.wakeup()}
	s.base, s.end = context.WithCancel(ctx)
	s.run, s.stop = sweepContext(s.base)
	adopted, err := d.adoptHandover(s.run, nil)
	if err != nil {
		d.logf("reload: %v", err)
	}
	d.recordRuntime(adopted)
	d.settleAttempt()
	d.repinHooks("")
	if d.window() != nil {
		d.wg.Add(1)
		go func() { defer d.wg.Done(); d.guardHealth(s.base) }()
	}
	return s
}

func (s *Sweeps) Sweep() error {
	s.d.sweepBegan()
	return s.d.Sweep(s.run)
}

func (s *Sweeps) End() { s.end() }

func (s *Sweeps) After(err error) { s.d.afterSweep(err) }

func (s *Sweeps) Between() bool {
	d := s.d
	if d.Reload == nil || s.ctx.Err() != nil || d.drainingNow() {
		return false
	}
	settings, ok := d.driverSettings()
	if !ok {
		return false
	}
	d.Reload.revision = d.appliedRevision()
	if d.Reload.OnHold == nil {
		d.Reload.OnHold = d.recordReloadHold
	}
	if d.window() == nil {
		d.selfUpdate(s.run)
	}
	rl := d.reloadDue(s.ctx, settings)
	if rl == nil || !d.mayReexec() {
		return false
	}
	sessions, procs, err := d.reexec(s.ctx, rl, s.stop)
	if err == nil {
		return true
	}
	if s.ctx.Err() != nil {
		return true
	}
	d.logf("reload: %v; serve keeps running its current build", err)
	if s.run.Err() != nil {
		s.run, s.stop = sweepContext(s.base)
		for _, h := range sessions {
			d.adopt(s.run, h, procs[h.Item])
		}
	}
	return false
}

// sweepContext is the context sweeps and the sessions they start run under:
// ended (by its stop) for a re-execution's handover, or with its parent.
func sweepContext(parent context.Context) (context.Context, context.CancelFunc) {
	return context.WithCancel(parent)
}

// Wait blocks until every session this driver started has ended and been
// settled (satelle serve --once).
func (d *Driver) Wait() { d.wg.Wait() }

// Stop waits, at most grace, for the driver's goroutines to finish after
// its context ended: each supervised session's hand-over renewal and any
// ledger write in flight. It reports whether they all finished.
func (d *Driver) Stop(grace time.Duration) bool {
	done := make(chan struct{})
	go func() { d.wg.Wait(); close(done) }()
	select {
	case <-done:
		return true
	case <-time.After(grace):
		d.logf("stop: work still running after %s; leaving it to the next driver", grace)
		return false
	}
}

// Drain stops the driver starting new work (no claim, review, gate run or
// train pass); the sessions, reviews and train pass already running carry
// on, their leases renewed, and Serve returns once they have all finished.
func (d *Driver) Drain() {
	wake := d.wakeup()
	d.mu.Lock()
	first := !d.draining
	d.draining = true
	d.mu.Unlock()
	if first {
		d.logf("draining: no new work is started; serve stops once the running sessions, reviews and train pass finish")
	}
	select {
	case wake <- struct{}{}:
	default:
	}
}

func (d *Driver) wakeup() chan struct{} {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.wake == nil {
		d.wake = make(chan struct{}, 1)
	}
	return d.wake
}

func (d *Driver) drainingNow() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.draining
}

// halted reports whether the driver may start no new work: it drains or
// its context has ended (a stop hands over).
func (d *Driver) halted(ctx context.Context) bool {
	return ctx.Err() != nil || d.drainingNow() || d.busy()
}

// drained reports whether a draining driver has nothing left running.
func (d *Driver) drained() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.draining && len(d.own) == 0 && len(d.reviewing) == 0 && len(d.checking) == 0 && !d.training
}

func (d *Driver) Drained() bool { return d.drained() }

func (d *Driver) Woken() <-chan struct{} { return d.wakeup() }

// Supervised lists the items whose sessions this driver supervises (it
// started or adopted them), sorted.
func (d *Driver) Supervised() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	out := make([]string, 0, len(d.own))
	for id := range d.own {
		out = append(out, id)
	}
	slices.Sort(out)
	return out
}

func items(s *factory.State) []*factory.Item {
	out := s.Queue()
	var other []*factory.Item
	for _, it := range s.Items {
		if it.Kind != "" && it.Kind != factory.StoryKind {
			other = append(other, it)
		}
	}
	slices.SortFunc(other, func(a, b *factory.Item) int { return cmp.Compare(a.ID, b.ID) })
	return append(out, other...)
}

// owned is a session this driver started (from its claim) or adopted, and
// supervises until its process is confirmed stopped (or the driver stops).
type owned struct {
	epoch      uint64
	agent      string
	principal  string   // the agent principal holding the lease
	session    string   // the session name, once launched
	redispatch int      // the [driver] redispatch it was dispatched under
	proc       *process // nil until started
}

// supervising reports whether this driver supervises a session of the
// item: its lease expiry is the supervisor's to settle.
func (d *Driver) supervising(id string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	_, ok := d.own[id]
	return ok
}

// owned is a copy, taken under the lock, of the session this driver
// supervises for id (its process is published when its start returns).
func (d *Driver) owned(id string) (owned, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	o, ok := d.own[id]
	if !ok {
		return owned{}, false
	}
	return *o, true
}

func (d *Driver) reviewingNow(id string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.reviewing[id]
}

func (d *Driver) checkingNow(id string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	_, held := d.held[id]
	return d.checking[id] || held
}

func (d *Driver) nudge() {
	wake := d.wakeup()
	select {
	case wake <- struct{}{}:
	default:
	}
}

func (d *Driver) reviews() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return len(d.reviewing)
}

// publish records the started session's process, under the lock that
// owned copies under.
func (d *Driver) publish(o *owned, proc *process, session string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	o.proc, o.session = proc, session
}

func (d *Driver) dropFinishedStoryFiles(s *factory.State) {
	if s.KeepStoryFiles() {
		return
	}
	held, err := s.HeldStoryFiles(d.Control, filepath.Join(d.Control, ".satelle", "stories"))
	if err != nil {
		d.logf("story files: %v", err)
		return
	}
	for _, h := range held {
		if h.Item.Finished() == "" {
			continue
		}
		if err := h.Remove(d.Control); err != nil {
			d.logf("%s: story file: %v", h.Item.ID, err)
			continue
		}
		err := d.primaryLedger().RecordStoryFileRemoved(h.Item.ID, h.Path)
		if d.fencedOut(err) {
			return
		}
		if err != nil {
			d.logf("%s: removed %s but did not record it: %v", h.Item.ID, h.Path, err)
			continue
		}
		d.logf("%s: removed %s (%s; the ledger is the only copy)", h.Item.ID, h.Path, h.Item.Finished())
	}
}

// id names this driver process in the sessions it starts.
func (d *Driver) id() string {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.token == "" {
		d.token = rand.Text()[:8]
	}
	return fmt.Sprintf("%s:%d:%s", d.host(), os.Getpid(), d.token)
}

// Sweep is one pass (SPEC 8.1): lapsed leases, then each placed item by
// its station: gates of a presentation or of a checks-only station, a
// judge station, an agent station to dispatch, or a station the driver
// cannot work yet (a wait). It does not wait for the sessions it starts.
func (d *Driver) Sweep(ctx context.Context) error {
	err := d.sweep(ctx)
	d.watchStopped()
	if revoked := d.revocation(); revoked != nil {
		return revoked
	}
	return err
}

func (d *Driver) sweep(ctx context.Context) error {
	ctx = gate.WithSlotDir(ctx, d.SlotDir)
	if ok, err := d.reachable(ctx); !ok {
		return err
	}
	f := d.Factory
	s, err := f.Snapshot()
	if err != nil {
		return err
	}
	if s.Policy == nil {
		return nil
	}
	pol, err := d.appliedPolicy(s.Policy.Revision)
	if err != nil {
		return fmt.Errorf("applied policy %s: %w", short(s.Policy.Revision), err)
	}
	if pol == nil {
		return nil
	}
	d.setSettings(pol.Driver)
	d.setDeclared(pol.Agents)
	d.setAppliedRevision(s.Policy.Revision)
	d.sweepScratch(&pol.Process)
	d.trimCaches(pol.Driver)
	// The driver lease is renewed first, before any of the sweep's
	// commands, so a busy hub that ends the sweep never starves it.
	primary := d.lead(s)
	if d.offline() || d.revocation() != nil || d.busy() {
		return nil
	}
	d.settleOutage()
	d.runSweepPasses(ctx, sweepStep{State: s, Policy: pol, Primary: primary})
	if primary {
		d.dropFinishedStoryFiles(s)
		defer d.train(ctx)
		defer d.watchChecks(ctx, pol)
	}
	redispatch := cmp.Or(pol.Driver.Redispatch, 1)
	now := f.Now().UnixMilli()
	// Sessions an earlier driver on this host left running under a live
	// lease are adopted (or settled at once when gone) before anything is
	// counted or lapsed.
	d.adoptLeft(ctx, s, pol, now)
	d.settleSuperseded(ctx, s)
	d.settleStale(ctx, s, now)
	for _, it := range items(s) {
		l := it.Lease
		if !primary || l == nil || l.Interactive || l.Train || l.Until > now || d.supervising(it.ID) {
			continue
		}
		held, err := d.primaryLedger().Lapse(it.ID, l.Epoch, factory.LapseExpired, redispatch, map[string]any{"until": l.Until})
		switch {
		case d.noteHub(err):
			return nil
		case d.fencedOut(err):
			primary = false
		case err != nil:
			d.logf("%s: lapse of epoch %d: %v", it.ID, l.Epoch, err)
		case held:
			d.logf("%s: lease epoch %d lapsed again; held as abandoned", it.ID, l.Epoch)
		default:
			d.logf("%s: lease epoch %d lapsed", it.ID, l.Epoch)
		}
	}
	if d.halted(ctx) {
		return nil // no new work: what runs is supervised until it ends
	}
	var tipWaits map[string]string
	if primary {
		tipWaits = d.applyTip()
	}
	if primary && d.applyPending(pol) {
		return nil
	}
	if s, err = f.Snapshot(); err != nil {
		return err
	}
	if primary {
		d.openPullRequests(ctx, s, pol)
		switch d.recordFlowLimits(s) {
		case flowLimitsOffline:
			return nil
		case flowLimitsFenced:
			primary = false
		}
	}
	// Performer sessions take the max_parallel slots; reviewer sessions do
	// not: a review run counts against max_reviewers only, so coding never
	// waits for reviews to finish (and the reverse).
	limit := d.performerLimit(pol.Driver)
	if d.orchestrating() {
		limit = 0
	}
	reviewLimit := pol.Driver.ReviewLimit()
	running := map[string]int{}
	live := 0
	host := d.host()
	counted := map[string]string{} // item -> the agent whose session takes a slot
	mine := map[string]bool{}
	for _, it := range s.Items {
		if it.Finished() != "" {
			continue
		}
		if o, ok := d.owned(it.ID); ok {
			counted[it.ID] = o.agent
			mine[it.ID] = true
		} else if takesSlot(it, now) {
			counted[it.ID] = strings.TrimPrefix(it.Lease.Owner, "agent:")
			if h := it.SessionHost(); h == "" || h == host {
				mine[it.ID] = true
			}
		}
	}
	for id, agent := range counted {
		running[agent]++
		if mine[id] {
			live++
		}
	}
	others := otherHosts(s.Hosts(now), host)
	have := d.lookPrograms(pol.Process.MemberNeeds())
	adm := d.admission(pol, s, now)
	weighed, startable, heldBack, admitted := false, false, false, adm.pressure == ""
	deferredNow, heldTo := map[string]string{}, ""
	d.notePressure(adm.pressure)
	queue := items(s)
	if adm.report != nil {
		reworkFirst(&pol.Process, s, queue)
	}
	// yield stops the item's own session, still running after it
	// presented, when every performer slot is taken: the story has moved
	// on and its slot is needed. It reports why when it cannot.
	yield := func(it *factory.Item) (bool, string) {
		agent, own := counted[it.ID]
		if live < limit || !own || it.Lease != nil && it.Lease.Until > now {
			return false, ""
		}
		if ok, why := d.reconcile(ctx, it); !ok {
			return false, why
		}
		delete(counted, it.ID)
		running[agent]--
		if mine[it.ID] {
			delete(mine, it.ID)
			live--
		}
		return true, ""
	}
	// slot reports whether the item may start a performer session. When
	// every slot is taken and one is its own lingering session, that
	// session yields it; when it cannot be stopped the item waits with
	// the reason.
	slot := func(it *factory.Item) bool {
		if limit < 1 {
			return false
		}
		if live < limit {
			return true
		}
		if ok, why := yield(it); !ok {
			if why != "" {
				d.wait(it, "its own earlier session holds the only free slot: "+why)
			}
			return false // queued: the slots are other stories'
		}
		return true
	}
	set, setErr := pol.LauncherSet()
	for _, it := range queue {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		primary = primary && d.Primary()
		if d.offline() || d.revocation() != nil || d.busy() {
			return nil
		}
		if d.drainingNow() {
			return nil // drained mid-sweep: no item after this point is started
		}
		// A live lease is its holder's; an expired dispatched one is settled
		// above (or by its supervisor); an expired interactive one may be
		// replaced once its tree is safe. A session still running after
		// satelle done blocks only the tree's reuse, not the gates.
		if it.Hold != nil && it.Hold.Obligation == factory.LaunchFailed {
			if primary {
				d.releaseLaunchHold(pol, it)
			}
			continue // worked from the next sweep, once released
		}
		if it.AwaitsAssessment() {
			if primary && !d.reviewingNow(it.ID) && d.reviews() < reviewLimit && (!s.PendingTouches(it) || d.applyStalled(s)) {
				d.assess(ctx, pol, it)
			}
			continue
		}
		if w := it.CheckWait; w != nil && w.Gate == "andon" {
			continue
		}
		if it.Station == "" || it.Done || it.Cancelled || it.Hold != nil || d.reviewingNow(it.ID) || d.checkingNow(it.ID) ||
			it.Lease != nil && (it.Lease.Until > now || !it.Lease.Interactive) {
			continue
		}
		flow, ok := pol.Workflows[it.Workflow]
		st, declared := flow.Stations[it.Station]
		if !ok || !declared || st.Terminal {
			continue
		}
		if factory.TrainStation(flow, st) {
			continue // the train's (train.go)
		}
		if s.DependencyGated(it) {
			blocked := s.DependencyBlockOf(it.ID).Blocked()
			if primary && (blocked || it.WaitsForDependencies()) {
				d.dependencies(it)
			}
			if blocked {
				continue
			}
		}
		if it.Station == flow.Start {
			needs := pol.Process.Members[it.Member].Needs
			if cause := factory.NoHostHasProgramsCause(it.Member, needs, append([]factory.HostLoad{{Host: host, Programs: have}}, others...)); cause != "" {
				weighed = true
				d.wait(it, cause)
				continue
			}
		}
		_, presented := s.PresentedRevision(it.ID)
		judged := judgeStation(&pol.Process, st)
		unattachable := len(st.Outputs) > 0 && !st.PresentsRecords()
		checked := presented || !st.Performed() && len(st.Gates) > 0 && st.Action == "" && st.Wait == "" && st.Command == ""
		if !primary && !judged && checked && len(st.Outputs) == 0 && d.runsHostChecks(pol, s, d.Factory.Blob, it, st, f.Now()) {
			d.gateHostChecks(ctx, pol, s, it, st)
		}
		if !primary && (presented || !st.Performed() || unattachable) {
			continue
		}
		if cause := d.unreadRecords(s, it, st); cause != "" {
			d.wait(it, cause)
			continue
		}
		switch {
		case unattachable:
			d.hold(it, fmt.Sprintf("station %s requires outputs (%s), which only an agent station without a worktree attaches (satelle attach)", it.Station, strings.Join(st.Outputs, ", ")))
		case factory.StationLands(flow, st):
			if d.reconcilePolicy(s, it) || d.pausedForApply(s, it) {
				continue
			}
			d.landStation(ctx, pol, it, st)
		case judged && (presented || !st.Performed()):
			if d.reconcilePolicy(s, it) {
				continue // routed back or re-presented: the next sweep works it there
			}
			if d.pausedForApply(s, it) {
				continue
			}
			if d.Judge == nil {
				if d.reviews() >= reviewLimit {
					continue // queued: max_reviewers runs are reviewing; no performer slot is taken
				}
				// A review takes no performer slot, but a lingering
				// performer of this story gives its slot back first.
				if _, why := yield(it); why != "" {
					d.logf("%s: its earlier session still runs beside the review: %s", it.ID, why)
				}
				d.review(ctx, s, pol, it)
				continue
			}
			d.judge(ctx, &pol.Process, it, st)
		case checked:
			if p, ok := s.PresentedRevision(it.ID); ok && p.Policy != s.Policy.Revision && d.reconcilePolicy(s, it) {
				continue
			}
			if d.pausedForApply(s, it) {
				continue
			}
			run, fallback := d.gateRoute(pol, s, it, st, f.Now())
			if !run {
				continue
			}
			d.checks(ctx, pol, s, it, st, d.primaryLedger(), fallback)
		case st.Command != "" && !st.Performed() && d.reconcilePolicy(s, it):
			continue
		case st.Performed():
			needs := pol.Process.Members[it.Member].Needs
			joined := append([]factory.HostLoad{{Host: host, Programs: have}}, others...)
			if lacks := joined[0].Lacks(needs); len(lacks) > 0 {
				weighed = true
				if cause, _ := cannotHere(it, host, joined, needs); primary && cause != "" {
					d.wait(it, cause)
				}
				continue
			}
			checkout, root, err := d.memberPlace(it.Member)
			if err != nil {
				weighed = true
				if primary {
					d.holdUnplaced(pol, it, err)
				}
				continue
			}
			if primary && st.Worktree && it.Lease == nil && !it.Run.Unresolved() && it.Git != nil {
				blocked, err := gitx.CheckWorktree(checkout, root, it.ID, it.Git.Pushed)
				if err != nil {
					weighed = true
					d.wait(it, "the story's worktree cannot be checked against the recorded tip: "+err.Error())
					continue
				}
				if blocked != nil {
					weighed = true
					d.holdBlocked(it, blocked)
					continue
				}
			}
			if why, skip := cannotHere(it, host, joined, needs); skip {
				weighed = true
				if why != "" {
					d.wait(it, why)
				}
				continue
			}
			if !slot(it) {
				continue // queued: the concurrency limit is reached
			}
			deferredTo, lapsed := d.deferredLast[it.ID]
			if heldBack && !lapsed {
				deferredNow[it.ID] = heldTo
				continue
			}
			if adm.pressure != "" {
				admitted = false
				continue
			}
			if why := adm.bufferHold(&pol.Process, it); why != "" {
				admitted = false
				if primary {
					d.wait(it, why)
				}
				continue
			}
			if setErr != nil {
				d.wait(it, "the launchers cannot be read: "+setErr.Error())
				continue
			}
			if ok, why := d.reconcile(ctx, it); !ok {
				d.wait(it, why)
				continue
			}
			if l := it.Lease; l != nil {
				if ok, why := d.treeSafe(pol, it); !ok {
					d.wait(it, why)
					continue
				}
			}
			// An agent whose cooling has passed is probed, once, before it
			// is offered the station at the item's effective risk (SPEC 22.3
			// decision 5).
			risked := st
			risked.Risk = RiskFor(&pol.Process, pol.Process.Workflows[it.Workflow], it, st).Risk
			if d.recoverAgents(ctx, pol, s, it, wantedAgents(&pol.Process, risked)) {
				if fresh, err := f.Snapshot(); err == nil {
					s = fresh
				}
			}
			// The station at the item's effective risk (SPEC 22.3): the
			// selection, a wait's performers and the prompt all use it.
			sp := d.planStart(pol, s, it, risked)
			sel, st := SelectSized(&pol.Process, s, it, st, running, d.installed, s.Cooling(host, f.Now()), d.fitter(pol, set, it, sp))
			sp.record(&sel)
			weighed = true
			if sel.Chosen == "" {
				if !primary {
					continue
				}
				if d.holdOverLimit(pol, it, st, sel, sp) {
					continue
				}
				if reset, cooling := sel.Unavailable(); cooling {
					d.waitUnavailable(s, &pol.Process, it, st, sel, reset)
				} else {
					d.wait(it, sel.Why)
				}
				continue
			}
			if d.halted(ctx) {
				return nil // a drain or stop came while this item was prepared
			}
			startable = true
			if least, ok := lessLoaded(ableHosts(factory.Capable(others, needs), it), live); ok && !lapsed {
				heldBack, heldTo = true, least.Host
				deferredNow[it.ID] = least.Host
				d.noteBalance(it.ID, host, live, least)
				continue
			}
			if d.dispatch(ctx, pol, set, s, it, st, sel) {
				running[sel.Chosen]++
				live++
				adm.started(&pol.Process, it)
				if lapsed {
					d.noteLapsed(it.ID, host, deferredTo)
				}
			}
		case st.Action == "rebase":
			if d.pausedForApply(s, it) {
				continue
			}
			d.rebase(ctx, pol, it, st)
		case st.Action == "apply" && s.Pending != nil && (tipWaits[it.ID] == "" && (s.Pending.Via == it.ID || slices.Contains(s.Pending.Items, it.ID)) || d.applyStalled(s)):
			d.wait(it, d.pendingApplyWait(s))
		case st.Action == "apply":
			d.wait(it, cmp.Or(tipWaits[it.ID], ApplyWaitCause(s.LandedRevision(it.ID))))
		case st.Action == "run" && st.Actions != "", st.Action == "update":
			continue
		case st.Action != "":
			d.hold(it, fmt.Sprintf("the %s action is not built yet", st.Action))
		case st.Wait != "":
			d.wait(it, "waits for "+st.Wait)
		}
	}
	d.setHeldBack(heldBack)
	d.deferredLast = deferredNow
	d.report(s, limit, pol.Driver.ReviewLimit(), live >= limit || startable || !weighed && admitted, adm.report, now)
	if primary && !d.halted(ctx) {
		d.improve(ctx, s, pol)
		d.applyPending(pol)
	}
	return nil
}

func ApplyWaitCause(landed string) string {
	if landed == "" {
		return "waits for its land station to record the revision it landed"
	}
	return "waits for the control branch's tip to contain its landing " + short(landed) + "; the primary then records one apply of that tip"
}

// train starts a pass of the trains unless one still runs, the driver
// drains or its context has ended.
func (d *Driver) train(ctx context.Context) {
	if d.Train == nil || !d.Primary() {
		return
	}
	d.mu.Lock()
	if d.training || d.draining || ctx.Err() != nil {
		d.mu.Unlock()
		return
	}
	d.training = true
	d.mu.Unlock()
	d.wg.Add(1)
	go func() {
		defer d.wg.Done()
		defer func() {
			d.mu.Lock()
			d.training = false
			d.mu.Unlock()
		}()
		if err := d.Train.Sweep(ctx); err != nil && ctx.Err() == nil {
			d.logf("train: %v", err)
		}
	}()
}

// judgeStation reports whether any of the station's gates is a judge or an
// approval: such a station is the Judge's.
func judgeStation(p *kernel.Process, st kernel.Station) bool {
	for _, g := range st.Gates {
		if k := p.Gates[g].Kind; k == "judge" || k == "approval" {
			return true
		}
	}
	return false
}

// hold records once that this build cannot perform the item's station
// (x01 D2): a hold with the cause, which a person releases with satelle
// unpark once the build or the workflow changes, instead of a wait the
// sweep repeats forever.
func (d *Driver) hold(it *factory.Item, cause string) {
	if !d.Primary() {
		return
	}
	wrote, err := d.primaryLedger().DriverHold(it.ID, it.Station, cause)
	switch {
	case d.fencedOut(err):
	case err != nil:
		d.logf("%s: hold at %s: %v", it.ID, it.Station, err)
	case wrote:
		d.logf("%s: held at %s: %s", it.ID, it.Station, cause)
	}
}

func (d *Driver) dependencies(it *factory.Item) {
	b, err := d.primaryLedger().RecordDependencies(it.ID)
	switch {
	case d.fencedOut(err):
	case err != nil:
		d.logf("%s: dependencies at %s: %v", it.ID, it.Station, err)
	case !b.Wrote:
	case b.Cancelled != "":
		d.logf("%s: held at %s: it depends on %s, which was cancelled", it.ID, it.Station, b.Cancelled)
	case len(b.WaitsFor) > 0:
		d.logf("%s: waits at %s: %s", it.ID, it.Station, factory.DependencyWaitCause(b.WaitsFor))
	default:
		d.logf("%s: its dependencies are done", it.ID)
	}
}

func (d *Driver) wait(it *factory.Item, cause string) {
	if !d.Primary() {
		return
	}
	wrote, err := d.primaryLedger().DriverWait(it.ID, it.Station, cause)
	switch {
	case d.fencedOut(err):
	case err != nil:
		d.logf("%s: wait at %s: %v", it.ID, it.Station, err)
	case wrote:
		d.logf("%s: waits at %s: %s", it.ID, it.Station, cause)
	}
}

const admitWait = 5 * time.Second

func (d *Driver) checks(ctx context.Context, pol *policy.Policy, s *factory.State, it *factory.Item, st kernel.Station, ledger Ledger, fallback string) {
	if w := it.CheckWait; w != nil && w.Gate != "" {
		d.mu.Lock()
		last := d.tried[it.ID]
		d.mu.Unlock()
		if time.Since(last) < cmp.Or(d.RetryWait, time.Minute) {
			return
		}
	}
	d.mu.Lock()
	if d.checking[it.ID] || d.draining || ctx.Err() != nil {
		d.mu.Unlock()
		return
	}
	if d.checking == nil {
		d.checking = map[string]bool{}
	}
	d.checking[it.ID] = true
	d.mu.Unlock()
	if it.CheckWait == nil {
		d.logf("%s: checking at %s beside the sweep", it.ID, it.Station)
	}
	expect := gate.ExpectOf(s, it.ID)
	queued, finished := make(chan struct{}), make(chan struct{})
	var once sync.Once
	run := gate.WithQueued(d.pressureContext(ctx, pol), func() { once.Do(func() { close(queued) }) })
	if fallback != "" {
		run = gate.WithFallback(run, fallback)
		d.logf("%s: %s", it.ID, fallback)
	}
	l := &holdingLedger{Ledger: ledger, d: d, station: it.Station}
	d.wg.Add(1)
	go func() {
		defer d.wg.Done()
		defer close(finished)
		d.fetchPresented(it, expect.Revision)
		d.runChecks(run, l, it, expect)
		d.mu.Lock()
		delete(d.checking, it.ID)
		if d.tried == nil {
			d.tried = map[string]time.Time{}
		}
		d.tried[it.ID] = time.Now()
		d.mu.Unlock()
		d.nudge()
	}()
	select {
	case <-queued:
	case <-finished:
	case <-ctx.Done():
	case <-time.After(admitWait):
	}
}

func (d *Driver) runChecks(ctx context.Context, l Ledger, it *factory.Item, expect gate.Expect) {
	results, err := gate.RunExpect(ctx, l, d.Control, it.ID, expect)
	if err != nil {
		if errors.Is(err, errHeld) {
			d.logf("%s: gate results at %s held: the hub did not answer their record; they are sent when it answers", it.ID, it.Station)
			return
		}
		if hub.Revoked(err) && d.noteHub(err) {
			d.logf("%s: gate results at %s discarded: the hub refused them with 403", it.ID, it.Station)
			return
		}
		if hub.Unreachable(err) && d.noteHub(err) {
			d.logf("%s: checks at %s not run: the hub did not answer; the next sweep after it answers runs them", it.ID, it.Station)
			return
		}
		if hub.Busy(err) && d.noteHub(err) {
			d.logf("%s: checks at %s not run: the hub is busy; the next sweep runs them", it.ID, it.Station)
			return
		}
		if d.fencedOut(err) {
			d.logf("%s: gate results at %s discarded: refused as fenced; the primary runs them again on the same revision", it.ID, it.Station)
			return
		}
		if ctx.Err() != nil {
			d.logf("%s: checks at %s interrupted; nothing is recorded and the next sweep runs them again", it.ID, it.Station)
			return
		}
		d.logf("%s: gates at %s: %v", it.ID, it.Station, err)
		return
	}
	summary := gatesSummary(results)
	after, _ := d.Factory.Snapshot()
	where := ""
	if after != nil {
		if now := after.Items[it.ID]; now != nil {
			switch {
			case now.Hold != nil:
				where = "; held"
			case now.Station != it.Station:
				where = "; now at " + now.Station
			case now.CheckWait != nil:
				if it.CheckWait.Unchanged(now.CheckWait) {
					return
				}
				where = "; waits"
			}
		}
	}
	d.logf("%s: gates at %s:%s%s", it.ID, it.Station, summary, where)
}

// gatesSummary is the serve log's account of a suite: each gate and its
// result, and for a queue wait the resource and how many of its slots are
// busy.
func gatesSummary(results []factory.CheckResult) string {
	summary := ""
	for _, r := range results {
		summary += fmt.Sprintf(" %s=%s", r.Gate, r.Result)
		if r.Slots != nil {
			summary += fmt.Sprintf(" (%s on %s)", r.Cause, r.Slots)
		}
	}
	return summary
}

// judge asks the Judge about a judge or approval station. Through this
// seam only a wait is recorded (factory.RecordVerdict refuses a pass or a
// rejection): the judge runner commits its own per-gate results.
func (d *Driver) judge(ctx context.Context, p *kernel.Process, it *factory.Item, st kernel.Station) {
	j := d.Judge
	if j == nil {
		j = NotBuilt{}
	}
	v, err := j.Judge(ctx, it.ID)
	if err != nil {
		d.logf("%s: judge at %s: %v", it.ID, it.Station, err)
		return
	}
	if v.Result == "" {
		return // the judge recorded its own guarded results
	}
	var judges []string
	for _, g := range st.Gates {
		if k := p.Gates[g].Kind; k == "judge" || k == "approval" {
			judges = append(judges, g)
		}
	}
	if v.Gate == "" && len(judges) > 0 {
		v.Gate = judges[0]
	}
	if !slices.Contains(judges, v.Gate) {
		d.logf("%s: judge at %s named %q, which is not a judge or approval gate there", it.ID, it.Station, v.Gate)
		return
	}
	wrote, err := d.primaryLedger().RecordVerdict(it.ID, it.Station, v)
	switch {
	case d.fencedOut(err):
		d.logf("%s: verdict at %s discarded: refused as fenced", it.ID, it.Station)
	case err != nil:
		d.logf("%s: verdict at %s: %v", it.ID, it.Station, err)
	case wrote:
		d.logf("%s: %s at %s: %s %s", it.ID, v.Gate, it.Station, v.Result, v.Cause)
	}
}

// launched is the session.launch evidence.
type launched struct {
	Agent     string             `json:"agent"`
	Principal string             `json:"principal,omitempty"`
	Harness   string             `json:"harness,omitempty"`
	Model     string             `json:"model,omitempty"`
	Session   string             `json:"session"`
	Launcher  string             `json:"launcher"`
	Fallback  string             `json:"fallback,omitempty"`
	Alive     []string           `json:"alive,omitempty"`
	Stop      []string           `json:"stop,omitempty"`
	Prompt    string             `json:"prompt"`
	Context   string             `json:"context"`
	Log       string             `json:"log"`
	Situation string             `json:"situation"`
	Worktree  string             `json:"worktree"`
	Branch    string             `json:"branch"`
	Base      string             `json:"base"`
	Start     *kernel.Start      `json:"start,omitempty"`
	Mode      *kernel.ModeChange `json:"mode,omitempty"`
}

// setRun records a session state change, logging a failure.
func (d *Driver) setRun(id string, epoch uint64, state string, group int, why string) bool {
	if state == factory.RunStopped && group == 0 {
		return d.endRun(id, epoch, why, nil)
	}
	if _, err := d.Factory.SetRunState(id, epoch, state, group, why); err != nil {
		d.logf("%s: session of epoch %d to %s: %v", id, epoch, state, err)
		return false
	}
	return true
}

func (d *Driver) endRun(id string, epoch uint64, why string, ended []string) bool {
	end := factory.RunEnd{Usage: d.sessionUsage(id, epoch), Ended: factory.EndedProcesses(ended)}
	var err error
	if end.Usage != nil || end.Ended != nil {
		_, err = d.Factory.EndRun(id, epoch, why, end)
	} else {
		_, err = d.Factory.SetRunState(id, epoch, factory.RunStopped, 0, why)
	}
	if err != nil {
		d.logf("%s: session of epoch %d to %s: %v", id, epoch, factory.RunStopped, err)
		return false
	}
	return true
}

// probeRun is what is known of a recorded session the driver does not
// supervise: a child's process group, an interactive harness's pid, or a
// launcher's probe run where the session was launched (a directory that
// is gone leaves it unknown). A session still recorded as starting may be
// mid-start in the process that recorded it: it is unknown while that
// process runs; once it is gone a gated child (headless, interactive) has
// exited unstarted, and a launcher's start is probed only after its start
// command could no longer be running.
func (d *Driver) probeRun(ctx context.Context, r *factory.Run) state {
	if d.foreign(r.Driver) {
		// Another host's process group, pid or launcher is not this host's
		// to probe or stop.
		return unknown
	}
	switch {
	case r.Group != 0:
		return sessionState(r.Group)
	case r.Pid != 0:
		return pidState(r.Pid)
	case r.State == factory.RunStarting:
		switch d.starter(r.Driver) {
		case live:
			return unknown
		case absent:
			if len(r.Alive) == 0 {
				return absent
			}
			if d.Factory.Now().UnixMilli()-r.Since < (startLimit + probeLimit).Milliseconds() {
				return unknown
			}
		default:
			return unknown
		}
	}
	if len(r.Alive) == 0 || !isDir(r.Dir) {
		return unknown
	}
	return probe(ctx, r.Alive, r.Dir)
}

func isDir(dir string) bool {
	fi, err := os.Stat(dir)
	return dir != "" && err == nil && fi.IsDir()
}

// pidState is what is known of a single process.
func pidState(pid int) state {
	switch err := syscall.Kill(pid, 0); {
	case err == nil || errors.Is(err, syscall.EPERM):
		return live
	case errors.Is(err, syscall.ESRCH):
		return absent
	}
	return unknown
}

// foreign reports whether a recorded driver (host:pid:token) names another
// host. A record without one is taken as this host's.
func (d *Driver) foreign(driver string) bool {
	host, _, _ := strings.Cut(driver, ":")
	return host != "" && host != d.host()
}

// starter is whether the process that recorded a session's start still
// runs (live), is gone (absent) or cannot be told (another host). This
// driver's own starts are in d.own while in flight, so one it no longer
// owns has ended.
func (d *Driver) starter(id string) state {
	if id == d.id() {
		return absent
	}
	host, rest, _ := strings.Cut(id, ":")
	pidText, _, _ := strings.Cut(rest, ":")
	pid, err := strconv.Atoi(pidText)
	if host != d.host() || err != nil || pid <= 0 {
		return unknown
	}
	return pidState(pid)
}

// reconcile makes sure the item's last session is confirmed stopped before
// its tree is reused (factory.Claim refuses otherwise, for an operator's
// open too). A session this driver supervises is stopped (its story has
// moved on and needs the tree again); another is probed, and stopped when
// it lives, except an operator's interactive harness, which is waited for.
// Unknown stays unknown, and a start that may be in flight stays starting:
// nothing is dispatched until it is known.
func (d *Driver) reconcile(ctx context.Context, it *factory.Item) (bool, string) {
	r := it.Run
	if !r.Unresolved() {
		return true, ""
	}
	if d.supersedes(it) {
		d.logf("%s: session %s (epoch %d) of host %s is left to its host; this host's claim supersedes it", it.ID, r.Session, r.Epoch, r.Host())
		return true, ""
	}
	var st state
	if o, ok := d.owned(it.ID); ok && o.epoch == r.Epoch && o.proc != nil {
		d.logf("%s: stopping session %s (epoch %d) before its tree is reused", it.ID, r.Session, r.Epoch)
		d.setRun(it.ID, r.Epoch, factory.RunStopping, 0, "the story needs its tree again")
		st = o.proc.terminate(ctx)
	} else if ok {
		return false, fmt.Sprintf("session %s (epoch %d) is still being started", r.Session, r.Epoch)
	} else {
		st = d.probeRun(ctx, r)
		switch {
		case st == live && r.Interactive:
			return false, fmt.Sprintf("the interactive session %s (pid %d, epoch %d) that satelle open launched for %s still runs; end it and the story is dispatched again", r.Session, r.Pid, r.Epoch, r.Owner)
		case st == live:
			d.logf("%s: session %s (epoch %d) runs without a lease; stopping it", it.ID, r.Session, r.Epoch)
			d.setRun(it.ID, r.Epoch, factory.RunStopping, 0, "it runs without a lease")
			if r.Group != 0 {
				st = stopGroup(ctx, r.Group)
			} else if isDir(r.Dir) {
				st = stopHeld(ctx, r.Alive, r.Stop, r.Dir)
			} else {
				st = unknown
			}
		}
	}
	switch st {
	case absent:
		if d.setRun(it.ID, r.Epoch, factory.RunStopped, 0, "confirmed gone") {
			return true, ""
		}
		return false, fmt.Sprintf("session %s (epoch %d) is gone but could not be recorded stopped", r.Session, r.Epoch)
	case live:
		return false, fmt.Sprintf("session %s (epoch %d) still runs and could not be stopped (launcher %s); stop it and the story is dispatched again", r.Session, r.Epoch, r.Launcher)
	}
	if r.State == factory.RunStarting {
		return false, fmt.Sprintf("session %s (epoch %d) may still be starting (recorded by %s); the story is not dispatched until its start has ended", r.Session, r.Epoch, r.Driver)
	}
	d.setRun(it.ID, r.Epoch, factory.RunUnknown, 0, "its probe could not tell")
	return false, fmt.Sprintf("the state of session %s (epoch %d) is unknown; the story is not dispatched until it is known", r.Session, r.Epoch)
}

// treeSafe decides whether a tree left by an expired interactive lease may
// be given to a new session: when it exists it must be clean and at the
// recorded tip, so nothing the operator's session left is lost or mixed in.
func (d *Driver) treeSafe(pol *policy.Policy, it *factory.Item) (bool, string) {
	_, root, err := d.memberPlace(it.Member)
	if err != nil {
		return false, err.Error()
	}
	tree := filepath.Join(root, it.ID)
	if _, err := os.Stat(tree); err != nil {
		return true, ""
	}
	want := ""
	if it.Git != nil {
		want = cmp.Or(it.Git.Pushed, it.Git.Base)
	}
	status, err := exec.Command("git", "-C", tree, "status", "--porcelain").Output()
	head, herr := exec.Command("git", "-C", tree, "rev-parse", "HEAD").Output()
	switch {
	case err != nil || herr != nil:
		return false, fmt.Sprintf("the tree of the expired interactive lease (epoch %d) cannot be read: %v", it.Lease.Epoch, cmp.Or(err, herr))
	case len(strings.TrimSpace(string(status))) > 0:
		return false, fmt.Sprintf("the expired interactive lease (epoch %d) left uncommitted changes in %s; commit and push them, or discard them, and the story is dispatched again", it.Lease.Epoch, tree)
	case want != "" && strings.TrimSpace(string(head)) != want:
		return false, fmt.Sprintf("the expired interactive lease (epoch %d) left %s at %s, not the recorded tip %s; push or reset it, and the story is dispatched again", it.Lease.Epoch, tree, short(strings.TrimSpace(string(head))), short(want))
	}
	return true, ""
}

// dispatch claims the item for the selected agent and starts its session
// in the background. It reports whether it claimed.
func (d *Driver) dispatch(ctx context.Context, pol *policy.Policy, set kernel.LauncherSet, s *factory.State, it *factory.Item, st kernel.Station, sel Selection) bool {
	evidence, _ := json.Marshal(sel)
	claimed, err := d.Factory.Claim(sel.Principal, factory.Claim{Item: it.ID, Selection: string(evidence)})
	if errors.Is(err, factory.ErrLeased) {
		d.logf("%s: %s selected, but the story is leased elsewhere; no session is started: %v", it.ID, sel.Chosen, err)
		return false
	}
	if err != nil {
		d.noteHub(err)
		d.logf("%s: claim for %s: %v", it.ID, sel.Chosen, err)
		return false
	}
	epoch := claimed.Lease.Epoch
	o := &owned{epoch: epoch, agent: sel.Chosen, principal: sel.Principal, redispatch: cmp.Or(pol.Driver.Redispatch, 1)}
	d.mu.Lock()
	if d.own == nil {
		d.own = map[string]*owned{}
	}
	d.own[it.ID] = o
	d.mu.Unlock()
	d.logf("%s: %s selected (%s); claimed epoch %d at %s", it.ID, sel.Chosen, sel.Why, epoch, it.Station)
	k := d.keep(ctx, sel.Principal, it.ID, epoch)
	d.wg.Add(1)
	go func() {
		defer d.wg.Done()
		defer func() {
			k.stop()
			d.mu.Lock()
			if d.own[it.ID] == o {
				delete(d.own, it.ID)
			}
			d.mu.Unlock()
		}()
		d.session(ctx, pol, set, s, claimed, st, sel, k, o)
	}()
	return true
}

// keeper renews a dispatched lease from its claim on, through preparation
// and the session, until stopped; gone is closed when a renewal is refused
// (the lease expired, was settled by someone else, or ended by satelle done).
type keeper struct {
	gone    chan struct{}
	quit    chan struct{}
	expired chan struct{}
	once    sync.Once
	// The lease it renews: its holder, item and epoch.
	principal, id string
	epoch         uint64
}

func (k *keeper) stop() { k.once.Do(func() { close(k.quit) }) }

func (k *keeper) lost() bool {
	select {
	case <-k.gone:
		return true
	default:
		return false
	}
}

func (d *Driver) keep(ctx context.Context, principal, id string, epoch uint64) *keeper {
	return d.keeping(ctx, principal, id, epoch, false)
}

// keeping is keep; with now the first renewal is made at once (an adopted
// session's lease, renewed as soon as it is adopted), not a tick later.
func (d *Driver) keeping(ctx context.Context, principal, id string, epoch uint64, now bool) *keeper {
	k := &keeper{gone: make(chan struct{}), quit: make(chan struct{}), expired: make(chan struct{}), principal: principal, id: id, epoch: epoch}
	until := d.cachedUntil(id, epoch)
	d.wg.Add(1)
	go func() {
		defer d.wg.Done()
		t := time.NewTicker(d.tick())
		defer t.Stop()
		expiry := time.NewTimer(d.untilIn(until))
		defer expiry.Stop()
		for first := now; ; first = false {
			if !first {
				select {
				case <-ctx.Done():
					return
				case <-k.quit:
					return
				case <-t.C:
				case <-expiry.C:
				}
			}
			renewed, err := d.Factory.Renew(principal, id, epoch)
			switch {
			case err == nil:
				until = renewed.Lease.Until
				expiry.Reset(d.untilIn(until))
				_ = worktree.Update(d.runtime(), id, epoch, func(l *worktree.Lease) { l.Until = until })
			case errors.Is(err, factory.ErrFenced):
				close(k.gone)
				return
			case (hub.Unreachable(err) || hub.Busy(err)) && until > 0 && d.Factory.Now().UnixMilli() >= until:
				close(k.expired)
				return
			case hub.Busy(err):
				d.noteHub(err)
				expiry.Reset(d.untilIn(until))
				d.logf("%s: renewal of epoch %d: the hub is busy; the session runs on until its cached lease expiry %s", id, epoch, time.UnixMilli(until).UTC().Format(time.RFC3339))
			case hub.Unreachable(err):
				d.noteHub(err)
				expiry.Reset(d.untilIn(until))
				d.logf("%s: renewal of epoch %d: the hub did not answer; the session runs on until its cached lease expiry %s", id, epoch, time.UnixMilli(until).UTC().Format(time.RFC3339))
			default:
				d.noteHub(err)
				d.logf("%s: renewal of epoch %d failed: %v", id, epoch, err)
			}
		}
	}()
	return k
}

func (d *Driver) cachedUntil(id string, epoch uint64) int64 {
	s, err := d.Factory.Snapshot()
	if err != nil || s.Items[id] == nil || s.Items[id].Lease == nil || s.Items[id].Lease.Epoch != epoch {
		return 0
	}
	return s.Items[id].Lease.Until
}

func (d *Driver) untilIn(until int64) time.Duration {
	if until == 0 {
		return time.Hour
	}
	return max(time.Millisecond, time.Duration(until-d.Factory.Now().UnixMilli())*time.Millisecond)
}

// handover renews a supervised session's lease once as the driver stops
// (satelle serve interrupted or terminated), so the next driver on this
// host has a whole lease to adopt the session in; the session keeps
// running. A lease already ended (presented, settled) is left alone.
func (d *Driver) handover(k *keeper, name string) {
	k.stop()
	if k.lost() {
		return
	}
	renewed, err := d.Factory.Renew(k.principal, k.id, k.epoch)
	switch {
	case errors.Is(err, factory.ErrFenced):
		d.logf("%s: session %s runs on after serve stops (its lease epoch %d has already ended)", k.id, name, k.epoch)
	case err != nil:
		d.logf("%s: hand-over renewal of epoch %d failed: %v", k.id, k.epoch, err)
	default:
		_ = worktree.Update(d.runtime(), k.id, k.epoch, func(l *worktree.Lease) { l.Until = renewed.Lease.Until })
		d.logf("%s: handed over session %s: it runs on under lease epoch %d until %s for the next satelle serve to adopt",
			k.id, name, k.epoch, time.UnixMilli(renewed.Lease.Until).UTC().Format(time.RFC3339))
	}
}

// fate is what became of a lease whose renewal was refused.
type fate int

const (
	fateExpired fate = iota // still recorded, expired: this driver settles it
	fateMoved               // presented or released: the session finishes on its own
	fateTaken               // settled by another driver or replaced: the session must stop
)

func (d *Driver) fate(id string, epoch uint64) fate {
	if d.Pull != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		err := d.Pull(ctx)
		cancel()
		if err != nil {
			d.logf("%s: the hub's record of epoch %d cannot be read: %v", id, epoch, err)
		}
	}
	s, err := d.Factory.Snapshot()
	if err != nil {
		return fateExpired
	}
	return fateOf(s, id, epoch)
}

func fateOf(s *factory.State, id string, epoch uint64) fate {
	it := s.Items[id]
	if it == nil {
		return fateTaken
	}
	if it.Lease != nil && it.Lease.Epoch == epoch {
		return fateExpired
	}
	if it.Lease != nil {
		return fateTaken
	}
	events := s.ItemEvents(id)
	for i := len(events) - 1; i >= 0; i-- {
		if e := events[i]; e.Subject == id && e.Operation == factory.OpLapse && e.Epoch == epoch {
			return fateTaken
		}
	}
	return fateMoved
}

// session prepares the worktree, launches the agent and supervises it.
func (d *Driver) session(ctx context.Context, pol *policy.Policy, set kernel.LauncherSet, before *factory.State, it *factory.Item, st kernel.Station, sel Selection, k *keeper, o *owned) {
	f, id, epoch := d.Factory, it.ID, it.Lease.Epoch
	agentName, principal := sel.Chosen, sel.Principal
	abandon := d.abandoner(id, epoch, cmp.Or(pol.Driver.Redispatch, 1))
	fail := func(why string) { abandon(factory.LapseEnded, why, nil) }
	agent := memberAgent(pol.Agents[agentName], it.Member)
	checkout, root, err := d.memberPlace(it.Member)
	if err != nil {
		fail("the worktree cannot be prepared: " + err.Error())
		return
	}
	main := cmp.Or(pol.Members[it.Member].Main, "main")
	var w gitx.Worktree
	if st.PresentsRecords() {
		c, err := gitx.EnsureCheckout(checkout, root, id, main)
		if err != nil {
			fail("the read checkout cannot be prepared: " + err.Error())
			return
		}
		if err := f.RecordCheckout(principal, id, epoch, c.Revision); err != nil {
			fail("the read checkout cannot be recorded: " + err.Error())
			return
		}
		w = gitx.Worktree{Path: c.Path, Base: c.Revision}
	} else {
		w, err = gitx.EnsureWorktree(checkout, root, id, main, it.Git.Pushed)
		if blocked := (*gitx.WorktreeBlocked)(nil); errors.As(err, &blocked) {
			abandon(factory.LapseBlocked, "the story's worktree cannot be prepared: "+err.Error(), d.blockedEvidence(it, blocked))
			return
		}
		if err != nil {
			fail("the worktree cannot be prepared: " + err.Error())
			return
		}
		if err := f.RecordWorktree(principal, id, epoch, w.Branch, w.Base); err != nil {
			fail("the worktree cannot be recorded: " + err.Error())
			return
		}
	}
	s, err := f.Snapshot()
	if err != nil {
		fail(err.Error())
		return
	}
	cur := s.Items[id]
	if cur.Lease == nil || cur.Lease.Epoch != epoch {
		d.logf("%s: epoch %d ended before its session launched", id, epoch)
		return
	}
	base := cur.Git.Base
	if st.PresentsRecords() {
		base = w.Base
	}
	lf := worktree.Lease{Item: id, Epoch: epoch, Until: cur.Lease.Until, Holder: principal, Member: it.Member, Station: it.Station,
		Base: base, Policy: s.Policy.Revision, Branch: w.Branch, Worktree: w.Path, Checkout: checkout, Project: filepath.Join(d.Control, ".satelle"),
		ReadOnly: st.PresentsRecords()}
	if err := worktree.Write(d.runtime(), lf); err != nil {
		fail("the lease file cannot be written: " + err.Error())
		return
	}
	if err := worktree.WritePointer(w.Path, worktree.Pointer{Project: lf.Project, Item: id}); err != nil {
		fail("the worktree pointer cannot be written: " + err.Error())
		return
	}

	brief := d.brief(pol, before, cur, st, w.Path, epoch)
	prompt, start := brief.Compose()
	digest, err := f.PutBlob([]byte(prompt))
	if err != nil {
		fail("the prompt cannot be stored: " + err.Error())
		return
	}
	vars, contextPath := d.sessionVars(it, epoch, w.Path, agent)
	logPath := vars.Log
	name := vars.Session
	if err := freshSessionDir(filepath.Dir(contextPath), filepath.Dir(logPath)); err != nil {
		fail("the session directory cannot be prepared: " + err.Error())
		return
	}
	if err := os.WriteFile(contextPath, []byte(prompt), 0o600); err != nil {
		fail(err.Error())
		return
	}
	logFile, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		fail(err.Error())
		return
	}
	defer logFile.Close()
	if over := agent.OverPrompt(start.Total); over != "" {
		fail(start.Refusal(over) + "; not launched")
		return
	}
	if slices.ContainsFunc(agent.Launch, func(a string) bool { return strings.Contains(a, "{settings}") }) {
		settings, err := hook.LaunchSettings(d.Control, pol, d.Origin)
		if err != nil {
			fail("the harness settings cannot be generated: " + err.Error())
			return
		}
		vars.Settings = settings
	}
	withheld := pol.Withheld(cmp.Or(it.Member, "self"))
	if err := prepareWithheld(withheld, filepath.Dir(contextPath)); err != nil {
		fail("the session's withheld credential directories cannot be prepared: " + err.Error())
		return
	}
	env := append(d.sessionEnv(id, epoch, name, vars.Settings), withheldEnv(withheld, filepath.Dir(contextPath))...)
	if d.Credentials != nil && !k.lost() && ctx.Err() == nil {
		path, err := d.writeCredential(ctx, principal, id, epoch)
		if err != nil {
			fail("the session's lease credential cannot be minted: " + err.Error())
			return
		}
		// Appended last, so it replaces any SATELLE_TOKEN_FILE the driver
		// itself inherited: the session's only bearer is its lease's.
		env = append(env, "SATELLE_TOKEN_FILE="+path)
	}
	if k.lost() || ctx.Err() != nil {
		// Nothing is launched once the lease is gone or the driver stops.
		if k.lost() && d.fate(id, epoch) == fateExpired {
			abandon(factory.LapseExpired, "the lease expired before the session launched", nil)
		}
		return
	}
	launcher, fallback, why := Choose(set, agent, d.installed)
	fit := FitLaunch(launcher, agent, vars, prompt, contextPath, env, os.Environ())
	start.Exec, start.Delivery = fit.Exec, fit.Delivery
	if fit.Refused != "" {
		fail(start.Refusal(fit.Refused) + "; not launched")
		return
	}
	vars = fit.Vars
	plan := fit.Plan
	plan.Fallback = why
	fb := Resolve(fallback, agent, vars, env)
	rec := launched{Agent: agentName, Principal: principal, Harness: agent.Harness, Model: agent.Model, Session: name,
		Prompt: digest, Context: contextPath, Log: logPath, Situation: string(brief.Situation), Worktree: w.Path, Branch: w.Branch, Base: base,
		Start: &start}
	record := func(p Plan) error {
		rec.Launcher, rec.Fallback, rec.Alive, rec.Stop, rec.Mode = p.Launcher, p.Fallback, p.Alive, p.Stop, p.Mode
		return d.recordLaunch(ctx, k, id, epoch, func() error {
			return f.RecordLaunch(id, epoch, factory.Run{Session: name, Launcher: p.Launcher, Alive: p.Alive, Stop: p.Stop, Dir: w.Path, Driver: d.id()}, rec)
		})
	}
	register := func(group int) error {
		_, err := f.SetRunState(id, epoch, factory.RunLive, group, "")
		return err
	}
	if plan.Mode != nil {
		fmt.Fprintf(logFile, "satelle: %s\n", plan.Mode.Line())
	}
	proc, plan, out, err := launch(ctx, plan, &fb, w.Path, env, logFile, func(p Plan) error {
		// A plan that definitely did not start is confirmed stopped before
		// the next is recorded.
		if r := d.currentRun(id); r != nil && r.Epoch == epoch && r.State == factory.RunStarting {
			d.setRun(id, epoch, factory.RunStopped, 0, "did not start")
		}
		return record(p)
	}, register)
	switch {
	case out == notStarted:
		if hub.AcceptedUnread(err) {
			d.gaveUpOnHub(ctx, k, id, epoch, err, abandon)
			return
		}
		if r := d.currentRun(id); r != nil && r.Epoch == epoch && r.State == factory.RunStarting {
			// Not started: a command that could not run, a child refused at
			// the gate, or a launcher's session its probe found absent.
			d.setRun(id, epoch, factory.RunStopped, 0, "did not start")
		}
		switch {
		case ctx.Err() != nil:
			return // the driver stops; the lease lapses unrenewed
		case errors.Is(err, factory.ErrFenced):
			d.logf("%s: epoch %d: the lease ended before the launch was recorded", id, epoch)
			if d.fate(id, epoch) == fateExpired {
				abandon(factory.LapseExpired, "the lease expired before the session launched", nil)
			}
		case unrunnable(err):
			// The agent's program cannot be executed: the agent is
			// unavailable (cause launch) and cools.
			abandon(factory.LapseEnded, "the session could not start: "+err.Error(), map[string]any{unrunnableKey: err.Error()})
		default:
			fail("the session could not start: " + err.Error())
		}
		return
	case out == ambiguous:
		d.setRun(id, epoch, factory.RunUnknown, 0, "the launcher failed: "+err.Error())
		d.logf("%s: launcher %s failed (%v) and the session's state is unknown; supervising it by its probe", id, plan.Launcher, err)
	default:
		if proc.detached() {
			d.setRun(id, epoch, factory.RunLive, 0, "")
		}
		d.logf("%s: launched %s via %s as %s (%s; log %s)", id, agentName, plan.Launcher, name, brief.Situation, logPath)
	}
	d.publish(o, proc, name)
	d.supervise(ctx, proc, k, lf, name, abandon)
}

func (d *Driver) currentRun(id string) *factory.Run {
	s, err := d.Factory.Snapshot()
	if err != nil || s.Items[id] == nil {
		return nil
	}
	return s.Items[id].Run
}

// unknownLimit is how many probes in a row may fail to tell whether a
// session lives before the driver stops renewing its lease: the lease then
// lapses and the item waits until the session's state is known again.
const unknownLimit = 10

// supervise follows the session until its process is confirmed gone (or
// the driver stops). While the lease is held it is renewed (keeper); after
// satelle done the session may still run, and is followed until it exits
// (the gates run meanwhile; the tree is reused only once it is stopped). A
// session that ends with its lease still held ended without satelle done (a
// lapse); a lease that expires under a live session, or that another
// driver settled, stops the session first.
func (d *Driver) supervise(ctx context.Context, proc *process, k *keeper, lf worktree.Lease, name string, abandon func(cause, why string, extra map[string]any)) {
	id, epoch := lf.Item, lf.Epoch
	tick := time.NewTicker(d.tick())
	defer tick.Stop()
	var exited <-chan struct{}
	if !proc.polled() {
		exited = proc.exited
	}
	gone := k.gone
	unknowns := 0
	// stopped records the confirmed end (or what is known instead) and
	// settles a lease the session left without satelle done.
	stopped := func(st state, why string, exit error, ended []string) {
		k.stop()
		if len(ended) > 0 {
			d.logf("%s: session %s left %d processes running; ended them: %s", id, name, len(ended), strings.Join(ended, ", "))
		}
		fate := d.fate(id, epoch)
		recorded := false
		switch st {
		case absent:
			recorded = d.endRun(id, epoch, why, ended)
		case live:
			d.setRun(id, epoch, factory.RunLive, 0, "could not be stopped")
		default:
			d.setRun(id, epoch, factory.RunUnknown, 0, why)
		}
		if d.supersededRun(id, epoch) {
			d.logf("%s: superseded session %s ended (%s)", id, name, st)
			if recorded {
				d.orphan(id, epoch)
			}
			return
		}
		if fate != fateExpired {
			_ = worktree.Remove(d.runtime(), id, epoch)
			d.dropCredential(id, epoch)
			d.logf("%s: session %s ended (%s)", id, name, st)
			return
		}
		extra := map[string]any{"session": st.String()}
		if exit != nil {
			extra["exit"] = exit.Error()
		}
		if code, ok := exitCode(exit); ok && exited != nil && proc.cmd != nil && proc.cmd.ProcessState != nil {
			extra[exitKey] = code
		}
		abandon(factory.LapseEnded, "the session ended without satelle done", extra)
	}
	for {
		select {
		case <-ctx.Done():
			// The driver stops: the session runs on, handed over to the
			// next driver on this host, which adopts it.
			d.handover(k, name)
			return
		case <-exited:
			st, ended := reapSession(ctx, proc.group)
			stopped(st, "exited", proc.err, ended)
			return
		case <-k.expired:
			d.offlineExpiry(ctx, proc, k, lf, name)
			return
		case <-gone:
			gone = nil
			switch d.fate(id, epoch) {
			case fateMoved:
				continue // presented: followed until it exits
			case fateExpired:
				d.setRun(id, epoch, factory.RunStopping, 0, "its lease expired")
				st := proc.terminate(ctx)
				d.logf("%s: lease epoch %d expired under session %s; stopped it (%s)", id, epoch, name, st)
				if st == absent {
					d.setRun(id, epoch, factory.RunStopped, 0, "stopped after its lease expired")
				} else {
					d.setRun(id, epoch, factory.RunUnknown, 0, "could not be confirmed stopped")
				}
				abandon(factory.LapseExpired, "the lease expired while the session ran", map[string]any{"session": st.String()})
			case fateTaken:
				d.setRun(id, epoch, factory.RunStopping, 0, "its lease was settled elsewhere")
				st := proc.terminate(ctx)
				d.logf("%s: lease epoch %d was settled elsewhere; stopped session %s (%s)", id, epoch, name, st)
				if st == absent && d.setRun(id, epoch, factory.RunStopped, 0, "stopped after its lease was settled") && d.supersededRun(id, epoch) {
					d.orphan(id, epoch)
				}
			}
			return
		case <-tick.C:
			if !proc.polled() {
				if r := d.currentRun(id); r != nil && r.Epoch == epoch && r.State == factory.RunStopped {
					return // stopped by reconcile; the exit settles nothing more
				}
				continue
			}
			switch proc.state(ctx) {
			case absent:
				if proc.detached() {
					stopped(absent, "its launcher reports it gone", nil, nil)
					return
				}
				st, ended := reapSession(ctx, proc.group)
				stopped(st, "its agent exited", nil, ended)
				return
			case live:
				if unknowns > 0 {
					d.setRun(id, epoch, factory.RunLive, 0, "its probe answers again")
				}
				unknowns = 0
			case unknown:
				unknowns++
				d.logf("%s: session %s: probe failed (%d in a row)", id, name, unknowns)
				if unknowns >= unknownLimit {
					k.stop()
					d.setRun(id, epoch, factory.RunUnknown, 0, "its probe failed repeatedly")
					d.logf("%s: session %s's state is unknown; its lease is left to lapse", id, name)
					return
				}
			}
		}
	}
}

func (d *Driver) offlineExpiry(ctx context.Context, proc *process, k *keeper, lf worktree.Lease, name string) {
	k.stop()
	st := proc.terminate(ctx)
	d.strand(lf.Item, lf.Epoch)
	d.noteExpired(lf.Item)
	d.logf("%s: lease epoch %d reached its cached expiry while the hub is unreachable; stopped session %s through its launcher (%s) and kept its worktree %s until the hub answers",
		lf.Item, lf.Epoch, name, st, lf.Worktree)
}

// memberPlace is where member's checkout and worktree root are on this
// host (members.local.toml; the control repository is self's checkout).
func (d *Driver) memberPlace(member string) (string, string, error) {
	local, err := policy.LoadLocal(d.Control)
	if err != nil {
		return "", "", err
	}
	m := local.Members[member]
	if m.Checkout == "" && member == "self" {
		m.Checkout = d.Control
	}
	if m.Checkout == "" || m.Worktrees == "" {
		fix := fmt.Sprintf("satelle member add %s --checkout PATH --worktrees PATH", member)
		if member == "self" {
			fix = fmt.Sprintf("satelle member add self --checkout %s --worktrees %s-wt (or satelle factory setup)", m.Checkout, m.Checkout)
		}
		return "", "", fmt.Errorf("member %s has no checkout or worktree root on this host; run %s", member, fix)
	}
	return m.Checkout, m.Worktrees, nil
}

func (d *Driver) blockedEvidence(it *factory.Item, b *gitx.WorktreeBlocked) map[string]any {
	return map[string]any{"member": it.Member, "host": d.Host, "worktree": b.Path, "recorded": b.Recorded, "blocked": b.Cause, "paths": b.Paths}
}

func (d *Driver) holdBlocked(it *factory.Item, b *gitx.WorktreeBlocked) {
	why := "the story's worktree cannot be prepared: " + b.Error()
	wrote, err := d.primaryLedger().LaunchHold(it.ID, it.Station, why, d.blockedEvidence(it, b))
	switch {
	case d.fencedOut(err):
	case err != nil:
		d.logf("%s: hold at %s: %v", it.ID, it.Station, err)
	case wrote:
		d.logf("%s: held at %s: %s", it.ID, it.Station, why)
	}
}

func (d *Driver) holdUnplaced(pol *policy.Policy, it *factory.Item, err error) {
	why := "the worktree cannot be prepared: " + err.Error()
	wrote, err := d.primaryLedger().LaunchHold(it.ID, it.Station, why, map[string]any{
		"member": it.Member, "depends": d.launchDepends(pol, nil)})
	switch {
	case d.fencedOut(err):
	case err != nil:
		d.logf("%s: hold at %s: %v", it.ID, it.Station, err)
	case wrote:
		d.logf("%s: held at %s: %s", it.ID, it.Station, why)
	}
}

// takesSlot reports whether an item's live lease takes one of the
// driver's performer slots (max_parallel): a dispatched agent's lease
// does; an interactive session's and a train's do not (a train runs no
// agent). Reviewers hold no lease and never take a performer slot: their
// runs and sessions count against max_reviewers (d.reviews, d.sessions).
func takesSlot(it *factory.Item, now int64) bool {
	return it.HoldsPerformerSlot(now)
}
