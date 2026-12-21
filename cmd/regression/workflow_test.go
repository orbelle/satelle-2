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
		`go test -count=1 -timeout 15m -json "${part[@]}"`,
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
	requireAll(t, "AC2", "regression.yml", wf, "issues: write", "actions: read")
	report := section(t, wf, "  report:")
	requireAll(t, "AC2", "the report job", report,
		"needs: [commit, vet, suite]",
		"if: ${{ !cancelled() && needs.vet.result != 'skipped' && needs.suite.result != 'skipped' }}",
		"pattern: regression-part-*",
		`cat "$RUNNER_TEMP"/parts/test-results-*.json > "$RUNNER_TEMP/test-results.json"`,
		"VET: ${{ needs.vet.result }}",
		"TEST: ${{ needs.suite.result }}",
		`go run ./cmd/regression report -commit "$COMMIT" -vet "$VET" -test "$TEST" -results "$RUNNER_TEMP/test-results.json" -run-url "$RUN_URL"`,
		"fetch-depth: 0",
		"if: needs.vet.result != 'success' || needs.suite.result != 'success'",
	)
	if strings.Contains(wf, "if: always() && needs.") || strings.Contains(report, "if: always()") {
		t.Error("AC2: regression.yml reports a cancelled run to the issue")
	}
	for _, job := range []string{"  vet:", "  suite:"} {
		if strings.Contains(section(t, wf, job), "continue-on-error") {
			t.Errorf("AC2: the %s job passes when its step fails, so the report reads success", strings.TrimSpace(job))
		}
	}
}

func TestAC1ReleaseRunsNoRaceDetectorButTestsEveryPackageBeforePublishing(t *testing.T) {
	wf := workflow(t, "release-checks.yml")
	for _, name := range []string{"release.yml", "release-checks.yml"} {
		if other := workflow(t, name); strings.Contains(other, "-race") || strings.Contains(other, "regression.yml") {
			t.Errorf("AC1: %s runs the race detector or calls the regression workflow", name)
		}
	}
	test := section(t, wf, "  test:")
	requireAll(t, "AC1", "the test job", test,
		"needs: nightly",
		"ref: ${{ github.event.pull_request.head.sha }}",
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
	checks := workflow(t, "release-checks.yml")
	requireAll(t, "AC1", "the test job", section(t, checks, "  test:"), "ref: ${{ github.event.pull_request.head.sha }}", "go test -count=1")
	wf := workflow(t, "release.yml")
	release := section(t, wf, "  release:")
	requireAll(t, "AC1", "the release job", release,
		"gh run list --workflow release-checks.yml --commit \"$HEAD\" --event pull_request --status success",
		"contents: write",
		`gh release create "$TAG" --target "$COMMIT"`,
	)
	if strings.Contains(release, "if:") {
		t.Error("AC1: the release job publishes without every job it needs passing")
	}
	if strings.Count(wf, "gh release create") != 1 {
		t.Error("AC1: release.yml publishes from more than the release job")
	}
	if strings.Contains(checks, "contents: write") || strings.Contains(section(t, wf, "permissions:"), "write") {
		t.Error("AC1: only the release job may write contents")
	}
}

func TestAC2ReleaseChecksTheLatestNightlyRunBeforeAnyBuild(t *testing.T) {
	wf := workflow(t, "release-checks.yml")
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
	if !strings.Contains(section(t, wf, "  test:"), "needs: nightly") || !strings.Contains(section(t, wf, "  load:"), "needs: nightly") ||
		!strings.Contains(section(t, wf, "  images:"), "needs: [nightly, test, load]") {
		t.Error("AC2: a job builds before the nightly check passes")
	}
}

func TestAC3ReleaseNotesCarryTheNightlyRun(t *testing.T) {
	requireAll(t, "AC3", "the record step", stepBody(t, section(t, workflow(t, "release-checks.yml"), "  images:"), "Record what Release promotes"),
		"NIGHTLY: ${{ needs.nightly.outputs.notes }}", `printf '%s\n' "$NIGHTLY" > release-record/nightly.txt`)
	release := section(t, workflow(t, "release.yml"), "  release:")
	requireAll(t, "AC3", "the release job", release, "NIGHTLY=$(cat release-record/nightly.txt)", "$NIGHTLY\" \\")
}

func TestAC4RegressionRunsDailyAndOnDispatch(t *testing.T) {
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
		"`go vet ./...` and `go test -count=1 ./...` with Postgres",
		"Story gates and the release train's gates do not run it",
		"once a night",
		"once and without the race detector, which no test run uses",
		"Regression: the full suite fails on main",
		"A passing run closes it",
	)
	if !strings.Contains(strings.Join(strings.Fields(doc), " "), "No test run uses the race detector. The full suite runs once a day in the nightly regression") {
		t.Error("AC4: Publish a release does not say no test run uses the race detector")
	}
}

const serverLoadRun = "go test -tags serverload -count=1 -timeout 45m -run '^TestAC1AC2AC4ServerLoadAtProductionScale$' ./integration"

func TestAC3ReleaseRunsTheServerLoadTestOnceOnItsCommitAndAFailureBlocksIt(t *testing.T) {
	wf := workflow(t, "release-checks.yml")
	load := section(t, wf, "  load:")
	requireAll(t, "AC3", "the load job", load,
		"needs: nightly",
		"ref: ${{ github.event.pull_request.head.sha }}",
		serverLoadRun,
		"|| status=$?",
		`exit "$status"`,
		`jq -r '.breaches[] | "::error title=Server load limit broken::" + .' "$SERVER_LOAD_RECORD"`,
	)
	if strings.Count(wf, "-tags serverload") != 1 || strings.Count(load, "go test") != 1 {
		t.Error("AC3: the server load test does not run exactly once in release-checks.yml")
	}
	for _, other := range []string{"  nightly:", "  test:", "  images:"} {
		if strings.Contains(section(t, wf, other), "serverload") {
			t.Errorf("AC3: the %s job runs the server load test too", strings.TrimSpace(other))
		}
	}
	if strings.Contains(load, "continue-on-error") || strings.Contains(section(t, wf, "  images:"), "if:") {
		t.Error("AC3: the images are pushed after a failed load test")
	}
	if !strings.Contains(section(t, wf, "  images:"), "needs: [nightly, test, load]") {
		t.Error("AC3: the images job does not wait for the load test")
	}
	for _, name := range []string{"regression.yml", "platforms.yml", "release.yml"} {
		if strings.Contains(workflow(t, name), "serverload") {
			t.Errorf("AC3: %s runs the server load test, which runs once per release", name)
		}
	}
	src := repoFile(t, "integration", "server_load_test.go")
	if !strings.HasPrefix(src, "//go:build serverload\n") || !strings.Contains(src, "func TestAC1AC2AC4ServerLoadAtProductionScale(t *testing.T)") ||
		!strings.Contains(src, "serverload.Production") || !strings.Contains(src, "t.Errorf(\"%s\", breach)") {
		t.Error("AC3: integration/server_load_test.go is not the build-tagged production-scale test that fails on each breach")
	}
}

func TestAC4ReleaseRecordsTheServerLoadNumbersBesideIt(t *testing.T) {
	checks := workflow(t, "release-checks.yml")
	requireAll(t, "AC4", "the load job", section(t, checks, "  load:"),
		"record: ${{ steps.load.outputs.record }}",
		"SERVER_LOAD_RECORD: ${{ runner.temp }}/server-load.json",
		`echo "record=$(jq -c . "$SERVER_LOAD_RECORD")" >> "$GITHUB_OUTPUT"`,
	)
	requireAll(t, "AC4", "the images job", section(t, checks, "  images:"),
		"LOAD: ${{ needs.load.outputs.record }}",
		`printf '%s\n' "$LOAD" | jq . > release-record/server-load.json`,
	)
	requireAll(t, "AC4", "the release job", section(t, workflow(t, "release.yml"), "  release:"),
		"cp release-record/server-load.json server-load.json",
		"LOAD_NOTES=$(jq -r .notes server-load.json)",
		"$LOAD_NOTES The full record is server-load.json.",
		"dist-release/* server-load.json",
	)
	doc := strings.Join(strings.Fields(repoFile(t, "docs", "RUN.md")), " ")
	requireAll(t, "AC4", "docs/RUN.md", doc,
		"## Server load test",
		serverLoadRun,
		"`server-load.json`",
		"p50, p95 and slowest request",
		"memory peak",
	)
}
