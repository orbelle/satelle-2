package main

import (
	"bytes"
	"go/parser"
	"go/token"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

const module = "github.com/orbelle/satelle/v2/"

func TestAC1TheNightlyRunsTheRaceDetectorOverTheConcurrentPackagesAndEveryOtherPackageWithoutIt(t *testing.T) {
	wf := workflow(t, "regression.yml")
	race := section(t, wf, "      - name: go test -race over the concurrent packages")
	rest := section(t, wf, "      - name: go test over every other package")
	requireAll(t, "AC1", "the race step", race, "id: race", "continue-on-error: true", `go test -race -count=1 -timeout 25m -json $(cat "$RUNNER_TEMP/race-packages")`)
	requireAll(t, "AC1", "the rest step", rest, "id: test", "continue-on-error: true", `go test -count=1 -timeout 35m -json $(cat "$RUNNER_TEMP/rest-packages")`)
	if strings.Contains(rest, "-race") {
		t.Error("AC1: the rest of the suite runs under the race detector")
	}
	if runs := regexp.MustCompile(`(?m)^\s+go test .*$`).FindAllString(wf, -1); len(runs) != 2 {
		t.Errorf("AC1: regression.yml runs go test %d times, want the race run and the rest: %q", len(runs), runs)
	}
	requireAll(t, "AC1", "regression.yml", wf,
		"      - name: Name the tests run under the race detector",
		`go run ./cmd/regression raced -results "$RUNNER_TEMP/race-results.json" >> "$GITHUB_STEP_SUMMARY"`,
		"${{ runner.temp }}/race-packages",
		"${{ runner.temp }}/race-results.json",
		"${{ runner.temp }}/test-results.json",
	)

	t.Chdir(filepath.Join("..", ".."))
	raced, others, err := SplitPackages()
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"driver", "hub", "server", "gate", "replica"} {
		if !slices.Contains(raced, module+want) {
			t.Errorf("AC1: %s is not run under the race detector: %q", want, raced)
		}
	}
	for _, want := range []string{"integration", "acceptance", "cmd/satelle", "tui"} {
		if !slices.Contains(others, module+want) {
			t.Errorf("AC1: %s is not run without the race detector: %q", want, others)
		}
	}
	all, err := goList("./...")
	if err != nil {
		t.Fatal(err)
	}
	both := append(slices.Clone(raced), others...)
	slices.Sort(both)
	slices.Sort(all)
	if !slices.Equal(both, all) {
		t.Errorf("AC1: the two runs do not cover every package once:\nrace %q\nrest %q\nall  %q", raced, others, all)
	}
	var out bytes.Buffer
	if code := run([]string{"packages", "race"}, &out, &bytes.Buffer{}); code != 0 || strings.Fields(out.String())[0] != raced[0] {
		t.Errorf("AC1: packages race exits %d with %q", code, out.String())
	}
}

const racedResults = `{"Action":"run","Package":"example.com/m/driver","Test":"TestClaims"}
{"Action":"pass","Package":"example.com/m/driver","Test":"TestClaims/sub"}
{"Action":"pass","Package":"example.com/m/driver","Test":"TestClaims"}
{"Action":"skip","Package":"example.com/m/driver","Test":"TestSkipped"}
{"Action":"fail","Package":"example.com/m/hub","Test":"TestServes"}
{"Action":"pass","Package":"example.com/m/hub"}
`

func TestAC1TheNightlysSummaryNamesTheTestsThatRanUnderTheRaceDetector(t *testing.T) {
	path := filepath.Join(t.TempDir(), "race-results.json")
	if err := os.WriteFile(path, []byte(racedResults), 0o644); err != nil {
		t.Fatal(err)
	}
	out := runCmd(t, "raced", "-results", path)
	for _, want := range []string{
		"## Ran under the race detector\n",
		"`go test -race` ran 3 tests in 2 packages:",
		"- `example.com/m/driver` (2): TestClaims, TestSkipped\n",
		"- `example.com/m/hub` (1): TestServes\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("AC1: the summary lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "TestClaims/sub") || strings.Contains(out, "Data races") {
		t.Errorf("AC1: the summary lists a subtest or a race that was not reported:\n%s", out)
	}
}

const boundingTime = `package p

import (
	"testing"
	"time"
)

func TestFast(t *testing.T) {
	start := time.Now()
	work()
	if took := time.Since(start); took > time.Second {
		t.Fatal(took)
	}
}
`

const boundingAllocation = `package p

import (
	"runtime"
	"testing"
)

func TestSmall(t *testing.T) {
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
}
`

const boundingAPollTime = `package p

import (
	"testing"
	"time"
)

func TestAnswersAtOnce(t *testing.T) {
	poll := func() (time.Duration, int) {
		start := time.Now()
		return time.Since(start), 1
	}
	if took, n := poll(); n != 1 || took >= time.Second {
		t.Fatal(took)
	}
}
`

const waitingAtLeast = `package p

import (
	"testing"
	"time"
)

func TestRetries(t *testing.T) {
	start := time.Now()
	retry()
	if time.Since(start) < time.Second {
		t.Fatal("returned before retrying")
	}
	t.Logf("took %s", time.Since(start))
}
`

func boundsIn(t *testing.T, src string) []Bound {
	t.Helper()
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "p_test.go", src, parser.ParseComments)
	if err != nil {
		t.Fatal(err)
	}
	if BuiltWithoutRace(f) {
		return nil
	}
	return Bounds(fset, f)
}

func TestAC2ATestFileThatBoundsElapsedTimeOrAllocationFailsTheCheckUnlessItCarriesANotRaceConstraint(t *testing.T) {
	for name, src := range map[string]string{"elapsed time": boundingTime, "allocation": boundingAllocation, "a polled elapsed time": boundingAPollTime} {
		if got := boundsIn(t, src); len(got) == 0 {
			t.Errorf("AC2: a file bounding %s passes the check without a !race constraint", name)
		}
		for _, constrained := range []string{"//go:build !race\n\n", "//go:build linux && !race\n\n"} {
			if got := boundsIn(t, constrained+src); len(got) != 0 {
				t.Errorf("AC2: a file bounding %s under %q fails the check: %v", name, strings.TrimSpace(constrained), got)
			}
		}
		for _, other := range []string{"//go:build race\n\n", "//go:build linux\n\n", "//go:build !race || linux\n\n"} {
			if got := boundsIn(t, other+src); len(got) == 0 {
				t.Errorf("AC2: a file bounding %s under %q, still built with -race, passes the check", name, strings.TrimSpace(other))
			}
		}
	}
	if got := boundsIn(t, waitingAtLeast); len(got) != 0 {
		t.Errorf("AC2: a file that only bounds time from below fails the check: %v", got)
	}

	root := t.TempDir()
	write := func(name, src string) {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(root, name)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, name), []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("a/fast_test.go", boundingTime)
	write("a/fast_bound_test.go", "//go:build !race\n\n"+boundingAllocation)
	write("a/fast.go", boundingTime)
	write("testdata/fixture_test.go", boundingTime)
	got, err := UnconstrainedBounds(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].File != "a/fast_test.go" || got[0].Func != "TestFast" {
		t.Errorf("AC2: the check over a tree reports %v, want a/fast_test.go TestFast alone", got)
	}
}

func TestAC2EveryTestThatBoundsElapsedTimeOrAllocationIsBuiltWithoutTheRaceDetector(t *testing.T) {
	got, err := UnconstrainedBounds(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	for _, b := range got {
		t.Errorf("AC2: %s: move the test to a file with //go:build !race", b)
	}
}

const racyPackage = `package racy

func Count(n int) int {
	total := 0
	done := make(chan bool)
	for range n {
		go func() {
			total++
			done <- true
		}()
	}
	for range n {
		<-done
	}
	return total
}
`

const racyTest = `package racy

import "testing"

func TestCountsConcurrently(t *testing.T) {
	if Count(8) == 0 {
		t.Fatal("counted nothing")
	}
}
`

func TestAC4ADataRaceInAConcurrentPackageFailsTheNightlyAndTheIssueNamesTheRace(t *testing.T) {
	dir := t.TempDir()
	for name, body := range map[string]string{"go.mod": "module example.com/racy\n\ngo 1.22\n", "racy.go": racyPackage, "racy_test.go": racyTest} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	test := exec.Command("go", "test", "-race", "-count=1", "-json", "./...")
	test.Dir = dir
	test.Env = append(os.Environ(), "GOFLAGS=", "GOWORK=off", "GOTOOLCHAIN=local")
	results, err := test.Output()
	if err == nil {
		t.Fatalf("AC4: go test -race passed over a data race:\n%s", results)
	}
	path := filepath.Join(t.TempDir(), "race-results.json")
	if err := os.WriteFile(path, results, 0o644); err != nil {
		t.Fatal(err)
	}
	wf := workflow(t, "regression.yml")
	if !strings.Contains(section(t, wf, "      - name: Fail on a regression"), "steps.race.outcome != 'success'") {
		t.Error("AC4: a failed race run does not fail the nightly")
	}

	h := newHistory(t)
	gh := newGH(t, `[]`, `{"workflow_runs":[{"head_sha":"`+h.lastPass+`","conclusion":"success"}]}`)
	runCmd(t, "report", "-commit", h.head, "-vet", "success", "-race", "failure", "-test", "success", "-race-results", path, "-results", writeResults(t), "-run-url", "https://example.com/run/4")
	body := gh.body()
	for _, want := range []string{
		"`go test -race -count=1` over the concurrent packages (./driver/... ./factory/... ./gate/... ./hub/... ./replica/... ./server/...): failure",
		"- `example.com/racy` TestCountsConcurrently (under the race detector)\n",
		"## Data races\n",
		"### `example.com/racy` TestCountsConcurrently\n",
		"WARNING: DATA RACE",
		"racy.go:",
		"- `example.com/m/a` TestBroken\n",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("AC4: the issue body lacks %q:\n%s", want, body)
		}
	}

	out := runCmd(t, "raced", "-results", path)
	if !strings.Contains(out, "- `example.com/racy` (1): TestCountsConcurrently\n") || !strings.Contains(out, "WARNING: DATA RACE") {
		t.Errorf("AC4: the run's summary does not name the race:\n%s", out)
	}
}
