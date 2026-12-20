package driver

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os/exec"
	"slices"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/policy"
)

const DefaultActionsEvery = 30 * time.Second

type ActionsLedger interface {
	RecordDispatch(actor string, r factory.ActionsRun) error
	RecordRunConcluded(actor string, r factory.ActionsRun) error
	RecordUpdateSettled(actor string, u factory.UpdateSettle) error
}

type actionsWatch struct {
	running bool
	at      time.Time
	before  map[string][]int64
}

type ghActionsRun struct {
	DatabaseID   int64  `json:"databaseId"`
	DisplayTitle string `json:"displayTitle"`
	Status       string `json:"status"`
	Conclusion   string `json:"conclusion"`
	URL          string `json:"url"`
	Jobs         []struct {
		Name       string `json:"name"`
		Conclusion string `json:"conclusion"`
		Steps      []struct {
			Name       string `json:"name"`
			Conclusion string `json:"conclusion"`
		} `json:"steps"`
	} `json:"jobs"`
}

var _ = registerSweepPass(sweepPass{Name: "actions", New: func(d *Driver) func(context.Context, sweepStep) {
	return func(ctx context.Context, step sweepStep) {
		d.updateDue(step.State)
		if step.Primary {
			d.watchActions(ctx, step.State, step.Policy)
		}
	}
}})

type actionItem struct {
	it   *factory.Item
	st   kernel.Station
	flow kernel.Flow
}

func actionItems(s *factory.State, action string) []actionItem {
	if s == nil || s.Policy == nil {
		return nil
	}
	var out []actionItem
	for _, id := range slices.Sorted(maps.Keys(s.Items)) {
		it := s.Items[id]
		if it.Station == "" || it.Done || it.Cancelled || it.Hold != nil {
			continue
		}
		flow := s.Policy.Workflows[it.Workflow]
		st, ok := flow.Stations[it.Station]
		if ok && st.Action == action && (action != "run" || st.Actions != "") {
			out = append(out, actionItem{it: it, st: st, flow: flow})
		}
	}
	return out
}

func (d *Driver) watchActions(ctx context.Context, s *factory.State, pol *policy.Policy) {
	if len(actionItems(s, "run")) == 0 && len(actionItems(s, "update")) == 0 {
		return
	}
	now := time.Now()
	d.mu.Lock()
	if d.actions.running || d.draining || ctx.Err() != nil || !d.actions.at.IsZero() && now.Sub(d.actions.at) < cmp.Or(d.ActionsEvery, DefaultActionsEvery) {
		d.mu.Unlock()
		return
	}
	d.actions.running, d.actions.at = true, now
	d.mu.Unlock()
	d.wg.Add(1)
	go func() {
		defer d.wg.Done()
		defer func() {
			d.mu.Lock()
			d.actions.running = false
			d.mu.Unlock()
		}()
		d.driveActions(ctx, s, pol)
	}()
}

func (d *Driver) driveActions(ctx context.Context, s *factory.State, pol *policy.Policy) {
	l, ok := d.primaryLedger().(ActionsLedger)
	if !ok {
		return
	}
	for _, a := range actionItems(s, "run") {
		if ctx.Err() != nil || !d.Primary() {
			return
		}
		d.driveRun(ctx, l, s, pol, a)
	}
	for _, a := range actionItems(s, "update") {
		if ctx.Err() != nil || !d.Primary() {
			return
		}
		d.settleUpdate(l, a)
	}
}

func (d *Driver) actionsRepo(s *factory.State, it *factory.Item) (string, bool) {
	origin := ""
	if s.Policy != nil {
		origin = s.Policy.Origins[it.Member]
	}
	return kernel.Member{Origin: origin}.GitHubRepo()
}

func (d *Driver) driveRun(ctx context.Context, l ActionsLedger, s *factory.State, pol *policy.Policy, a actionItem) {
	it, st := a.it, a.st
	commit := factory.ItemCommit(it)
	repo, ok := d.actionsRepo(s, it)
	switch {
	case commit == "":
		d.hold(it, fmt.Sprintf("station %s dispatches %s on the item's commit, and %s names none", it.Station, st.Actions, it.ID))
		return
	case !ok:
		d.hold(it, fmt.Sprintf("station %s dispatches GitHub Actions workflow %s, and member %s has no github.com origin", it.Station, st.Actions, it.Member))
		return
	}
	run := factory.ActionsRun{Item: it.ID, Workflow: st.Actions, Repo: repo, Commit: commit}
	if p := it.Dispatched; p != nil && it.DispatchedAt == it.Station && p.Commit == commit && p.Workflow == st.Actions {
		run.Run, run.URL = p.Run, p.URL
		d.pollRun(ctx, l, it, run)
		return
	}
	key := it.ID + "\x00" + it.Station + "\x00" + commit
	d.mu.Lock()
	before, dispatched := d.actions.before[key]
	d.mu.Unlock()
	if !dispatched {
		runs, err := d.commitRuns(ctx, repo, st.Actions, commit)
		if err != nil {
			d.logf("actions: %s at %s: the runs of %s are not read, so it is not dispatched: %v", it.ID, it.Station, st.Actions, err)
			return
		}
		for _, r := range runs {
			before = append(before, r.DatabaseID)
		}
		main := "main"
		if pol != nil {
			main = cmp.Or(pol.Members[it.Member].Main, main)
		}
		if _, err := d.gh(ctx, "workflow", "run", st.Actions, "--repo", repo, "--ref", main, "-f", "commit="+commit); err != nil {
			d.logf("actions: %s at %s: %s is not dispatched on %s: %v; the next sweep tries again", it.ID, it.Station, st.Actions, short(commit), err)
			return
		}
		d.mu.Lock()
		if d.actions.before == nil {
			d.actions.before = map[string][]int64{}
		}
		d.actions.before[key] = before
		d.mu.Unlock()
		d.logf("actions: %s at %s: dispatched %s on %s for %s", it.ID, it.Station, st.Actions, main, short(commit))
	}
	runs, err := d.commitRuns(ctx, repo, st.Actions, commit)
	if err != nil {
		d.logf("actions: %s at %s: the run of %s is not found yet: %v", it.ID, it.Station, st.Actions, err)
		return
	}
	for _, r := range runs {
		if slices.Contains(before, r.DatabaseID) {
			continue
		}
		run.Run, run.URL = r.DatabaseID, r.URL
		err := l.RecordDispatch(driverActor, run)
		if d.actionsRefused(it, err) {
			return
		}
		d.mu.Lock()
		delete(d.actions.before, key)
		d.mu.Unlock()
		d.logf("actions: %s at %s: %s run %d runs %s (%s)", it.ID, it.Station, st.Actions, r.DatabaseID, short(commit), r.URL)
		d.pollRun(ctx, l, it, run)
		return
	}
}

func (d *Driver) actionsRefused(it *factory.Item, err error) bool {
	switch {
	case err == nil:
		return false
	case d.noteHub(err), d.fencedOut(err):
	default:
		d.logf("actions: %s at %s: %v", it.ID, it.Station, err)
	}
	return true
}

func (d *Driver) commitRuns(ctx context.Context, repo, workflow, commit string) ([]ghActionsRun, error) {
	out, err := d.gh(ctx, "run", "list", "--repo", repo, "--workflow", workflow, "--event", "workflow_dispatch", "--limit", "50",
		"--json", "databaseId,displayTitle,status,conclusion,url")
	if err != nil {
		return nil, err
	}
	var runs []ghActionsRun
	if err := json.Unmarshal(out, &runs); err != nil {
		return nil, fmt.Errorf("unreadable gh output: %w", err)
	}
	var mine []ghActionsRun
	for _, r := range runs {
		if r.DatabaseID > 0 && strings.Contains(r.DisplayTitle, commit) {
			mine = append(mine, r)
		}
	}
	return mine, nil
}

func (d *Driver) pollRun(ctx context.Context, l ActionsLedger, it *factory.Item, run factory.ActionsRun) {
	out, err := d.gh(ctx, "run", "view", fmt.Sprint(run.Run), "--repo", run.Repo, "--json", "databaseId,status,conclusion,url,jobs")
	var r ghActionsRun
	if err == nil {
		err = json.Unmarshal(out, &r)
	}
	if err != nil {
		d.logf("actions: %s at %s: %s run %d is not read: %v; the next sweep reads it again", it.ID, it.Station, run.Workflow, run.Run, err)
		return
	}
	if r.Status != "completed" || r.Conclusion == "" {
		return
	}
	run.Conclusion, run.URL = r.Conclusion, cmp.Or(r.URL, run.URL)
	if !run.Passed() {
		run.FailingStep = failingStep(r)
	}
	err = l.RecordRunConcluded(driverActor, run)
	if err == nil {
		if run.Passed() {
			d.logf("actions: %s at %s: %s run %d passed on %s", it.ID, it.Station, run.Workflow, run.Run, short(run.Commit))
		} else {
			d.logf("actions: %s held at %s: %s run %d concluded %s at %s", it.ID, it.Station, run.Workflow, run.Run, run.Conclusion, cmp.Or(run.FailingStep, "no named step"))
		}
		return
	}
	d.actionsRefused(it, err)
}

func failingStep(r ghActionsRun) string {
	for _, j := range r.Jobs {
		if j.Conclusion != "failure" && j.Conclusion != "timed_out" && j.Conclusion != "cancelled" {
			continue
		}
		for _, s := range j.Steps {
			if s.Conclusion == "failure" || s.Conclusion == "timed_out" || s.Conclusion == "cancelled" {
				return j.Name + " / " + s.Name
			}
		}
		return j.Name
	}
	return ""
}

func (d *Driver) settleUpdate(l ActionsLedger, a actionItem) {
	err := l.RecordUpdateSettled(driverActor, factory.UpdateSettle{Item: a.it.ID})
	switch {
	case err == nil:
		d.logf("actions: %s at %s: every joined worker reports %s; it moves on", a.it.ID, a.it.Station, short(factory.ItemCommit(a.it)))
	case errors.Is(err, factory.ErrWorkersBehind) || strings.Contains(err.Error(), factory.ErrWorkersBehind.Error()):
		d.logf("actions: %s waits at %s: %v", a.it.ID, a.it.Station, err)
	default:
		d.actionsRefused(a.it, err)
	}
}

func (d *Driver) updateDue(s *factory.State) {
	u := d.SelfUpdate
	if u == nil {
		return
	}
	for _, a := range actionItems(s, "update") {
		commit := factory.ItemCommit(a.it)
		if commit != "" && len(factory.WorkersBehind([]factory.WorkerVersion{{Host: d.host(), Version: d.Build.Version, Commit: d.Build.Commit}}, commit)) > 0 {
			if !u.next.IsZero() {
				d.logf("update: %s at %s publishes %s and this worker runs %s; it updates and reloads between sweeps", a.it.ID, a.it.Station, short(commit), cmp.Or(d.Build.Version, d.Build.Commit, "an unknown build"))
			}
			u.next = time.Time{}
			return
		}
	}
}

func (d *Driver) movedTip(pol *policy.Policy, member string) (string, error) {
	if d.MainTip != nil {
		return d.MainTip(member)
	}
	checkout, _, err := d.memberPlace(member)
	if err != nil {
		return "", err
	}
	main := "main"
	if pol != nil {
		main = cmp.Or(pol.Members[member].Main, main)
	}
	out, err := exec.Command("git", "-C", checkout, "ls-remote", "origin", "refs/heads/"+main).Output()
	if err != nil {
		return "", fmt.Errorf("the tip of %s's %s is not read: %w", member, main, err)
	}
	sha, _, _ := strings.Cut(strings.TrimSpace(string(out)), "\t")
	if len(sha) < 40 {
		return "", fmt.Errorf("origin of %s has no %s", member, main)
	}
	return sha, nil
}
