package main

import (
	"bytes"
	"maps"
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
	swapWorkflow   = ".github/workflows/swap.yml"
	swapScript     = "scripts/release/swap.sh"
)

var (
	repository    = filepath.Join("..", "..")
	runsFly       = regexp.MustCompile(`(^|[\s;&|({"'` + "`" + `])(flyctl|fly)\s+[a-z-]+|exec\.Command(Context)?\([^)]*"(flyctl|fly)"|\$\{?FLYCTL\b|superfly/`)
	settingFlag   = regexp.MustCompile(`(^|[\s"'` + "`" + `])(--config|--env)([\s="'` + "`" + `]|$)`)
	buildsOrTests = regexp.MustCompile(`\bgo\s+(build|run|test|vet|install|generate)\b|\bmake\b|\bdocker\s+(build|buildx\s+(build|bake)|compose|run)\b|\bpodman\b|\bbuildah\b|\bgoreleaser\b|--remote-only|--local-only|--dockerfile|setup-go|docker/build-push-action|release/build\.sh|check-goals|_test\b`)
	usesAction    = regexp.MustCompile(`\buses:\s*(\S+)`)
	flyAction     = regexp.MustCompile(`\bsuperfly/flyctl-actions/setup-flyctl@`)
	swapCall      = regexp.MustCompile(`\bfly (status|machines list|config show|deploy|machine (start|stop) "\$id") --app "\$FLY_APP"`)
	anyFlag       = regexp.MustCompile(`\s(--?[a-z][a-z-]*)`)
	swapFlags     = []string{"--app", "--json", "--image", "--only-machines", "--update-only", "--ha", "--deploy-retries", "--yes"}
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
		runs := line
		switch {
		case name == swapWorkflow:
			runs = flyAction.ReplaceAllString(line, "")
		case name == swapScript && swapCall.MatchString(line):
			runs = swapCall.ReplaceAllString(line, "")
			for _, flag := range anyFlag.FindAllStringSubmatch(line, -1) {
				if !slices.Contains(swapFlags, flag[1]) {
					add("gives flyctl "+flag[1], line)
				}
			}
		}
		if runsFly.MatchString(runs) {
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
		{publishScript, `fly status --app "$FLY_APP" --json`},
		{swapScript, `fly deploy --app "$FLY_APP" --image x --config other.toml`},
		{swapScript, `fly deploy --app "$FLY_APP" --image x -c other.toml`},
		{swapScript, `fly deploy --app "$FLY_APP" --image x --env KEY=value`},
		{swapScript, "fly deploy --app \"$FLY_APP\" --image x \\\n\t-e KEY=value"},
		{swapScript, `fly deploy --app "$FLY_APP" --image x --vm-cpus 8`},
		{swapScript, `fly secrets set KEY=value --app "$FLY_APP"`},
		{swapScript, `fly scale count 3 --app "$FLY_APP"`},
		{swapScript, `fly machine update "$id" --app "$FLY_APP" --image x`},
		{swapScript, `fly status --app "$FLY_APP"; fly scale count 3`},
		{swapScript, `flyctl machine destroy m1`},
		{swapWorkflow, `run: flyctl deploy --app x`},
		{swapWorkflow, "- uses: superfly/flyctl-actions/setup-flyctl@master"},
		{swapWorkflow, "- uses: superfly/other@ed8efb33836e8b2096c7fd3ba1c8afe303ebbff1"},
		{workerWorkflow, "- uses: superfly/flyctl-actions/setup-flyctl@ed8efb33836e8b2096c7fd3ba1c8afe303ebbff1"},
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
		{swapWorkflow, "- uses: superfly/flyctl-actions/setup-flyctl@ed8efb33836e8b2096c7fd3ba1c8afe303ebbff1"},
		{swapScript, `fly status --app "$FLY_APP" --json`},
		{swapScript, `fly deploy --app "$FLY_APP" --image x --only-machines "$id" --update-only --yes`},
		{swapScript, `! among "$id" "$asleep" || fly machine start "$id" --app "$FLY_APP"`},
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
	if !slices.Contains(names, publishScript) || !slices.Contains(names, workerWorkflow) || !slices.Contains(names, swapWorkflow) || !slices.Contains(names, swapScript) {
		t.Fatalf("AC6: the check does not read each workflow and script of a release: %q", names)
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

func workflows(t *testing.T) map[string]string {
	t.Helper()
	dir := filepath.Join(repository, ".github", "workflows")
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	found := map[string]string{}
	for _, e := range entries {
		raw, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		found[".github/workflows/"+e.Name()] = string(raw)
	}
	return found
}

func TestTheOnlyWorkflowsAreThoseOfTheWorkersImageAndTheSwap(t *testing.T) {
	found := workflows(t)
	if len(found) != 2 || found[workerWorkflow] == "" || found[swapWorkflow] == "" {
		t.Fatalf("the workflows are %q", slices.Sorted(maps.Keys(found)))
	}
}

func parts(text, begin string) []string {
	at := regexp.MustCompile("(?m)^"+begin).FindAllStringIndex(text, -1)
	var found []string
	for i, a := range at {
		end := len(text)
		if i+1 < len(at) {
			end = at[i+1][0]
		}
		found = append(found, text[a[0]:end])
	}
	return found
}

func TestWorkflowsAreStartedByHandAndOnlyTheSwapReadsTheTokenOfFly(t *testing.T) {
	const token = "FLY_API_TOKEN: ${{ secrets.FLY_API_TOKEN }}\n"
	secret := regexp.MustCompile(`(?i)\bsecrets\b`)
	for name, text := range workflows(t) {
		var started []string
		for _, block := range parts(text, `\S`) {
			if rest, ok := strings.CutPrefix(block, "on:"); ok {
				for _, event := range parts(rest, ` {2}\S`) {
					started = append(started, strings.TrimSpace(strings.SplitN(event, "\n", 2)[0]))
				}
				if !strings.HasPrefix(rest, "\n") {
					started = append(started, rest)
				}
			}
		}
		if !slices.Equal(started, []string{"workflow_dispatch:"}) {
			t.Errorf("%s is started by %q", name, started)
		}
		if name != swapWorkflow && secret.MatchString(text) {
			t.Errorf("%s uses a secret", name)
		}
	}
	text := workflows(t)[swapWorkflow]
	_, jobs, _ := strings.Cut(text, "\njobs:\n")
	environments := map[string]bool{}
	for _, job := range parts(jobs, ` {2}\S`) {
		named := regexp.MustCompile(`(?m)^ {4}environment: (\S+)$`).FindStringSubmatch(job)
		if named == nil || environments[named[1]] {
			t.Fatalf("a job of the swap names no environment of its own:\n%s", job)
		}
		environments[named[1]] = true
		for _, step := range parts(job, ` {6}- `) {
			if swaps := strings.Contains(step, "run: sh "+swapScript+" "); swaps != (strings.Count(step, token) == 1) {
				t.Errorf("the token of Fly is not with the step that swaps the image, and with it alone:\n%s", step)
			}
		}
	}
	if all := secret.FindAllString(text, -1); len(environments) != 2 || len(all) != len(environments) {
		t.Errorf("the swap has the environments %v and uses %d secrets", environments, len(all))
	}
	if !strings.Contains(text, "\nconcurrency:\n  group: swap\n  cancel-in-progress: false\n  queue: max\n") {
		t.Error("a swap does not wait for the one before, or is dropped while it waits")
	}
}

func dispatched(t *testing.T, text, environment string, inputs map[string]string) func(string) string {
	t.Helper()
	_, declared, _ := strings.Cut(text, "\n    inputs:\n")
	declared, _, _ = strings.Cut(declared, "\n\n")
	values := map[string]string{
		"secrets.FLY_API_TOKEN": flyToken, "github.token": registryToken, "github.repository": "orbelle/satelle-2",
		"vars.FLY_APP": "app-" + environment, "vars.FLY_ORG": "org-" + environment, "vars.PUBLIC_ADDRESS": "https://" + environment + ".example",
	}
	for _, input := range parts(declared, ` {6}\S`) {
		name, _, _ := strings.Cut(strings.TrimSpace(input), ":")
		values["inputs."+name] = inputs[name]
	}
	expression := regexp.MustCompile(`\$\{\{ *(\S+) *\}\}`)
	return func(line string) string {
		return expression.ReplaceAllStringFunc(line, func(found string) string { return values[expression.FindStringSubmatch(found)[1]] })
	}
}

func TestTheWorkflowGivesTheServerAndThenTheHubTheReleaseItIsStartedWith(t *testing.T) {
	text := workflows(t)[swapWorkflow]
	named := regexp.MustCompile(`(?m)^run-name: (.*)$`).FindStringSubmatch(text)
	if named == nil || dispatched(t, text, "", map[string]string{"tag": "v2.3.4"})(named[1]) != "swap v2.3.4" {
		t.Errorf("the run is not named by the tag: %q", named)
	}
	_, all, _ := strings.Cut(text, "\njobs:\n")
	jobs := parts(all, ` {2}\S`)
	if len(jobs) != 2 {
		t.Fatalf("the swap has %d jobs", len(jobs))
	}
	for i, kind := range []string{"server", "hub"} {
		needs := regexp.MustCompile(`(?m)^ {4}needs: (.*)$`).FindStringSubmatch(jobs[i])
		if i == 0 && needs != nil || i == 1 && (needs == nil || !strings.HasPrefix(jobs[0], "  "+needs[1]+":\n")) {
			t.Errorf("the job of the %s waits for %q", kind, needs)
		}
		environment := "satelle-2-" + kind
		if !strings.Contains(jobs[i], "\n    environment: "+environment+"\n") {
			t.Fatalf("job %d does not wait for the confirmation of %s", i, environment)
		}
		steps := slices.DeleteFunc(parts(jobs[i], ` {6}- `), func(step string) bool { return !strings.Contains(step, "\n        run: ") })
		if len(steps) != 1 {
			t.Fatalf("the job of the %s runs %d commands", kind, len(steps))
		}
		given, command, _ := strings.Cut(steps[0], "\n        run: ")
		_, given, _ = strings.Cut(given, "\n        env:\n")
		s := newSwap(t)
		s.world.Fly.App, s.world.Fly.Org, s.world.Fly.Address = "app-"+environment, "org-"+environment, "https://"+environment+".example"
		before := digest([]byte("the image before"))
		s.world.Fly.Health[before] = standInHealth{"2.3.10", s.world.Fly.Health[before].Commit, true}
		start := func(inputs map[string]string) (string, error) {
			value := dispatched(t, text, environment, inputs)
			env := []string{"GITHUB_REF=refs/heads/main"}
			for _, line := range strings.Split(given, "\n") {
				name, setting, _ := strings.Cut(strings.TrimSpace(line), ": ")
				env = append(env, name+"="+value(setting))
			}
			cmd := exec.Command("sh", "-ec", value(strings.TrimSpace(command)))
			cmd.Dir = repository
			return s.runSwap(cmd, env)
		}
		out, err := start(map[string]string{"tag": s.tag})
		mustFail(t, kind+" without the way back", out, err, "refused", "runs v2.3.10, which is newer")
		out, err = start(map[string]string{"tag": s.tag, "way_back": s.tag})
		must(t, kind+" with the way back", out, err, s.world.Fly.App+" runs "+s.tag)
		image := flyRegistry + "/" + s.world.Fly.App + "@" + digest([]byte("the manifest of "+kind))
		if got := s.world.Fly.Releases; !slices.Equal(got, []string{image, image}) {
			t.Errorf("the job of the %s gave its app %q", kind, got)
		}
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
