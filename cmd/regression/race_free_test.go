package main

import (
	"bytes"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

var raceSetting = regexp.MustCompile(`(^|[^-\w])-race\b|GORACE|GOFLAGS=[^\n]*race`)

func raceFreeScanned(path string) bool {
	slash := filepath.ToSlash(path)
	switch {
	case strings.HasPrefix(slash, ".github/workflows/"), slash == "Makefile", slash == "README.md":
		return true
	case strings.HasSuffix(slash, ".sh"), strings.HasSuffix(slash, ".toml"):
		return true
	case strings.HasPrefix(slash, "docs/") && strings.HasSuffix(slash, ".md"):
		return true
	case strings.HasPrefix(slash, "help/topics/"):
		return true
	case strings.HasPrefix(slash, "internal/testutil/"):
		return true
	case strings.HasPrefix(slash, "integration/") && strings.HasSuffix(slash, ".go") && !strings.Contains(slash, "/testdata/"):
		return regexp.MustCompile(`(env|helpers?|fixture_env)_test\.go$`).MatchString(slash)
	}
	return false
}

func TestAC1NoWorkflowScriptTestHelperOrBuildConstraintUsesTheRaceDetector(t *testing.T) {
	root := filepath.Join("..", "..")
	scanned := 0
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, path)
		if d.IsDir() {
			if name := d.Name(); rel != "." && (strings.HasPrefix(name, ".") && name != ".github" || name == "node_modules") {
				return filepath.SkipDir
			}
			return nil
		}
		isGo := strings.HasSuffix(rel, ".go")
		if !isGo && !raceFreeScanned(rel) {
			return nil
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if raceFreeScanned(rel) {
			scanned++
			for i, line := range strings.Split(string(raw), "\n") {
				if raceSetting.MatchString(line) {
					t.Errorf("AC1: %s:%d sets the race detector: %s", rel, i+1, strings.TrimSpace(line))
				}
			}
		}
		if isGo {
			for i, line := range strings.Split(string(raw), "\n") {
				if trimmed := strings.TrimSpace(line); strings.HasPrefix(trimmed, "//go:build") && strings.Contains(trimmed, "race") {
					t.Errorf("AC1: %s:%d has a race build constraint: %s", rel, i+1, trimmed)
				}
				if strings.HasPrefix(line, "package ") {
					break
				}
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if scanned < 5 {
		t.Fatalf("AC1: only %d workflows, scripts and test helpers were searched", scanned)
	}
}

func TestAC1RaceSettingMatchesEveryFormItIsSearchedFor(t *testing.T) {
	for _, line := range []string{"go test -race ./...", "GOFLAGS=-race", "GOFLAGS='-count=1 -race'", `os.Setenv("GORACE", "x")`, "-race"} {
		if !raceSetting.MatchString(line) {
			t.Errorf("AC1: %q is not found", line)
		}
	}
	for _, line := range []string{"go test -count=1 ./...", "the race run took 96 seconds", "a data race was reported", "--trace"} {
		if raceSetting.MatchString(line) {
			t.Errorf("AC1: %q is found", line)
		}
	}
}

func TestAC2TheNightlyRunsVetAndTheWholeSuiteWithTheIntegrationPackageOnceWithoutTheRaceDetector(t *testing.T) {
	wf := workflow(t, "regression.yml")
	if !strings.Contains(section(t, wf, "  vet:"), "run: go vet ./...") {
		t.Error("AC2: the nightly does not run go vet ./...")
	}
	suite := section(t, wf, "  suite:")
	tests := regexp.MustCompile(`go test [^\n>]*`).FindAllString(wf, -1)
	if len(tests) != 1 || !strings.Contains(suite, tests[0]) {
		t.Fatalf("AC2: the nightly runs go test %d times, want once in the suite job: %q", len(tests), tests)
	}
	run := " " + tests[0] + " "
	if !strings.Contains(run, ` "${part[@]}" `) || !strings.Contains(run, " -count=1 ") {
		t.Errorf("AC2: the nightly's go test does not run its part uncached: %q", tests[0])
	}
	for _, banned := range []string{" -race ", " -short ", " -run ", " -skip ", " -tags "} {
		if strings.Contains(run, banned) {
			t.Errorf("AC2: the nightly's go test has %q: %q", strings.TrimSpace(banned), tests[0])
		}
	}
	requireAll(t, "AC2", "the suite job", suite,
		"part: [1, 2, 3, 4]",
		`go run ./cmd/regression part -part "$PART" -of 4 > "$RUNNER_TEMP/part"`,
		`mapfile -t part < "$RUNNER_TEMP/part"`,
	)

	all, err := exec.Command("go", "list", "../../...").Output()
	if err != nil {
		t.Fatal(err)
	}
	const integration = "github.com/orbelle/satelle/v2/integration"
	var want []string
	for _, pkg := range strings.Fields(string(all)) {
		if pkg != integration {
			want = append(want, pkg)
		}
	}
	if len(want) == len(strings.Fields(string(all))) {
		t.Fatal("AC2: ./... does not hold the integration package")
	}
	first, err := PartArgs(filepath.Join("..", ".."), 1, 4)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(first, " ") != strings.Join(want, " ") {
		t.Errorf("AC2: part 1 is not every package but the integration package:\n%v\nwant\n%v", first, want)
	}

	list := exec.Command("go", "test", "-list", ".", "./integration")
	list.Dir = filepath.Join("..", "..")
	listed, err := list.Output()
	if err != nil {
		t.Fatal(err)
	}
	var integrationTests []string
	for _, line := range strings.Fields(string(listed)) {
		if strings.HasPrefix(line, "Test") {
			integrationTests = append(integrationTests, line)
		}
	}
	runs := map[string]int{}
	for part := 2; part <= 4; part++ {
		args, err := PartArgs(filepath.Join("..", ".."), part, 4)
		if err != nil {
			t.Fatal(err)
		}
		if len(args) != 3 || args[0] != "-run" || args[2] != "./integration" {
			t.Fatalf("AC2: part %d is %q, want -run PATTERN ./integration", part, args)
		}
		pattern := regexp.MustCompile(args[1])
		for _, name := range integrationTests {
			if pattern.MatchString(name) {
				runs[name]++
			}
		}
	}
	for _, name := range integrationTests {
		if runs[name] != 1 {
			t.Errorf("AC2: %s runs in %d parts of the nightly, want 1", name, runs[name])
		}
	}
	if len(integrationTests) < 100 {
		t.Fatalf("AC2: go test -list found only %d integration tests", len(integrationTests))
	}
}

func TestAC3TheReleaseGoesOnAfterAPassingNightlyAndIsRefusedAfterAFailedOne(t *testing.T) {
	wf := workflow(t, "release-checks.yml")
	requireAll(t, "AC3", "release-checks.yml", wf, `go run ./cmd/regression nightly | tee -a "$GITHUB_OUTPUT"`, "needs: nightly", "needs: [nightly, test, load]")
	newGH(t, `[]`, `{"workflow_runs":[{"id":11,"head_sha":"good","display_title":"Regression on good","conclusion":"success","html_url":"https://example.com/run/11"}]}`)
	var stdout, stderr bytes.Buffer
	if code := run([]string{"nightly"}, &stdout, &stderr); code != 0 || !strings.Contains(stdout.String(), "result=success\n") {
		t.Errorf("AC3: after a passing nightly the release exits %d: %s%s", code, stdout.String(), stderr.String())
	}
	newGH(t, `[]`, `{"workflow_runs":[{"id":12,"head_sha":"bad","display_title":"Regression on bad","conclusion":"failure","html_url":"https://example.com/run/12"}]}`)
	stdout.Reset()
	stderr.Reset()
	if code := run([]string{"nightly"}, &stdout, &stderr); code != 1 || !strings.Contains(stderr.String(), "release refused") || !strings.Contains(stderr.String(), "12") {
		t.Errorf("AC3: after a failed nightly the release exits %d: %s%s", code, stdout.String(), stderr.String())
	}
}
