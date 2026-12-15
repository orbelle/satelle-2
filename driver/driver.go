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
	"path/filepath"
	"slices"
	"sync"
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
	// Judge decides judge and approval stations (NotBuilt until stage 8).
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
	// Tick is how often a live session's lease is renewed and a launcher's
	// session probed (default a third of the lease).
	Tick time.Duration
	// RetryWait is how long a check suite that waited is left before it
	// runs again (default one minute).
	RetryWait time.Duration

	mu      sync.Mutex
	running map[string]uint64 // item -> epoch of a session this driver supervises
	tried   map[string]time.Time
	wg      sync.WaitGroup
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

func (d *Driver) runtime() string { return filepath.Join(d.Control, ".satelle", "runtime") }

// Serve sweeps every interval until ctx ends. Sessions it started keep
// running when it stops; their leases lapse unrenewed and the next driver
// re-dispatches them.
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

func (d *Driver) supervised(id string, epoch uint64) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	e, ok := d.running[id]
	return ok && e == epoch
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
	now := time.Now().UnixMilli()
	for _, it := range items(s) {
		l := it.Lease
		if l == nil || l.Interactive || l.Until > now || d.supervised(it.ID, l.Epoch) {
			continue
		}
		held, err := f.Lapse(it.ID, l.Epoch, factory.LapseExpired, redispatch, map[string]any{"until": l.Until})
		switch {
		case err != nil:
			d.logf("%s: lapse of epoch %d: %v", it.ID, l.Epoch, err)
		case held:
			d.logf("%s: lease epoch %d lapsed again; held as abandoned", it.ID, l.Epoch)
		default:
			d.logf("%s: lease epoch %d lapsed; dispatching again", it.ID, l.Epoch)
		}
	}
	if s, err = f.Snapshot(); err != nil {
		return err
	}
	limit := max(pol.Driver.MaxParallel, 1)
	running := map[string]int{}
	live := 0
	for _, it := range s.Items {
		if it.Lease != nil && !it.Lease.Interactive && it.Lease.Until > now {
			running[it.Lease.Owner]++
			live++
		}
	}
	set, setErr := pol.LauncherSet()
	for _, it := range items(s) {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if it.Station == "" || it.Done || it.Cancelled || it.Hold != nil || it.Lease != nil && it.Lease.Until > now {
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
		case judged && (presented || !st.Performed()):
			d.judge(ctx, &pol.Process, flow, it, st)
		case presented || !st.Performed() && len(st.Gates) > 0 && st.Action == "" && st.Wait == "" && st.Command == "":
			d.checks(ctx, s, it, st, presented)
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

// checks runs the station's check gates (gate.Run) on the presented
// revision, or at a checks-only station on the item's recorded revision.
func (d *Driver) checks(ctx context.Context, s *factory.State, it *factory.Item, st kernel.Station, presented bool) {
	if w := it.CheckWait; w != nil && w.Gate != "" {
		d.mu.Lock()
		last := d.tried[it.ID]
		d.mu.Unlock()
		if time.Since(last) < cmp.Or(d.RetryWait, time.Minute) {
			return
		}
	}
	base, revision := "", ""
	if presented {
		p, _ := s.PresentedRevision(it.ID)
		base, revision = p.Base, p.Revision
	} else if it.Git != nil {
		base, revision = it.Git.Base, it.Git.Pushed
	}
	results, err := gate.Run(ctx, d.Factory, d.Control, it.ID, base, revision)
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

// judge hands a judge or approval station to the Judge and records its
// verdict.
func (d *Driver) judge(ctx context.Context, p *kernel.Process, flow kernel.Flow, it *factory.Item, st kernel.Station) {
	j := d.Judge
	if j == nil {
		j = NotBuilt{}
	}
	v, err := j.Judge(ctx, it.ID)
	if err != nil {
		d.logf("%s: judge at %s: %v", it.ID, it.Station, err)
		return
	}
	mode := kernel.Observe
	for _, g := range st.Gates {
		gd := p.Gates[g]
		if gd.Kind != "judge" && gd.Kind != "approval" {
			continue
		}
		if v.Gate == "" {
			v.Gate = g
		}
		if kernel.EffectiveMode(p.Mode, flow.Mode, st.Mode, gd.Mode) == kernel.Enforce {
			mode = kernel.Enforce
		}
	}
	wrote, err := d.Factory.RecordVerdict(it.ID, it.Station, mode, v)
	switch {
	case err != nil:
		d.logf("%s: verdict at %s: %v", it.ID, it.Station, err)
	case wrote:
		d.logf("%s: %s at %s: %s %s", it.ID, v.Gate, it.Station, v.Result, v.Cause)
	}
}

// dispatch claims the item for the selected agent and starts its session
// in the background. It reports whether it claimed.
func (d *Driver) dispatch(ctx context.Context, pol *policy.Policy, set kernel.LauncherSet, s *factory.State, it *factory.Item, st kernel.Station, sel Selection) bool {
	evidence, _ := json.Marshal(sel)
	claimed, err := d.Factory.Claim(sel.Chosen, factory.Claim{Item: it.ID, Selection: string(evidence)})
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
	d.wg.Add(1)
	go func() {
		defer d.wg.Done()
		defer func() {
			d.mu.Lock()
			if d.running[it.ID] == epoch {
				delete(d.running, it.ID)
			}
			d.mu.Unlock()
		}()
		d.session(ctx, pol, set, s, claimed, st, sel.Chosen)
	}()
	return true
}

// session prepares the worktree, launches the agent and supervises it
// until it ends: renewing the lease while it lives, then settling a lease
// it left without satelle done.
func (d *Driver) session(ctx context.Context, pol *policy.Policy, set kernel.LauncherSet, before *factory.State, it *factory.Item, st kernel.Station, agentName string) {
	f, id, epoch := d.Factory, it.ID, it.Lease.Epoch
	redispatch := cmp.Or(pol.Driver.Redispatch, 1)
	abandon := func(why string, extra map[string]any) {
		_ = worktree.Remove(d.runtime(), id, epoch)
		if extra == nil {
			extra = map[string]any{}
		}
		extra["reason"] = why
		held, err := f.Lapse(id, epoch, factory.LapseEnded, redispatch, extra)
		switch {
		case err != nil:
			d.logf("%s: epoch %d: %s (%v)", id, epoch, why, err)
		case held:
			d.logf("%s: epoch %d: %s; held as abandoned", id, epoch, why)
		default:
			d.logf("%s: epoch %d: %s; dispatching again", id, epoch, why)
		}
	}
	agent := pol.Agents[agentName]
	checkout, root, err := d.memberPlace(it.Member)
	if err != nil {
		abandon("the worktree cannot be prepared: "+err.Error(), nil)
		return
	}
	main := cmp.Or(pol.Members[it.Member].Main, "main")
	w, err := gitx.EnsureWorktree(checkout, root, id, main, it.Git.Pushed)
	if err != nil {
		abandon("the worktree cannot be prepared: "+err.Error(), nil)
		return
	}
	if err := f.RecordWorktree(agentName, id, epoch, w.Branch, w.Base); err != nil {
		abandon("the worktree cannot be recorded: "+err.Error(), nil)
		return
	}
	s, err := f.Snapshot()
	if err != nil {
		abandon(err.Error(), nil)
		return
	}
	cur := s.Items[id]
	base := cur.Git.Base
	lf := worktree.Lease{Item: id, Epoch: epoch, Until: cur.Lease.Until, Holder: agentName, Member: it.Member, Station: it.Station,
		Base: base, Policy: s.Policy.Revision, Branch: w.Branch, Worktree: w.Path, Checkout: checkout, Project: filepath.Join(d.Control, ".satelle")}
	if err := worktree.Write(d.runtime(), lf); err != nil {
		abandon("the lease file cannot be written: "+err.Error(), nil)
		return
	}
	if err := worktree.WritePointer(w.Path, worktree.Pointer{Project: lf.Project, Item: id}); err != nil {
		abandon("the worktree pointer cannot be written: "+err.Error(), nil)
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
		abandon("the prompt cannot be stored: "+err.Error(), nil)
		return
	}
	name := fmt.Sprintf("%s-%d", id, epoch)
	contextPath := filepath.Join(d.runtime(), "context", name+".md")
	logPath := filepath.Join(d.runtime(), "logs", name+".log")
	for _, p := range []string{contextPath, logPath} {
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			abandon(err.Error(), nil)
			return
		}
	}
	if err := os.WriteFile(contextPath, []byte(prompt), 0o600); err != nil {
		abandon(err.Error(), nil)
		return
	}
	logFile, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		abandon(err.Error(), nil)
		return
	}
	defer logFile.Close()
	vars := Vars{Prompt: prompt, Session: name, Dir: w.Path, Context: contextPath, Log: logPath, Model: agent.Model, Item: id, Epoch: epoch}
	if slices.ContainsFunc(agent.Launch, func(a string) bool { return contains(a, "{settings}") }) {
		settings, err := hook.LaunchSettings(d.Control, pol, d.Origin)
		if err != nil {
			abandon("the harness settings cannot be generated: "+err.Error(), nil)
			return
		}
		vars.Settings = settings
	}
	env := []string{"SATELLE_ITEM=" + id, fmt.Sprintf("SATELLE_EPOCH=%d", epoch), "SATELLE_SESSION=" + name}
	if d.Bin != "" {
		env = append(env, "SATELLE_BIN="+d.Bin)
	}
	launcher, fallback, why := Choose(set, agent, d.installed)
	plan := Resolve(launcher, agent, vars, env)
	plan.Fallback = why
	proc, err := start(ctx, plan, w.Path, env, logFile)
	if err != nil && launcher.Name != fallback.Name {
		plan = Resolve(fallback, agent, vars, env)
		plan.Fallback = fmt.Sprintf("launcher %s failed: %v", launcher.Name, err)
		proc, err = start(ctx, plan, w.Path, env, logFile)
	}
	record := map[string]any{"agent": agentName, "harness": agent.Harness, "model": agent.Model, "session": name,
		"launcher": plan.Launcher, "fallback": plan.Fallback, "prompt": digest, "context": contextPath, "log": logPath,
		"situation": brief.Situation, "worktree": w.Path, "branch": w.Branch, "base": base}
	if err != nil {
		abandon("the session could not start: "+err.Error(), record)
		return
	}
	if err := f.RecordLaunch(id, epoch, record); err != nil {
		d.logf("%s: epoch %d: launch not recorded: %v", id, epoch, err)
	}
	d.logf("%s: launched %s via %s as %s (%s; log %s)", id, agentName, plan.Launcher, name, brief.Situation, logPath)
	d.supervise(ctx, proc, agentName, lf, abandon)
}

// supervise renews the lease while the session lives and settles it when
// the session ends: a presentation needs nothing; a lease still held is a
// session that ended without satelle done.
func (d *Driver) supervise(ctx context.Context, proc *process, agentName string, lf worktree.Lease, abandon func(string, map[string]any)) {
	f, id, epoch := d.Factory, lf.Item, lf.Epoch
	tick := time.NewTicker(cmp.Or(d.Tick, factory.LeaseSeconds*time.Second/3))
	defer tick.Stop()
	ended := proc.done
	if proc.detached() {
		ended = nil // the start command already returned; the probe decides
	}
	exit := ""
wait:
	for {
		select {
		case <-ctx.Done():
			return // the driver stops; the lease lapses unrenewed
		case err := <-ended:
			if err != nil {
				exit = err.Error()
			}
			break wait
		case <-tick.C:
			if proc.detached() && !proc.lives(ctx) {
				break wait
			}
			if !d.leased(id, epoch) {
				// Presented (or fenced): nothing left to renew. A headless
				// session may still be finishing; it is waited for.
				if proc.detached() {
					break wait
				}
				continue
			}
			renewed, err := f.Renew(agentName, id, epoch)
			if err != nil {
				d.logf("%s: renewal of epoch %d failed: %v", id, epoch, err)
				continue
			}
			_ = worktree.Update(d.runtime(), id, epoch, func(l *worktree.Lease) { l.Until = renewed.Lease.Until })
		}
	}
	if !d.leased(id, epoch) {
		_ = worktree.Remove(d.runtime(), id, epoch)
		d.logf("%s: session %s-%d ended", id, id, epoch)
		return
	}
	extra := map[string]any{}
	if exit != "" {
		extra["exit"] = exit
	}
	abandon("the session ended without satelle done", extra)
}

// leased reports whether the item still holds the lease of epoch.
func (d *Driver) leased(id string, epoch uint64) bool {
	s, err := d.Factory.Snapshot()
	if err != nil {
		return true
	}
	it := s.Items[id]
	return it != nil && it.Lease != nil && it.Lease.Epoch == epoch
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

func contains(s, sub string) bool { return len(sub) > 0 && len(s) >= len(sub) && (s == sub || indexOf(s, sub) >= 0) }

func indexOf(s, sub string) int {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return i
		}
	}
	return -1
}

var errStopped = errors.New("stopped")
