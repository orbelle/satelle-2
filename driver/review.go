package driver

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"slices"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/gitx"
	"github.com/orbelle/satelle/v2/hub"
	"github.com/orbelle/satelle/v2/judge"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/policy"
)

// review runs a judge or approval station with the judge runner
// (judge.Runner), off the sweep: at most one run per item at a time and
// at most [driver] max_reviewers runs at once (Sweep), none
// while an earlier run's wait has not reached its reset or the retry
// interval. The runner evaluates the station's checks (gate.Evaluate),
// launches cold reviewer sessions and commits every gate's result in one
// guarded transaction (factory.RecordReviews) bound to the presentation it
// reviewed, so a verdict is recorded once: a second run finds the item
// moved and records nothing. Every run shares the driver's reviewer
// sessions (d.sessions), so at most max_reviewers reviewer sessions run
// at once across the driver, whatever their stations' gates.
func (d *Driver) review(ctx context.Context, s *factory.State, pol *policy.Policy, it *factory.Item) {
	presented, ok := s.ReviewPresentation(it.ID)
	if !ok {
		d.wait(it, "a judge station reviews a presentation; nothing current was presented for review")
		return
	}
	d.mu.Lock()
	if d.reviewing == nil {
		d.reviewing = map[string]bool{}
	}
	if d.reviewing[it.ID] || d.draining || ctx.Err() != nil {
		d.mu.Unlock()
		return // already reviewing, or no new work: a drain or stop came
	}
	if w := it.CheckWait; w != nil && w.Gate != "" && d.Factory.Now().Before(revisit(w, d.tried[it.ID], cmp.Or(d.RetryWait, time.Minute))) {
		d.mu.Unlock()
		return
	}
	d.reviewing[it.ID] = true
	d.mu.Unlock()
	d.logf("%s: reviewing at %s", it.ID, it.Station)
	l := &holdingLedger{Ledger: d.primaryLedger(), d: d, station: it.Station}
	d.wg.Add(1)
	go func() {
		defer d.wg.Done()
		// A reviewer whose cooling has passed is probed, once, before the
		// runner asks the roster (SPEC 22.3 decision 5).
		if flow, ok := pol.Workflows[it.Workflow]; ok {
			d.recoverAgents(ctx, pol, s, it, wantedAgents(&pol.Process, flow.Stations[it.Station]))
		}
		d.fetchPresented(it, presented.Revision)
		res, err := judge.Runner{Launcher: reviewLauncher{d: d, pol: pol}, Sessions: &d.sessions}.Run(ctx, l, d.Control, it.ID)
		if err == nil {
			d.holdUnlaunchable(pol, it, res)
			if now, err := d.Factory.Snapshot(); err == nil {
				d.openPullRequests(ctx, now, pol)
			}
		}
		d.mu.Lock()
		delete(d.reviewing, it.ID)
		if d.tried == nil {
			d.tried = map[string]time.Time{}
		}
		d.tried[it.ID] = time.Now()
		d.mu.Unlock()
		switch {
		case errors.Is(err, errHeld):
			d.logf("%s: review results at %s held: the hub did not answer their record; they are sent when it answers", it.ID, it.Station)
			return
		case hub.Unreachable(err) && d.noteHub(err):
			d.logf("%s: review at %s not finished: the hub did not answer; the next sweep after it answers reviews it", it.ID, it.Station)
			return
		case hub.Busy(err) && d.noteHub(err):
			d.logf("%s: review at %s not finished: the hub is busy; the next sweep reviews it", it.ID, it.Station)
			return
		case d.fencedOut(err):
			d.logf("%s: review at %s discarded: refused as fenced or revoked; the primary reviews it again", it.ID, it.Station)
			return
		}
		if err != nil {
			d.logf("%s: review at %s: %v", it.ID, it.Station, err)
			return
		}
		var gates []string
		for _, r := range res.Gates {
			g := r.Gate + "=" + r.Result
			if r.Result == "wait" {
				// An unavailable judge's log line says why, not only "wait".
				g += fmt.Sprintf("[%s: %s]", r.Cause, d.reason(r.Output))
			}
			gates = append(gates, g)
		}
		d.logf("%s: reviewed at %s: %s (%s)", it.ID, it.Station, res.Result, strings.Join(gates, " "))
	}()
}

// reason is the text of a result's output blob on one line, clipped.
func (d *Driver) reason(digest string) string {
	b, err := d.Factory.Blob(digest)
	if err != nil {
		return "output " + digest
	}
	text := strings.Join(strings.Fields(string(b)), " ")
	if len(text) > 300 {
		text = text[:300] + "…"
	}
	return cmp.Or(text, "no output")
}

// holdUnlaunchable holds an item whose review gate waits only because its
// reviewers cannot be executed for a reason a retry will not change
// (judge.CauseExec): once, with the reason, instead of retrying every
// sweep. The hold records what the launch depends on (launchDepends), so
// releaseLaunchHold resumes the item when that changes.
func (d *Driver) holdUnlaunchable(pol *policy.Policy, it *factory.Item, res judge.Result) {
	for _, r := range res.Gates {
		if r.Result != "wait" || r.Cause != judge.CauseExec {
			continue
		}
		reasons := map[string]string{}
		for _, a := range r.Reviews {
			if (a.Cause == judge.CauseExec || a.Cause == factory.CauseSize) && !a.Reused {
				if _, seen := reasons[a.Agent]; !seen {
					reasons[a.Agent] = d.reason(a.Output)
				}
			}
		}
		agents := slices.Sorted(maps.Keys(reasons))
		var each []string
		for _, a := range agents {
			each = append(each, a+": "+reasons[a])
		}
		why := fmt.Sprintf("gate %s: reviewer %s cannot be launched: %s", r.Gate, strings.Join(agents, ", "), strings.Join(each, "; "))
		wrote, err := d.primaryLedger().LaunchHold(it.ID, it.Station, why, map[string]any{
			"gate": r.Gate, "agents": agents, "depends": d.launchDepends(pol, agents)})
		switch {
		case d.fencedOut(err):
		case err != nil:
			d.logf("%s: hold at %s: %v", it.ID, it.Station, err)
		case wrote:
			d.logf("%s: held at %s: %s", it.ID, it.Station, why)
		}
		return
	}
}

// launchDepends names what a launch hold depends on: the applied policy,
// the satelle binary and each failed agent's executable (path, size and
// modification time, or absent).
func (d *Driver) launchDepends(pol *policy.Policy, agents []string) string {
	parts := []string{"policy " + pol.Revision}
	if exe, err := os.Executable(); err == nil {
		parts = append(parts, "satelle "+stamp(exe))
	}
	for _, a := range agents {
		prog := ""
		if launch := pol.Agents[a].Launch; len(launch) > 0 {
			prog = launch[0]
		}
		parts = append(parts, a+" "+stamp(prog))
	}
	return strings.Join(parts, "; ")
}

func stamp(prog string) string {
	path, err := exec.LookPath(prog)
	if err != nil {
		return cmp.Or(prog, "?") + " absent"
	}
	fi, err := os.Stat(path)
	if err != nil {
		return path + " absent"
	}
	return fmt.Sprintf("%s %d %s", path, fi.Size(), fi.ModTime().UTC().Format(time.RFC3339Nano))
}

// releaseLaunchHold resumes an item held because its reviewers could not
// be launched once what the launch depended on changed: the applied
// policy, the satelle binary or an agent's executable.
func (d *Driver) releaseLaunchHold(pol *policy.Policy, it *factory.Item) {
	var ev struct {
		Agents  []string
		Depends string
		Member  string
		Blocked string
		Host    *string
	}
	if json.Unmarshal([]byte(it.Hold.Evidence), &ev) != nil {
		return
	}
	if ev.Blocked != "" {
		if ev.Host == nil || *ev.Host == d.Host {
			d.releaseBlocked(it, ev.Member)
		}
		return
	}
	if ev.Depends == "" {
		return
	}
	now := d.launchDepends(pol, ev.Agents)
	if ev.Member != "" {
		if _, _, err := d.memberPlace(ev.Member); err != nil {
			return
		}
		now = "member " + ev.Member + " has a checkout and worktree root on this host"
	} else if now == ev.Depends {
		return
	}
	wrote, err := d.primaryLedger().ReleaseLaunchHold(it.ID, "what the launch depended on changed: "+now)
	switch {
	case d.fencedOut(err):
	case err != nil:
		d.logf("%s: release at %s: %v", it.ID, it.Hold.Station, err)
	case wrote:
		d.logf("%s: launch hold at %s released: what it depended on changed (%s)", it.ID, it.Hold.Station, now)
	}
}

func (d *Driver) releaseBlocked(it *factory.Item, member string) {
	checkout, root, err := d.memberPlace(member)
	if err != nil || it.Git == nil {
		return
	}
	blocked, err := gitx.CheckWorktree(checkout, root, it.ID, it.Git.Pushed)
	if err != nil || blocked != nil {
		return
	}
	why := "the story's worktree no longer blocks the recorded tip " + it.Git.Pushed
	wrote, err := d.primaryLedger().ReleaseLaunchHold(it.ID, why)
	switch {
	case d.fencedOut(err):
	case err != nil:
		d.logf("%s: release at %s: %v", it.ID, it.Hold.Station, err)
	case wrote:
		d.logf("%s: hold at %s released: %s", it.ID, it.Hold.Station, why)
	}
}

// revisit is when a judge station's wait is looked at again: at its reset
// (the roster's cooldown) or, without one, a retry interval after the last
// try, but never later than the wait's bound, when the runner settles an
// enforced wait as a hold (SPEC 12.2) without launching a reviewer still
// cooling down.
func revisit(w *factory.CheckWait, tried time.Time, retry time.Duration) time.Time {
	next := tried.Add(retry)
	if reset, err := time.Parse(time.RFC3339, w.Reset); err == nil {
		next = reset
	}
	if !w.Since.IsZero() {
		if deadline := w.Since.Add(factory.WaitBound); deadline.Before(next) {
			next = deadline
		}
	}
	return next
}

// reviewLauncher starts cold reviewer sessions through the driver's
// launchers: the agent's own or the default. A review's verdict is read
// from the session's stdout, so a launcher whose sessions live on in a
// terminal manager (one with an alive probe) cannot carry it; such a
// review, and a headless one, runs as judge.Headless does. A launcher
// whose start command is the session wraps the reviewer's launch.
type reviewLauncher struct {
	d   *Driver
	pol *policy.Policy
}

func (l reviewLauncher) Launch(ctx context.Context, s judge.Session) ([]byte, int, error) {
	set, err := l.pol.LauncherSet()
	if err != nil {
		return nil, -1, err
	}
	agent := l.pol.Agents[s.Agent]
	launcher, _, why := Choose(set, agent, l.d.installed)
	if launcher.Name == kernel.Headless || len(launcher.Alive) > 0 {
		if why == "" && launcher.Name != kernel.Headless {
			why = "its sessions live on in the launcher, and a verdict is read from stdout"
		}
		note := ""
		if why != "" {
			note = "; " + why
		}
		l.d.logf("review session %s (%s): headless%s", s.Name, s.Agent, note)
		return judge.Headless{}.Launch(ctx, s)
	}
	v := Vars{Session: s.Name, Dir: s.Dir}
	var argv []string
	for _, a := range launcher.Start {
		if a == "{launch}" {
			argv = append(argv, s.Launch...)
			continue
		}
		argv = append(argv, v.expand(a))
	}
	if slices.Equal(argv, s.Launch) {
		return judge.Headless{}.Launch(ctx, s)
	}
	l.d.logf("review session %s (%s): via %s", s.Name, s.Agent, launcher.Name)
	s.Launch = argv
	out, exit, err := judge.Headless{}.Launch(ctx, s)
	if err != nil {
		err = fmt.Errorf("launcher %s: %w", launcher.Name, err)
	}
	return out, exit, err
}

// reconcilePolicy reconciles an item at a judge or approval station whose
// last presentation was made under an earlier policy than the applied one
// (factory.PlanReconcile): once, it routes the item back to the earliest
// station on the way the applied policy inserted or changed, or re-presents
// its confirmed tip under the applied policy. It reports whether it acted
// (wrote, waited because the earlier policy cannot be read, or deferred
// because the write lost a race): the station is not reviewed against a
// snapshot whose presentation is stale. A lost race is logged and the next
// sweep plans again from the ledger as it then stands.
func (d *Driver) reconcilePolicy(s *factory.State, it *factory.Item) bool {
	if _, ok := s.ReviewPresentation(it.ID); ok {
		return false
	}
	r, ok, err := factory.PlanReconcile(s, it.ID, s.Policy.Defs(), d.priorDefs)
	if err != nil {
		// Recorded once (DriverWait), not retried as a review: an owner
		// can move it on with satelle return.
		d.wait(it, "its presentation was made under an earlier policy that cannot be reconciled: "+err.Error()+
			"; an owner can run satelle return "+it.ID+" --why REASON")
		return true
	}
	if !ok {
		return false
	}
	if err := d.primaryLedger().RecordReconcile(s, r); err != nil {
		d.logf("%s: reconcile at %s deferred to the next sweep: %v", it.ID, it.Station, err)
		return true
	}
	if r.To != "" {
		d.logf("%s: routed back from %s to %s: presented under policy %s; %s", it.ID, it.Station, r.To, short(r.Previous), r.Reason)
	} else {
		d.logf("%s: re-presented %s at %s under policy %s (was %s): %s", it.ID, short(r.Revision), it.Station, short(r.Policy), short(r.Previous), r.Reason)
	}
	return true
}

// priorDefs reads an earlier policy revision from the control repository,
// once per revision.
func (d *Driver) priorDefs(rev string) (factory.PolicyDefs, error) {
	d.mu.Lock()
	defs, ok := d.priors[rev]
	d.mu.Unlock()
	if ok {
		return defs, nil
	}
	if rev == "" {
		return factory.PolicyDefs{}, fmt.Errorf("the presentation names no policy revision")
	}
	pol, err := policy.Load(d.Control, rev)
	if err != nil {
		return factory.PolicyDefs{}, err
	}
	defs = factory.DefsOf(rev, pol.Process)
	d.mu.Lock()
	if d.priors == nil {
		d.priors = map[string]factory.PolicyDefs{}
	}
	d.priors[rev] = defs
	d.mu.Unlock()
	return defs, nil
}
