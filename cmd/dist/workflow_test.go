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
	workerWorkflow = ".github/workflows/worker.yml"
	publishScript  = "scripts/release/publish.sh"
)

var (
	repository    = filepath.Join("..", "..")
	runsFly       = regexp.MustCompile(`(^|[\s;&|({"'` + "`" + `])(flyctl|fly)\s+[a-z-]+|exec\.Command(Context)?\([^)]*"(flyctl|fly)"|\$\{?FLYCTL\b|superfly/`)
	settingFlag   = regexp.MustCompile(`(^|[\s"'` + "`" + `])(--config|--env)([\s="'` + "`" + `]|$)`)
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
		if settingFlag.MatchString(line) {
			add("changes settings", line)
		}
		if runsFly.MatchString(line) {
			add("runs flyctl", line)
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
		{publishScript, `flyctl deploy --config other.toml --image x`},
		{publishScript, "flyctl deploy --app x \\\n\t--config=other.toml"},
		{publishScript, `flyctl deploy -c other.toml`},
		{publishScript, `flyctl deploy --image x --env KEY=value`},
		{publishScript, `flyctl deploy --image x -e KEY=value`},
		{publishScript, `flyctl secrets set KEY=value`},
		{publishScript, `flyctl --app x secrets import`},
		{publishScript, `flyctl machine update m1 --image x`},
		{publishScript, `flyctl machines update m1`},
		{publishScript, `flyctl deploy --app "$APP" --image "$IMAGE"`},
		{publishScript, `flyctl config show --app "$APP"`},
		{publishScript, `flyctl machine start "$id" --app "$APP"`},
		{"scripts/other.sh", `flyctl status`},
		{"scripts/other.sh", `"$FLYCTL" status`},
		{"cmd/x/main.go", `exec.Command("flyctl", "deploy")`},
		{"cmd/x/main.go", `args = append(args, "--config", path)`},
		{"cloud/fly.toml", ""},
		{workerWorkflow, "run: go build ./..."},
		{workerWorkflow, "run: go test ./..."},
		{workerWorkflow, "run: make check"},
		{workerWorkflow, "run: docker build ."},
		{workerWorkflow, "run: docker buildx build ."},
		{workerWorkflow, `run: sh scripts/release/build.sh "$GITHUB_SHA"`},
		{workerWorkflow, "- uses: actions/setup-go@d23441a48e516b6c34aea4fa41551a30e30af803"},
		{workerWorkflow, "- uses: actions/checkout@v6"},
	} {
		if len(breaches(c.name, c.line)) == 0 {
			t.Errorf("AC6: %s may hold %q", c.name, c.line)
		}
	}
	for _, c := range []struct{ name, line string }{
		{"host/x.go", `"name each program once, such as flyctl, or its absolute path"`},
		{workerWorkflow, "- uses: actions/checkout@d23441a48e516b6c34aea4fa41551a30e30af803"},
	} {
		if got := breaches(c.name, c.line); len(got) != 0 {
			t.Errorf("AC6: %q", got)
		}
	}
}

func TestNothingHereRunsFlyctlOrChangesItsSettings(t *testing.T) {
	list := exec.Command("git", "-C", repository, "ls-files", "-z", "--cached", "--others", "--exclude-standard")
	out, err := list.Output()
	if err != nil {
		t.Fatal(err)
	}
	names := strings.Split(strings.TrimRight(string(out), "\x00"), "\x00")
	if !slices.Contains(names, publishScript) || !slices.Contains(names, workerWorkflow) {
		t.Fatalf("AC6: the check does not read %s and %s", publishScript, workerWorkflow)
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

func TestTheOnlyWorkflowIsThatOfTheWorkersImage(t *testing.T) {
	entries, err := os.ReadDir(filepath.Join(repository, ".github", "workflows"))
	if err != nil || len(entries) != 1 || entries[0].Name() != filepath.Base(workerWorkflow) {
		t.Fatalf("the workflows are %v (%v)", entries, err)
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
