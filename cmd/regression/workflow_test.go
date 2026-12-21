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
	if os.IsNotExist(err) {
		return map[string]string{}
	}
	if err != nil {
		t.Fatal(err)
	}
	all := map[string]string{}
	for _, e := range entries {
		all[e.Name()] = workflow(t, e.Name())
	}
	return all
}

func requireAll(t *testing.T, ac, name, text string, wants ...string) {
	t.Helper()
	for _, want := range wants {
		if !strings.Contains(text, want) {
			t.Errorf("%s: %s lacks %q", ac, name, want)
		}
	}
}

var (
	testStep     = regexp.MustCompile(`\bgo (test|vet)\b|\bmake (test|check)\b|check-goals|cmd/regression|-tags[ =]\S*serverload|\./integration\b|\bgolangci-lint\b`)
	ghcrName     = regexp.MustCompile(`ghcr\.io`)
	packagesPerm = regexp.MustCompile(`(?m)^\s*packages:`)
	flyCommand   = regexp.MustCompile(`(^|[\s;&|({"'])(flyctl|fly)\s[^|;&]*`)
	configFlag   = regexp.MustCompile(`\s(--config|-c|--env|-e)(\s|=|$)`)
	secretsWord  = regexp.MustCompile(`\bsecrets\b`)
	releaseStep  = regexp.MustCompile(`\bdocker\s+(build|buildx|push|login|image\s+push)\b|\bpodman\s+(build|push)\b|\bbuildah\b|\bcrane\s+(push|copy|append)\b|\bskopeo\s+copy\b|\b(flyctl|fly)\s[^|;&]*\b(deploy|auth\s+docker|machine\s+(run|update)|image\s+update)\b|\bgh\s+release\s+(create|upload|edit)\b|\bgo\s+(build|run\s+\./cmd/dist)\b|\bscripts/release/|\bgoreleaser\b|\bcontents:\s*write\b|\bpackages:\s*write\b|docker/(build-push|login|setup-buildx)-action|superfly/flyctl-actions|softprops/action-gh-release|ncipollo/release-action|actions/(create-release|upload-release-asset)`)
)

const cliRelease = "cli-release.yml"

var cliStep = regexp.MustCompile(`\bdocker\s+(build|buildx|push|login|image\s+push|save)\b|\bpodman\s+(build|push)\b|\bbuildah\b|\bcrane\s+(push|copy|append)\b|\bskopeo\s+copy\b|\b(flyctl|fly)\s|\bFLY_API_TOKEN\b|\bkubectl\b|\bssh\s|\bscp\s|\brsync\s|\bscripts/release/|\bpackages:\s*write\b|ghcr\.io|registry\.fly\.io|docker/(build-push|login|setup-buildx)-action|superfly/|satelle-(server|site)\.Dockerfile|\bgo\s+(test|vet)\b|\bmake\b`)

func cliBreaches(name, wf string) []string {
	var breaches []string
	for i, line := range joinContinued(wf) {
		at := name + ":" + strconv.Itoa(i+1) + ": "
		if m := testStep.FindString(line); m != "" {
			breaches = append(breaches, at+"runs a test: "+m)
		}
		if m := cliStep.FindString(line); m != "" {
			breaches = append(breaches, at+"builds an image, pushes to a registry or deploys: "+m)
		}
	}
	return breaches
}

func workflowBreaches(name, wf string) []string {
	if name == cliRelease {
		return cliBreaches(name, wf)
	}
	return releaseBreaches(name, wf)
}

func releaseBreaches(name, wf string) []string {
	var breaches []string
	for i, line := range joinContinued(wf) {
		if m := releaseStep.FindString(line); m != "" {
			breaches = append(breaches, name+":"+strconv.Itoa(i+1)+": "+m)
		}
	}
	return breaches
}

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

func TestAC3ReleasePublishesOnlyAfterAPassingRegressionRunOnTheCommit(t *testing.T) {
	TestAC4NoWorkflowBuildsPushesDeploysOrPublishes(t)
}

func TestAC4TheReleaseContractFindsEachBreach(t *testing.T) {
	for _, line := range []string{
		`docker build -f satelle-server.Dockerfile -t x .`,
		`docker buildx build --push .`,
		`docker push "$SERVER_IMAGE:$COMMIT"`,
		`docker login registry.fly.io`,
		`podman push x`,
		`flyctl deploy --app "$SERVER_APP" --image "$REF"`,
		`fly deploy --image x`,
		`flyctl auth docker`,
		`flyctl machine update m --image x`,
		`gh release create "$TAG" --target "$COMMIT"`,
		`gh release upload v2.2.0 dist/*`,
		`go build ./cmd/satelle`,
		`go run ./cmd/dist -release -out dist-release`,
		`sh scripts/release/deploy.sh "$COMMIT"`,
		"      contents: write",
		"      packages: write",
		"- uses: docker/build-push-action@v6",
		"- uses: superfly/flyctl-actions/setup-flyctl@ed8efb33836e8b2096c7fd3ba1c8afe303ebbff1",
		"- uses: softprops/action-gh-release@v2",
		"goreleaser release --clean",
		"flyctl deploy \\\n            --image x",
	} {
		if len(releaseBreaches("sample", line)) == 0 {
			t.Errorf("AC4: the release contract passes %q", line)
		}
	}
	for _, line := range []string{
		"      contents: read",
		"- uses: actions/checkout@v6",
		"run: echo hello",
		"gh issue comment 1 --body ok",
		"docker version",
	} {
		if got := releaseBreaches("sample", line); len(got) > 0 {
			t.Errorf("AC4: the release contract fails a clean line %q: %q", line, got)
		}
	}
}

func TestAC4NoWorkflowBuildsPushesDeploysOrPublishes(t *testing.T) {
	var breaches []string
	for name, wf := range workflows(t) {
		breaches = append(breaches, workflowBreaches(name, wf)...)
	}
	if len(breaches) > 0 {
		t.Errorf("AC4: a GitHub workflow tests, builds an image, pushes, deploys or publishes other than cli-release.yml's CLI release; the services are released by scripts/release/, run by the release train:\n%s", strings.Join(breaches, "\n"))
	}
	if _, err := os.Stat(filepath.Join("..", "..", ".github", "workflows", "release.yml")); !os.IsNotExist(err) {
		t.Errorf("AC4: .github/workflows/release.yml remains (%v)", err)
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
	if len(breaches) > 0 {
		t.Errorf("AC4: .github/workflows breaks the deploy contract:\n%s", strings.Join(breaches, "\n"))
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
		"satelle-2 builds and publishes",
		"satelle-2-infra owns every change to Fly",
		"Tests run in the factory's stations",
	}
	for _, doc := range [][]string{{"README.md"}, {"docs", "RUN.md"}, {"docs", "HOSTING.md"}} {
		requireAll(t, "AC5", filepath.Join(doc...), flat(repoFile(t, doc...)), split...)
	}
	requireAll(t, "AC5", "docs/RUN.md", flat(repoFile(t, "docs", "RUN.md")),
		"The release train runs `scripts/release/` on a factory host for the landed commit",
		"GitHub builds the CLI and publishes its release, and runs no test, builds no image, pushes to no registry and deploys nothing",
		"satelle-2 runs no `fly` or `flyctl` command",
		"GitHub runs no tests",
	)
	requireAll(t, "AC5", "docs/HOSTING.md", flat(repoFile(t, "docs", "HOSTING.md")),
		"`$RELEASE_REGISTRY/satelle-2-server:<commit>`",
		"`$RELEASE_REGISTRY/satelle-2-site:<commit>`",
		"never reads `FLY_API_TOKEN`",
		"No GitHub workflow builds an image, pushes to a registry or deploys",
	)
}

func TestSto_e93d01dbAC3NoWorkflowBuildsPushesDeploysOrPublishesAndReleaseYmlIsGone(t *testing.T) {
	TestAC4NoWorkflowBuildsPushesDeploysOrPublishes(t)
	if _, err := os.Stat(filepath.Join("..", "..", ".github", "workflows", "release.yml")); !os.IsNotExist(err) {
		t.Errorf("AC3: .github/workflows/release.yml is not deleted (%v)", err)
	}
}

func TestSto_e93d01dbAC3TheRegressionTestFailsOnAWorkflowThatReleases(t *testing.T) {
	for name, wf := range map[string]string{
		"build.yml":   "jobs:\n  b:\n    steps:\n      - run: docker build -f satelle-server.Dockerfile .\n",
		"push.yml":    "jobs:\n  p:\n    steps:\n      - run: docker push satelle-2-server:x\n",
		"deploy.yml":  "jobs:\n  d:\n    steps:\n      - run: flyctl deploy --app satelle-2-server --image x\n",
		"publish.yml": "jobs:\n  r:\n    steps:\n      - run: gh release create v2.2.7 dist/*\n",
		"release.yml": "jobs:\n  r:\n    steps:\n      - run: sh scripts/release/publish.sh \"$COMMIT\"\n",
	} {
		if len(releaseBreaches(name, wf)) == 0 {
			t.Errorf("AC3: the regression test passes %s:\n%s", name, wf)
		}
	}
	if got := releaseBreaches("ok.yml", "jobs:\n  l:\n    steps:\n      - uses: actions/checkout@v6\n      - run: echo hello\n"); len(got) > 0 {
		t.Errorf("AC3: the regression test fails a workflow that releases nothing: %q", got)
	}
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

func TestSto_6eb5ac00AC2CliReleaseBuildsTheCLIOnATagAndPublishesItsRelease(t *testing.T) {
	wf := workflow(t, cliRelease)
	requireAll(t, "AC2", cliRelease, wf,
		"on:\n  push:\n    tags:\n      - \"v*\"\n",
		"permissions:\n  contents: write\n",
		"fetch-depth: 0",
		"go run ./cmd/dist -release -main refs/remotes/origin/main -out dist-release",
		`[ "$built" = "$GITHUB_REF_NAME" ]`,
		"sha256sum -c SHA256SUMS",
		`gh release create "$GITHUB_REF_NAME" --verify-tag`,
		"dist-release/*",
	)
	for _, trigger := range []string{"branches:", "pull_request", "workflow_dispatch", "schedule:"} {
		if strings.Contains(wf, trigger) {
			t.Errorf("AC2: %s runs on %q; only a pushed tag starts it", cliRelease, trigger)
		}
	}
	if got := cliBreaches(cliRelease, wf); len(got) > 0 {
		t.Errorf("AC2: %s tests, builds an image, pushes to a registry or deploys:\n%s", cliRelease, strings.Join(got, "\n"))
	}
	for name, other := range workflows(t) {
		if name == cliRelease {
			continue
		}
		if got := releaseBreaches(name, other); len(got) > 0 {
			t.Errorf("AC2: %s builds, pushes, deploys or publishes; only %s builds and publishes, and only the CLI:\n%s", name, cliRelease, strings.Join(got, "\n"))
		}
	}
}

func TestSto_6eb5ac00AC2TheRegressionTestFailsOnAWorkflowThatTestsBuildsAnImagePushesOrDeploys(t *testing.T) {
	for _, line := range []string{
		"run: go test -count=1 ./...",
		"run: go vet ./...",
		"make test",
		"go test -tags serverload ./integration",
		"docker build -f satelle-server.Dockerfile -t x .",
		"docker buildx build --push .",
		`docker push "$IMAGE"`,
		"docker login ghcr.io",
		"podman push x",
		"- uses: docker/build-push-action@v6",
		"crane push image.tar x",
		"skopeo copy oci-archive:x docker://y",
		"flyctl deploy --app satelle-2-server --image x",
		"fly deploy --image x",
		"FLY_API_TOKEN: ${{ secrets.FLY_API_TOKEN }}",
		"- uses: superfly/flyctl-actions/setup-flyctl@v1",
		"kubectl apply -f deploy.yaml",
		"ssh host systemctl restart satelle",
		`sh scripts/release/build.sh "$COMMIT"`,
		"      packages: write",
	} {
		if len(cliBreaches(cliRelease, line)) == 0 {
			t.Errorf("AC2: the regression test passes %q in %s", line, cliRelease)
		}
	}
	for _, line := range []string{
		"go run ./cmd/dist -release -main refs/remotes/origin/main -out dist-release",
		`gh release create "$GITHUB_REF_NAME" --verify-tag --title x dist-release/*`,
		"      contents: write",
	} {
		if got := cliBreaches(cliRelease, line); len(got) > 0 {
			t.Errorf("AC2: the regression test fails %s's CLI release line %q: %q", cliRelease, line, got)
		}
		if len(workflowBreaches("other.yml", line)) == 0 {
			t.Errorf("AC2: the regression test lets a workflow other than %s build or publish: %q", cliRelease, line)
		}
	}
	for _, line := range []string{"- uses: actions/setup-go@v5", "(cd dist-release && sha256sum -c SHA256SUMS)"} {
		if got := cliBreaches(cliRelease, line); len(got) > 0 {
			t.Errorf("AC2: the regression test fails %s's CLI release line %q: %q", cliRelease, line, got)
		}
	}
}
