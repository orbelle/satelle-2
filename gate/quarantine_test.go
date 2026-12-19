package gate

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
)

const quarantineA = `package a

func A() int { return 1 }
`

const quarantineATest = `package a

import "testing"

func TestAlwaysA(t *testing.T) { t.Fatal("broken in the changed package") }
`

const quarantineBTest = `package b

import (
	"os"
	"strings"
	"testing"
)

func TestBroken(t *testing.T) { t.Fatal("broken on main") }

func TestCoupled(t *testing.T) {
	data, err := os.ReadFile("../a/marker.txt")
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(string(data)) == "story" {
		t.Fatal("coupled to the story's marker")
	}
}
`

type quarantineRepo struct {
	dir, base, revision string
}

func newQuarantineRepo(t *testing.T) quarantineRepo {
	t.Helper()
	dir := t.TempDir()
	run := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatal(err, string(out))
		}
		return strings.TrimSpace(string(out))
	}
	write := func(files map[string]string) {
		t.Helper()
		for name, text := range files {
			path := filepath.Join(dir, filepath.FromSlash(name))
			if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
	t.Setenv("GOWORK", "off")
	t.Setenv("GOFLAGS", "")
	run("init", "-q", "-b", "main")
	write(map[string]string{
		"go.mod":          "module example.org/fixture\n\ngo 1.22\n",
		"a/a.go":          quarantineA,
		"a/a_test.go":     quarantineATest,
		"a/marker.txt":    "base\n",
		"b/b_test.go":     quarantineBTest,
		"docs/readme.txt": "fixture\n",
	})
	run("add", "-A")
	run("-c", "user.name=T", "-c", "user.email=t@e.org", "commit", "-qm", "base")
	base := run("rev-parse", "HEAD")
	write(map[string]string{"a/a.go": strings.Replace(quarantineA, "1", "2", 1), "a/marker.txt": "story\n"})
	run("add", "-A")
	run("-c", "user.name=T", "-c", "user.email=t@e.org", "commit", "-qm", "story changes package a")
	return quarantineRepo{dir: dir, base: base, revision: run("rev-parse", "HEAD")}
}

func (q quarantineRepo) check(t *testing.T, c check) (factory.CheckResult, string) {
	t.Helper()
	r := factory.CheckResult{Gate: "unit", Base: q.base, Revision: q.revision}
	out := c.detached(t.Context(), "", q.dir, &r)
	return r, string(out)
}

func TestAC1ATestOutsideTheChangeFailingOnTheBaseTooIsQuarantinedAndPasses(t *testing.T) {
	q := newQuarantineRepo(t)
	r, out := q.check(t, freshCheck(`go test -count=1 -run '^TestBroken$' ./b/...`, rerunCommand))
	if r.Result != "pass" || r.Exit != 0 || len(r.Findings) != 1 {
		t.Fatalf("AC1: %+v\n%s", r, out)
	}
	f := r.Findings[0]
	if !f.Quarantined || f.Fix != "" || f.ID != "unit:quarantine" || f.Location != "example.org/fixture/b" || f.Test != "TestBroken" {
		t.Fatalf("AC1: finding %+v", f)
	}
	if strings.Count(f.Text, "broken on main") < 2 || !strings.Contains(f.Text, "on the base "+q.base) || !strings.Contains(f.Text, "at "+q.revision) {
		t.Fatalf("AC1: the finding keeps both outputs: %s", f.Text)
	}
	if !strings.Contains(out, "SATELLE-BASE "+q.base+" example.org/fixture/b TestBroken") {
		t.Fatalf("AC1: the test ran on the base:\n%s", out)
	}
}

func TestAC1ATestInTheChangedPackageFailingOnTheBaseTooIsNotRunOnTheBase(t *testing.T) {
	q := newQuarantineRepo(t)
	r, out := q.check(t, freshCheck(`go test -count=1 -run '^TestAlwaysA$' ./a/...`, rerunCommand))
	if r.Result != "reject" || len(r.Findings) != 1 || r.Findings[0].Quarantined || r.Findings[0].Test != "TestAlwaysA" {
		t.Fatalf("AC1: %+v\n%s", r, out)
	}
	if strings.Contains(out, "SATELLE-BASE") {
		t.Fatalf("AC1: a test of a changed package ran on the base:\n%s", out)
	}
}

func TestAC2AQuarantinedTestIsSkippedAndNotChargedWhenItFailsAnyway(t *testing.T) {
	q := newQuarantineRepo(t)
	c := unitCheck(`go test -count=1 -v -run '^TestBroken$' ./b/...`, rerunCommand)
	c.quarantined = []factory.Quarantine{{Package: "example.org/fixture/b", Test: "TestBroken", Fix: "sto_fix"}}
	r, out := q.check(t, c)
	if r.Result != "pass" || len(r.Findings) != 0 || strings.Contains(out, "--- FAIL") {
		t.Fatalf("AC2: a quarantined test is skipped: %+v\n%s", r, out)
	}
	c.command = `env GOFLAGS= go test -count=1 -run '^TestBroken$' ./b/...`
	r, out = q.check(t, c)
	if r.Result != "pass" || r.Exit != 0 || len(r.Findings) != 1 {
		t.Fatalf("AC2: %+v\n%s", r, out)
	}
	if f := r.Findings[0]; !f.Quarantined || f.Fix != "sto_fix" || f.ID != "unit:quarantined" || f.Test != "TestBroken" {
		t.Fatalf("AC2: finding %+v", f)
	}
	if strings.Contains(out, "SATELLE-BASE") || strings.Contains(out, "SATELLE-RERUN") {
		t.Fatalf("AC2: a quarantined test ran again:\n%s", out)
	}
}

func TestAC3ATestOutsideTheChangePassingOnTheBaseRejects(t *testing.T) {
	q := newQuarantineRepo(t)
	r, out := q.check(t, freshCheck(`go test -count=1 -run '^TestCoupled$' ./b/...`, rerunCommand))
	if r.Result != "reject" || r.Exit != 1 || len(r.Findings) != 1 {
		t.Fatalf("AC3: %+v\n%s", r, out)
	}
	if f := r.Findings[0]; f.Quarantined || f.ID != "unit:test" || f.Test != "TestCoupled" || !strings.Contains(f.Text, "failed again when run alone") {
		t.Fatalf("AC3: finding %+v", f)
	}
	if !strings.Contains(out, "SATELLE-BASE "+q.base+" example.org/fixture/b TestCoupled") {
		t.Fatalf("AC3: the test ran on the base:\n%s", out)
	}
}

func TestAC4ATestNoLongerQuarantinedRunsAgain(t *testing.T) {
	q := newQuarantineRepo(t)
	c := unitCheck(`go test -count=1 -v -run '^TestBroken$' ./b/...`, "")
	c.quarantined = []factory.Quarantine{{Package: "example.org/fixture/b", Test: "TestBroken", Fix: "sto_fix"}}
	if r, out := q.check(t, c); r.Result != "pass" {
		t.Fatalf("AC4: %+v\n%s", r, out)
	}
	c.quarantined = nil
	r, out := q.check(t, c)
	if r.Result != "reject" || len(r.Findings) != 1 || r.Findings[0].Quarantined || !strings.Contains(out, "--- FAIL: TestBroken") {
		t.Fatalf("AC4: the test runs and is charged again: %+v\n%s", r, out)
	}
}

func TestAC1OutsideChangeFollowsDependenciesTestdataAndModuleFiles(t *testing.T) {
	q := newQuarantineRepo(t)
	if !outsideChange(t.Context(), q.dir, q.base, q.revision, "example.org/fixture/b") {
		t.Fatal("AC1: package b does not import package a")
	}
	if outsideChange(t.Context(), q.dir, q.base, q.revision, "example.org/fixture/a") {
		t.Fatal("AC1: package a is the change")
	}
	if outsideChange(t.Context(), q.dir, q.base, q.revision, "example.org/fixture/missing") {
		t.Fatal("AC1: a package go list cannot place is not outside")
	}
}

func freshCheck(command, rerun string) check {
	c := unitCheck(command, rerun)
	c.fresh = true
	return c
}

func TestAC1ABaseRunThatFailsWithoutReportingTheTestDoesNotQuarantineIt(t *testing.T) {
	q := newQuarantineRepo(t)
	rerun := `grep -q story a/marker.txt || exit 3; ` + rerunCommand
	r, out := q.check(t, freshCheck(`go test -count=1 -run '^TestBroken$' ./b/...`, rerun))
	if r.Result != "reject" || len(r.Findings) != 1 || r.Findings[0].Quarantined || r.Findings[0].Test != "TestBroken" {
		t.Fatalf("AC1: %+v\n%s", r, out)
	}
	if !strings.Contains(out, "SATELLE-BASE "+q.base) || !strings.Contains(out, "without reporting TestBroken failing") {
		t.Fatalf("AC1: the base run is recorded as not reporting the test:\n%s", out)
	}
}

func TestAC1AGateWhoseResultRaisesNoFixStoryQuarantinesNothingNew(t *testing.T) {
	q := newQuarantineRepo(t)
	r, out := q.check(t, unitCheck(`go test -count=1 -run '^TestBroken$' ./b/...`, rerunCommand))
	if r.Result != "reject" || len(r.Findings) != 1 || r.Findings[0].Quarantined || strings.Contains(out, "SATELLE-BASE") {
		t.Fatalf("AC1: %+v\n%s", r, out)
	}
}

const scopedBTest = `package b

import "testing"

func TestParent(t *testing.T) {
	t.Run("bad", func(t *testing.T) { t.Fatal("broken on main") })
	t.Run("good", func(t *testing.T) {})
}

func TestShared(t *testing.T) { t.Fatal("broken in b") }
`

const scopedCTest = `package c

import "testing"

func TestShared(t *testing.T) { t.Log("c ran") }
`

func scopedModule(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	for name, text := range map[string]string{
		"go.mod":      "module example.org/fixture\n\ngo 1.22\n",
		"b/b_test.go": scopedBTest,
		"c/c_test.go": scopedCTest,
	} {
		path := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("GOWORK", "off")
	t.Setenv("GOFLAGS", "")
	return dir
}

func TestAC2AQuarantineSkipsOnlyItsOwnTestInItsOwnPackage(t *testing.T) {
	dir := scopedModule(t)
	held := func(names ...string) check {
		c := unitCheck(`go test -count=1 -v ./...`, "")
		for _, n := range names {
			c.quarantined = append(c.quarantined, factory.Quarantine{Package: "example.org/fixture/b", Test: n, Fix: "sto_fix"})
		}
		return c
	}
	if got := held("TestParent/bad").skipFlag(dir); got != "-skip=^TestParent$/^bad$" {
		t.Fatalf("AC2: a subtest skips alone: %q", got)
	}
	if got := held("TestShared").skipFlag(dir); got != "" {
		t.Fatalf("AC2: a name declared in another package is not skipped: %q", got)
	}
	if got := (check{quarantined: []factory.Quarantine{{Package: "example.org/other/b", Test: "TestParent/bad"}}}).skipFlag(dir); got != "" {
		t.Fatalf("AC2: a package outside the module is not skipped: %q", got)
	}
	c := held("TestParent/bad", "TestShared")
	r := factory.CheckResult{Gate: "unit"}
	out := string(c.runCommand(t.Context(), dir, "", nil, &r, nil))
	if r.Result != "pass" || len(r.Findings) != 1 || r.Findings[0].Test != "TestShared" || r.Findings[0].Location != "example.org/fixture/b" || r.Findings[0].Fix != "sto_fix" {
		t.Fatalf("AC2: %+v\n%s", r, out)
	}
	for _, want := range []string{"--- PASS: TestParent/good", "c ran", "--- FAIL: TestShared"} {
		if !strings.Contains(out, want) {
			t.Fatalf("AC2: want %q in the run:\n%s", want, out)
		}
	}
	if strings.Contains(out, "TestParent/bad") {
		t.Fatalf("AC2: the quarantined subtest ran:\n%s", out)
	}
}

func TestAC2AParentFailingWhileOnlyItsSubtestIsQuarantinedIsCharged(t *testing.T) {
	c := check{quarantined: []factory.Quarantine{{Package: "p", Test: "TestParent/bad", Fix: "sto_fix"}}}
	if _, held := c.quarantinedAs(failedTest{Package: "p", Name: "TestParent"}); held {
		t.Fatal("AC2: the parent's own failure is excused")
	}
	if _, held := c.quarantinedAs(failedTest{Package: "q", Name: "TestParent/bad"}); held {
		t.Fatal("AC2: a same-named test of another package is excused")
	}
	for _, name := range []string{"TestParent/bad", "TestParent/bad/deeper"} {
		if fix, held := c.quarantinedAs(failedTest{Package: "p", Name: name}); !held || fix != "sto_fix" {
			t.Fatalf("AC2: %s is not excused", name)
		}
	}
}

func TestAC4AFixStoryAndATrainCarryingItRunTheTestTheyFix(t *testing.T) {
	quarantine := func(id, test string) *factory.Item {
		return &factory.Item{ID: id, Kind: factory.StoryKind, Member: "m", Source: "quarantine p " + test,
			Fields: map[string]string{"origin": factory.OriginQuarantine}}
	}
	s := &factory.State{Items: map[string]*factory.Item{
		"sto_fix1": quarantine("sto_fix1", "TestOne"),
		"sto_fix2": quarantine("sto_fix2", "TestTwo"),
		"sto_x":    {ID: "sto_x", Kind: factory.StoryKind, Member: "m"},
	}}
	tests := func(q []factory.Quarantine) []string {
		var out []string
		for _, h := range q {
			out = append(out, h.Test)
		}
		return out
	}
	if got := QuarantineFor(s, s.Items["sto_x"]); !slices.Equal(tests(got.Held), []string{"TestOne", "TestTwo"}) || len(got.Owned) != 0 {
		t.Fatalf("AC2: another story holds both and fixes neither: %+v", got)
	}
	if got := QuarantineFor(s, s.Items["sto_fix1"]); !slices.Equal(tests(got.Held), []string{"TestTwo"}) || !slices.Equal(tests(got.Owned), []string{"TestOne"}) {
		t.Fatalf("AC4: the fix story runs its own test: %+v", got)
	}
	train := &factory.Item{ID: "trn_1", Member: "m", Train: &factory.Train{Stories: []string{"sto_x", "sto_fix2"}}}
	if got := QuarantineFor(s, train); !slices.Equal(tests(got.Held), []string{"TestOne"}) || !slices.Equal(tests(got.Owned), []string{"TestTwo"}) {
		t.Fatalf("AC4: a train carrying a fix story runs its test: %+v", got)
	}
}

func TestAC4AFixStoryMissingItsTestsPackageIsChargedNotQuarantinedAgain(t *testing.T) {
	q := newQuarantineRepo(t)
	for _, owned := range []string{"TestBroken", "TestBroken/sub"} {
		c := freshCheck(`go test -count=1 -run '^TestBroken$' ./b/...`, rerunCommand)
		c.owned = []factory.Quarantine{{Package: "example.org/fixture/b", Test: owned, Fix: "sto_fix"}}
		r, out := q.check(t, c)
		if r.Result != "reject" || len(r.Findings) != 1 {
			t.Fatalf("AC4: the fix story passed with its test failing: %+v\n%s", r, out)
		}
		if f := r.Findings[0]; f.Quarantined || f.ID != "unit:test" || f.Test != "TestBroken" {
			t.Fatalf("AC4: finding %+v", f)
		}
		if strings.Contains(out, "SATELLE-BASE "+q.base) || !strings.Contains(out, "is the test sto_fix fixes: not run on the base") {
			t.Fatalf("AC4: the fix story's test ran on the base:\n%s", out)
		}
	}
	c := freshCheck(`go test -count=1 -run '^TestBroken$' ./b/...`, rerunCommand)
	c.owned = []factory.Quarantine{{Package: "example.org/fixture/b", Test: "TestOther", Fix: "sto_fix"}}
	if r, out := q.check(t, c); r.Result != "pass" || len(r.Findings) != 1 || !r.Findings[0].Quarantined {
		t.Fatalf("AC1: another test failing on the base is still quarantined for a fix story: %+v\n%s", r, out)
	}
}
