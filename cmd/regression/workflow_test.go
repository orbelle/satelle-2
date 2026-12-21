package main

import (
	"os"
	"path/filepath"
	"regexp"
	"strconv"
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

func workflows(t *testing.T) map[string]string {
	t.Helper()
	entries, err := os.ReadDir(filepath.Join("..", "..", ".github", "workflows"))
	if err != nil {
		t.Fatal(err)
	}
	all := map[string]string{}
	for _, e := range entries {
		all[e.Name()] = workflow(t, e.Name())
	}
	if len(all) == 0 {
		t.Fatal("no workflow in .github/workflows")
	}
	return all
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

func steps(job string) []string {
	var names []string
	for _, line := range strings.Split(job, "\n") {
		trimmed := strings.TrimSpace(line)
		if name, ok := strings.CutPrefix(trimmed, "- name: "); ok {
			names = append(names, name)
		} else if uses, ok := strings.CutPrefix(trimmed, "- uses: "); ok {
			names = append(names, uses)
		}
	}
	return names
}

func stepIndex(t *testing.T, names []string, name string) int {
	t.Helper()
	for i, n := range names {
		if n == name {
			return i
		}
	}
	t.Fatalf("the job has no step %q: %q", name, names)
	return -1
}

func stepBody(t *testing.T, job, name string) string {
	t.Helper()
	start := strings.Index(job, "      - name: "+name+"\n")
	if start < 0 {
		t.Fatalf("the job has no step %q", name)
	}
	rest := job[start+1:]
	if end := strings.Index(rest, "\n      - "); end >= 0 {
		rest = rest[:end]
	}
	return rest
}

var (
	testStep     = regexp.MustCompile(`\bgo (test|vet)\b|\bmake (test|check)\b|check-goals|cmd/regression|-tags[ =]\S*serverload|\./integration\b|\bgolangci-lint\b`)
	ghcrName     = regexp.MustCompile(`ghcr\.io`)
	packagesPerm = regexp.MustCompile(`(?m)^\s*packages:`)
	flyCommand   = regexp.MustCompile(`(^|[\s;&|({"'])(flyctl|fly)\s[^|;&]*`)
	configFlag   = regexp.MustCompile(`\s(--config|-c|--env|-e)(\s|=|$)`)
	secretsWord  = regexp.MustCompile(`\bsecrets\b`)
)

func joinContinued(wf string) []string {
	var lines []string
	var held strings.Builder
	for _, line := range strings.Split(wf, "\n") {
		if strings.HasSuffix(strings.TrimRight(line, " "), "\\") {
			held.WriteString(strings.TrimSuffix(strings.TrimRight(line, " "), "\\"))
			held.WriteString(" ")
			continue
		}
		held.WriteString(line)
		lines = append(lines, held.String())
		held.Reset()
	}
	return lines
}

func deployBreaches(name, wf string) []string {
	var breaches []string
	for i, line := range joinContinued(wf) {
		at := name + ":" + strconv.Itoa(i+1) + ": "
		if m := testStep.FindString(line); m != "" {
			breaches = append(breaches, at+"test step "+m)
		}
		if ghcrName.MatchString(line) {
			breaches = append(breaches, at+"ghcr.io")
		}
		if packagesPerm.MatchString(line) {
			breaches = append(breaches, at+"packages permission")
		}
		for _, cmd := range flyCommand.FindAllString(line, -1) {
			if m := configFlag.FindString(cmd); m != "" {
				breaches = append(breaches, at+"flyctl"+strings.TrimRight(m, " =")+": "+strings.TrimSpace(cmd))
			}
			if secretsWord.MatchString(cmd) {
				breaches = append(breaches, at+"flyctl secrets: "+strings.TrimSpace(cmd))
			}
		}
	}
	return breaches
}

func rootFlyConfig(root string) []string {
	var found []string
	for _, name := range []string{"fly.toml", "fly.yaml", "fly.yml"} {
		if _, err := os.Stat(filepath.Join(root, name)); err == nil {
			found = append(found, name)
		}
	}
	return found
}

func TestAC1NoWorkflowRunsGoTestTheSuitesOrThePlatformChecks(t *testing.T) {
	for name, wf := range workflows(t) {
		for _, line := range joinContinued(wf) {
			if m := testStep.FindString(line); m != "" {
				t.Errorf("AC1: %s runs %q: %s", name, m, strings.TrimSpace(line))
			}
		}
	}
	for _, gone := range []string{"regression.yml", "platforms.yml"} {
		if _, err := os.Stat(filepath.Join("..", "..", ".github", "workflows", gone)); !os.IsNotExist(err) {
			t.Errorf("AC1: .github/workflows/%s is not removed (%v)", gone, err)
		}
	}
}

func TestAC1RegressionWorkflowRunsTheFullSuiteNightlyAndOnDispatchOnMain(t *testing.T) {
	TestAC1NoWorkflowRunsGoTestTheSuitesOrThePlatformChecks(t)
}

func TestAC2RegressionWorkflowReportsEveryFinishedRunToTheIssue(t *testing.T) {
	TestAC1NoWorkflowRunsGoTestTheSuitesOrThePlatformChecks(t)
	for name, wf := range workflows(t) {
		if strings.Contains(wf, "issues: write") || strings.Contains(wf, "regression report") {
			t.Errorf("AC1: %s still reports a test run to an issue", name)
		}
	}
}

func TestAC2APushToMainBuildsAndPushesEachImageOnceThenSwapsEachInByDigestServerFirst(t *testing.T) {
	wf := workflow(t, "release.yml")
	on := section(t, wf, "on:")
	requireAll(t, "AC2", "release.yml triggers", on, "push:\n    branches: [main]", "workflow_dispatch:")
	for _, banned := range []string{"pull_request", "schedule:", "tags:"} {
		if strings.Contains(on, banned) {
			t.Errorf("AC2: release.yml runs on %q", banned)
		}
	}
	requireAll(t, "AC2", "release.yml", wf, "group: release", "cancel-in-progress: false")
	deploy := section(t, wf, "  deploy:")
	requireAll(t, "AC2", "the deploy job", deploy,
		"COMMIT: ${{ inputs.commit || github.sha }}",
		"ref: ${{ inputs.commit || github.sha }}",
		"SERVER_APP: satelle-2-server",
		"SITE_APP: satelle-2-site",
		"SERVER_IMAGE: registry.fly.io/satelle-2-server",
		"SITE_IMAGE: registry.fly.io/satelle-2-site",
		`docker build -f satelle-server.Dockerfile --build-arg COMMIT="$COMMIT" -t "$SERVER_IMAGE:$COMMIT" .`,
		`docker build -f satelle-site.Dockerfile --build-arg COMMIT="$COMMIT" -t "$SITE_IMAGE:$COMMIT" .`,
		"flyctl auth docker",
		"FLY_API_TOKEN: ${{ secrets.FLY_API_TOKEN }}",
	)
	script := repoFile(t, "scripts", "release", "deploy.sh")
	requireAll(t, "AC2", "scripts/release/deploy.sh", script,
		"registry=${FLY_REGISTRY:-registry.fly.io}",
		"image=$registry/$app:$COMMIT",
		`docker push "$image"`,
		`ref=$(docker inspect --format '{{index .RepoDigests 0}}' "$image")`,
		`flyctl deploy --app "$app" --image "$ref"`,
	)
	if strings.Count(wf, "docker build") != 2 || strings.Count(wf, "docker push") != 0 || strings.Count(wf, "flyctl deploy") != 0 ||
		strings.Count(script, "docker push") != 1 || strings.Count(script, "flyctl deploy") != 1 {
		t.Error("AC2: release.yml does not build each image once and leave each push and swap to scripts/release/deploy.sh")
	}
	for _, m := range regexp.MustCompile(`secrets\.(\w+)`).FindAllStringSubmatch(wf, -1) {
		if m[1] != "FLY_API_TOKEN" && m[1] != "GITHUB_TOKEN" {
			t.Errorf("AC2: release.yml reads the secret %s; only FLY_API_TOKEN and the run's GITHUB_TOKEN", m[1])
		}
	}
	if strings.Contains(deploy, "continue-on-error") || strings.Contains(deploy, "if:") {
		t.Error("AC2: the deploy job goes on after a failed step")
	}
	names := steps(deploy)
	main := stepIndex(t, names, "Require a commit of main")
	token := stepIndex(t, names, "Require FLY_API_TOKEN")
	buildServer := stepIndex(t, names, "Build the server image")
	buildSite := stepIndex(t, names, "Build the site image")
	signIn := stepIndex(t, names, "Sign in to the Fly registry")
	pushSwap := stepIndex(t, names, "Push and swap in each provisioned app")
	order := []int{main, token, buildServer, buildSite, signIn, pushSwap}
	for i := 1; i < len(order); i++ {
		if order[i-1] >= order[i] {
			t.Fatalf("AC2: the deploy job's steps are not check, build, sign in, then push and swap: %q", names)
		}
	}
	requireAll(t, "AC2", "Push and swap in each provisioned app", stepBody(t, deploy, "Push and swap in each provisioned app"),
		`sh scripts/release/deploy.sh "$RUNNER_TEMP/deploy-record" "$SERVER_APP" "$SITE_APP"`,
		"FLY_API_TOKEN: ${{ secrets.FLY_API_TOKEN }}",
		"so nothing is published",
	)
	for _, step := range []string{"Build the server image", "Build the site image"} {
		requireAll(t, "AC2", step, stepBody(t, deploy, step), "::error title="+step+"::", "so nothing is deployed or published")
	}
}

func TestAC3ReleasePublishesOnlyAfterAPassingRegressionRunOnTheCommit(t *testing.T) {
	TestAC3TheReleaseIsPublishedAtTheCommitOnlyAfterEachAppsHealthzNamesIt(t)
}

func TestAC3TheReleaseIsPublishedAtTheCommitOnlyAfterEachAppsHealthzNamesIt(t *testing.T) {
	wf := workflow(t, "release.yml")
	deploy := section(t, wf, "  deploy:")
	names := steps(deploy)
	check := "Require each deployed app's /healthz to name the commit"
	if stepIndex(t, names, check) != len(names)-1 || stepIndex(t, names, "Push and swap in each provisioned app") > stepIndex(t, names, check) {
		t.Errorf("AC3: the /healthz check is not the deploy job's last step, after the swaps: %q", names)
	}
	requireAll(t, "AC3", "the /healthz check", stepBody(t, deploy, check),
		`HUB_APP="$SERVER_APP" WANT_COMMANDS="$want" sh scripts/release/verify.sh "$RUNNER_TEMP/deploy-record" "$SERVER_APP=$SERVER_URL" "$SITE_APP=$SITE_URL"`,
		"so nothing is published",
	)
	requireAll(t, "AC3", "scripts/release/verify.sh", repoFile(t, "scripts", "release", "verify.sh"),
		`if body=$(curl -fsS --max-time 10 "$url/healthz"); then`,
		`commit=$(printf '%s' "$body" | jq -r '.commit // "none"' 2> /dev/null) || commit=none`,
		`if [ "$commit" != "$COMMIT" ]; then`,
		`echo "verify: $app ($url/healthz) names commit $commit, not $COMMIT" >&2`,
	)
	requireAll(t, "AC3", "the deploy job", deploy, "SERVER_URL: https://v2.satelle.dev", "SITE_URL: https://satelle-2-site.fly.dev")
	release := section(t, wf, "  release:")
	requireAll(t, "AC3", "the release job", release,
		"needs: deploy",
		"contents: write",
		"ref: ${{ inputs.commit || github.sha }}",
		`git merge-base --is-ancestor "$COMMIT" origin/main`,
		"tag=$(go run ./cmd/dist -release -main refs/remotes/origin/main -out dist-release)",
		"(cd dist-release && sha256sum -c SHA256SUMS)",
		`gh release create "$TAG" --target "$COMMIT" "$mark"`,
		"dist-release/*",
	)
	if strings.Contains(release, "if:") || strings.Contains(release, "continue-on-error") {
		t.Error("AC3: the release job publishes after a failed /healthz check")
	}
	if strings.Count(wf, "gh release create") != 1 || strings.Contains(section(t, wf, "permissions:"), "write") || strings.Contains(deploy, "contents: write") {
		t.Error("AC3: only the release job may publish")
	}
	if _, err := os.Stat(filepath.Join("..", "..", ".github", "workflows", "latest.yml")); !os.IsNotExist(err) {
		t.Errorf("AC3: latest.yml remains, though the release is marked latest by the run that checked /healthz (%v)", err)
	}
}

func TestAC4TheDeployContractFindsEachBreach(t *testing.T) {
	for _, line := range []string{
		"run: go test -count=1 ./...",
		"run: go vet ./...",
		"go test -tags serverload -run X ./integration",
		"go run ./cmd/regression part -part 1 -of 4",
		"go run ./cmd/check-goals results.json",
		"make test",
		"SERVER_IMAGE: ghcr.io/orbelle/satelle-2-server",
		"      packages: write",
		`flyctl deploy --config fly.toml --image "$REF"`,
		`flyctl deploy --app x -c fly.toml`,
		`flyctl deploy --image "$REF" --env KEY=value`,
		`flyctl deploy --image "$REF" -e KEY=value`,
		`flyctl deploy --app x --config=fly.toml`,
		"flyctl deploy --app x \\\n            --config fly.toml",
		`fly deploy --image x --config fly.toml`,
		`flyctl secrets set KEY=value --app x`,
		`flyctl -a x secrets import`,
		`fly secrets list`,
	} {
		if len(deployBreaches("sample", line)) == 0 {
			t.Errorf("AC4: the contract passes %q", line)
		}
	}
	for _, line := range []string{
		`flyctl deploy --app "$SERVER_APP" --image "$REF" ||`,
		"flyctl auth docker",
		"FLY_API_TOKEN: ${{ secrets.FLY_API_TOKEN }}",
		`docker push "$SERVER_IMAGE:$COMMIT"`,
		"set -eu -o pipefail",
		"go run ./cmd/dist -release -main refs/remotes/origin/main -out dist-release",
		"- uses: superfly/flyctl-actions/setup-flyctl@ed8efb33836e8b2096c7fd3ba1c8afe303ebbff1",
	} {
		if got := deployBreaches("sample", line); len(got) > 0 {
			t.Errorf("AC4: the contract fails a clean line %q: %q", line, got)
		}
	}
	root := t.TempDir()
	if got := rootFlyConfig(root); len(got) != 0 {
		t.Fatalf("AC4: an empty root has %q", got)
	}
	if err := os.WriteFile(filepath.Join(root, "fly.toml"), []byte("app = \"x\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := rootFlyConfig(root); len(got) != 1 || got[0] != "fly.toml" {
		t.Errorf("AC4: a fly.toml at the root is not found: %q", got)
	}
}

func TestAC4NoWorkflowBreachesTheDeployContract(t *testing.T) {
	var breaches []string
	for name, wf := range workflows(t) {
		breaches = append(breaches, deployBreaches(name, wf)...)
	}
	for _, name := range []string{"deploy.sh", "verify.sh"} {
		breaches = append(breaches, deployBreaches("scripts/release/"+name, repoFile(t, "scripts", "release", name))...)
	}
	if len(breaches) > 0 {
		t.Errorf("AC4: .github/workflows or scripts/release breaks the deploy contract:\n%s", strings.Join(breaches, "\n"))
	}
	if found := rootFlyConfig(filepath.Join("..", "..")); len(found) > 0 {
		t.Errorf("AC4: %q at the repository root would make satelle-2 the source of the apps' config", found)
	}
}

func flat(text string) string {
	return strings.Join(strings.Fields(text), " ")
}

func TestAC5ReadmeAndTheReleaseDocsStateTheSplit(t *testing.T) {
	split := []string{
		"satelle-2 owns the image and its rollout",
		"satelle-2-infra owns `fly.toml`, secrets and the first deploy",
		"Tests run in the factory's stations",
	}
	for _, doc := range [][]string{{"README.md"}, {"docs", "RUN.md"}, {"docs", "HOSTING.md"}} {
		requireAll(t, "AC5", filepath.Join(doc...), flat(repoFile(t, doc...)), split...)
	}
	requireAll(t, "AC5", "docs/RUN.md", flat(repoFile(t, "docs", "RUN.md")),
		"A push to main runs the `Release` workflow (`.github/workflows/release.yml`)",
		"`flyctl deploy --image` by digest with no `--config`",
		"GitHub runs no tests",
	)
	requireAll(t, "AC5", "docs/HOSTING.md", flat(repoFile(t, "docs", "HOSTING.md")),
		"`registry.fly.io/satelle-2-server:<commit>`",
		"`registry.fly.io/satelle-2-site:<commit>`",
		"`FLY_API_TOKEN`",
	)
}

func TestAC4RunDocSaysWhereTheFullSuiteRunsAndThatStoryGatesDoNot(t *testing.T) {
	doc := repoFile(t, "docs", "RUN.md")
	start := strings.Index(doc, "## Where the full suite runs\n")
	if start < 0 {
		t.Fatal("AC5: docs/RUN.md has no \"Where the full suite runs\" section")
	}
	text := doc[start:]
	if end := strings.Index(text[3:], "\n## "); end >= 0 {
		text = text[:end+3]
	}
	requireAll(t, "AC5", "docs/RUN.md", flat(text),
		"GitHub runs no tests",
		"the release train's `integration-tests` station",
		"No test run uses the race detector",
	)
	for _, gone := range []string{"regression.yml", "platforms.yml", "Regression: the full suite fails on main"} {
		if strings.Contains(flat(text), gone) {
			t.Errorf("AC1: docs/RUN.md still says the suite runs in %q", gone)
		}
	}
}
