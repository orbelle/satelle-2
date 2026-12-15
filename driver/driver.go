// Package driver is satelle serve's driver (SPEC 8.1): it watches the
// ledger and works every placed item whose station is ready. At an agent
// station it selects an agent from the pool, claims the lease, prepares the
// worktree, builds the session's context and launches the session through
// a launcher declared in substrate. It runs a presented station's check
// gates (package gate), hands judge and approval stations to a Judge,
// notices lapsed leases and sessions that ended without satelle done, and
// keeps at most the substrate's number of sessions running at once.
//
// Its own acts (agent.selected, the claim, session.launch, gate results,
// item.advance, item.return, lease.lapse, hold, driver.wait) are real in
// every mode; what it would refuse in observe mode is recorded as such by
// the gates (SPEC 10.1).
package driver

import (
	"cmp"
	"context"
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
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/policy"
	"github.com/orbelle/satelle/v2/worktree"
)

// Driver is one host's driver over one factory's ledger.
type Driver struct {
	Factory *factory.Factory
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

	mu        sync.Mutex
	running   map[string]uint64 // item -> epoch of a session this driver supervises
	ended     map[string]bool   // sessions known to have ended
	reviewing map[string]bool   // items whose judge station is being reviewed
	tried     map[string]time.Time
	wg        sync.WaitGroup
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

// Serve sweeps every interval until ctx ends. Sessions it started keep
// running when it stops; their leases lapse unrenewed and the next driver
// reconciles them (stops a session still running) before dispatching again.
func (d *Driver) Serve(ctx context.Context, every time.Duration) error {
	for {
		if err := d.Sweep(ctx); err != nil && ctx.Err() == nil {
			d.logf("sweep: %v", err)
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(every):
		}
	}
}

// Wait blocks until every session this driver started has ended and been
// settled (satelle serve --once).
func (d *Driver) Wait() { d.wg.Wait() }

// items lists the placed kernel items: stories in the order raised, then
// other kinds by ID.
func items(s *factory.State) []*factory.Item {
	out := s.Stories()
	var other []*factory.Item
	for _, it := range s.Items {
		if it.Kind != "" && it.Kind != factory.StoryKind {
			other = append(other, it)
		}
	}
	slices.SortFunc(other, func(a, b *factory.Item) int { return cmp.Compare(a.ID, b.ID) })
	return append(out, other...)
}

// supervising reports whether this driver supervises a session of the
// item (any epoch): such an item is the supervisor's until its session is
// settled, even after its lease expired.
func (d *Driver) supervising(id string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	_, ok := d.running[id]
	return ok
}

func (d *Driver) reviewingNow(id string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.reviewing[id]
}

func (d *Driver) reviews() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return len(d.reviewing)
}

func (d *Driver) sessionEnded(name string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.ended[name]
}

func (d *Driver) markEnded(name string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.ended == nil {
		d.ended = map[string]bool{}
	}
	d.ended[name] = true
}

// Sweep is one pass (SPEC 8.1): lapsed leases, then each placed item by
// its station: gates of a presentation or of a checks-only station, a
// judge station, an agent station to dispatch, or a station the driver
// cannot work yet (a wait). It does not wait for the sessions it starts.
func (d *Driver) Sweep(ctx context.Context) error {
	f := d.Factory
	s, err := f.Snapshot()
	if err != nil {
		return err
	}
	if s.Policy == nil {
		return nil
	}
	pol, err := policy.Load(d.Control, s.Policy.Revision)
	if err != nil {
		return fmt.Errorf("applied policy %s: %w", short(s.Policy.Revision), err)
	}
	redispatch := cmp.Or(pol.Driver.Redispatch, 1)
	now := f.Now().UnixMilli()
	for _, it := range items(s) {
		l := it.Lease
		if l == nil || l.Interactive || l.Until > now || d.supervising(it.ID) {
			continue // a supervised session's expiry is settled by its supervisor
		}
		held, err := f.Lapse(it.ID, l.Epoch, factory.LapseExpired, redispatch, map[string]any{"until": l.Until})
		switch {
		case err != nil:
			d.logf("%s: lapse of epoch %d: %v", it.ID, l.Epoch, err)
		case held:
			d.logf("%s: lease epoch %d lapsed again; held as abandoned", it.ID, l.Epoch)
		default:
			d.logf("%s: lease epoch %d lapsed", it.ID, l.Epoch)
		}
	}
	if s, err = f.Snapshot(); err != nil {
		return err
	}
	limit := max(pol.Driver.MaxParallel, 1)
	running := map[string]int{}
	live := d.reviews()
	for _, it := range s.Items {
		if it.Lease != nil && !it.Lease.Interactive && (it.Lease.Until > now || d.supervising(it.ID)) {
			running[strings.TrimPrefix(it.Lease.Owner, "agent:")]++
			live++
		}
	}
	set, setErr := pol.LauncherSet()
	for _, it := range items(s) {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if it.Station == "" || it.Done || it.Cancelled || it.Hold != nil || it.Lease != nil || d.supervising(it.ID) || d.reviewingNow(it.ID) {
			continue
		}
		flow, ok := pol.Workflows[it.Workflow]
		st, declared := flow.Stations[it.Station]
		if !ok || !declared || st.Terminal {
			continue
		}
		_, presented := s.PresentedRevision(it.ID)
		judged := judgeStation(&pol.Process, st)
		switch {
		case len(st.Outputs) > 0:
			// Declared outputs are presented with satelle attach: until it
			// exists nothing may present or advance here.
			d.wait(it, fmt.Sprintf("station %s requires outputs (%s), which need satelle attach; it is not built yet", it.Station, strings.Join(st.Outputs, ", ")))
		case judged && (presented || !st.Performed()):
			if d.Judge == nil {
				if live >= limit {
					continue // queued: reviewers are sessions too
				}
				if !d.reviewingNow(it.ID) {
					d.review(ctx, s, pol, it)
					if d.reviewingNow(it.ID) {
						live++
					}
				}
				continue
			}
			d.judge(ctx, &pol.Process, it, st)
		case presented || !st.Performed() && len(st.Gates) > 0 && st.Action == "" && st.Wait == "" && st.Command == "":
			d.checks(ctx, s, it, st)
		case st.Performed() && !st.Worktree:
			d.wait(it, "an agent station that writes no tree presents with satelle attach, which is not built yet")
		case st.Performed():
			if live >= limit {
				continue // queued: the concurrency limit is reached
			}
			if setErr != nil {
				d.wait(it, "the launchers cannot be read: "+setErr.Error())
				continue
			}
			if ok, why := d.reconcile(ctx, s, it.ID); !ok {
				d.wait(it, why)
				continue
			}
			sel := Select(&pol.Process, s, it.Station, st, running, d.installed)
			if sel.Chosen == "" {
				d.wait(it, sel.Why)
				continue
			}
			if d.dispatch(ctx, pol, set, s, it, st, sel) {
				running[sel.Chosen]++
				live++
			}
		case st.Action != "":
			d.wait(it, fmt.Sprintf("the %s action is not built yet", st.Action))
		case st.Wait != "":
			d.wait(it, "waits for "+st.Wait)
		}
	}
	return nil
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

func (d *Driver) wait(it *factory.Item, cause string) {
	wrote, err := d.Factory.DriverWait(it.ID, it.Station, cause)
	switch {
	case err != nil:
		d.logf("%s: wait at %s: %v", it.ID, it.Station, err)
	case wrote:
		d.logf("%s: waits at %s: %s", it.ID, it.Station, cause)
	}
}

// checks runs the station's check gates on exactly the item the sweep saw
// (gate.RunExpect): the presented revision at a worktree station, the
// recorded pushed tip downstream of it. A later move of the item makes the
// run stale, and it records nothing.
func (d *Driver) checks(ctx context.Context, s *factory.State, it *factory.Item, st kernel.Station) {
	if w := it.CheckWait; w != nil && w.Gate != "" {
		d.mu.Lock()
		last := d.tried[it.ID]
		d.mu.Unlock()
		if time.Since(last) < cmp.Or(d.RetryWait, time.Minute) {
			return
		}
	}
	results, err := gate.RunExpect(ctx, d.Factory, d.Control, it.ID, gate.ExpectOf(s, it.ID))
	d.mu.Lock()
	if d.tried == nil {
		d.tried = map[string]time.Time{}
	}
	d.tried[it.ID] = time.Now()
	d.mu.Unlock()
	if err != nil {
		d.logf("%s: gates at %s: %v", it.ID, it.Station, err)
		return
	}
	summary := ""
	for _, r := range results {
		summary += fmt.Sprintf(" %s=%s", r.Gate, r.Result)
	}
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
				where = "; waits"
			}
		}
	}
	d.logf("%s: gates at %s:%s%s", it.ID, it.Station, summary, where)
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
	wrote, err := d.Factory.RecordVerdict(it.ID, it.Station, v)
	switch {
	case err != nil:
		d.logf("%s: verdict at %s: %v", it.ID, it.Station, err)
	case wrote:
		d.logf("%s: %s at %s: %s %s", it.ID, v.Gate, it.Station, v.Result, v.Cause)
	}
}

// launched is a session.launch record: enough to find the session again
// (a driver restarted, a lease lapsed) and to stop it.
type launched struct {
	Agent     string   `json:"agent"`
	Principal string   `json:"principal,omitempty"`
	Harness   string   `json:"harness,omitempty"`
	Model     string   `json:"model,omitempty"`
	Session   string   `json:"session"`
	Launcher  string   `json:"launcher"`
	Fallback  string   `json:"fallback,omitempty"`
	Alive     []string `json:"alive,omitempty"`
	Stop      []string `json:"stop,omitempty"`
	Pidfile   string   `json:"pidfile,omitempty"`
	Prompt    string   `json:"prompt"`
	Context   string   `json:"context"`
	Log       string   `json:"log"`
	Situation string   `json:"situation"`
	Worktree  string   `json:"worktree"`
	Branch    string   `json:"branch"`
	Base      string   `json:"base"`
	epoch     uint64
}

// lastLaunch is the item's last session.launch record.
func lastLaunch(s *factory.State, id string) (launched, bool) {
	for i := len(s.Events) - 1; i >= 0; i-- {
		e := s.Events[i]
		if e.Subject != id || e.Operation != factory.OpLaunch {
			continue
		}
		var l launched
		if json.Unmarshal([]byte(e.Evidence), &l) != nil {
			return launched{}, false
		}
		l.epoch = e.Epoch
		return l, true
	}
	return launched{}, false
}

// stateOf probes a recorded session: by its launcher's alive probe, or by
// the pid file of a child the driver started.
func (d *Driver) stateOf(ctx context.Context, l launched) state {
	if len(l.Alive) > 0 {
		return probe(ctx, l.Alive, l.Worktree)
	}
	st, _ := pidState(l.Pidfile, l.Session)
	return st
}

// stopRecorded stops a recorded session the driver no longer owns.
func (d *Driver) stopRecorded(ctx context.Context, l launched) state {
	if len(l.Alive) > 0 {
		if len(l.Stop) > 0 {
			c, cancel := context.WithTimeout(ctx, probeLimit)
			_ = exec.CommandContext(c, l.Stop[0], l.Stop[1:]...).Run()
			cancel()
		}
		return settle(ctx, func() state { return probe(ctx, l.Alive, l.Worktree) })
	}
	st, pid := pidState(l.Pidfile, l.Session)
	if st != live {
		return st
	}
	_ = syscall.Kill(-pid, syscall.SIGTERM)
	if st = settle(ctx, func() state { s, _ := pidState(l.Pidfile, l.Session); return s }); st != live {
		return st
	}
	_ = syscall.Kill(-pid, syscall.SIGKILL)
	return settle(ctx, func() state { s, _ := pidState(l.Pidfile, l.Session); return s })
}

// reconcile makes sure no earlier session of the item still runs before a
// new one is dispatched into its tree: the last recorded session is probed
// and, when it lives (a driver that stopped, a lease that lapsed), stopped.
// While its state is unknown or it cannot be stopped, the item is not
// dispatched: a lease never has two sessions.
func (d *Driver) reconcile(ctx context.Context, s *factory.State, id string) (bool, string) {
	l, ok := lastLaunch(s, id)
	if !ok || d.sessionEnded(l.Session) {
		return true, ""
	}
	st := d.stateOf(ctx, l)
	if st == live {
		d.logf("%s: session %s of epoch %d still runs without a lease; stopping it", id, l.Session, l.epoch)
		st = d.stopRecorded(ctx, l)
	}
	switch st {
	case absent:
		d.markEnded(l.Session)
		return true, ""
	case live:
		return false, fmt.Sprintf("session %s of epoch %d still runs and could not be stopped (launcher %s); stop it and the story is dispatched again", l.Session, l.epoch, l.Launcher)
	}
	return false, fmt.Sprintf("the state of session %s of epoch %d is unknown (its probe failed); the story is not dispatched until it is known", l.Session, l.epoch)
}

// dispatch claims the item for the selected agent and starts its session
// in the background. It reports whether it claimed.
func (d *Driver) dispatch(ctx context.Context, pol *policy.Policy, set kernel.LauncherSet, s *factory.State, it *factory.Item, st kernel.Station, sel Selection) bool {
	evidence, _ := json.Marshal(sel)
	claimed, err := d.Factory.Claim(sel.Principal, factory.Claim{Item: it.ID, Selection: string(evidence)})
	if err != nil {
		d.logf("%s: claim for %s: %v", it.ID, sel.Chosen, err)
		return false
	}
	epoch := claimed.Lease.Epoch
	d.mu.Lock()
	if d.running == nil {
		d.running = map[string]uint64{}
	}
	d.running[it.ID] = epoch
	d.mu.Unlock()
	d.logf("%s: %s selected (%s); claimed epoch %d at %s", it.ID, sel.Chosen, sel.Why, epoch, it.Station)
	k := d.keep(ctx, sel.Principal, it.ID, epoch)
	d.wg.Add(1)
	go func() {
		defer d.wg.Done()
		defer func() {
			k.stop()
			d.mu.Lock()
			if d.running[it.ID] == epoch {
				delete(d.running, it.ID)
			}
			d.mu.Unlock()
		}()
		d.session(ctx, pol, set, s, claimed, st, sel, k)
	}()
	return true
}

// keeper renews a dispatched lease from its claim on, through preparation
// and the session, until stopped; gone is closed when a renewal is refused
// (the lease expired, was settled by someone else, or ended by satelle done).
type keeper struct {
	gone chan struct{}
	quit chan struct{}
	once sync.Once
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
	k := &keeper{gone: make(chan struct{}), quit: make(chan struct{})}
	d.wg.Add(1)
	go func() {
		defer d.wg.Done()
		t := time.NewTicker(d.tick())
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-k.quit:
				return
			case <-t.C:
			}
			renewed, err := d.Factory.Renew(principal, id, epoch)
			switch {
			case err == nil:
				_ = worktree.Update(d.runtime(), id, epoch, func(l *worktree.Lease) { l.Until = renewed.Lease.Until })
			case errors.Is(err, factory.ErrFenced):
				close(k.gone)
				return
			default:
				d.logf("%s: renewal of epoch %d failed: %v", id, epoch, err)
			}
		}
	}()
	return k
}

// fate is what became of a lease whose renewal was refused.
type fate int

const (
	fateExpired fate = iota // still recorded, expired: this driver settles it
	fateMoved               // presented or released: the session finishes on its own
	fateTaken               // settled by another driver or replaced: the session must stop
)

func (d *Driver) fate(id string, epoch uint64) fate {
	s, err := d.Factory.Snapshot()
	if err != nil {
		return fateExpired
	}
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
	for i := len(s.Events) - 1; i >= 0; i-- {
		if e := s.Events[i]; e.Subject == id && e.Operation == factory.OpLapse && e.Epoch == epoch {
			return fateTaken
		}
	}
	return fateMoved
}

// session prepares the worktree, launches the agent and supervises it
// until it ends: renewing the lease while it lives, then settling a lease
// it left without satelle done.
func (d *Driver) session(ctx context.Context, pol *policy.Policy, set kernel.LauncherSet, before *factory.State, it *factory.Item, st kernel.Station, sel Selection, k *keeper) {
	f, id, epoch := d.Factory, it.ID, it.Lease.Epoch
	agentName, principal := sel.Chosen, sel.Principal
	redispatch := cmp.Or(pol.Driver.Redispatch, 1)
	abandon := func(cause, why string, extra map[string]any) {
		_ = worktree.Remove(d.runtime(), id, epoch)
		if extra == nil {
			extra = map[string]any{}
		}
		extra["reason"] = why
		held, err := f.Lapse(id, epoch, cause, redispatch, extra)
		switch {
		case err != nil:
			d.logf("%s: epoch %d: %s (%v)", id, epoch, why, err)
		case held:
			d.logf("%s: epoch %d: %s; held as abandoned", id, epoch, why)
		default:
			d.logf("%s: epoch %d: %s; dispatching again", id, epoch, why)
		}
	}
	fail := func(why string) { abandon(factory.LapseEnded, why, nil) }
	agent := pol.Agents[agentName]
	checkout, root, err := d.memberPlace(it.Member)
	if err != nil {
		fail("the worktree cannot be prepared: " + err.Error())
		return
	}
	main := cmp.Or(pol.Members[it.Member].Main, "main")
	w, err := gitx.EnsureWorktree(checkout, root, id, main, it.Git.Pushed)
	if err != nil {
		fail("the worktree cannot be prepared: " + err.Error())
		return
	}
	if err := f.RecordWorktree(principal, id, epoch, w.Branch, w.Base); err != nil {
		fail("the worktree cannot be recorded: " + err.Error())
		return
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
	lf := worktree.Lease{Item: id, Epoch: epoch, Until: cur.Lease.Until, Holder: principal, Member: it.Member, Station: it.Station,
		Base: base, Policy: s.Policy.Revision, Branch: w.Branch, Worktree: w.Path, Checkout: checkout, Project: filepath.Join(d.Control, ".satelle")}
	if err := worktree.Write(d.runtime(), lf); err != nil {
		fail("the lease file cannot be written: " + err.Error())
		return
	}
	if err := worktree.WritePointer(w.Path, worktree.Pointer{Project: lf.Project, Item: id}); err != nil {
		fail("the worktree pointer cannot be written: " + err.Error())
		return
	}

	// The context, also the prompt (SPEC 8.2), recorded as a blob.
	failures := lastReturn(before, f, id)
	brief := Brief{Factory: cmp.Or(pol.Name, s.Policy.Name), Policy: pol, Control: d.Control, Item: cur, Station: it.Station,
		Worktree: w.Path, Situation: situation(before, id, failures), Findings: failures}
	if brief.Situation == Resume {
		brief.LogTail = logTail(d.previousLog(before, id, epoch))
	}
	prompt := brief.Prompt()
	digest, err := f.PutBlob([]byte(prompt))
	if err != nil {
		fail("the prompt cannot be stored: " + err.Error())
		return
	}
	name := fmt.Sprintf("%s-%d", id, epoch)
	contextPath := filepath.Join(d.runtime(), "context", name+".md")
	logPath := filepath.Join(d.runtime(), "logs", name+".log")
	pidPath := d.pidfile(name)
	for _, p := range []string{contextPath, logPath, pidPath} {
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			fail(err.Error())
			return
		}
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
	vars := Vars{Prompt: prompt, Session: name, Dir: w.Path, Context: contextPath, Log: logPath, Model: agent.Model, Item: id, Epoch: epoch}
	if slices.ContainsFunc(agent.Launch, func(a string) bool { return strings.Contains(a, "{settings}") }) {
		settings, err := hook.LaunchSettings(d.Control, pol, d.Origin)
		if err != nil {
			fail("the harness settings cannot be generated: " + err.Error())
			return
		}
		vars.Settings = settings
	}
	env := []string{"SATELLE_ITEM=" + id, fmt.Sprintf("SATELLE_EPOCH=%d", epoch), "SATELLE_SESSION=" + name}
	if d.Bin != "" {
		env = append(env, "SATELLE_BIN="+d.Bin)
	}
	if k.lost() || ctx.Err() != nil {
		// Nothing is launched once the lease is gone or the driver stops.
		if k.lost() && d.fate(id, epoch) == fateExpired {
			abandon(factory.LapseExpired, "the lease expired before the session launched", nil)
		}
		return
	}
	launcher, fallback, why := Choose(set, agent, d.installed)
	plan := Resolve(launcher, agent, vars, env)
	plan.Fallback = why
	fb := Resolve(fallback, agent, vars, env)
	rec := launched{Agent: agentName, Principal: principal, Harness: agent.Harness, Model: agent.Model, Session: name,
		Prompt: digest, Context: contextPath, Log: logPath, Situation: string(brief.Situation), Worktree: w.Path, Branch: w.Branch, Base: base}
	record := func(p Plan) error {
		rec.Launcher, rec.Fallback, rec.Alive, rec.Stop, rec.Pidfile = p.Launcher, p.Fallback, p.Alive, p.Stop, ""
		if len(p.Alive) == 0 {
			rec.Pidfile = pidPath
		}
		return f.RecordLaunch(id, epoch, rec)
	}
	proc, plan, out, err := launch(ctx, plan, &fb, w.Path, env, logFile, record)
	if proc != nil && !proc.detached() {
		_ = os.WriteFile(pidPath, []byte(strconv.Itoa(proc.cmd.Process.Pid)), 0o600)
	}
	switch {
	case out == notStarted && ctx.Err() != nil:
		return // the driver stops; the lease lapses unrenewed
	case out == notStarted && errors.Is(err, factory.ErrFenced):
		d.logf("%s: epoch %d: the lease ended before the launch was recorded", id, epoch)
		if d.fate(id, epoch) == fateExpired {
			abandon(factory.LapseExpired, "the lease expired before the session launched", nil)
		}
		return
	case out == notStarted:
		fail("the session could not start: " + err.Error())
		return
	case out == ambiguous:
		d.logf("%s: launcher %s failed (%v) and the session's state is unknown; supervising it by its probe", id, plan.Launcher, err)
	default:
		d.logf("%s: launched %s via %s as %s (%s; log %s)", id, agentName, plan.Launcher, name, brief.Situation, logPath)
	}
	d.supervise(ctx, proc, k, lf, name, abandon)
}

// unknownLimit is how many probes in a row may fail to tell whether a
// session lives before the driver stops renewing its lease: the lease then
// lapses and the item waits until the session's state is known again.
const unknownLimit = 10

// supervise follows the session until it ends or its lease is gone. While
// the lease is held it is renewed (keeper). A session that ends with its
// lease still held ended without satelle done (a lapse); a lease that
// expires under a live session, or that another driver settled, stops the
// session first, so its tree never has two writers.
func (d *Driver) supervise(ctx context.Context, proc *process, k *keeper, lf worktree.Lease, name string, abandon func(cause, why string, extra map[string]any)) {
	id, epoch := lf.Item, lf.Epoch
	tick := time.NewTicker(d.tick())
	defer tick.Stop()
	var exited <-chan error
	if !proc.detached() {
		exited = proc.done
	}
	gone := k.gone
	unknowns := 0
	ended := func(exit error) {
		k.stop()
		d.markEnded(name)
		if d.fate(id, epoch) != fateExpired {
			_ = worktree.Remove(d.runtime(), id, epoch)
			d.logf("%s: session %s ended", id, name)
			return
		}
		extra := map[string]any{}
		if exit != nil {
			extra["exit"] = exit.Error()
		}
		abandon(factory.LapseEnded, "the session ended without satelle done", extra)
	}
	for {
		select {
		case <-ctx.Done():
			return // the driver stops: the session runs on; the next driver reconciles it
		case err := <-exited:
			ended(err)
			return
		case <-gone:
			gone = nil
			switch d.fate(id, epoch) {
			case fateMoved:
				if proc.detached() {
					d.markEnded(name) // presented: the session closes itself
					_ = worktree.Remove(d.runtime(), id, epoch)
					return
				}
				continue // a headless session finishing after satelle done
			case fateExpired:
				state := proc.terminate(ctx)
				d.logf("%s: lease epoch %d expired under session %s; stopped it (%s)", id, epoch, name, state)
				if state == absent {
					d.markEnded(name)
				}
				abandon(factory.LapseExpired, "the lease expired while the session ran", map[string]any{"session": state.String()})
			case fateTaken:
				state := proc.terminate(ctx)
				d.logf("%s: lease epoch %d was settled elsewhere; stopped session %s (%s)", id, epoch, name, state)
				if state == absent {
					d.markEnded(name)
				}
			}
			return
		case <-tick.C:
			if !proc.detached() {
				continue
			}
			switch proc.state(ctx) {
			case absent:
				ended(nil)
				return
			case live:
				unknowns = 0
			case unknown:
				unknowns++
				d.logf("%s: session %s: probe failed (%d in a row)", id, name, unknowns)
				if unknowns >= unknownLimit {
					k.stop()
					d.logf("%s: session %s's state is unknown; its lease is left to lapse", id, name)
					return
				}
			}
		}
	}
}

// previousLog is the log of the item's last session before epoch.
func (d *Driver) previousLog(s *factory.State, id string, epoch uint64) string {
	if epoch < 2 {
		return ""
	}
	return filepath.Join(d.runtime(), "logs", fmt.Sprintf("%s-%d.log", id, s.Items[id].Epoch))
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
		return "", "", fmt.Errorf("member %s has no checkout or worktree root on this host; run satelle member add %s --checkout PATH --worktrees PATH", member, member)
	}
	return m.Checkout, m.Worktrees, nil
}
