package main

import (
	"os/exec"
	"regexp"
	"strings"
	"testing"
)

func jobNames(t *testing.T, wf string) []string {
	t.Helper()
	var names []string
	for _, line := range strings.Split(section(t, wf, "jobs:"), "\n") {
		if strings.HasPrefix(line, "  ") && !strings.HasPrefix(line, "   ") && strings.HasSuffix(line, ":") {
			names = append(names, strings.TrimSuffix(strings.TrimSpace(line), ":"))
		}
	}
	return names
}

func TestAC1APullRequestToMainRunsEveryReleaseJobButPublishing(t *testing.T) {
	wf := workflow(t, "release-checks.yml")
	on := section(t, wf, "on:")
	if !strings.Contains(on, "pull_request:\n    branches: [main]") || strings.Contains(on, "push:") || strings.Contains(on, "workflow_dispatch:") {
		t.Errorf("AC1: release-checks.yml does not run on a pull request to main:\n%s", on)
	}
	if got := strings.Join(jobNames(t, wf), " "); got != "nightly test load images" {
		t.Errorf("AC1: release-checks.yml runs jobs %q, want nightly, test, load and images", got)
	}
	requireAll(t, "AC1", "release-checks.yml", wf,
		`go run ./cmd/regression nightly | tee -a "$GITHUB_OUTPUT"`,
		"run: go vet ./...",
		"run: go test -count=1 -timeout 35m ./...",
		"SATELLE_TEST_POSTGRES_URL: postgres://postgres:release@localhost:5432/postgres?sslmode=disable",
		serverLoadRun,
		"HEAD: ${{ github.event.pull_request.head.sha }}",
		`docker push "$SERVER_IMAGE:pr-$HEAD"`,
		`docker push "$SITE_IMAGE:pr-$HEAD"`,
		"SERVER_IMAGE: "+serverImage,
		"SITE_IMAGE: "+siteImage,
		"name: release-record",
	)
	for _, job := range jobNames(t, wf) {
		if !strings.Contains(section(t, wf, "  "+job+":"), "ref: ${{ github.event.pull_request.head.sha }}") {
			t.Errorf("AC1: the %s job does not check out the pull request's head commit", job)
		}
	}
	if strings.Contains(wf, "gh release") || strings.Contains(wf, "contents: write") {
		t.Error("AC1: release-checks.yml publishes a release")
	}
	if got := strings.Join(jobNames(t, workflow(t, "release.yml")), " "); got != "release" {
		t.Errorf("AC1: release.yml runs jobs %q, want only release", got)
	}
}

func TestAC2ReleasePromotesThePullRequestsImagesWithoutABuildOrATest(t *testing.T) {
	wf := workflow(t, "release.yml")
	job := section(t, wf, "  release:")
	for _, banned := range []string{"go test", "go vet", "serverload", "cmd/regression nightly", "docker build ", "docker push", "services:", "needs:"} {
		if strings.Contains(wf, banned) {
			t.Errorf("AC2: release.yml runs %q", banned)
		}
	}
	names := steps(t, job)
	order := []string{
		"Require a commit of main",
		"Find the pull request that merged the commit",
		"Require the pull request's checks to have run on the commit's tree",
		"Fetch the record of the pull request's passing Release checks",
		"Check the version and build the assets",
		"Sign in to the image registry with the run's own token",
		"Promote the pull request's images to the version and the commit",
		"Tag and publish, not latest, and hand the deploy to satelle-2-infra",
	}
	for i := 1; i < len(order); i++ {
		if stepIndex(t, names, order[i-1]) > stepIndex(t, names, order[i]) {
			t.Errorf("AC2: %q runs after %q: %q", order[i-1], order[i], names)
		}
	}
	requireAll(t, "AC2", "the release job", job,
		"packages: write",
		"actions: read",
		"pull-requests: read",
		`git diff --quiet "$HEAD" "$FULL"`,
		`gh run list --workflow release-checks.yml --commit "$HEAD" --event pull_request --status success`,
		`gh run download "$run" -n release-record -D release-record`,
		`docker buildx imagetools create -t "$repo:$TAG" -t "$repo:$FULL" "$repo:pr-$HEAD"`,
		`if [ "$repo@$digest" != "$built" ]; then`,
		"no pull request to main merged $FULL, so no Release checks ran on it and nothing is published",
		"pull request $PR's Release checks did not run to success at $HEAD",
		"$repo:pr-$HEAD, which pull request $PR's Release checks pushed, is missing or was not retagged, so nothing is published",
	)
	if strings.Contains(job, "continue-on-error") || strings.Contains(job, "if: ") {
		t.Error("AC2: the release job goes on after a failed step")
	}
}

func TestAC2ReleaseFindsThePullRequestThatMergedTheCommit(t *testing.T) {
	body := stepBody(t, section(t, workflow(t, "release.yml"), "  release:"), "Find the pull request that merged the commit")
	m := regexp.MustCompile(`--jq '([^']+)'`).FindStringSubmatch(body)
	if m == nil {
		t.Fatalf("AC2: the step has no --jq filter:\n%s", body)
	}
	for _, c := range []struct{ pulls, want string }{
		{`[{"number":51,"merged_at":"2026-12-21T00:00:00Z","base":{"ref":"main"},"head":{"sha":"abc"}}]`, "51 abc"},
		{`[{"number":50,"merged_at":null,"base":{"ref":"main"},"head":{"sha":"old"}},{"number":52,"merged_at":"2026-12-21T00:00:00Z","base":{"ref":"main"},"head":{"sha":"def"}}]`, "52 def"},
		{`[{"number":53,"merged_at":"2026-12-21T00:00:00Z","base":{"ref":"release/x"},"head":{"sha":"ghi"}}]`, ""},
		{`[]`, ""},
	} {
		cmd := exec.Command("jq", "-r", m[1])
		cmd.Stdin = strings.NewReader(c.pulls)
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("AC2: jq %s: %v", m[1], err)
		}
		if got := strings.TrimSpace(string(out)); got != c.want {
			t.Errorf("AC2: the pull request of %s is %q, want %q", c.pulls, got, c.want)
		}
	}
	for _, want := range []string{`echo "number=${found%% *}"`, `echo "head=${found##* }"`, `if [ -z "$found" ]; then`} {
		if !strings.Contains(body, want) {
			t.Errorf("AC2: the step lacks %q", want)
		}
	}
	out, err := exec.Command("bash", "-c", `found="51 abc"; echo "${found%% *}/${found##* }"`).Output()
	if err != nil || strings.TrimSpace(string(out)) != "51/abc" {
		t.Errorf("AC2: the step splits %q into %q (%v)", "51 abc", out, err)
	}
}

func TestAC4ARefusedPushNamesThePackageAndTheAccessItNeeds(t *testing.T) {
	images := section(t, workflow(t, "release-checks.yml"), "  images:")
	for step, pkg := range map[string]string{"Push the server image": "orbelle/satelle-2-server", "Push the site image": "orbelle/satelle-2-site"} {
		body := stepBody(t, images, step)
		requireAll(t, "AC4", step, body,
			"::error title="+step+"::ghcr.io refused ",
			"the package "+pkg+" must grant the repository $GITHUB_REPOSITORY the Write role (package settings, Manage Actions access)",
		)
		if !strings.HasPrefix(serverImage, "ghcr.io/orbelle/satelle-2-") || !strings.Contains(serverImage+" "+siteImage, "ghcr.io/"+pkg) {
			t.Errorf("AC4: %s names %s, which is not the image's package", step, pkg)
		}
	}
	requireAll(t, "AC4", "the sign-in step", stepBody(t, images, "Sign in to the image registry with the run's own token"),
		"the run needs packages: write, which a pull request from a fork does not get")
	if !strings.Contains(images, "packages: write") {
		t.Error("AC4: the images job does not ask for packages: write")
	}
}
