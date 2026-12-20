package driver

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/gate"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/policy"
)

var (
	_ ActionsLedger = (*factory.Factory)(nil)
)

const fakeActionsGH = `#!/bin/sh
dir=%q
echo "$*" >> "$dir/calls"
case "$1 $2" in
"workflow run")
	touch "$dir/dispatched-$3"
	;;
"run list")
	wf=
	while [ $# -gt 0 ]; do
		case "$1" in
		--workflow) wf=$2; shift ;;
		esac
		shift
	done
	if [ -e "$dir/dispatched-$wf" ] && [ -e "$dir/list-$wf" ]; then cat "$dir/list-$wf"; else echo '[]'; fi
	;;
"run view")
	cat "$dir/view-$3"
	;;
esac
`

const (
	oldCommit = "1111111111111111111111111111111111111111"
	tipCommit = "2222222222222222222222222222222222222222"
	newCommit = "3333333333333333333333333333333333333333"
)

type actionsGH struct {
	t   *testing.T
	dir string
	bin string
}

func newActionsGH(t *testing.T) actionsGH {
	t.Helper()
	dir := testutil.TempDir(t)
	g := actionsGH{t: t, dir: dir, bin: filepath.Join(dir, "gh")}
	g.write("gh", fmt.Sprintf(fakeActionsGH, dir))
	if err := os.Chmod(g.bin, 0o755); err != nil {
		t.Fatal(err)
	}
	return g
}

func (g actionsGH) write(name, body string) {
	g.t.Helper()
	if err := os.WriteFile(filepath.Join(g.dir, name), []byte(body), 0o600); err != nil {
		g.t.Fatal(err)
	}
}

func (g actionsGH) run(workflow, title string, id int64, status, conclusion, jobs string) {
	url := fmt.Sprintf("https://github.com/me/app/actions/runs/%d", id)
	g.write("list-"+workflow, fmt.Sprintf(`[{"databaseId":%d,"displayTitle":%q,"status":%q,"conclusion":%q,"url":%q}]`, id, title, status, conclusion, url))
	g.write(fmt.Sprintf("view-%d", id), fmt.Sprintf(`{"databaseId":%d,"status":%q,"conclusion":%q,"url":%q,"jobs":%s}`, id, status, conclusion, url, jobs))
}

func (g actionsGH) calls() string {
	b, _ := os.ReadFile(filepath.Join(g.dir, "calls"))
	return string(b)
}

func publishFactory(t *testing.T, clock *time.Time, stations map[string]kernel.Station, start string, with ...func(*kernel.Process)) *factory.Factory {
	t.Helper()
	return publishFactoryAt(t, clock, stations, start, strings.Repeat("a", 40), with...)
}

func publishFactoryAt(t *testing.T, clock *time.Time, stations map[string]kernel.Station, start, rev string, with ...func(*kernel.Process)) *factory.Factory {
	t.Helper()
	f, err := factory.InitOwned(testutil.TempDir(t), "demo", factory.Owner{Name: "bob"})
	if err != nil {
		t.Fatal(err)
	}
	f.Clock = func() time.Time { return *clock }
	proc := kernel.Process{Workflows: map[string]kernel.Flow{"publish": {Name: "publish", Kind: "publish", Prefix: "pub", Version: 1, Start: start, Stations: stations}}}
	proc.Name, proc.Members = "demo", map[string]kernel.Member{"self": {Origin: "git@github.com:me/app.git", Main: "main"}}
	proc.Schedules = map[string]kernel.Schedule{"publish": {Workflow: "publish", Every: "1h", Moved: true}}
	for _, w := range with {
		w(&proc)
	}
	if _, err := f.ApplyPolicy("bob", "", func(kernel.Authority, string) (kernel.Process, string, error) {
		return proc, rev, nil
	}); err != nil {
		t.Fatal(err)
	}
	return f
}

func publishRunStations() map[string]kernel.Station {
	return map[string]kernel.Station{
		"regression": {Action: "run", Actions: "regression.yml", Next: "publish"},
		"publish":    {Action: "run", Actions: "release.yml", Next: "verify"},
		"verify":     {Gates: []string{"verify"}, Next: "update"},
		"update":     {Action: "update", Next: "done"},
		"done":       {Terminal: true},
	}
}

func actionsState(t *testing.T, f *factory.Factory) *factory.State {
	t.Helper()
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func sweepActions(t *testing.T, d *Driver, f *factory.Factory) *factory.State {
	t.Helper()
	d.runSweepPasses(context.Background(), sweepStep{State: actionsState(t, f), Primary: true})
	d.wg.Wait()
	return actionsState(t, f)
}

func onlyPublishItem(t *testing.T, s *factory.State) *factory.Item {
	t.Helper()
	runs := s.TaskRuns("publish")
	if len(runs) == 0 {
		t.Fatal("no publish item was raised")
	}
	return runs[len(runs)-1]
}

func gateResults(s *factory.State, id string) []factory.CheckResult {
	var out []factory.CheckResult
	for _, e := range s.ItemEvents(id) {
		var r factory.CheckResult
		if e.Operation == factory.OpGateResult && json.Unmarshal([]byte(e.Evidence), &r) == nil {
			out = append(out, r)
		}
	}
	return out
}

func TestAC1AC2ThePrimaryDispatchesEachRunOnTheItemsCommitWaitsAndRecordsItAsTheGateResult(t *testing.T) {
	clock := time.Date(2026, 12, 20, 5, 30, 0, 0, time.UTC)
	f := publishFactory(t, &clock, publishRunStations(), "regression")
	g := newActionsGH(t)
	var log strings.Builder
	d := &Driver{Factory: f, Control: t.TempDir(), Log: &log, GH: g.bin, ActionsEvery: time.Nanosecond,
		MainTip: func(string) (string, error) { return tipCommit, nil }}
	s := sweepActions(t, d, f)
	it := onlyPublishItem(t, s)
	if it.Station != "regression" || it.Revision != tipCommit {
		t.Fatalf("AC2: the publish item starts at %s on %q", it.Station, it.Revision)
	}
	g.run("regression.yml", "Regression on "+tipCommit, 101, "in_progress", "", "[]")
	s = sweepActions(t, d, f)
	it = s.Items[it.ID]
	if !strings.Contains(g.calls(), "workflow run regression.yml --repo me/app --ref main -f commit="+tipCommit) {
		t.Fatalf("AC1: Regression was not dispatched on the item's commit:\n%s", g.calls())
	}
	if it.Dispatched == nil || it.Dispatched.Run != 101 || it.Station != "regression" {
		t.Fatalf("AC1: the dispatched run is not recorded, or the item moved before it concluded: %+v at %s\n%s", it.Dispatched, it.Station, log.String())
	}
	if n := strings.Count(g.calls(), "workflow run"); n != 1 {
		t.Fatalf("AC1: %d dispatches", n)
	}
	s = sweepActions(t, d, f)
	if n := strings.Count(g.calls(), "workflow run"); n != 1 || s.Items[it.ID].Station != "regression" {
		t.Fatalf("AC1: the primary did not wait for the running run: %d dispatches, at %s", n, s.Items[it.ID].Station)
	}
	g.run("regression.yml", "Regression on "+tipCommit, 101, "completed", "success", "[]")
	s = sweepActions(t, d, f)
	it = s.Items[it.ID]
	if it.Station != "publish" || it.Dispatched != nil {
		t.Fatalf("AC2: after a passing Regression the item is at %s (%+v)\n%s", it.Station, it.Dispatched, log.String())
	}
	results := gateResults(s, it.ID)
	if len(results) != 1 {
		t.Fatalf("AC1: gate results %+v", results)
	}
	r := results[0]
	if r.Kind != factory.RunGateKind || r.Result != "pass" || r.Run == nil || r.Run.Run != 101 ||
		r.Run.URL != "https://github.com/me/app/actions/runs/101" || r.Run.Conclusion != "success" || r.Revision != tipCommit {
		t.Fatalf("AC1: the gate result does not record the run id, URL and conclusion: %+v %+v", r, r.Run)
	}
	g.run("release.yml", "Release "+tipCommit, 202, "completed", "success", "[]")
	s = sweepActions(t, d, f)
	if it = s.Items[it.ID]; it.Station != "verify" {
		t.Fatalf("AC2: after a passing Release the item is at %s\n%s", it.Station, log.String())
	}
	if !strings.Contains(g.calls(), "workflow run release.yml --repo me/app --ref main -f commit="+tipCommit) {
		t.Fatalf("AC2: Release was not dispatched after Regression:\n%s", g.calls())
	}
}

func TestAC3AFailingRunHoldsTheItemAtItsStationWithTheFailingStepAndNoLaterStationRuns(t *testing.T) {
	clock := time.Date(2026, 12, 20, 5, 30, 0, 0, time.UTC)
	f := publishFactory(t, &clock, publishRunStations(), "regression")
	g := newActionsGH(t)
	var log strings.Builder
	d := &Driver{Factory: f, Control: t.TempDir(), Log: &log, GH: g.bin, ActionsEvery: time.Nanosecond,
		MainTip: func(string) (string, error) { return tipCommit, nil }}
	it := onlyPublishItem(t, sweepActions(t, d, f))
	jobs := `[{"name":"test","conclusion":"success","steps":[{"name":"go test","conclusion":"success"}]},` +
		`{"name":"race","conclusion":"failure","steps":[{"name":"checkout","conclusion":"success"},{"name":"go test -race","conclusion":"failure"},{"name":"report","conclusion":"skipped"}]}]`
	g.run("regression.yml", "Regression on "+tipCommit, 303, "completed", "failure", jobs)
	s := sweepActions(t, d, f)
	it = s.Items[it.ID]
	if it.Hold == nil || it.Hold.Station != "regression" || it.Hold.Obligation != factory.HoldRunFailed || it.Station != "regression" {
		t.Fatalf("AC3: the failing run does not hold the item at regression: %+v at %s\n%s", it.Hold, it.Station, log.String())
	}
	if !strings.Contains(it.Hold.Evidence, "race / go test -race") || !strings.Contains(it.Hold.Evidence, "actions/runs/303") {
		t.Fatalf("AC3: the hold's evidence does not name the failing step: %s", it.Hold.Evidence)
	}
	results := gateResults(s, it.ID)
	if len(results) != 1 || results[0].Result != "reject" || results[0].Run.FailingStep != "race / go test -race" || results[0].Run.Conclusion != "failure" {
		t.Fatalf("AC3: the gate result %+v", results)
	}
	g.run("release.yml", "Release "+tipCommit, 404, "completed", "success", "[]")
	for range 2 {
		s = sweepActions(t, d, f)
	}
	if strings.Contains(g.calls(), "release.yml") || s.Items[it.ID].Station != "regression" || len(gateResults(s, it.ID)) != 1 {
		t.Fatalf("AC3: a later station ran after the hold:\n%s", g.calls())
	}
}

func reportWorker(t *testing.T, f *factory.Factory, host, version, commit string) {
	t.Helper()
	limit := 1
	if err := f.ReportDriver("satelle", factory.DriverClaim{Host: host, Version: version, Commit: commit, MaxParallel: &limit}); err != nil {
		t.Fatal(err)
	}
}

func TestAC4TheItemReachesDoneOnlyWhenEveryJoinedWorkerReportsThePublishedVersion(t *testing.T) {
	clock := time.Date(2026, 12, 20, 5, 30, 0, 0, time.UTC)
	f := publishFactory(t, &clock, map[string]kernel.Station{"update": {Action: "update", Next: "done"}, "done": {Terminal: true}}, "update")
	var log strings.Builder
	d := &Driver{Factory: f, Control: t.TempDir(), Log: &log, ActionsEvery: time.Nanosecond,
		MainTip: func(string) (string, error) { return tipCommit, nil }}
	reportWorker(t, f, "nuc", "2.2.190", oldCommit)
	reportWorker(t, f, "box", "2.2.191", tipCommit)
	it := onlyPublishItem(t, sweepActions(t, d, f))
	s := sweepActions(t, d, f)
	if it = s.Items[it.ID]; it.Done || it.Station != "update" {
		t.Fatalf("AC4: the item left update while nuc runs 2.2.190: at %s done %v", it.Station, it.Done)
	}
	if !strings.Contains(log.String(), "nuc runs 2.2.190") {
		t.Fatalf("AC4: the wait does not name the worker behind:\n%s", log.String())
	}
	worker := &Driver{Factory: f, Host: "nuc", Build: Build{Version: "2.2.190", Commit: oldCommit}, Log: &log,
		SelfUpdate: &SelfUpdate{next: clock.Add(time.Hour)}}
	worker.runSweepPasses(context.Background(), sweepStep{State: s})
	if !worker.SelfUpdate.next.IsZero() {
		t.Fatal("AC4: a worker behind the published version does not update at its next pause between sweeps")
	}
	current := &Driver{Factory: f, Host: "box", Build: Build{Version: "2.2.191", Commit: tipCommit}, Log: &log,
		SelfUpdate: &SelfUpdate{next: clock.Add(time.Hour)}}
	current.runSweepPasses(context.Background(), sweepStep{State: s})
	if current.SelfUpdate.next.IsZero() {
		t.Fatal("AC4: a worker already on the published version updates again")
	}
	claim := factory.DriverClaim{Host: "nuc", Version: "2.2.191", Commit: tipCommit}
	limit := 1
	claim.MaxParallel = &limit
	if !s.ReportDue("nuc", claim, clock.UnixMilli()) {
		t.Fatal("AC4: a worker that reloaded into the published version does not report it at once")
	}
	reportWorker(t, f, "nuc", "2.2.191", tipCommit)
	s = sweepActions(t, d, f)
	if it = s.Items[it.ID]; !it.Done {
		t.Fatalf("AC4: every worker reports %s and the item is at %s\n%s", tipCommit, it.Station, log.String())
	}
	results := gateResults(s, it.ID)
	if len(results) != 1 || results[0].Kind != factory.UpdateGateKind || len(results[0].Workers) != 2 {
		t.Fatalf("AC4: the update's gate result does not name the workers: %+v", results)
	}
}

func TestAC5OnePublishItemIsRaisedForMainsTipWhenMainMovedAndNoneIsOpen(t *testing.T) {
	clock := time.Date(2026, 12, 20, 5, 30, 0, 0, time.UTC)
	f := publishFactory(t, &clock, map[string]kernel.Station{"update": {Action: "update", Next: "done"}, "done": {Terminal: true}}, "update")
	tip := tipCommit
	var log strings.Builder
	d := &Driver{Factory: f, Control: t.TempDir(), Log: &log, ActionsEvery: time.Nanosecond,
		MainTip: func(string) (string, error) { return tip, nil }}
	s := sweepActions(t, d, f)
	if runs := s.TaskRuns("publish"); len(runs) != 1 || runs[0].Revision != tipCommit || runs[0].Kind != "publish" || runs[0].Station != "update" {
		t.Fatalf("AC5: the first due raised %+v", runs)
	}
	clock = clock.Add(time.Hour)
	tip = newCommit
	if s = sweepActions(t, d, f); len(s.TaskRuns("publish")) != 1 {
		t.Fatalf("AC5: a publish item was raised while one is open: %+v", s.TaskRuns("publish"))
	}
	reportWorker(t, f, "nuc", "2.2.191", tipCommit)
	if s = sweepActions(t, d, f); !s.TaskRuns("publish")[0].Done {
		t.Fatalf("AC5: the first publish item did not finish:\n%s", log.String())
	}
	tip = tipCommit
	clock = clock.Add(time.Hour)
	if s = sweepActions(t, d, f); len(s.TaskRuns("publish")) != 1 {
		t.Fatalf("AC5: a publish item was raised though main has not moved: %+v", s.TaskRuns("publish"))
	}
	tip = newCommit
	s = sweepActions(t, d, f)
	runs := s.TaskRuns("publish")
	if len(runs) != 2 || runs[1].Revision != newCommit {
		t.Fatalf("AC5: main moved to %s and the publish items are %+v\n%s", newCommit, runs, log.String())
	}
	if s = sweepActions(t, d, f); len(s.TaskRuns("publish")) != 2 {
		t.Fatalf("AC5: more than one publish item for one tip: %+v", s.TaskRuns("publish"))
	}
}

func verifiedPublish(t *testing.T) (*factory.Factory, *Driver, actionsGH, string, string, *strings.Builder) {
	t.Helper()
	control := testutil.TempDir(t)
	healthy := filepath.Join(testutil.TempDir(t), "healthy")
	pack := filepath.Join("..", "policy", "packs", "publish")
	files := map[string]string{
		"satelle.toml": "name = \"demo\"\nmode = \"observe\"\n[members.self]\norigin = \"git@github.com:me/app.git\"\nmain = \"main\"\n" +
			"[members.self.commands]\nverify = \"sh {scripts}/healthy.sh " + healthy + "\"\n" +
			"[schedules.publish]\nworkflow = \"publish\"\nevery = \"1h\"\nmoved = true\n",
		"scripts/healthy.sh": "grep -qx \"$(git rev-parse HEAD)\" \"$1\"\n",
	}
	for _, name := range []string{"workflows/publish.toml", "gates.toml"} {
		b, err := os.ReadFile(filepath.Join(pack, name))
		if err != nil {
			t.Fatal(err)
		}
		files[name] = string(b)
	}
	for name, body := range files {
		path := filepath.Join(control, ".satelle", name)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	gitIn(t, control, "init", "-q", "-b", "main")
	gitIn(t, control, "add", ".satelle")
	gitIn(t, control, "commit", "-q", "-m", "publish pack")
	tip := gitIn(t, control, "rev-parse", "HEAD")
	pol, err := policy.Load(control, tip)
	if err != nil {
		t.Fatal(err)
	}
	f, err := factory.InitOwned(testutil.TempDir(t), "demo", factory.Owner{Name: "bob"})
	if err != nil {
		t.Fatal(err)
	}
	clock := time.Date(2026, 12, 20, 5, 30, 0, 0, time.UTC)
	f.Clock = func() time.Time { return clock }
	if _, err := f.ApplyPolicy("bob", "", func(kernel.Authority, string) (kernel.Process, string, error) { return pol.Process, tip, nil }); err != nil {
		t.Fatal(err)
	}
	g := newActionsGH(t)
	log := &strings.Builder{}
	d := &Driver{Factory: f, Control: control, Log: log, GH: g.bin, ActionsEvery: time.Nanosecond,
		MainTip: func(string) (string, error) { return tip, nil }}
	it := onlyPublishItem(t, sweepActions(t, d, f))
	g.run("regression.yml", "Regression on "+tip, 101, "completed", "success", "[]")
	sweepActions(t, d, f)
	g.run("release.yml", "Release "+tip, 202, "completed", "success", "[]")
	if s := sweepActions(t, d, f); s.Items[it.ID].Station != "verify" {
		t.Fatalf("AC2: after Regression and Release the item is at %s\n%s", s.Items[it.ID].Station, log.String())
	}
	return f, d, g, it.ID, healthy, log
}

func verifyNow(t *testing.T, d *Driver, f *factory.Factory, id string) *factory.State {
	t.Helper()
	s := actionsState(t, f)
	d.runChecks(context.Background(), f, s.Items[id], gate.ExpectOf(s, id))
	return actionsState(t, f)
}

func TestAC2APublishItemPassesRegressionPublishVerifyAndUpdateInThatOrder(t *testing.T) {
	f, d, _, id, healthy, log := verifiedPublish(t)
	s := actionsState(t, f)
	tip := s.Items[id].Revision
	if err := os.WriteFile(healthy, []byte(tip+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	s = verifyNow(t, d, f, id)
	if it := s.Items[id]; it.Station != "update" || it.Hold != nil {
		t.Fatalf("AC2: a passing verify leaves the item at %s (hold %+v)\n%s", it.Station, it.Hold, log.String())
	}
	reportWorker(t, f, "nuc", "2.2.191", tip)
	s = sweepActions(t, d, f)
	it := s.Items[id]
	if !it.Done || strings.Join(it.Completed, ",") != "regression,publish,verify,update" {
		t.Fatalf("AC2: the item passed %v and done %v\n%s", it.Completed, it.Done, log.String())
	}
	var ops []string
	for _, e := range s.ItemEvents(id) {
		if e.Operation == factory.OpUpdateSettled || e.Operation == factory.OpRunConcluded {
			ops = append(ops, e.Operation)
		}
	}
	if strings.Join(ops, ",") != "run.concluded,run.concluded,fleet.updated" {
		t.Fatalf("AC4: the ledger records %v", ops)
	}
}

func TestAC3AFailingVerifyHoldsTheItemAtVerifyAndUpdateNeverRuns(t *testing.T) {
	f, d, _, id, healthy, log := verifiedPublish(t)
	if err := os.WriteFile(healthy, []byte(oldCommit+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	s := verifyNow(t, d, f, id)
	it := s.Items[id]
	if it.Station != "verify" || it.Hold == nil {
		t.Fatalf("AC3: a failing verify leaves the item at %s (hold %+v)\n%s", it.Station, it.Hold, log.String())
	}
	reportWorker(t, f, "nuc", "2.2.191", it.Revision)
	if s = sweepActions(t, d, f); s.Items[id].Station != "verify" || s.Items[id].Done {
		t.Fatalf("AC3: update ran after the failing verify: at %s\n%s", s.Items[id].Station, log.String())
	}
}

func TestAC1ADispatchIsRecordedBeforeGHRunsSoARestartedPrimaryNeverDispatchesItTwice(t *testing.T) {
	clock := time.Date(2026, 12, 20, 5, 30, 0, 0, time.UTC)
	f := publishFactory(t, &clock, publishRunStations(), "regression")
	g := newActionsGH(t)
	var log strings.Builder
	driver := func() *Driver {
		return &Driver{Factory: f, Control: t.TempDir(), Log: &log, GH: g.bin, ActionsEvery: time.Nanosecond, Clock: func() time.Time { return clock },
			MainTip: func(string) (string, error) { return tipCommit, nil }}
	}
	d := driver()
	it := onlyPublishItem(t, sweepActions(t, d, f))
	s := sweepActions(t, d, f)
	if p := s.Items[it.ID].Dispatched; p == nil || p.Run != 0 || p.Requested == 0 || strings.Count(g.calls(), "workflow run") != 1 {
		t.Fatalf("AC1: the dispatch is not recorded before its run appears: %+v\n%s", p, g.calls())
	}
	restarted := driver()
	sweepActions(t, restarted, f)
	if n := strings.Count(g.calls(), "workflow run"); n != 1 {
		t.Fatalf("AC1: a restarted primary dispatched again: %d dispatches", n)
	}
	g.run("regression.yml", "Regression on "+tipCommit, 101, "in_progress", "", "[]")
	if s = sweepActions(t, restarted, f); s.Items[it.ID].Dispatched == nil || s.Items[it.ID].Dispatched.Run != 101 {
		t.Fatalf("AC1: the restarted primary did not find the dispatched run: %+v\n%s", s.Items[it.ID].Dispatched, log.String())
	}
	if n := strings.Count(g.calls(), "workflow run"); n != 1 {
		t.Fatalf("AC1: %d dispatches", n)
	}
}

func TestAC1ADispatchWhoseRunNeverAppearsIsDispatchedAgainAfterTheWindow(t *testing.T) {
	clock := time.Date(2026, 12, 20, 5, 30, 0, 0, time.UTC)
	f := publishFactory(t, &clock, publishRunStations(), "regression")
	g := newActionsGH(t)
	var log strings.Builder
	d := &Driver{Factory: f, Control: t.TempDir(), Log: &log, GH: g.bin, ActionsEvery: time.Nanosecond, DispatchWindow: time.Hour, Clock: func() time.Time { return clock },
		MainTip: func(string) (string, error) { return tipCommit, nil }}
	onlyPublishItem(t, sweepActions(t, d, f))
	sweepActions(t, d, f)
	sweepActions(t, d, f)
	if n := strings.Count(g.calls(), "workflow run"); n != 1 {
		t.Fatalf("AC1: %d dispatches inside the window", n)
	}
	clock = clock.Add(2 * time.Hour)
	sweepActions(t, d, f)
	if n := strings.Count(g.calls(), "workflow run"); n != 2 {
		t.Fatalf("AC1: a dispatch whose run never appeared was not dispatched again after the window: %d\n%s", n, log.String())
	}
}

func TestAC4AWorkerBehindIsNudgedOnceSoItsUpdateBackoffHolds(t *testing.T) {
	clock := time.Date(2026, 12, 20, 5, 30, 0, 0, time.UTC)
	f := publishFactory(t, &clock, map[string]kernel.Station{"update": {Action: "update", Next: "done"}, "done": {Terminal: true}}, "update")
	var log strings.Builder
	d := &Driver{Factory: f, Control: t.TempDir(), Log: &log, ActionsEvery: time.Nanosecond,
		MainTip: func(string) (string, error) { return tipCommit, nil }}
	s := sweepActions(t, d, f)
	worker := &Driver{Factory: f, Host: "nuc", Build: Build{Version: "2.2.190", Commit: oldCommit}, Log: &log,
		SelfUpdate: &SelfUpdate{next: clock.Add(time.Hour)}}
	worker.runSweepPasses(context.Background(), sweepStep{State: s})
	if !worker.SelfUpdate.next.IsZero() {
		t.Fatal("AC4: a worker behind is not nudged to update")
	}
	backoff := clock.Add(10 * time.Minute)
	worker.SelfUpdate.next = backoff
	for range 3 {
		worker.runSweepPasses(context.Background(), sweepStep{State: s})
	}
	if !worker.SelfUpdate.next.Equal(backoff) || strings.Count(log.String(), "update: ") != 1 {
		t.Fatalf("AC4: the update's backoff was wiped by later sweeps: next %v\n%s", worker.SelfUpdate.next, log.String())
	}
}
