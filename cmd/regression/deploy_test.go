package main

import (
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/hub"
)

const serverImage = `registry.fly.io/satelle-2-server:$COMMIT`

func flyctlCommands(wf string) [][]string {
	var commands [][]string
	var current []string
	inFlyctl := false
	end := func() {
		if inFlyctl {
			commands = append(commands, current)
		}
		current, inFlyctl = nil, false
	}
	for _, line := range strings.Split(strings.ReplaceAll(wf, "\\\n", " "), "\n") {
		for _, field := range strings.Fields(line) {
			word := strings.Trim(field, `"'{}()`)
			switch {
			case word == "&&" || word == "||" || word == "|" || word == ";" || word == "":
				end()
				continue
			case !inFlyctl && (word == "flyctl" || word == "fly" || strings.HasSuffix(word, "/flyctl")):
				inFlyctl = true
				continue
			}
			if inFlyctl {
				current = append(current, word)
			}
			if strings.HasSuffix(field, ";") {
				end()
			}
		}
		end()
	}
	return commands
}

func deployBreaches(t *testing.T, wf, root string) []string {
	t.Helper()
	var breaches []string
	for _, args := range flyctlCommands(wf) {
		command := "flyctl " + strings.Join(args, " ")
		if slices.Contains(args, "secrets") {
			breaches = append(breaches, "the workflow runs flyctl secrets: "+command)
		}
		if !slices.Contains(args, "deploy") {
			continue
		}
		for _, arg := range args {
			name, _, _ := strings.Cut(strings.TrimSuffix(arg, ";"), "=")
			switch name {
			case "--config", "-c", "--env", "-e":
				breaches = append(breaches, "the deploy passes "+name+": "+command)
			}
		}
	}
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && d.Name() == ".git" {
			return filepath.SkipDir
		}
		if !d.IsDir() && d.Name() == "fly.toml" {
			rel, _ := filepath.Rel(root, path)
			breaches = append(breaches, "the repository holds "+rel)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return breaches
}

func TestAC2TheDeployPassesNoConfigEnvOrSecretsAndTheRepositoryHoldsNoFlyToml(t *testing.T) {
	if breaches := deployBreaches(t, workflow(t, "release.yml"), filepath.Join("..", "..")); len(breaches) > 0 {
		t.Errorf("AC2: the server deploy breaks its contract:\n%s", strings.Join(breaches, "\n"))
	}
}

func TestAC2TheDeployContractFailsOnConfigEnvSecretsAndAFlyToml(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "deploy"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "deploy", "fly.toml"), []byte("app = \"satelle-2-server\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	wf := strings.Join([]string{
		`flyctl deploy --image "` + serverImage + `" -a satelle-2-server --config fly.toml`,
		`fly deploy --image x -c fly.toml`,
		`flyctl deploy --image x --env=A=1`,
		`flyctl deploy --image x -e A=1`,
		`flyctl secrets set A=1 -a satelle-2-server`,
		`fly secrets import`,
		`flyctl deploy --image x \`,
		`  -a satelle-2-server \`,
		`  --config=wrapped.toml`,
		`flyctl -a satelle-2-server deploy --env GLOBAL=1`,
		`/usr/local/bin/flyctl --config global.toml deploy`,
		`true && flyctl -a satelle-2-server secrets set GLOBAL=1`,
	}, "\n")
	got := strings.Join(deployBreaches(t, wf, root), "\n")
	for _, want := range []string{"passes --config", "passes -c", "passes --env", "passes -e", "runs flyctl secrets: flyctl secrets set", "runs flyctl secrets: flyctl secrets import", "passes --config: flyctl deploy --image x -a satelle-2-server --config=wrapped.toml", "passes --env: flyctl -a satelle-2-server deploy --env GLOBAL=1", "passes --config: flyctl --config global.toml deploy", "runs flyctl secrets: flyctl -a satelle-2-server secrets set GLOBAL=1", "holds " + filepath.Join("deploy", "fly.toml")} {
		if !strings.Contains(got, want) {
			t.Errorf("AC2: the contract does not fail on %q; it found:\n%s", want, got)
		}
	}
	clean := strings.Join([]string{
		`flyctl deploy --image "` + serverImage + `" -a satelle-2-server ||`,
		`  { echo "::error::not deployed"; exit 1; }`,
		`flyctl machines list -a satelle-2-server --json | jq -c . > before.json`,
		`{ flyctl auth docker && docker push x; } || exit 1`,
		`bash -c 'echo deploy --config'`,
	}, "\n")
	if clean := deployBreaches(t, clean, t.TempDir()); len(clean) > 0 {
		t.Errorf("AC2: the contract fails a clean image swap: %q", clean)
	}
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
	t.Fatalf("the deploy job has no step %q: %q", name, names)
	return -1
}

func TestAC1TheReleaseBuildsPushesAndDeploysTheServerImageAtItsCommitBeforeItPublishes(t *testing.T) {
	wf := workflow(t, "release.yml")
	deploy := section(t, wf, "  deploy:")
	requireAll(t, "AC1", "the deploy job", deploy,
		"needs: [nightly, test, load]",
		"COMMIT: ${{ inputs.commit || github.sha }}",
		"ref: ${{ inputs.commit || github.sha }}",
		"FLY_API_TOKEN: ${{ secrets.FLY_API_TOKEN }}",
		`docker build -f satelle-server.Dockerfile --build-arg COMMIT="$COMMIT" -t "`+serverImage+`" .`,
		`docker push "`+serverImage+`"`,
		`flyctl deploy --image "`+serverImage+`" -a satelle-2-server`,
	)
	if strings.Count(wf, "docker build -f satelle-server.Dockerfile") != 1 || strings.Count(wf, `docker push "`+serverImage) != 1 || strings.Count(wf, "flyctl deploy --image \""+serverImage) != 1 {
		t.Error("AC1: release.yml does not build, push and deploy the server image exactly once")
	}
	names := steps(t, deploy)
	if !(stepIndex(t, names, "Build the server image") < stepIndex(t, names, "Push the server image") &&
		stepIndex(t, names, "Push the server image") < stepIndex(t, names, "Deploy the server image")) {
		t.Errorf("AC1: the deploy job does not build, then push, then deploy: %q", names)
	}
	release := section(t, wf, "  release:")
	if !strings.Contains(release, "needs: [nightly, test, load, deploy]") || strings.Contains(release, "if:") {
		t.Error("AC1: the release job publishes without waiting for the server deploy to pass")
	}
	if strings.Contains(deploy, "gh release") || strings.Contains(deploy, "contents: write") {
		t.Error("AC1: the deploy job can publish")
	}
}

func TestAC3TheDeployFailsUnlessTheHubReportsTheCommandSetOfTheBuild(t *testing.T) {
	deploy := section(t, workflow(t, "release.yml"), "  deploy:")
	requireAll(t, "AC3", "the deploy job", deploy,
		`echo "want=$(go run ./cmd/dist -commands)" >> "$GITHUB_OUTPUT"`,
		"WANT: ${{ steps.commands.outputs.want }}",
		"curl -fsS --max-time 10 https://v2.satelle.dev/v1/hub | jq -r '.commands // 0'",
		`if [ "$got" = "$WANT" ]; then`,
		"https://v2.satelle.dev/v1/hub reports command set $got, but the build at $COMMIT has command set $WANT, so nothing is published",
	)
	names := steps(t, deploy)
	if stepIndex(t, names, "Deploy the server image") > stepIndex(t, names, "Require the hub to report the command set of the build") {
		t.Errorf("AC3: the hub is checked before the deploy: %q", names)
	}
	out, err := exec.Command("go", "run", "../dist", "-commands").Output()
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSpace(string(out)); got != strconv.Itoa(hub.CommandSet) {
		t.Errorf("AC3: go run ./cmd/dist -commands prints %q, the build's command set is %d", got, hub.CommandSet)
	}
}

func TestAC4AMissingTokenOrAFailedBuildPushOrDeployFailsTheRunNamingTheStepAndPublishesNothing(t *testing.T) {
	deploy := section(t, workflow(t, "release.yml"), "  deploy:")
	names := steps(t, deploy)
	token := stepIndex(t, names, "Require FLY_API_TOKEN")
	for _, later := range []string{"superfly/flyctl-actions/setup-flyctl@ed8efb33836e8b2096c7fd3ba1c8afe303ebbff1", "Build the server image", "Push the server image", "Deploy the server image"} {
		if stepIndex(t, names, later) < token {
			t.Errorf("AC4: %q runs before FLY_API_TOKEN is required", later)
		}
	}
	requireAll(t, "AC4", "the deploy job", deploy,
		`if [ -z "$FLY_API_TOKEN" ]; then`,
		"::error title=Require FLY_API_TOKEN::the repository secret FLY_API_TOKEN is not set",
		"::error title=Build the server image::",
		"::error title=Push the server image::",
		"::error title=Deploy the server image::",
	)
	if strings.Contains(deploy, "continue-on-error") || strings.Contains(deploy, "if:") {
		t.Error("AC4: a failed deploy step can let the run go on")
	}
	if !strings.Contains(section(t, workflow(t, "release.yml"), "  release:"), "needs: [nightly, test, load, deploy]") {
		t.Error("AC4: the release publishes without the deploy job passing")
	}
}

func TestHealthzAC5TheReleaseFailsUnlessEveryMachineHealthzAnswers200NamingTheDeployedCommit(t *testing.T) {
	deploy := section(t, workflow(t, "release.yml"), "  deploy:")
	requireAll(t, "AC5", "the deploy job", deploy,
		`machines=$(jq -r '[.[].id] | join(",")' "$RUNNER_TEMP/machines-after.json")`,
		`go run ./cmd/validate-release -url https://v2.satelle.dev -commit "$COMMIT" -machines "$machines" -timeout 5m ||`,
		"::error title=Require every machine's /healthz to answer 200 naming the commit::satelle-2-server lists no machine",
		"::error title=Require every machine's /healthz to answer 200 naming the commit::a satelle-2-server machine's /healthz did not answer 200 naming $COMMIT",
	)
	names := steps(t, deploy)
	swap := stepIndex(t, names, "Deploy the server image")
	listed := stepIndex(t, names, "Require each machine's size, env and mounts as before the deploy")
	validated := stepIndex(t, names, "Require every machine's /healthz to answer 200 naming the commit")
	if !(swap < listed && listed < validated) {
		t.Errorf("AC5: every machine's /healthz is not validated after the deploy lists the machines: %q", names)
	}
	if !strings.Contains(section(t, workflow(t, "release.yml"), "  release:"), "needs: [nightly, test, load, deploy]") {
		t.Error("AC5: the release publishes without the healthz validation passing")
	}
}

func TestAC5TheDeployFailsUnlessEachMachineKeepsItsSizeEnvAndMounts(t *testing.T) {
	deploy := section(t, workflow(t, "release.yml"), "  deploy:")
	requireAll(t, "AC5", "the deploy job", deploy,
		"MACHINES: '[.[] | {id, size: .config.guest, env: (.config.env // {}), mounts: [(.config.mounts // [])[] | {volume, path}]}] | sort_by(.id)'",
		`flyctl machines list -a satelle-2-server --json | jq -S "$MACHINES" > "$RUNNER_TEMP/machines-before.json"`,
		`flyctl machines list -a satelle-2-server --json | jq -S "$MACHINES" > "$RUNNER_TEMP/machines-after.json"`,
		`cmp -s "$RUNNER_TEMP/machines-before.json" "$RUNNER_TEMP/machines-after.json"`,
		`jq -rn --slurpfile before "$RUNNER_TEMP/machines-before.json" --slurpfile after "$RUNNER_TEMP/machines-after.json" "$CHANGED"`,
	)
	if strings.Contains(deploy, `cat "$RUNNER_TEMP/machines-`) || strings.Contains(deploy, "diff -u") {
		t.Error("AC5: the deploy job prints the machines' env values to the log")
	}
	names := steps(t, deploy)
	before := stepIndex(t, names, "Record each machine's size, env and mounts before the deploy")
	swap := stepIndex(t, names, "Deploy the server image")
	after := stepIndex(t, names, "Require each machine's size, env and mounts as before the deploy")
	if !(before < swap && swap < after) {
		t.Errorf("AC5: the machines are not recorded before the deploy and compared after it: %q", names)
	}
}
