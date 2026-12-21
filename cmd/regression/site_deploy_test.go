package main

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

const siteImage = `registry.fly.io/satelle-2-site:$COMMIT`

func siteDeploy(t *testing.T) (string, []string) {
	t.Helper()
	deploy := section(t, workflow(t, "release.yml"), "  deploy:")
	return deploy, steps(t, deploy)
}

func stepBody(t *testing.T, job, name string) string {
	t.Helper()
	start := strings.Index(job, "      - name: "+name+"\n")
	if start < 0 {
		t.Fatalf("the deploy job has no step %q", name)
	}
	rest := job[start+1:]
	if end := strings.Index(rest, "\n      - "); end >= 0 {
		rest = rest[:end]
	}
	return rest
}

func TestSiteAC1TheReleaseChecksBuildsPushesAndDeploysTheSiteImageAtItsCommitAfterTheServer(t *testing.T) {
	wf := workflow(t, "release.yml")
	deploy, names := siteDeploy(t)
	requireAll(t, "AC1", "the deploy job", deploy,
		`go test -count=1 -run '^(TestLinkCheck|TestPageRenderCheck)$' -v ./site`,
		`docker build -f satelle-site.Dockerfile --build-arg COMMIT="$COMMIT" -t "`+siteImage+`" .`,
		`docker push "`+siteImage+`"`,
		`flyctl deploy --image "`+siteImage+`" -a satelle-2-site`,
	)
	if strings.Count(wf, "docker build -f satelle-site.Dockerfile") != 1 || strings.Count(wf, `docker push "`+siteImage) != 1 || strings.Count(wf, `flyctl deploy --image "`+siteImage) != 1 {
		t.Error("AC1: release.yml does not build, push and deploy the site image exactly once")
	}
	if strings.Count(wf, "docker build") != 2 || strings.Count(wf, "flyctl deploy") != 2 {
		t.Error("AC1: release.yml builds or deploys an image other than the server's and the site's")
	}
	check := stepIndex(t, names, "Check the site's links and pages")
	build := stepIndex(t, names, "Build the site image")
	push := stepIndex(t, names, "Push the site image")
	swap := stepIndex(t, names, "Deploy the site image")
	serverSwap := stepIndex(t, names, "Deploy the server image")
	serverHealthy := stepIndex(t, names, "Require every machine's /healthz to answer 200 naming the commit")
	if !(check < build && build < push && push < swap) {
		t.Errorf("AC1: the deploy job does not check, then build, then push, then deploy the site: %q", names)
	}
	if !(serverSwap < push && serverHealthy < swap) {
		t.Errorf("AC1: the site is pushed or deployed before satelle-2-server is deployed and validated: %q", names)
	}
	for _, name := range []string{"Record each site machine's size, env and mounts before the deploy", "Push the site image", "Deploy the site image", "Require each site machine's size, env and mounts as before the deploy"} {
		body := stepBody(t, deploy, name)
		if !strings.Contains(body, "FLY_API_TOKEN: ${{ secrets.FLY_SITE_API_TOKEN }}") || strings.Contains(body, "secrets.FLY_API_TOKEN") {
			t.Errorf("AC1: step %q does not reach satelle-2-site with FLY_SITE_API_TOKEN alone:\n%s", name, body)
		}
	}
	if !strings.Contains(section(t, wf, "  release:"), "needs: [nightly, test, load, deploy]") {
		t.Error("AC1: the release job publishes without waiting for the site deploy to pass")
	}
}

func TestSiteAC1TheReleaseRunsTheSiteChecksItNames(t *testing.T) {
	deploy, _ := siteDeploy(t)
	body := stepBody(t, deploy, "Check the site's links and pages")
	requireAll(t, "AC1", "the site check step", body,
		"set -eu -o pipefail",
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
			t.Errorf("AC1: the release runs %s, which site/ does not define", name)
		}
	}
}

func TestSiteAC2TheReleaseFailsUnlessEverySiteMachineHealthzAnswers200NamingTheCommit(t *testing.T) {
	deploy, names := siteDeploy(t)
	requireAll(t, "AC2", "the deploy job", deploy,
		`machines=$(jq -r '[.[].id] | join(",")' "$RUNNER_TEMP/site-machines-after.json")`,
		`go run ./cmd/validate-release -url https://satelle-2-site.fly.dev -commit "$COMMIT" -machines "$machines" -timeout 5m ||`,
		"::error title=Require every site machine's /healthz to answer 200 naming the commit::satelle-2-site lists no machine",
		"::error title=Require every site machine's /healthz to answer 200 naming the commit::a satelle-2-site machine's /healthz did not answer 200 naming $COMMIT: each pending machine is named above",
	)
	swap := stepIndex(t, names, "Deploy the site image")
	listed := stepIndex(t, names, "Require each site machine's size, env and mounts as before the deploy")
	validated := stepIndex(t, names, "Require every site machine's /healthz to answer 200 naming the commit")
	if !(swap < listed && listed < validated) {
		t.Errorf("AC2: every site machine's /healthz is not validated after the deploy lists the machines: %q", names)
	}
}

func TestSiteAC3TheDeployFailsUnlessEachSiteMachineKeepsItsSizeEnvAndMounts(t *testing.T) {
	deploy, names := siteDeploy(t)
	requireAll(t, "AC3", "the deploy job", deploy,
		`flyctl machines list -a satelle-2-site --json | jq -S "$MACHINES" > "$RUNNER_TEMP/site-machines-before.json"`,
		`flyctl machines list -a satelle-2-site --json | jq -S "$MACHINES" > "$RUNNER_TEMP/site-machines-after.json"`,
		`cmp -s "$RUNNER_TEMP/site-machines-before.json" "$RUNNER_TEMP/site-machines-after.json"`,
		`jq -rn --slurpfile before "$RUNNER_TEMP/site-machines-before.json" --slurpfile after "$RUNNER_TEMP/site-machines-after.json" "$CHANGED"`,
		"::error title=Require each site machine's size, env and mounts as before the deploy::the deploy of $COMMIT changed a satelle-2-site machine's size, env or mounts, so nothing is published",
	)
	before := stepIndex(t, names, "Record each site machine's size, env and mounts before the deploy")
	swap := stepIndex(t, names, "Deploy the site image")
	after := stepIndex(t, names, "Require each site machine's size, env and mounts as before the deploy")
	if !(before < swap && swap < after) {
		t.Errorf("AC3: the site machines are not recorded before the deploy and compared after it: %q", names)
	}
	if strings.Contains(deploy, `cat "$RUNNER_TEMP/site-machines-`) {
		t.Error("AC3: the deploy job prints the site machines' env values to the log")
	}
}

func TestSiteAC4AMissingSiteTokenFailsTheRunNamingTheStepBeforeAnythingIsDeployedOrPublished(t *testing.T) {
	deploy, names := siteDeploy(t)
	requireAll(t, "AC4", "the deploy job", deploy,
		"FLY_SITE_API_TOKEN: ${{ secrets.FLY_SITE_API_TOKEN }}",
		`if [ -z "$FLY_SITE_API_TOKEN" ]; then`,
		"::error title=Require FLY_SITE_API_TOKEN::the repository secret FLY_SITE_API_TOKEN is not set, so "+siteImage+" is not deployed and nothing is published",
		"::error title=Build the site image::",
		"::error title=Push the site image::",
		"::error title=Deploy the site image::",
	)
	token := stepIndex(t, names, "Require FLY_SITE_API_TOKEN")
	for _, later := range []string{"Push the server image", "Deploy the server image", "Build the site image", "Push the site image", "Deploy the site image"} {
		if stepIndex(t, names, later) < token {
			t.Errorf("AC4: %q runs before FLY_SITE_API_TOKEN is required", later)
		}
	}
	if strings.Contains(deploy, "continue-on-error") || strings.Contains(deploy, "if:") {
		t.Error("AC4: a failed site step can let the run go on")
	}
}
