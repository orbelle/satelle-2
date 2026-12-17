package main

import (
	"os"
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
	requireAll(t, "AC1", "regression.yml triggers", on, "workflow_dispatch:", "workflow_call:", "commit:", "type: string")
	for _, banned := range []string{"push:", "pull_request"} {
		if strings.Contains(on, banned) {
			t.Errorf("AC1: regression.yml runs on %q, on the story path", banned)
		}
	}
	requireAll(t, "AC1", "regression.yml", wf,
		`git merge-base --is-ancestor "$COMMIT" origin/main`,
		"COMMIT: ${{ inputs.commit || github.sha }}",
		"ref: ${{ inputs.commit || github.sha }}",
		"run: go vet ./...",
		"go test -race -count=1 -timeout 55m -json ./...",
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
		"if: ${{ !cancelled() && steps.vet.outcome != 'skipped' && steps.test.outcome != 'skipped' }}",
		"VET: ${{ steps.vet.outcome }}",
		"TEST: ${{ steps.test.outcome }}",
		`go run ./cmd/regression report -commit "$COMMIT" -vet "$VET" -test "$TEST" -results "$RUNNER_TEMP/test-results.json" -run-url "$RUN_URL"`,
		"fetch-depth: 0",
		"if: steps.vet.outcome != 'success' || steps.test.outcome != 'success'",
	)
	if n := strings.Count(wf, "continue-on-error: true"); n != 2 {
		t.Errorf("AC2: %d steps continue on error, want vet and test", n)
	}
	if strings.Contains(wf, "if: always() && steps.") {
		t.Error("AC2: regression.yml reports a cancelled run to the issue")
	}
}

func TestAC3ReleasePublishesOnlyAfterAPassingRegressionRunOnTheCommit(t *testing.T) {
	wf := workflow(t, "release.yml")
	verify := section(t, wf, "  verify:")
	requireAll(t, "AC3", "the verify job", verify,
		"actions: read",
		"passed: ${{ steps.find.outputs.passed }}",
		"set -eu -o pipefail",
		"COMMIT: ${{ inputs.commit || github.sha }}",
		`go run ./cmd/regression passed -commit "$COMMIT" | tee -a "$GITHUB_OUTPUT"`,
	)
	regression := section(t, wf, "  regression:")
	requireAll(t, "AC3", "the regression job", regression,
		"needs: verify",
		"if: needs.verify.outputs.passed != 'true'",
		"uses: ./.github/workflows/regression.yml",
		"issues: write",
		"commit: ${{ inputs.commit || github.sha }}",
	)
	release := section(t, wf, "  release:")
	requireAll(t, "AC3", "the release job", release,
		"needs: [verify, regression]",
		"if: ${{ !cancelled() && needs.verify.result == 'success' && (needs.verify.outputs.passed == 'true' || needs.regression.result == 'success') }}",
		"contents: write",
		`gh release create "$TAG" --target "$COMMIT"`,
	)
	if strings.Contains(verify+regression, "contents: write") || strings.Contains(section(t, wf, "permissions:"), "write") {
		t.Error("AC3: only the release job may write contents")
	}
	if strings.Contains(wf, "go test") {
		t.Error("AC3: release.yml runs the suite itself instead of the regression workflow")
	}
	if strings.Count(wf, "gh release create") != 1 {
		t.Error("AC3: release.yml publishes from more than the release job")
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
		"`go vet ./...` and `go test -race -count=1 ./...` with Postgres",
		"Story gates and the release train's gates do not run it",
		"once a night",
		"before a release publishes",
		"Regression: the full suite fails on main",
		"A passing run closes it",
	)
	if !strings.Contains(strings.Join(strings.Fields(doc), " "), "A release publishes only a commit the full regression suite passed on") {
		t.Error("AC4: Publish a release does not say a release needs a passing regression run")
	}
}
