package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func writeTree(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for name, body := range files {
		path := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func TestAC1NightlyRunsTheRaceDetectorOverTheConcurrentPackagesAndTheRestOnceWithoutIt(t *testing.T) {
	wf := workflow(t, "regression.yml")
	race, suite := section(t, wf, "  race:"), section(t, wf, "  suite:")
	requireAll(t, "AC1", "the race job", race,
		`run: go run ./cmd/regression packages -race > "$RUNNER_TEMP/race-packages"`,
		"id: race",
		`run: xargs go test -race -count=1 -timeout 30m -json < "$RUNNER_TEMP/race-packages" > "$RUNNER_TEMP/race-results.json"`,
		`go run ./cmd/regression ran -results "$RUNNER_TEMP/race-results.json" > "$RUNNER_TEMP/race-tests.md"`,
		`cat "$RUNNER_TEMP/race-tests.md" >> "$GITHUB_STEP_SUMMARY"`,
		"${{ runner.temp }}/race-results.json",
		"${{ runner.temp }}/race-tests.md",
		"image: postgres:17-alpine",
	)
	requireAll(t, "AC1", "the suite job", suite,
		"run: go vet ./...",
		`run: go run ./cmd/regression packages -plain > "$RUNNER_TEMP/plain-packages"`,
		`run: xargs go test -count=1 -timeout 30m -json < "$RUNNER_TEMP/plain-packages" > "$RUNNER_TEMP/test-results.json"`,
		"image: postgres:17-alpine",
	)
	if strings.Contains(suite, "-race") || strings.Contains(race, "needs:") || strings.Contains(suite, "needs:") {
		t.Error("AC1: the suite job runs the race detector, or one test job waits on the other")
	}
	if strings.Contains(wf, "-json ./...") {
		t.Error("AC1: regression.yml still runs the whole module in one go test")
	}

	s, err := SplitPackages(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command("go", "list", "../../...").Output()
	if err != nil {
		t.Fatal(err)
	}
	all := strings.Fields(string(out))
	both := slices.Sorted(slices.Values(append(slices.Clone(s.Race), s.Plain...)))
	if !slices.Equal(both, slices.Sorted(slices.Values(all))) {
		t.Errorf("AC1: the race and plain lists do not split the packages once each:\nrace %q\nplain %q", s.Race, s.Plain)
	}
	for _, root := range ConcurrentRoots {
		if !slices.Contains(s.Race, modulePath+"/"+root) {
			t.Errorf("AC1: %s is not run under the race detector", root)
		}
	}
	for _, pkg := range []string{"worker", "judge", "hook", "tui", "cmd/satelle"} {
		if !slices.Contains(s.Race, modulePath+"/"+pkg) {
			t.Errorf("AC1: %s starts goroutines but is not run under the race detector", pkg)
		}
	}
	for _, pkg := range []string{"integration", "acceptance", "ledger", "policy", "kernel"} {
		if !slices.Contains(s.Plain, modulePath+"/"+pkg) {
			t.Errorf("AC1: %s is not run without the race detector", pkg)
		}
	}
}

func TestAC1AFixtureModuleSplitsByWhetherItsCodeStartsGoroutines(t *testing.T) {
	root := t.TempDir()
	writeTree(t, root, map[string]string{
		"go.mod":                 "module " + modulePath + "\n\ngo 1.22\n",
		"driver/d.go":            "package driver\n\nfunc Plain() int { return 1 }\n",
		"worker/w.go":            "package worker\n\nfunc Start(f func()) { go f() }\n",
		"plain/p.go":             "package plain\n\nfunc P() int { return 2 }\n",
		"plain/p_test.go":        "package plain\n\nimport \"testing\"\n\nfunc TestP(t *testing.T) { go func() {}() }\n",
		"integration/i.go":       "package integration\n\nfunc Start(f func()) { go f() }\n",
		"server/web/handlers.go": "package web\n",
	})
	s, err := SplitPackages(root)
	if err != nil {
		t.Fatal(err)
	}
	wantRace := []string{modulePath + "/driver", modulePath + "/server/web", modulePath + "/worker"}
	wantPlain := []string{modulePath + "/integration", modulePath + "/plain"}
	if !slices.Equal(s.Race, wantRace) || !slices.Equal(s.Plain, wantPlain) {
		t.Errorf("AC1: race %q plain %q, want race %q plain %q", s.Race, s.Plain, wantRace, wantPlain)
	}
}

const raceRunResults = `{"Action":"run","Package":"example.com/m/driver","Test":"TestA"}
{"Action":"pass","Package":"example.com/m/driver","Test":"TestA/sub"}
{"Action":"pass","Package":"example.com/m/driver","Test":"TestA"}
{"Action":"skip","Package":"example.com/m/hub","Test":"TestNeedsPostgres"}
{"Action":"fail","Package":"example.com/m/hub","Test":"TestB"}
{"Action":"fail","Package":"example.com/m/hub"}
{"Action":"pass","Package":"example.com/m/server"}
`

func TestAC1TheRunNamesTheTestsThatRanUnderTheRaceDetector(t *testing.T) {
	path := filepath.Join(t.TempDir(), "race-results.json")
	if err := os.WriteFile(path, []byte(raceRunResults), 0o644); err != nil {
		t.Fatal(err)
	}
	out := runCmd(t, "ran", "-results", path)
	for _, want := range []string{
		"## Tests that ran under the race detector",
		"3 tests in 2 packages ran under `go test -race`",
		"- `example.com/m/driver` TestA: pass\n",
		"- `example.com/m/hub` TestB: fail\n",
		"- `example.com/m/hub` TestNeedsPostgres: skip\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("AC1: the summary lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "TestA/sub") {
		t.Errorf("AC1: the summary lists a subtest:\n%s", out)
	}
}

const boundedSource = `package p

import (
	"runtime"
	"testing"
	"time"
)

func TestTimed(t *testing.T) {
	start := time.Now()
	work()
	if took := time.Since(start); took > time.Second {
		t.Fatalf("took %s", took)
	}
}
`

func TestAC2ATestFileThatBoundsTimeOrAllocationFailsTheCheckUnlessItIsLeftOutOfRaceBuilds(t *testing.T) {
	root := t.TempDir()
	writeTree(t, root, map[string]string{
		"a/elapsed_test.go":         boundedSource,
		"a/fenced_test.go":          "//go:build !race\n\n" + boundedSource,
		"a/linuxfenced_test.go":     "//go:build linux && !race\n\n" + boundedSource,
		"a/notlinux_test.go":        "//go:build !linux\n\n" + boundedSource,
		"a/since_test.go":           "package p\n\nimport (\"testing\"; \"time\")\n\nfunc TestS(t *testing.T) {\n\tstart := time.Now()\n\tif time.Now().Sub(start) >= 5*time.Second {\n\t\tt.Error(\"slow\")\n\t}\n}\n",
		"a/reversed_test.go":        "package p\n\nimport (\"testing\"; \"time\")\n\nfunc TestR(t *testing.T) {\n\tstart := time.Now()\n\tif 5*time.Second < time.Since(start) {\n\t\tt.Error(\"slow\")\n\t}\n}\n",
		"a/stamps_test.go":          "package p\n\nimport (\"testing\"; \"time\")\n\nfunc TestStamps(t *testing.T) {\n\tcommitted := time.Now()\n\tfor _, at := range finished() {\n\t\tif at.Sub(committed) > 100*time.Millisecond {\n\t\t\tt.Error(\"late\")\n\t\t}\n\t}\n}\n",
		"c/fakeclock_test.go":       "package p\n\nimport (\"testing\"; \"time\")\n\nfunc TestFake(t *testing.T) {\n\tstart := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)\n\tif next().Sub(start) > time.Minute {\n\t\tt.Error(\"backoff\")\n\t}\n}\n",
		"b/allocs_test.go":          "package p\n\nimport \"testing\"\n\nfunc TestAllocs(t *testing.T) {\n\tif n := testing.AllocsPerRun(10, func() {}); n > 0 {\n\t\tt.Fatal(n)\n\t}\n}\n",
		"b/memstats_test.go":        "package p\n\nimport (\"runtime\"; \"testing\")\n\nfunc TestMem(t *testing.T) {\n\tvar ms runtime.MemStats\n\truntime.ReadMemStats(&ms)\n}\n",
		"c/lower_test.go":           "package p\n\nimport (\"testing\"; \"time\")\n\nfunc TestLower(t *testing.T) {\n\tstart := time.Now()\n\tif time.Since(start) < time.Second {\n\t\tt.Fatal(\"too soon\")\n\t}\n}\n",
		"c/poll_test.go":            "package p\n\nimport (\"testing\"; \"time\")\n\nfunc TestPoll(t *testing.T) {\n\tstart := time.Now()\n\tfor !done() {\n\t\tif time.Since(start) > time.Minute {\n\t\t\tt.Fatal(\"never done\")\n\t\t}\n\t}\n}\n",
		"c/logged_test.go":          "package p\n\nimport (\"testing\"; \"time\")\n\nfunc TestLogged(t *testing.T) {\n\tstart := time.Now()\n\tif time.Since(start) > time.Second {\n\t\tt.Log(\"slow\")\n\t}\n}\n",
		"c/overran_test.go":         "package p\n\nimport (\"testing\"; \"time\"; \"github.com/orbelle/satelle/v2/internal/testutil\")\n\nfunc TestO(t *testing.T) {\n\tstart := time.Now()\n\tif testutil.Overran(time.Since(start), time.Second) {\n\t\tt.Fatal(\"slow\")\n\t}\n}\n",
		"c/testdata/skip_test.go":   boundedSource,
		".hidden/skipped_test.go":   boundedSource,
		"c/notatest.go":             boundedSource,
		"c/strings_mention_test.go": "package p\n\nconst src = `if time.Since(start) > time.Second { t.Fatal() }; runtime.ReadMemStats(&ms)`\n",
	})
	found, err := UnfencedBounds(root)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, b := range found {
		rel, _ := filepath.Rel(root, b.File)
		got = append(got, rel)
	}
	want := []string{"a/elapsed_test.go", "a/notlinux_test.go", "a/reversed_test.go", "a/since_test.go", "a/stamps_test.go", "b/allocs_test.go", "b/memstats_test.go"}
	if !slices.Equal(slices.Compact(got), want) {
		t.Errorf("AC2: the check found %q, want %q", got, want)
	}

	t.Chdir(root)
	var stdout, stderr bytes.Buffer
	if code := run([]string{"bounds"}, &stdout, &stderr); code != 1 {
		t.Fatalf("AC2: the check exits %d over unfenced bounds, want 1", code)
	}
	if !strings.Contains(stdout.String(), "a/elapsed_test.go:12: bounds elapsed time without a !race build constraint") ||
		!strings.Contains(stdout.String(), "b/memstats_test.go:7: measures allocation (runtime.ReadMemStats) without a !race build constraint") {
		t.Errorf("AC2: the check's output:\n%s", stdout.String())
	}
	for _, name := range want {
		if err := os.Remove(name); err != nil {
			t.Fatal(err)
		}
	}
	stdout.Reset()
	if code := run([]string{"bounds"}, &stdout, &stderr); code != 0 {
		t.Errorf("AC2: the check fails with every bound left out of race builds: %s", stdout.String())
	}
}

func TestAC2NoTestFileTheRaceDetectorBuildsBoundsTimeOrAllocation(t *testing.T) {
	found, err := UnfencedBounds(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	for _, b := range found {
		t.Errorf("AC2: %s:%d %s without a !race build constraint", b.File, b.Line, b.What)
	}
	for _, fenced := range []string{"factory/flatcost_test.go", "factory/readcost_test.go", "factory/heldstatecost_test.go", "server/storiescost_test.go"} {
		raw, err := os.ReadFile(filepath.Join("..", "..", fenced))
		if err != nil {
			t.Fatal(err)
		}
		if !strings.HasPrefix(string(raw), "//go:build !race\n") {
			t.Errorf("AC2: %s is built with the race detector", fenced)
		}
	}
}

func TestAC4ADataRaceInAConcurrentPackageFailsTheNightlyAndIsNamed(t *testing.T) {
	module := t.TempDir()
	writeTree(t, module, map[string]string{
		"go.mod":      "module " + modulePath + "\n\ngo 1.22\n",
		"driver/d.go": "package driver\n\ntype Counter struct{ n int }\n\nfunc (c *Counter) Add() { c.n++ }\n",
		"driver/d_test.go": `package driver

import "testing"

func TestCountersAddFromTwoGoroutines(t *testing.T) {
	var c Counter
	done := make(chan struct{})
	go func() {
		c.Add()
		close(done)
	}()
	c.Add()
	<-done
}
`,
		"plain/p.go":      "package plain\n\nfunc P() int { return 2 }\n",
		"plain/p_test.go": "package plain\n\nimport \"testing\"\n\nfunc TestP(t *testing.T) {}\n",
	})
	s, err := SplitPackages(module)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(s.Race, []string{modulePath + "/driver"}) {
		t.Fatalf("AC4: race packages %q", s.Race)
	}
	cmd := exec.Command("go", append([]string{"test", "-race", "-count=1", "-json"}, s.Race...)...)
	cmd.Dir = module
	cmd.Env = append(os.Environ(), "GOFLAGS=", "GOWORK=off")
	out, err := cmd.Output()
	if err == nil {
		t.Fatalf("AC4: go test -race passed over a data race:\n%s", out)
	}
	results := filepath.Join(t.TempDir(), "race-results.json")
	if err := os.WriteFile(results, out, 0o644); err != nil {
		t.Fatal(err)
	}
	races, err := DataRaces(bytes.NewReader(out))
	if err != nil {
		t.Fatal(err)
	}
	if len(races) == 0 || races[0].Package != modulePath+"/driver" || races[0].Test != "TestCountersAddFromTwoGoroutines" ||
		!strings.HasPrefix(races[0].Report, "WARNING: DATA RACE") || !strings.Contains(races[0].Report, "driver.(*Counter).Add") {
		t.Fatalf("AC4: races %+v", races)
	}

	h := newHistory(t)
	gh := newGH(t, `[]`, `{"workflow_runs":[{"head_sha":"`+h.lastPass+`","conclusion":"success"}]}`)
	runCmd(t, "report", "-commit", h.head, "-vet", "success", "-race", "failure", "-test", "success", "-race-results", results, "-run-url", "https://example.com/run/4")
	if calls := gh.calls(); len(calls) != 3 || !strings.HasPrefix(calls[2], "issue create --title "+IssueTitle) {
		t.Fatalf("AC4: gh calls %q", calls)
	}
	body := gh.body()
	for _, want := range []string{
		"- `go test -race -count=1` over the concurrent packages: failure\n",
		"- `" + modulePath + "/driver` TestCountersAddFromTwoGoroutines (under the race detector)\n",
		"## Data races\n\n1 data race(s) reported by the race detector:",
		"### `" + modulePath + "/driver` TestCountersAddFromTwoGoroutines\n\n```\nWARNING: DATA RACE\n",
		"driver.(*Counter).Add",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("AC4: the issue body lacks %q:\n%s", want, body)
		}
	}

	newGH(t, `[{"number":7,"title":"`+IssueTitle+`"}]`, `{}`)
	var stdout, stderr bytes.Buffer
	run([]string{"report", "-commit", h.head, "-vet", "success", "-race", "failure", "-test", "success"}, &stdout, &stderr)
	if strings.Contains(stdout.String(), "closed") {
		t.Errorf("AC4: a failed race run closed the issue: %s", stdout.String())
	}
}
