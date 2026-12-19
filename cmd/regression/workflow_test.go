package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func repoFile(t *testing.T, parts ...string) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(append([]string{"..", ".."}, parts...)...))
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func workflow(t *testing.T, name string) string {
	t.Helper()
	var lines []string
	for _, line := range strings.Split(repoFile(t, ".github", "workflows", name), "\n") {
		if !strings.HasPrefix(strings.TrimSpace(line), "#") {
			lines = append(lines, line)
		}
	}
	return strings.Join(lines, "\n")
}

func section(t *testing.T, wf, header string) string {
	t.Helper()
	start := strings.Index(wf, "\n"+header+"\n")
	if start < 0 {
		t.Fatalf("no %q in the workflow", header)
	}
	rest := wf[start+len(header)+2:]
	indent := len(header) - len(strings.TrimLeft(header, " "))
	var out []string
	for _, line := range strings.Split(rest, "\n") {
		trimmed := strings.TrimLeft(line, " ")
		if trimmed != "" && len(line)-len(trimmed) <= indent {
			break
		}
		out = append(out, line)
	}
	return strings.Join(out, "\n")
}

func requireAll(t *testing.T, ac, name, text string, wants ...string) {
	t.Helper()
	for _, want := range wants {
		if !strings.Contains(text, want) {
			t.Errorf("%s: %s lacks %q", ac, name, want)
		}
	}
}

func TestAC1RegressionWorkflowRunsTheFullSuiteNightlyAndOnDispatchOnMain(t *testing.T) {
	wf := workflow(t, "regression.yml")
	on := section(t, wf, "on:")
	if !regexp.MustCompile(`schedule:\n\s+- cron: '\d+ \d+ \* \* \*'`).MatchString(on) {
		t.Errorf("AC1: no nightly schedule in:\n%s", on)
	}
	requireAll(t, "AC1", "regression.yml triggers", on, "workflow_dispatch:", "commit:", "type: string")
	for _, banned := range []string{"push:", "pull_request", "workflow_call"} {
		if strings.Contains(on, banned) {
			t.Errorf("AC1: regression.yml runs on %q, on the story path", banned)
		}
	}
	requireAll(t, "AC1", "regression.yml", wf,
		`git merge-base --is-ancestor "$COMMIT" origin/main`,
		"COMMIT: ${{ inputs.commit || github.sha }}",
		"ref: ${{ inputs.commit || github.sha }}",
		"run: go vet ./...",
		`xargs go test -race -count=1 -timeout 30m -json < "$RUNNER_TEMP/race-packages"`,
		`xargs go test -count=1 -timeout 30m -json < "$RUNNER_TEMP/plain-packages"`,
		"image: postgres:17-alpine",
		"--health-cmd pg_isready",
		"SATELLE_TEST_POSTGRES_URL: postgres://postgres:regression@localhost:5432/postgres?sslmode=disable",
		"run-name: Regression on ${{ inputs.commit || github.sha }}",
		`git rev-parse HEAD > "$RUNNER_TEMP/tested-commit"`,
		`>> "$GITHUB_STEP_SUMMARY"`,
		"name: regression-${{ inputs.commit || github.sha }}",
		"${{ runner.temp }}/tested-commit",
	)
	if strings.Contains(wf, "$GITHUB_SHA") {
		t.Error("AC1: regression.yml tests the head of the ref instead of the commit it was given")
	}
	if strings.Contains(wf, "-short") {
		t.Error("AC1: regression.yml shortens the suite")
	}
}

func TestAC2RegressionWorkflowReportsEveryFinishedRunToTheIssue(t *testing.T) {
	wf := workflow(t, "regression.yml")
	requireAll(t, "AC2", "regression.yml", wf,
		"issues: write",
		"actions: read",
		"race: ${{ steps.race.outcome }}",
		"vet: ${{ steps.vet.outcome }}",
		"test: ${{ steps.test.outcome }}",
		"needs: [race, suite]",
		"if: ${{ !cancelled() && needs.suite.outputs.vet != '' && needs.suite.outputs.vet != 'skipped' && needs.race.outputs.race != '' && needs.race.outputs.race != 'skipped' && needs.suite.outputs.test != '' && needs.suite.outputs.test != 'skipped' }}",
		"VET: ${{ needs.suite.outputs.vet }}",
		"RACE: ${{ needs.race.outputs.race }}",
		"TEST: ${{ needs.suite.outputs.test }}",
		"pattern: regression-*${{ inputs.commit || github.sha }}",
		"merge-multiple: true",
		`go run ./cmd/regression report -commit "$COMMIT" -vet "$VET" -race "$RACE" -test "$TEST" -race-results "$RUNNER_TEMP/results/race-results.json" -results "$RUNNER_TEMP/results/test-results.json" -run-url "$RUN_URL"`,
		"fetch-depth: 0",
		"if: needs.suite.outputs.vet != 'success' || needs.race.outputs.race != 'success' || needs.suite.outputs.test != 'success'",
	)
	if n := strings.Count(wf, "continue-on-error: true"); n != 4 {
		t.Errorf("AC2: %d steps continue on error, want vet, the race run, the test run and fetching the results", n)
	}
	if strings.Contains(wf, "if: always() && steps.") || strings.Contains(section(t, wf, "  report:"), "if: always()") {
		t.Error("AC2: regression.yml reports a cancelled run to the issue")
	}
}

func TestAC1ReleaseRunsNoRaceDetectorButTestsEveryPackageBeforePublishing(t *testing.T) {
	wf := workflow(t, "release.yml")
	if strings.Contains(wf, "-race") {
		t.Error("AC1: release.yml runs the race detector")
	}
	if strings.Contains(wf, "regression.yml") {
		t.Error("AC1: release.yml calls the regression workflow, which runs the race detector")
	}
	test := section(t, wf, "  test:")
	requireAll(t, "AC1", "the test job", test,
		"needs: nightly",
		"ref: ${{ inputs.commit || github.sha }}",
		"run: go vet ./...",
		"run: go test -count=1 -timeout 35m ./...",
		"image: postgres:17-alpine",
		"SATELLE_TEST_POSTGRES_URL: postgres://postgres:release@localhost:5432/postgres?sslmode=disable",
	)
	if strings.Contains(test, "-short") || strings.Contains(test, "-run ") || strings.Contains(test, "-skip") {
		t.Error("AC1: the release shortens the suite")
	}
	out, err := exec.Command("go", "list", "../../...").Output()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(out), "github.com/orbelle/satelle/v2/integration\n") {
		t.Error("AC1: ./... does not hold the integration package")
	}
}

func TestAC3ReleasePublishesOnlyAfterAPassingRegressionRunOnTheCommit(t *testing.T) {
	wf := workflow(t, "release.yml")
	requireAll(t, "AC1", "the test job", section(t, wf, "  test:"), "ref: ${{ inputs.commit || github.sha }}", "go test -count=1")
	release := section(t, wf, "  release:")
	requireAll(t, "AC1", "the release job", release,
		"needs: [nightly, test]",
		"contents: write",
		`gh release create "$TAG" --target "$COMMIT"`,
	)
	if strings.Contains(release, "if:") {
		t.Error("AC1: the release job publishes without every job it needs passing")
	}
	if strings.Count(wf, "gh release create") != 1 {
		t.Error("AC1: release.yml publishes from more than the release job")
	}
	if strings.Contains(section(t, wf, "  nightly:")+section(t, wf, "  test:"), "contents: write") || strings.Contains(section(t, wf, "permissions:"), "write") {
		t.Error("AC1: only the release job may write contents")
	}
}

func TestAC2ReleaseChecksTheLatestNightlyRunBeforeAnyBuild(t *testing.T) {
	wf := workflow(t, "release.yml")
	jobs := section(t, wf, "jobs:")
	if !strings.HasPrefix(strings.TrimLeft(jobs, "\n"), "  nightly:") {
		t.Errorf("AC2: the nightly check is not the first job:\n%s", jobs)
	}
	nightly := section(t, wf, "  nightly:")
	requireAll(t, "AC2", "the nightly job", nightly,
		"actions: read",
		"notes: ${{ steps.latest.outputs.notes }}",
		"set -eu -o pipefail",
		`go run ./cmd/regression nightly | tee -a "$GITHUB_OUTPUT"`,
	)
	for _, build := range []string{"go build", "go test", "cmd/dist", "needs:"} {
		if strings.Contains(nightly, build) {
			t.Errorf("AC2: the nightly job runs %q", build)
		}
	}
	if !strings.Contains(section(t, wf, "  test:"), "needs: nightly") || !strings.Contains(section(t, wf, "  release:"), "needs: [nightly, test]") {
		t.Error("AC2: a job builds before the nightly check passes")
	}
}

func TestAC3ReleaseNotesCarryTheNightlyRun(t *testing.T) {
	release := section(t, workflow(t, "release.yml"), "  release:")
	requireAll(t, "AC3", "the release job", release, "NIGHTLY: ${{ needs.nightly.outputs.notes }}", "$NIGHTLY\" \\")
}

func TestAC4RegressionIsTheOnlyWorkflowRunningTheRaceDetectorDailyAndOnDispatch(t *testing.T) {
	entries, err := os.ReadDir(filepath.Join("..", "..", ".github", "workflows"))
	if err != nil {
		t.Fatal(err)
	}
	var racing []string
	for _, e := range entries {
		if strings.Contains(workflow(t, e.Name()), "-race") {
			racing = append(racing, e.Name())
		}
	}
	if len(racing) != 1 || racing[0] != "regression.yml" {
		t.Errorf("AC4: workflows running -race: %q, want only regression.yml", racing)
	}
	on := section(t, workflow(t, "regression.yml"), "on:")
	var triggers []string
	for _, line := range strings.Split(on, "\n") {
		if strings.HasPrefix(line, "  ") && !strings.HasPrefix(line, "   ") && strings.HasSuffix(strings.TrimSpace(line), ":") {
			triggers = append(triggers, strings.TrimSpace(line))
		}
	}
	if strings.Join(triggers, " ") != "schedule: workflow_dispatch:" {
		t.Errorf("AC4: regression.yml triggers %q, want schedule and workflow_dispatch", triggers)
	}
	if !regexp.MustCompile(`schedule:\n\s+- cron: '\d+ \d+ \* \* \*'`).MatchString(on) {
		t.Errorf("AC4: no daily schedule in:\n%s", on)
	}
}

func TestAC4RunDocSaysWhereTheFullSuiteRunsAndThatStoryGatesDoNot(t *testing.T) {
	doc := repoFile(t, "docs", "RUN.md")
	start := strings.Index(doc, "## Where the full suite runs\n")
	if start < 0 {
		t.Fatal("AC4: docs/RUN.md has no \"Where the full suite runs\" section")
	}
	text := doc[start:]
	if end := strings.Index(text[3:], "\n## "); end >= 0 {
		text = text[:end+3]
	}
	text = strings.Join(strings.Fields(text), " ")
	requireAll(t, "AC4", "docs/RUN.md", text,
		"`Regression` workflow (`.github/workflows/regression.yml`)",
		"`go vet ./...`, then `go test -race -count=1` over the concurrent packages, then `go test -count=1` over every other package and the integration package, with Postgres",
		"Story gates and the release train's gates do not run it",
		"once a night",
		"It is the only workflow that runs `go test -race`: a release never does",
		"Regression: the full suite fails on main",
		"A passing run closes it",
	)
	if !strings.Contains(strings.Join(strings.Fields(doc), " "), "A release never runs the race detector: `go test -race` runs once a day, in the nightly regression") {
		t.Error("AC4: Publish a release does not say a release never runs the race detector")
	}
}
