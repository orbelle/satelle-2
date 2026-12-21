package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/hub"
)

const (
	serverImage = `ghcr.io/orbelle/satelle-2-server`
	siteImage   = `ghcr.io/orbelle/satelle-2-site`
)

var flyWord = regexp.MustCompile(`(?i)\bfly(ctl)?\b|\bFLY_[A-Z_]*|registry\.fly\.io|\.fly\.dev|superfly/|fly-force-instance-id|\bflyctl\b`)

var machineCheck = regexp.MustCompile(`(?i)\bmachines?\b|\bmounts\b|config\.guest|validate-release|\s-a\s+satelle-2-|--app\b`)

func infraBreaches(name, wf string) []string {
	var breaches []string
	for i, line := range strings.Split(wf, "\n") {
		for _, re := range []*regexp.Regexp{flyWord, machineCheck} {
			if m := re.FindString(line); m != "" {
				breaches = append(breaches, name+":"+strconv.Itoa(i+1)+": "+m)
			}
		}
	}
	return breaches
}

func steps(t *testing.T, job string) []string {
	t.Helper()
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

func TestAC1NoWorkflowNamesFlyATokenAFlyAppOrChecksAMachine(t *testing.T) {
	dir := filepath.Join("..", "..", ".github", "workflows")
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var breaches []string
	for _, e := range entries {
		breaches = append(breaches, infraBreaches(e.Name(), workflow(t, e.Name()))...)
	}
	if len(breaches) > 0 {
		t.Errorf("AC1: .github/workflows names Fly or checks a machine:\n%s", strings.Join(breaches, "\n"))
	}
	if strings.Contains(workflow(t, "release.yml"), "\n  deploy:\n") {
		t.Error("AC1: release.yml still has a deploy job")
	}
}

func TestAC1TheCheckFindsEachFlyNameAndMachineCheck(t *testing.T) {
	for _, line := range []string{
		`FLY_API_TOKEN: ${{ secrets.FLY_API_TOKEN }}`,
		`FLY_SITE_API_TOKEN: ${{ secrets.FLY_SITE_API_TOKEN }}`,
		`- uses: superfly/flyctl-actions/setup-flyctl@ed8efb33836e8b2096c7fd3ba1c8afe303ebbff1`,
		`/usr/local/bin/flyctl deploy --image x`,
		`fly deploy --image x`,
		`docker push "registry.fly.io/satelle-2-server:$COMMIT"`,
		`go run ./cmd/validate-release -url https://satelle-2-site.fly.dev -commit "$COMMIT"`,
		`tool apps list -a satelle-2-server`,
		`tool status --app satelle-2-site`,
		`MACHINES: '[.[] | {id, size: .config.guest}]'`,
		`echo "size, env and mounts changed"`,
		`curl -H "Fly-Force-Instance-Id: $m" https://v2.satelle.dev/healthz`,
	} {
		if len(infraBreaches("sample", line)) == 0 {
			t.Errorf("AC1: the check passes %q", line)
		}
	}
	for _, line := range []string{
		`docker push "` + serverImage + `:$COMMIT"`,
		`curl -fsS --max-time 10 https://v2.satelle.dev/healthz | jq -r '.commit // "none"'`,
		`go test -count=1 -run '^(TestLinkCheck|TestPageRenderCheck)$' -v ./site`,
		`gh release edit "$TAG" --latest`,
	} {
		if got := infraBreaches("sample", line); len(got) > 0 {
			t.Errorf("AC1: the check fails a clean line %q: %q", line, got)
		}
	}
}

func TestAC2ThePullRequestBuildsAndPushesTheServerAndSiteImagesFromItsHeadToTheRegistryInfraPullsFrom(t *testing.T) {
	wf := workflow(t, "release-checks.yml")
	images := section(t, wf, "  images:")
	requireAll(t, "AC2", "the images job", images,
		"needs: [nightly, test, load]",
		"packages: write",
		"HEAD: ${{ github.event.pull_request.head.sha }}",
		"ref: ${{ github.event.pull_request.head.sha }}",
		"SERVER_IMAGE: "+serverImage,
		"SITE_IMAGE: "+siteImage,
		`docker build -f satelle-server.Dockerfile --build-arg COMMIT="$HEAD"`,
		`-t "$SERVER_IMAGE:pr-$HEAD" .`,
		`docker build -f satelle-site.Dockerfile --build-arg COMMIT="$HEAD"`,
		`-t "$SITE_IMAGE:pr-$HEAD" .`,
		`--label "org.opencontainers.image.revision=$HEAD"`,
		"GH_TOKEN: ${{ github.token }}",
		`docker login ghcr.io -u "$GITHUB_ACTOR" --password-stdin`,
		`docker push "$SERVER_IMAGE:pr-$HEAD"`,
		`docker push "$SITE_IMAGE:pr-$HEAD"`,
		`echo "ref=$(docker inspect --format '{{index .RepoDigests 0}}' "$SERVER_IMAGE:pr-$HEAD")" >> "$GITHUB_OUTPUT"`,
		`echo "ref=$(docker inspect --format '{{index .RepoDigests 0}}' "$SITE_IMAGE:pr-$HEAD")" >> "$GITHUB_OUTPUT"`,
		"::error title=Build the server image::",
		"::error title=Build the site image::",
		"::error title=Push the server image::",
		"::error title=Push the site image::",
	)
	if strings.Count(wf, "docker build ") != 2 || strings.Count(wf, "docker push") != 2 {
		t.Error("AC2: release-checks.yml does not build and push exactly the server and site images once each")
	}
	release := workflow(t, "release.yml")
	if strings.Contains(release, "docker build ") || strings.Contains(release, "docker push") {
		t.Error("AC2: release.yml builds or pushes an image instead of promoting the pull request's")
	}
	if regexp.MustCompile(`secrets\.`).MatchString(wf) || strings.Count(release, "secrets.") != 1 || !strings.Contains(release, "secrets.GITHUB_TOKEN") {
		t.Error("AC2: the workflows need a secret other than the run's own GITHUB_TOKEN")
	}
	if strings.Contains(wf, "gh release") || strings.Contains(wf, "contents: write") || strings.Contains(images, "continue-on-error") || strings.Contains(images, "if:") {
		t.Error("AC2: the pull request's checks can publish or go on after a failed step")
	}
	names := steps(t, images)
	check := stepIndex(t, names, "Check the site's links and pages")
	login := stepIndex(t, names, "Sign in to the image registry with the run's own token")
	for _, build := range []string{"Build the server image", "Build the site image"} {
		if i := stepIndex(t, names, build); !(check < i && i < login) {
			t.Errorf("AC2: %q does not run after the site is checked and before sign-in: %q", build, names)
		}
	}
	for _, push := range []string{"Push the server image", "Push the site image"} {
		if stepIndex(t, names, push) < login {
			t.Errorf("AC2: %q runs before sign-in: %q", push, names)
		}
	}
	job := section(t, release, "  release:")
	requireAll(t, "AC2", "the release job", job,
		"SERVER: ${{ steps.images.outputs.server }}",
		"SITE: ${{ steps.images.outputs.site }}",
		`'{tag: $tag, commit: $commit, server: $server, site: $site, pull_request: $pr, built: $built}' > images.json`,
		`gh release create "$TAG" --target "$COMMIT"`,
		"satelle-2-infra deploys them",
		"dist-release/* server-load.json images.json",
		"(cd dist-release && sha256sum -c SHA256SUMS)",
	)
}

func TestAC2TheReleaseRunsTheSiteChecksItNames(t *testing.T) {
	body := stepBody(t, section(t, workflow(t, "release-checks.yml"), "  images:"), "Check the site's links and pages")
	requireAll(t, "AC2", "the site check step", body,
		"set -eu -o pipefail",
		`go test -count=1 -run '^(TestLinkCheck|TestPageRenderCheck)$' -v ./site`,
		`for check in TestLinkCheck TestPageRenderCheck; do`,
		`grep -q -- "--- PASS: $check " "$RUNNER_TEMP/site-check.log"`,
		"::error title=Check the site's links and pages::",
	)
	var tests strings.Builder
	files, err := filepath.Glob(filepath.Join("..", "..", "site", "*_test.go"))
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		raw, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		tests.Write(raw)
	}
	for _, name := range []string{"TestLinkCheck", "TestPageRenderCheck"} {
		if !regexp.MustCompile(`(?m)^func ` + name + `\(t \*testing\.T\)`).MatchString(tests.String()) {
			t.Errorf("AC2: the release runs %s, which site/ does not define", name)
		}
	}
}

func TestAC3TheReleaseIsPublishedNotLatest(t *testing.T) {
	wf := workflow(t, "release.yml")
	release := section(t, wf, "  release:")
	if !strings.Contains(release, `gh release create "$TAG" --target "$COMMIT" --latest=false `) {
		t.Error("AC3: the release job does not publish the release marked not latest")
	}
	if regexp.MustCompile(`--latest(\s|"|$)`).MatchString(wf) || strings.Contains(wf, "gh release edit") || strings.Contains(wf, "mark=") {
		t.Error("AC3: release.yml can mark a release latest")
	}
}

func TestAC3TheLatestWorkflowMarksTheReleaseLatestOnlyOnceTheHubServesItsCommit(t *testing.T) {
	wf := workflow(t, "latest.yml")
	on := section(t, wf, "on:")
	if !strings.Contains(on, "workflow_dispatch:") || strings.Contains(on, "push:") || strings.Contains(on, "schedule:") || strings.Contains(on, "workflow_run:") {
		t.Errorf("AC3: latest.yml is not dispatched alone, by satelle-2-infra's report:\n%s", on)
	}
	requireAll(t, "AC3", "latest.yml", wf,
		"commit:\n        description: \"Release commit whose server satelle-2-infra deployed and validated\"\n        required: true",
		"group: latest",
		`git merge-base --is-ancestor "$COMMIT" origin/main`,
		`tag=$(git tag --points-at "$full" --list 'v*' | sort -V | tail -n 1)`,
		"want=$(go run ./cmd/dist -commands)",
		`commit=$(curl -fsS --max-time 10 https://v2.satelle.dev/healthz | jq -r '.commit // "none"')`,
		`commands=$(curl -fsS --max-time 10 https://v2.satelle.dev/v1/hub | jq -r '.commands // 0')`,
		`built=$(gh release download "$tag" -p images.json -O - | jq -r '.built // .commit')`,
		`if [ "$commit" = "$BUILT" ] && [ "$commands" = "$want" ]; then`,
		"so no release is marked latest",
		`gh release edit "$TAG" --latest`,
	)
	job := section(t, wf, "  latest:")
	names := steps(t, job)
	released := stepIndex(t, names, "Require a released commit of main")
	served := stepIndex(t, names, "Require the hub to serve the commit and its command set")
	marked := stepIndex(t, names, "Mark the release latest")
	if !(released < served && served < marked) {
		t.Errorf("AC3: the release is marked latest before its commit is released and served: %q", names)
	}
	if strings.Count(wf, "gh release edit") != 1 || strings.Contains(wf, "gh release create") || strings.Contains(job, "continue-on-error") || strings.Contains(job, "if:") {
		t.Error("AC3: latest.yml publishes, or marks latest other than once after its checks")
	}
	mark := stepBody(t, job, "Mark the release latest")
	requireAll(t, "AC3", "the mark step", mark, `sort -V | tail -n 1)" != "$TAG" ]; then`, "a later release, is already latest")
	out, err := exec.Command("go", "run", "../dist", "-commands").Output()
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSpace(string(out)); got != strconv.Itoa(hub.CommandSet) {
		t.Errorf("AC3: go run ./cmd/dist -commands prints %q, the build's command set is %d", got, hub.CommandSet)
	}
}
