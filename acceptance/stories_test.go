package acceptance_test

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/kernel"
)

func storyFactory(t *testing.T, cfg factory.Config) *factory.Factory {
	t.Helper()
	f, err := factory.Create(filepath.Join(testutil.TempDir(t), "factory"), cfg, factory.DefaultAuthority())
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func storyDo(t *testing.T, f *factory.Factory, actor string, c factory.Command) *factory.Item {
	t.Helper()
	r, err := f.Do(actor, c)
	if err != nil {
		t.Fatalf("%s %s at %s: %v", c.Op, c.ID, c.Station, err)
	}
	return r.Item
}

func storySnapshot(t *testing.T, f *factory.Factory) *factory.State {
	t.Helper()
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func storyFiles(correct bool) map[string]string {
	answer := "a - b"
	if correct {
		answer = "a + b"
	}
	return map[string]string{
		"go.mod":      "module fixture.test/story\n\ngo 1.25.0\n",
		"sum.go":      "package fixture\nfunc Sum(a, b int) int { return " + answer + " }\n",
		"sum_test.go": "package fixture\nimport \"testing\"\nfunc TestSum(t *testing.T) { if got := Sum(2, 3); got != 5 { t.Fatalf(\"got %d, want 5\", got) } }\n",
	}
}

// The worker executes the exact stored revision, including a real failing
// negative control; an arbitrary string labelled "pass" is not this fixture.
func storyUnit(t *testing.T, item *factory.Item, wantPass bool) string {
	t.Helper()
	dir := testutil.TempDir(t)
	for name, content := range item.Files {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	cmd := exec.Command("go", "test", "-count=1", "./...")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GOWORK=off", "GOPROXY=off", "GOSUMDB=off")
	output, err := cmd.CombinedOutput()
	if (err == nil) != wantPass {
		t.Fatalf("unexpected real unit result (want pass=%v): %v\n%s", wantPass, err, output)
	}
	return fmt.Sprintf("revision=%s\n$ go test -count=1 ./...\n%s", item.Revision, output)
}

func storyToUnit(t *testing.T, f *factory.Factory, id, worker string, correct bool) *factory.Item {
	t.Helper()
	storyDo(t, f, worker, factory.Command{Op: "advance", ID: id, Station: "plan"})
	return storyDo(t, f, worker, factory.Command{Op: "advance", ID: id, Station: "code", Files: storyFiles(correct)})
}

func storyFinish(t *testing.T, f *factory.Factory, item *factory.Item, worker, reviewer string) *factory.Item {
	t.Helper()
	evidence := storyUnit(t, item, true)
	item = storyDo(t, f, worker, factory.Command{Op: "advance", ID: item.ID, Station: "unit", Fields: map[string]string{"result": "pass"}, Evidence: evidence})
	item = storyDo(t, f, worker, factory.Command{Op: "advance", ID: item.ID, Station: "propose"})
	return storyDo(t, f, reviewer, factory.Command{Op: "advance", ID: item.ID, Station: "approve", Revision: item.Revision})
}

func storyPublications(t *testing.T, root string) []string {
	t.Helper()
	var paths []string
	err := filepath.WalkDir(root, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !entry.IsDir() {
			paths = append(paths, path)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return paths
}

func TestG01(t *testing.T) {
	own, other := testutil.TempDir(t), testutil.TempDir(t)
	cfg := factory.DefaultConfig("commission", own)
	cfg.Repositories["other"], cfg.Own = other, ""
	f := storyFactory(t, cfg)
	if _, err := f.Do("worker", factory.Command{Op: "submit", ID: "first", Fields: map[string]string{"intent": "publish correctly"}}); err == nil {
		t.Fatal("uncommissioned factory took work")
	}
	item := storySnapshot(t, f).Items["first"]
	if item.Hold == nil || item.Hold.Obligation != "commission" || item.Hold.Role != "admin" || item.Station != "intake" || len(item.Completed) != 0 {
		t.Fatalf("missing own binding was not diagnosed before assignment: %#v", item)
	}
	if _, err := f.Do("worker", factory.Command{Op: "claim", ID: item.ID}); err == nil {
		t.Fatal("held, uncommissioned work was assigned")
	}
	cfg.Own = "self"
	if err := f.Configure("worker", cfg); err == nil {
		t.Fatal("worker configured publishing authority")
	}
	bad := factory.DefaultConfig("commission", filepath.Join(testutil.TempDir(t), "nonexistent"))
	if err := f.Configure("operator", bad); err == nil {
		t.Fatal("unverified local forge was accepted")
	}
	if err := f.Configure("operator", cfg); err != nil {
		t.Fatal(err)
	}
	item = storyDo(t, f, "worker", factory.Command{Op: "resume", ID: "first"})
	if item.Station != "plan" || item.Repo != "self" {
		t.Fatalf("commissioned item did not reach readiness: %#v", item)
	}
	item = storyToUnit(t, f, item.ID, "worker", true)
	storyFinish(t, f, item, "worker", "reviewer")
	if got := storyPublications(t, own); len(got) != 1 {
		t.Fatalf("wanted one exact proposal at own destination, got %v", got)
	}
	if got := storyPublications(t, other); len(got) != 0 {
		t.Fatalf("publication escaped to another registered repository: %v", got)
	}
}

func TestG03(t *testing.T) {
	forge := testutil.TempDir(t)
	f := storyFactory(t, factory.DefaultConfig("containment", forge))
	if _, err := f.Do("worker", factory.Command{Op: "submit", ID: "malformed", Fields: map[string]string{"intent": ""}}); err == nil {
		t.Fatal("malformed intent passed intake")
	}
	bad := storySnapshot(t, f).Items["malformed"]
	if bad.Station != "intake" || bad.Hold == nil || len(bad.Files) != 0 {
		t.Fatalf("bad input reached implementation: %#v", bad)
	}
	storyDo(t, f, "worker2", factory.Command{Op: "submit", ID: "affected", Fields: map[string]string{"intent": "affected work"}})
	affected := storyToUnit(t, f, "affected", "worker2", true)
	failure := "disk verification failed before proposal publication"
	if _, err := f.Do("worker2", factory.Command{Op: "fault", ID: affected.ID, Evidence: failure}); err == nil {
		t.Fatal("fault did not stop affected work")
	}
	if _, err := f.Do("worker2", factory.Command{Op: "advance", ID: affected.ID, Station: "unit", Fields: map[string]string{"result": "pass"}, Evidence: "forged pass"}); err == nil {
		t.Fatal("known fault permitted the next operation")
	}
	storyDo(t, f, "worker3", factory.Command{Op: "submit", ID: "independent", Fields: map[string]string{"intent": "independent work"}})
	independent := storyToUnit(t, f, "independent", "worker3", true)
	storyFinish(t, f, independent, "worker3", "reviewer")
	s := storySnapshot(t, f)
	if s.Items["independent"].Station != "done" || s.Items["affected"].Proposal != "" {
		t.Fatal("containment either blocked unrelated work or allowed the affected side effect")
	}
	h := s.Items["affected"].Hold
	if h == nil || h.Station != "unit" || h.Obligation != "fault" || h.Evidence != failure {
		t.Fatalf("source station, obligation, or exact evidence lost: %#v", h)
	}
	if len(storyPublications(t, forge)) != 1 {
		t.Fatal("affected item published despite its hold")
	}
}

func TestG04(t *testing.T) {
	forge := testutil.TempDir(t)
	cfg := factory.DefaultConfig("recovery", forge)
	code := cfg.Flow.Stations["code"]
	code.Checks = []kernel.Check{{Field: "ready", Op: "equal", Value: "yes"}}
	cfg.Flow.Stations["code"] = code
	f := storyFactory(t, cfg)
	storyDo(t, f, "worker", factory.Command{Op: "submit", ID: "held", Fields: map[string]string{"intent": "missing intake obligation"}})
	storyDo(t, f, "worker", factory.Command{Op: "advance", ID: "held", Station: "plan"})
	if _, err := f.Do("worker", factory.Command{Op: "advance", ID: "held", Station: "code", Files: storyFiles(true)}); err == nil {
		t.Fatal("downstream missing readiness did not reproduce")
	}
	intake := cfg.Flow.Stations["intake"]
	intake.Checks = append(intake.Checks, kernel.Check{Field: "ready", Op: "equal", Value: "yes"})
	cfg.Flow.Stations["intake"] = intake
	if err := f.Configure("operator", cfg); err != nil {
		t.Fatal(err)
	}
	if _, err := f.Do("worker", factory.Command{Op: "submit", ID: "replay", Fields: map[string]string{"intent": "same defect"}}); err == nil {
		t.Fatal("corrected intake still accepted the known defect")
	}
	restarted, err := factory.Open(f.Dir)
	if err != nil {
		t.Fatal(err)
	}
	if storySnapshot(t, restarted).Items["held"].Hold == nil {
		t.Fatal("restart lost the recovery hold")
	}
	if _, err := restarted.Do("worker", factory.Command{Op: "advance", ID: "held", Station: "code", Files: storyFiles(true)}); err == nil {
		t.Fatal("restart bypassed pending recovery")
	}
	item := storyDo(t, restarted, "worker", factory.Command{Op: "resume", ID: "held", Fields: map[string]string{"ready": "yes"}})
	if item.Station != "code" || len(item.Files) != 0 {
		t.Fatalf("recovery did not resume the affected producing station: %#v", item)
	}
	item = storyDo(t, restarted, "worker", factory.Command{Op: "advance", ID: "held", Station: "code", Files: storyFiles(true)})
	item = storyFinish(t, restarted, item, "worker", "reviewer")
	if _, err := restarted.Do("worker", factory.Command{Op: "advance", ID: "held", Station: "propose"}); err == nil {
		t.Fatal("replayed completed side effect advanced")
	}
	if len(storyPublications(t, forge)) != 1 || item.ApprovedBy != "reviewer" {
		t.Fatal("recovery duplicated publication or lost approval")
	}
}

func TestG08(t *testing.T) {
	aCfg := factory.DefaultConfig("factory-a", testutil.TempDir(t))
	bCfg := factory.DefaultConfig("factory-b", testutil.TempDir(t))
	intake := bCfg.Flow.Stations["intake"]
	intake.Checks = append(intake.Checks, kernel.Check{Field: "license", Op: "equal", Value: "verified"})
	bCfg.Flow.Stations["intake"] = intake
	approve := bCfg.Flow.Stations["approve"]
	approve.Role = "operator"
	bCfg.Flow.Stations["approve"] = approve
	a, b := storyFactory(t, aCfg), storyFactory(t, bCfg)
	input := factory.Command{Op: "submit", ID: "same-input", Fields: map[string]string{"intent": "same input"}}
	storyDo(t, a, "worker", input)
	if _, err := b.Do("worker", input); err == nil {
		t.Fatal("domain-specific readiness declaration had no effect")
	}
	if storySnapshot(t, a).Items[input.ID].Station != "plan" || storySnapshot(t, b).Items[input.ID].Station != "intake" {
		t.Fatal("same kernel did not enforce each factory's declared readiness")
	}
	storyDo(t, b, "worker", factory.Command{Op: "resume", ID: input.ID, Fields: map[string]string{"license": "verified"}})
	item := storyToUnit(t, b, input.ID, "worker", true)
	evidence := storyUnit(t, item, true)
	storyDo(t, b, "worker", factory.Command{Op: "advance", ID: input.ID, Station: "unit", Fields: map[string]string{"result": "pass"}, Evidence: evidence})
	item = storyDo(t, b, "worker", factory.Command{Op: "advance", ID: input.ID, Station: "propose"})
	if _, err := b.Do("reviewer", factory.Command{Op: "advance", ID: input.ID, Station: "approve", Revision: item.Revision}); err == nil {
		t.Fatal("factory-specific review authority was ignored")
	}
	storyDo(t, b, "operator", factory.Command{Op: "advance", ID: input.ID, Station: "approve", Revision: item.Revision})
	escalated := bCfg
	if err := b.Configure("worker", escalated); err == nil {
		t.Fatal("local performer acquired admin capability")
	}
	cfg := storySnapshot(t, b).Config
	st := cfg.Flow.Stations["plan"]
	st.Role = "invented-root"
	cfg.Flow.Stations["plan"] = st
	if err := b.Configure("operator", cfg); err != nil {
		t.Fatal(err)
	}
	storyDo(t, b, "worker", factory.Command{Op: "submit", ID: "no-authority", Fields: map[string]string{"intent": "cannot invent authority", "license": "verified", "roles": "invented-root", "actor": "operator"}})
	if _, err := b.Do("worker", factory.Command{Op: "advance", ID: "no-authority", Station: "plan"}); err == nil {
		t.Fatal("a declared role or forged fields expanded underlying authority")
	}
	if got := storySnapshot(t, a).Config; got.Flow.Stations["approve"].Role != "reviewer" || len(got.Flow.Stations["intake"].Checks) != 1 {
		t.Fatal("factory-local rules changed another factory")
	}
}

func TestG09(t *testing.T) {
	forge := testutil.TempDir(t)
	f := storyFactory(t, factory.DefaultConfig("parallel-delivery", forge))
	ids := []string{"one", "two", "three"}
	workers := []string{"worker", "worker2", "worker3"}
	reviewers := []string{"reviewer", "reviewer", "reviewer2"}
	t.Run("concurrent delivery", func(t *testing.T) {
		for i, id := range ids {
			t.Run(id, func(t *testing.T) {
				t.Parallel()
				storyDo(t, f, workers[i], factory.Command{Op: "submit", ID: id, Fields: map[string]string{"intent": "deliver independently"}})
				item := storyToUnit(t, f, id, workers[i], i != 1)
				if i != 1 {
					storyFinish(t, f, item, workers[i], reviewers[i])
					return
				}
				evidence := storyUnit(t, item, false)
				if !strings.Contains(evidence, "want 5") {
					t.Fatalf("negative control did not execute the failing assertion: %s", evidence)
				}
				if _, err := f.Do(workers[i], factory.Command{Op: "advance", ID: id, Station: "unit", Fields: map[string]string{"result": "fail"}, Evidence: evidence}); err == nil {
					t.Fatal("real unit failure did not stop the story")
				}
			})
		}
	})
	s := storySnapshot(t, f)
	broken := s.Items["two"]
	oldRevision := broken.Revision
	if broken.Hold == nil || !strings.Contains(broken.Hold.Evidence, "want 5") {
		t.Fatal("failed assertion missing from durable unit hold")
	}
	if _, err := f.Do("scheduler", factory.Command{Op: "build", ID: "unapproved", Items: []string{"two"}}); err == nil {
		t.Fatal("unapproved revision entered a candidate")
	}
	s = storySnapshot(t, f)
	if s.Items["one"].ApprovedBy == "" || s.Items["three"].ApprovedBy == "" || s.Items["two"].ApprovedBy != "" {
		t.Fatal("one failed story prevented independent approvals or acquired one")
	}
	if len(s.Candidates) != 0 {
		t.Fatal("a story approval released or built something")
	}
	item := storyDo(t, f, "worker2", factory.Command{Op: "resume", ID: "two", Evidence: "correct implementation at the source"})
	if item.Station != "code" {
		t.Fatalf("failed unit did not return to the producing station: %#v", item)
	}
	item = storyDo(t, f, "worker2", factory.Command{Op: "advance", ID: item.ID, Station: "code", Files: storyFiles(true)})
	if item.Revision == oldRevision {
		t.Fatal("corrected files retained the failing revision identity")
	}
	item = storyFinish(t, f, item, "worker2", "reviewer")
	if item.ApprovedBy == "" || item.Revision == oldRevision {
		t.Fatal("rework did not obtain approval on the new revision")
	}
	if len(storyPublications(t, forge)) != 3 {
		t.Fatal("one exact proposal per independently delivered story was not published")
	}
}
