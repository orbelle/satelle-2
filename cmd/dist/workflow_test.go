package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

const (
	deployWorkflow = ".github/workflows/deploy.yml"
	deployScript   = "scripts/release/deploy.sh"
)

var (
	repository    = filepath.Join("..", "..")
	runsFly       = regexp.MustCompile(`(^|[\s;&|({"'` + "`" + `])(flyctl|fly)\s+[a-z-]+|exec\.Command(Context)?\([^)]*"(flyctl|fly)"|\$\{?FLYCTL\b|superfly/`)
	settingFlag   = regexp.MustCompile(`(^|[\s"'` + "`" + `])(--config|--env)([\s="'` + "`" + `]|$)`)
	shortFlag     = regexp.MustCompile(`\b(flyctl|fly)\s([^|;&]*\s)?(-c|-e)([\s=]|$)`)
	flySettings   = regexp.MustCompile(`\b(flyctl|fly)\s([^|;&]*\s)?(secrets|machines?\s+update)\b`)
	buildsOrTests = regexp.MustCompile(`\bgo\s+(build|run|test|vet|install|generate)\b|\bmake\b|\bdocker\s+(build|buildx\s+(build|bake)|compose|run)\b|\bpodman\b|\bbuildah\b|\bgoreleaser\b|--remote-only|--local-only|--dockerfile|setup-go|docker/build-push-action|release/build\.sh|check-goals|_test\b`)
	usesAction    = regexp.MustCompile(`\buses:\s*(\S+)`)
	pinnedAction  = regexp.MustCompile(`^[\w./-]+@[0-9a-f]{40}$`)
)

func joinContinued(text string) []string {
	return strings.Split(regexp.MustCompile(`\\\n\s*`).ReplaceAllString(text, " "), "\n")
}

func isUse(name string) bool {
	return !strings.HasSuffix(name, "_test.go") && !strings.HasSuffix(name, ".md")
}

func breaches(name, text string) []string {
	var found []string
	add := func(what, line string) {
		found = append(found, name+": "+what+": "+strings.TrimSpace(line))
	}
	if base := filepath.Base(name); slices.Contains([]string{"fly.toml", "fly.yaml", "fly.yml", "fly.json"}, base) {
		add("is a configuration of Fly", base)
	}
	if !isUse(name) {
		return found
	}
	workflow := strings.HasPrefix(name, ".github/workflows/")
	for _, line := range joinContinued(text) {
		if settingFlag.MatchString(line) || shortFlag.MatchString(line) || flySettings.MatchString(line) {
			add("changes settings", line)
		}
		if name != deployWorkflow && name != deployScript {
			if runsFly.MatchString(line) {
				add("runs flyctl", line)
			}
			if strings.Contains(line, "deploy.sh") {
				add("runs the script of "+deployWorkflow, line)
			}
		}
		if !workflow {
			continue
		}
		if buildsOrTests.MatchString(line) {
			add("builds or tests", line)
		}
		if m := usesAction.FindStringSubmatch(line); m != nil && !pinnedAction.MatchString(m[1]) {
			add("does not pin an action by its commit", line)
		}
	}
	return found
}

func TestAC6TheCheckFindsEachBreach(t *testing.T) {
	for _, c := range []struct{ name, line string }{
		{deployScript, `flyctl deploy --config other.toml --image x`},
		{deployScript, "flyctl deploy --app x \\\n\t--config=other.toml"},
		{deployScript, `flyctl deploy -c other.toml`},
		{deployScript, `flyctl deploy --image x --env KEY=value`},
		{deployScript, `flyctl deploy --image x -e KEY=value`},
		{deployScript, `flyctl secrets set KEY=value`},
		{deployScript, `flyctl --app x secrets import`},
		{deployScript, `flyctl machine update m1 --image x`},
		{deployScript, `flyctl machines update m1`},
		{"scripts/other.sh", `flyctl status`},
		{"scripts/other.sh", `"$FLYCTL" status`},
		{"Makefile", "\tsh scripts/release/deploy.sh"},
		{"cmd/x/main.go", `exec.Command("flyctl", "deploy")`},
		{"cmd/x/main.go", `args = append(args, "--config", path)`},
		{"cloud/fly.toml", ""},
		{deployWorkflow, "run: go build ./..."},
		{deployWorkflow, "run: go test ./..."},
		{deployWorkflow, "run: make check"},
		{deployWorkflow, "run: docker build ."},
		{deployWorkflow, "run: docker buildx build ."},
		{deployWorkflow, `run: sh scripts/release/build.sh "$GITHUB_SHA"`},
		{deployWorkflow, "- uses: actions/setup-go@d23441a48e516b6c34aea4fa41551a30e30af803"},
		{deployWorkflow, "- uses: actions/checkout@v6"},
	} {
		if len(breaches(c.name, c.line)) == 0 {
			t.Errorf("AC6: %s may hold %q", c.name, c.line)
		}
	}
	for _, c := range []struct{ name, line string }{
		{deployScript, `flyctl deploy --app "$APP" --image "$IMAGE"`},
		{deployScript, `flyctl config show --app "$APP"`},
		{deployScript, `flyctl machine start "$id" --app "$APP"`},
		{"host/x.go", `"name each program once, such as flyctl, or its absolute path"`},
		{deployWorkflow, "- uses: actions/checkout@d23441a48e516b6c34aea4fa41551a30e30af803"},
	} {
		if got := breaches(c.name, c.line); len(got) != 0 {
			t.Errorf("AC6: %q", got)
		}
	}
}

func TestAC6NothingHereChangesSettingsOrRunsFlyctlElsewhere(t *testing.T) {
	list := exec.Command("git", "-C", repository, "ls-files", "-z", "--cached", "--others", "--exclude-standard")
	out, err := list.Output()
	if err != nil {
		t.Fatal(err)
	}
	names := strings.Split(strings.TrimRight(string(out), "\x00"), "\x00")
	if !slices.Contains(names, deployScript) || !slices.Contains(names, deployWorkflow) {
		t.Fatalf("AC6: the check does not read %s and %s", deployScript, deployWorkflow)
	}
	for _, name := range names {
		raw, err := os.ReadFile(filepath.Join(repository, name))
		if os.IsNotExist(err) || strings.HasPrefix(name, ".satelle/") {
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		if bytes.IndexByte(raw, 0) >= 0 {
			raw = nil
		}
		for _, b := range breaches(name, string(raw)) {
			t.Errorf("AC6: %s", b)
		}
	}
}

func TestTheWorkflowsAreDeployAndWorkerAndDeploySwapsTheServerThenTheHub(t *testing.T) {
	entries, err := os.ReadDir(filepath.Join(repository, ".github", "workflows"))
	if err != nil || len(entries) != 2 || entries[0].Name() != "deploy.yml" || entries[1].Name() != "worker.yml" {
		t.Fatalf("AC8: the workflows are %v (%v)", entries, err)
	}
	raw, err := os.ReadFile(filepath.Join(repository, deployWorkflow))
	if err != nil {
		t.Fatal(err)
	}
	head, jobs, _ := strings.Cut(string(raw), "\njobs:\n")
	if want := "on:\n  push:\n    tags:\n      - \"v*\"\n\npermissions:\n  contents: read\n\n"; !strings.Contains(head, want) || strings.Count(string(raw), "permissions:") != 1 {
		t.Errorf("AC5: the workflow does not begin with a version tag and read access alone:\n%s", head)
	}
	if strings.Contains(jobs, "if:") || strings.Contains(jobs, "continue-on-error") {
		t.Error("AC5: a job may run after a failure")
	}
	parts := regexp.MustCompile(`(?m)^  (\w+):\n`).Split(jobs, -1)[1:]
	kinds := regexp.MustCompile(`(?m)^  (\w+):\n`).FindAllStringSubmatch(jobs, -1)
	if len(kinds) != 2 {
		t.Fatalf("AC5: the jobs are %v", kinds)
	}
	needs := ""
	for i, kind := range []string{"server", "hub"} {
		if kinds[i][1] != kind {
			t.Fatalf("AC5: job %d is %s, not %s", i, kinds[i][1], kind)
		}
		wants := []string{"    environment: satelle-2-" + kind + "\n", "FLY_API_TOKEN: ${{ secrets.FLY_API_TOKEN }}\n",
			"run: sh " + deployScript + ` "$GITHUB_SHA" "$GITHUB_REF_NAME" ` + kind + "\n"}
		if needs != "" {
			wants = append(wants, "    needs: "+needs+"\n")
		}
		for _, want := range wants {
			if !strings.Contains(parts[i], want) {
				t.Errorf("AC5: the job %s lacks %q", kind, want)
			}
		}
		needs = kind
	}
}

func TestAC8TheReleaseDoesNotMeasureTheOldServer(t *testing.T) {
	if _, err := os.Stat(filepath.Join(repository, "scripts", "cost-gate.sh")); !os.IsNotExist(err) {
		t.Errorf("AC8: scripts/cost-gate.sh is there (%v)", err)
	}
	for _, name := range []string{"scripts/release/build.sh", "scripts/release/lib.sh", "docs/RUN.md", "docs/HOSTING.md"} {
		raw, err := os.ReadFile(filepath.Join(repository, name))
		if err != nil {
			t.Fatal(err)
		}
		if text := strings.ToLower(string(raw)); strings.Contains(text, "cost-gate") || strings.Contains(text, "cost gate") {
			t.Errorf("AC8: %s names the cost gate", name)
		}
	}
}
