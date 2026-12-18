package driver

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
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

const (
	revA = "1111111111111111111111111111111111111111"
	revB = "2222222222222222222222222222222222222222"
	revC = "3333333333333333333333333333333333333333"
)

// trainAtCheck is a ledger whose candidate c (lease m1, epoch 1) carries
// story id and waits at its gated check station with revision revB on revA.
func trainAtCheck(t *testing.T) (*factory.Factory, kernel.Process, string, *factory.Item) {
	t.Helper()
	return trainAtCheckOf(t, func(*kernel.Process) {})
}

func trainAtCheckOf(t *testing.T, edit func(*kernel.Process)) (*factory.Factory, kernel.Process, string, *factory.Item) {
	t.Helper()
	f, err := factory.InitOwned(testutil.TempDir(t), "demo", factory.Owner{Name: "bob"})
	if err != nil {
		t.Fatal(err)
	}
	for name, role := range map[string]string{"dev": "developer", "m1": factory.DriverRole} {
		if err := f.AddPrincipal("bob", name, kernel.Principal{Roles: []string{role}}); err != nil {
			t.Fatal(err)
		}
	}
	p := kernel.Process{Workflows: map[string]kernel.Flow{
		"delivery": {Name: "delivery", Kind: "story", Prefix: "sto", Version: 1, Start: "code", Stations: map[string]kernel.Station{
			"code":     {Role: "developer", Task: "code", Worktree: true, Next: "approved"},
			"approved": {Wait: "candidate", Next: "done"},
			"done":     {Terminal: true}}},
		"ship": {Name: "ship", Kind: "candidate", Prefix: "cnd", Version: 1, Start: "gather", Stations: map[string]kernel.Station{
			"gather": {Action: "select", Select: kernel.Selection{Kind: "story", Station: "approved"}, Next: "merge"},
			"merge":  {Action: "merge", Extract: "code", Next: "check"},
			"check":  {Action: "isolate", Gates: []string{"it"}, Extract: "code", Failure: "merge", Rounds: 2, Next: "land"},
			"land":   {Action: "land", Command: "land", Next: "done"},
			"done":   {Terminal: true}}}}}
	p.Name = "demo"
	p.Members = map[string]kernel.Member{"self": {Commands: map[string]string{"it": "true", "land": "true"}}}
	p.Gates = map[string]kernel.Gate{"it": {Kind: "check", Command: "it", Mode: kernel.Enforce}}
	edit(&p)
	if _, err := f.ApplyPolicy("bob", "", func(kernel.Authority, string) (kernel.Process, string, error) { return p, revA, nil }); err != nil {
		t.Fatal(err)
	}
	r, err := f.NewStory("bob", factory.StoryFile{Title: "Pair them", Body: "## Intent\npair\n"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.ConfirmStory("bob", r.ID); err != nil {
		t.Fatal(err)
	}
	id := r.ID
	it, err := f.Claim("dev", factory.Claim{Item: id})
	if err != nil {
		t.Fatal(err)
	}
	n := it.Lease.Epoch
	for _, step := range []func() error{
		func() error { return f.RecordWorktree("dev", id, n, "story/"+id, revA) },
		func() error { return f.Push("dev", id, n, "", revC) },
		func() error { return f.PushConfirmed("dev", id, n, revC) },
		func() error { _, err := f.Present("dev", id, n, revC); return err },
	} {
		if err := step(); err != nil {
			t.Fatal(err)
		}
	}
	s, _ := f.Snapshot()
	if err := f.AdvanceUngated(s, id); err != nil {
		t.Fatal(err)
	}
	c, err := f.OpenTrain("m1", "ship", "self", factory.TrainStep{Step: factory.StepSelect, Stories: []string{id}})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.RecordTrain("m1", c.ID, 1, factory.TrainStep{Step: factory.StepMerged, Base: revA, Revision: revB, Stories: []string{id}}); err != nil {
		t.Fatal(err)
	}
	return f, p, id, c
}

// S22 rework, must-fix 4: a story the train extracts is dispatched for
// rework with why: its last return carries the failing gate, findings and
// output, so the driver's prompt shows them.
func TestExtractedStoryReworksWithTheTrainsFindings(t *testing.T) {
	f, p, id, c := trainAtCheck(t)
	out, _ := f.PutBlob([]byte("--- FAIL: TestPair\nleft and right clash\n"))
	findings := []factory.Finding{{ID: "TestPair", Text: "left and right clash"}}
	rejected := factory.CheckResult{Gate: "it", Kind: "check", Mode: kernel.Enforce, Result: "reject", Revision: revB, Base: revA, Policy: revA,
		GateDigest: factory.BlobDigest([]byte("g")), Output: out, Findings: findings}
	if err := f.RecordTrain("m1", c.ID, 1, factory.TrainStep{Step: factory.StepTested, Results: []factory.CheckResult{rejected}}); err != nil {
		t.Fatal(err)
	}
	if err := f.RecordTrain("m1", c.ID, 1, factory.TrainStep{Step: factory.StepExtract, Story: id, Cause: "gates", Findings: findings}); err != nil {
		t.Fatal(err)
	}
	s, _ := f.Snapshot()
	if s.Items[id].Station != "code" {
		t.Fatalf("extracted story at %s", s.Items[id].Station)
	}
	failures := lastReturn(s, f, id)
	if len(failures) != 1 || failures[0].Gate != "it" || !strings.Contains(failures[0].Tail, "--- FAIL: TestPair") {
		t.Fatalf("last return of the extracted story: %+v", failures)
	}
	sit := situation(s, id, failures)
	b := Brief{Factory: "demo", Policy: &policy.Policy{Process: p}, Control: t.TempDir(), Item: s.Items[id], Station: "code", Worktree: "/wt/" + id,
		Situation: sit, Findings: failures}
	prompt := b.Prompt()
	for _, want := range []string{"Situation: rework", "it: TestPair: left and right clash", "--- FAIL: TestPair"} {
		if !strings.Contains(prompt, want) {
			t.Errorf("the rework prompt lacks %q", want)
		}
	}
}

// S22 rework, must-fix 8: a train's live lease takes no agent slot, so a
// long integration run does not stop agent and review dispatch.
func TestTrainLeaseTakesNoAgentSlot(t *testing.T) {
	const now = int64(1_000_000)
	for _, tc := range []struct {
		lease *factory.Lease
		want  bool
	}{
		{&factory.Lease{Owner: "agent:claude", Until: now + 1}, true},
		{&factory.Lease{Owner: "agent:claude", Until: now - 1}, false},
		{&factory.Lease{Owner: "bob", Until: now + 1, Interactive: true}, false},
		{&factory.Lease{Owner: "satelle", Until: now + 1, Train: true}, false},
		{nil, false},
	} {
		if got := takesSlot(&factory.Item{Lease: tc.lease}, now); got != tc.want {
			t.Errorf("lease %+v takes a slot: %v, want %v", tc.lease, got, tc.want)
		}
	}
}

// AC1 (driver side), AC5 (sto_b609940b): the train's waiting members and
// pick take only items at the select station of the workflow the rule
// names; with no workflow named and one source, they take its items.
func TestTrainPicksOnlyFromTheNamedWorkflow(t *testing.T) {
	for _, tc := range []struct {
		workflow string
		sources  []string
	}{{"delivery", []string{"delivery", "other"}}, {"", []string{"delivery"}}} {
		f, err := factory.InitOwned(testutil.TempDir(t), "demo", factory.Owner{Name: "bob"})
		if err != nil {
			t.Fatal(err)
		}
		for name, role := range map[string]string{"dev": "developer", "m1": factory.DriverRole} {
			if err := f.AddPrincipal("bob", name, kernel.Principal{Roles: []string{role}}); err != nil {
				t.Fatal(err)
			}
		}
		p := kernel.Process{Workflows: map[string]kernel.Flow{
			"ship": {Name: "ship", Kind: "candidate", Prefix: "cnd", Version: 1, Start: "gather", Stations: map[string]kernel.Station{
				"gather": {Action: "select", Select: kernel.Selection{Kind: "story", Workflow: tc.workflow, Station: "approved"}, Next: "merge"},
				"merge":  {Action: "merge", Extract: "code", Next: "done"},
				"done":   {Terminal: true}}}}}
		for _, name := range tc.sources {
			p.Workflows[name] = kernel.Flow{Name: name, Kind: "story", Prefix: "sto", Version: 1, Start: "code", Stations: map[string]kernel.Station{
				"code":     {Role: "developer", Task: "code", Worktree: true, Next: "approved"},
				"approved": {Wait: "candidate", Next: "done"},
				"done":     {Terminal: true}}}
		}
		p.Name = "demo"
		p.Members = map[string]kernel.Member{"self": {}, "lib": {}}
		if _, err := f.ApplyPolicy("bob", "", func(kernel.Authority, string) (kernel.Process, string, error) { return p, revA, nil }); err != nil {
			t.Fatal(err)
		}
		approved := map[string]string{}
		for _, src := range []struct{ member, workflow string }{{"self", "delivery"}, {"lib", tc.sources[len(tc.sources)-1]}} {
			r, err := f.NewStory("bob", factory.StoryFile{Title: src.member + " on " + src.workflow, Member: src.member, Workflow: src.workflow, Body: "## Intent\nx\n"})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := f.ConfirmStory("bob", r.ID); err != nil {
				t.Fatal(err)
			}
			it, err := f.Claim("dev", factory.Claim{Item: r.ID})
			if err != nil {
				t.Fatal(err)
			}
			n := it.Lease.Epoch
			for _, step := range []func() error{
				func() error { return f.RecordWorktree("dev", r.ID, n, "story/"+r.ID, revA) },
				func() error { return f.Push("dev", r.ID, n, "", revC) },
				func() error { return f.PushConfirmed("dev", r.ID, n, revC) },
				func() error { _, err := f.Present("dev", r.ID, n, revC); return err },
			} {
				if err := step(); err != nil {
					t.Fatal(err)
				}
			}
			s, _ := f.Snapshot()
			if err := f.AdvanceUngated(s, r.ID); err != nil {
				t.Fatal(err)
			}
			approved[src.member] = r.ID
		}
		s, _ := f.Snapshot()
		tr := &Train{Ledger: f}
		flow := s.Policy.Workflows["ship"]
		members := tr.waitingMembers(s, flow)
		self, _ := tr.pick(s, flow, "gather", "self")
		lib, why := tr.pick(s, flow, "gather", "lib")
		if len(self) != 1 || self[0] != approved["self"] {
			t.Fatalf("workflow %q: self picked %v", tc.workflow, self)
		}
		if tc.workflow == "delivery" {
			// lib's story waits at approved on workflow other: not selected.
			if len(members) != 1 || members[0] != "self" || len(lib) != 0 || !strings.Contains(why, "no item waits") {
				t.Fatalf("a story of workflow other was taken: members %v, lib %v (%s)", members, lib, why)
			}
		} else if len(members) != 2 || len(lib) != 1 || lib[0] != approved["lib"] {
			t.Fatalf("the only source's items were not taken: members %v, lib %v (%s)", members, lib, why)
		}
	}
}

// AC1, AC2: the land command's {scripts} is the applied policy revision's
// .satelle/scripts, materialised from the control repository's objects
// (not its working tree, which holds an uncommitted edit) into a private
// directory that SATELLE_SCRIPTS also names and that is gone after the
// command; the command runs in the member checkout, which has no .satelle/.
func TestRunLandMaterialisesTheAppliedScripts(t *testing.T) {
	tmp := testutil.TempDir(t)
	t.Setenv("TMPDIR", tmp)
	control, member := testutil.TempDir(t), testutil.TempDir(t)
	run := func(dir string, args ...string) string {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=F", "GIT_AUTHOR_EMAIL=f@example.com", "GIT_COMMITTER_NAME=F", "GIT_COMMITTER_EMAIL=f@example.com")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	run(control, "init", "-q")
	script := filepath.Join(control, ".satelle", "scripts", "land.sh")
	if err := os.MkdirAll(filepath.Dir(script), 0o755); err != nil {
		t.Fatal(err)
	}
	applied := "#!/bin/sh\necho \"applied $1 $2 $3 in $(pwd) from $0 env $SATELLE_SCRIPTS\"\n"
	if err := os.WriteFile(script, []byte(applied), 0o755); err != nil {
		t.Fatal(err)
	}
	run(control, "add", ".")
	run(control, "commit", "-q", "-m", "policy")
	rev := run(control, "rev-parse", "HEAD")
	if err := os.WriteFile(script, []byte("#!/bin/sh\necho working tree; exit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	var log strings.Builder
	x := &step{t: &Train{Control: control, Log: &log}, ctx: t.Context(), pol: &policy.Policy{Revision: rev},
		it:       &factory.Item{ID: "cnd_1", Train: &factory.Train{Revision: revA, Base: revB, Branch: "candidate/cnd_1"}},
		checkout: member, main: "main"}
	out, err := x.runLand("sh {scripts}/land.sh {sha} {main} {remote}")
	if err != nil {
		t.Fatalf("%v: %s\n%s", err, out, log.String())
	}
	var dir string
	if _, err := fmt.Sscanf(out, "applied "+revA+" main origin in "+member+" from %s env %s", new(string), &dir); err != nil {
		t.Fatalf("output %q: %v", out, err)
	}
	if !strings.HasPrefix(dir, filepath.Join(tmp, "satelle-scripts-")) || !strings.Contains(out, " from "+dir+"/land.sh ") {
		t.Fatalf("not run from the private scripts directory: %q", out)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("the private scripts directory %s was kept: %v", dir, err)
	}
	// AC4: a revision whose scripts hold a symlink does not run the command.
	if err := os.Remove(script); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("/bin/true", script); err != nil {
		t.Fatal(err)
	}
	run(control, "add", ".")
	run(control, "commit", "-q", "-m", "symlink")
	x.pol = &policy.Policy{Revision: run(control, "rev-parse", "HEAD")}
	marker := filepath.Join(member, "ran")
	if out, err := x.runLand("touch " + marker + "; sh {scripts}/land.sh"); err == nil || out != "" {
		t.Fatalf("a symlinked script was materialised: %q %v", out, err)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatal("the land command ran though its scripts were refused")
	}
}

// AC2: the train's gates (step.gates) queue for the host gate slot with
// train priority. AC4: a candidate whose gate waits on the slot again,
// unchanged, appends no second gate.result and is not logged again.
func TestTrainGatesQueueWithTrainPriorityAndLogAWaitOnce(t *testing.T) {
	lockDir := t.TempDir()
	t.Setenv(gate.LockDirEnv, lockDir)
	prev := gate.QueueWait
	gate.QueueWait = 50 * time.Millisecond
	t.Cleanup(func() { gate.QueueWait = prev })
	held, err := gate.Acquire(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()

	f, p, _, c := trainAtCheck(t)
	var log bytes.Buffer
	tr := &Train{Ledger: f, Actor: "m1", Control: t.TempDir(), Log: &log}
	pol := &policy.Policy{Process: p, Revision: revA}
	sweep := func() []factory.CheckResult {
		t.Helper()
		s, err := f.Snapshot()
		if err != nil {
			t.Fatal(err)
		}
		it := s.Items[c.ID]
		flow := p.Workflows[it.Workflow]
		x := &step{t: tr, ctx: t.Context(), s: s, pol: pol, it: it, flow: flow, st: flow.Stations[it.Station], epoch: 1}
		results, err := x.gates(revA, revB)
		if err != nil {
			t.Fatal(err)
		}
		if len(results) != 1 || results[0].Result != "wait" || results[0].Cause != "queue" {
			t.Fatalf("gates behind a held slot: %+v", results)
		}
		if err := x.testedWait(results, results[0]); err != nil {
			t.Fatal(err)
		}
		return results
	}
	sweep()
	// The timed-out train waiter keeps its place, in the train class.
	entries, err := os.ReadDir(filepath.Join(lockDir, "gate.lock.queue"))
	if err != nil || len(entries) != 1 || !strings.HasPrefix(entries[0].Name(), fmt.Sprintf("%d-", 9-int(gate.PriorityTrain))) {
		t.Fatalf("AC2: the train's queue ticket: %v %v", entries, err)
	}
	s, _ := f.Snapshot()
	first, events := *s.Items[c.ID].CheckWait, len(s.Events)
	logged := log.String()
	if strings.Count(logged, "waits at check: gate it waits (queue on the default slot, 1 of 1 slots busy)") != 1 {
		t.Fatalf("first wait not logged once: %q", logged)
	}
	sweep()
	s, _ = f.Snapshot()
	if len(s.Events) != events || !s.Items[c.ID].CheckWait.Unchanged(&first) {
		t.Fatalf("AC4: an unchanged train wait appended %d events, wait %+v", len(s.Events)-events, s.Items[c.ID].CheckWait)
	}
	if log.String() != logged {
		t.Fatalf("AC4: an unchanged train wait was logged again: %q", strings.TrimPrefix(log.String(), logged))
	}
}

// AC1: the serve log line of a tested step states its verdict in plain
// words (pass, reject with the failing gates, wait with gate and cause,
// hold when a gate is not enforced)
// and never ends in a trailing space; a land command's line says ok or
// failed: <err>, never Go's <nil>.
func TestTrainLogLinesArePlainWords(t *testing.T) {
	pass := factory.CheckResult{Gate: "unit", Mode: kernel.Enforce, Result: "pass"}
	reject := factory.CheckResult{Gate: "integration", Mode: kernel.Enforce, Result: "reject"}
	advisory := factory.CheckResult{Gate: "lint", Mode: kernel.Observe, Result: "reject"}
	observed := factory.CheckResult{Gate: "lint", Mode: kernel.Observe, Result: "pass"}
	wait := factory.CheckResult{Gate: "integration", Mode: kernel.Enforce, Result: "wait", Cause: "runner busy"}
	for _, tc := range []struct {
		results []factory.CheckResult
		want    string
	}{
		{[]factory.CheckResult{pass}, "cnd_1: tested at integration-tests: pass"},
		// A gate that is not enforced never passes the candidate: factory's
		// trainTested holds it as gate-failed (rejected) or not-enforced
		// (passed), so the line says hold, not pass.
		{[]factory.CheckResult{pass, advisory}, "cnd_1: tested at integration-tests: hold as gate-failed (failing gates not enforced: lint; a failing candidate never lands)"},
		{[]factory.CheckResult{pass, observed}, "cnd_1: tested at integration-tests: hold as not-enforced (gates not enforced: lint (observe); a candidate lands only on an enforced pass)"},
		{[]factory.CheckResult{advisory, reject}, "cnd_1: tested at integration-tests: reject (failing gates: integration)"},
		{[]factory.CheckResult{pass, reject}, "cnd_1: tested at integration-tests: reject (failing gates: integration)"},
		{[]factory.CheckResult{pass, wait}, "cnd_1: tested at integration-tests: wait (gate integration: runner busy)"},
	} {
		got := stepLine("cnd_1", "integration-tests", factory.TrainStep{Step: factory.StepTested, Results: tc.results})
		if got != tc.want {
			t.Errorf("tested line %q, want %q", got, tc.want)
		}
		if strings.HasSuffix(got, " ") {
			t.Errorf("tested line %q ends in a space", got)
		}
	}
	if got := stepLine("cnd_1", "merge", factory.TrainStep{Step: factory.StepMerged, Revision: revA}); got != "cnd_1: merged at merge "+revA[:12] {
		t.Errorf("merged line %q", got)
	}
	if got := stepLine("cnd_1", "check", factory.TrainStep{Step: factory.StepWait, Cause: "gates"}); got != "cnd_1: wait at check (gates)" {
		t.Errorf("wait line %q", got)
	}

	var log strings.Builder
	x := &step{t: &Train{Log: &log}, ctx: t.Context(), pol: &policy.Policy{},
		it:       &factory.Item{ID: "cnd_1", Train: &factory.Train{Revision: revA, Base: revB, Branch: "candidate/cnd_1"}},
		checkout: testutil.TempDir(t), main: "main"}
	if _, err := x.runLand("true"); err != nil {
		t.Fatal(err)
	}
	if _, err := x.runLand("exit 3"); err == nil {
		t.Fatal("a failing land command reported no error")
	}
	lines := strings.Split(strings.TrimSpace(log.String()), "\n")
	if len(lines) != 2 || !strings.HasSuffix(lines[0], `land command "true": ok`) || !strings.HasSuffix(lines[1], `land command "exit 3": failed: exit status 3`) {
		t.Fatalf("land log lines: %q", lines)
	}
	if strings.Contains(log.String(), "<nil>") {
		t.Fatalf("the land log prints <nil>: %q", log.String())
	}
}

// TestLandEndedOnlyForThisEpochsLand (AC1, AC2): a lease counts as ended
// by the land only when the candidate is landed, done, still at this epoch
// and holding no lease. A candidate a later epoch claimed (bumping its
// epoch) and finished was not ended by this epoch's land: its renewal
// failing is a loss, so the fenced epoch's work stops and logs "lost".
func TestLandEndedOnlyForThisEpochsLand(t *testing.T) {
	landed := func(epoch uint64, lease *factory.Lease) *factory.Item {
		return &factory.Item{ID: "cnd_1", Done: true, Epoch: epoch,
			Train: &factory.Train{Landed: "abc"}, Lease: lease}
	}
	cases := []struct {
		name string
		it   *factory.Item
		want bool
	}{
		{"this epoch's land finished it and cleared the lease", landed(1, nil), true},
		{"a later epoch claimed and finished it", landed(2, nil), false},
		{"a later epoch holds it", landed(2, &factory.Lease{Owner: "train", Epoch: 2, Train: true}), false},
		{"this epoch still holds a lease", landed(1, &factory.Lease{Owner: "train", Epoch: 1, Train: true}), false},
		{"not done", &factory.Item{ID: "cnd_1", Epoch: 1, Train: &factory.Train{Landed: "abc"}}, false},
		{"not landed", &factory.Item{ID: "cnd_1", Done: true, Epoch: 1, Train: &factory.Train{}}, false},
		{"missing", nil, false},
	}
	for _, c := range cases {
		if got := landEnded(c.it, 1); got != c.want {
			t.Errorf("%s: landEnded = %v, want %v", c.name, got, c.want)
		}
	}
}
