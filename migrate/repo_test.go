package migrate

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/policy"
)

const storiesJSON = `[
  {"id":"sto_open1","kind":"story","title":"Add a health endpoint","body":"As an operator, I want /health, so that the probe passes.","criteria":["Given the service, when GET /health, then 200"],"status":"backlog","category":"feature","tags":["surface:api"],"repo":"app"},
  {"id":"sto_open2","kind":"story","title":"Tidy the process","body":"","status":"build","category":"chore"},
  {"id":"tas_1","kind":"task","title":"A task","status":"backlog"}
]`

func (f *fixture) repoMigrator() Repo {
	return Repo{Root: f.control, V1: filepath.Join(f.bin, "satelle"), Ignores: "/runtime/\n*.local.toml\n"}
}

func TestRepoPlanPrintsSubstrateRemovalsAndUnconvertedAC4(t *testing.T) {
	f := newFixture(t)
	writeFile(t, filepath.Join(f.root, "stories.json"), storiesJSON)
	before := tree(t, f.root)
	p, err := f.repoMigrator().Plan()
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	p.Print(&out)
	text := out.String()
	contains(t, "plan", text,
		"self   https://github.com/acme/acme-factory.git   main main   default workflow substrate",
		"app   https://github.com/acme/app.git   main main   default workflow delivery",
		"# test = \"go test -race -count=1 ./...\"   (suggested from go.mod; not written to satelle.toml", "# vet = \"go vet ./...\"", "validate = satelle validate --rev HEAD", "land = sh {scripts}/land.sh",
		".satelle/satelle.toml", ".satelle/workflows/delivery.toml", ".satelle/workflows/substrate.toml", ".satelle/gates.toml", ".satelle/agents.toml",
		".satelle/constitution.md   the factory constitution, carried from the 1.x principles (2)",
		".satelle/members/app/constitution.md", ".satelle/principles/start-small.md", ".satelle/principles/app-tests.md",
		".satelle/stories/inbox/sto_open1.md", ".satelle/stories/inbox/sto_open2.md",
		"1.x files it removes:", ".satelle/satelle.toml\n", ".satelle/repos.toml", ".satelle/workflows/default.toml", ".cursor/hooks.json", ".pi/extensions/satelle.ts",
		".claude/settings.json: 2 1.x hook entries removed",
		"member app ("+f.app+")", "  .satelle/satelle.toml",
		"what it cannot convert:", ".satelle/workflows: 1.x workflows", ".satelle/queues: 1.x queues", ".satelle/skills: 1.x skills",
		".satelle/repos/app/workflows: 1.x workflows", "[dispatch] in .satelle/satelle.toml", "[hook] inject")
	if strings.Contains(text, "tas_1") {
		t.Errorf("a 1.x task was exported as a story:\n%s", text)
	}
	if d := diff(before, tree(t, f.root)); len(d) != 0 {
		t.Fatalf("the plan changed something: %v", d)
	}

	files := map[string]string{}
	for _, w := range append(p.Write, p.Stories...) {
		files[w.Path] = string(w.Body)
	}
	contains(t, "satelle.toml", files[".satelle/satelle.toml"], "name = \"acme-factory\"", "[members.app]", "default_workflow = \"delivery\"")
	contains(t, "constitution", files[".satelle/constitution.md"], "title = \"acme-factory\"", "The control repository of the acme factory.", "Start small (principles/start-small.md): Each story is the smallest change")
	contains(t, "member constitution", files[".satelle/members/app/constitution.md"], "summary = \"Order-zero context for app, a Go service.\"", "app is a Go module.")
	for path, body := range files {
		if strings.HasSuffix(path, ".toml") {
			for _, line := range strings.Split(body, "\n") {
				if strings.HasPrefix(strings.TrimSpace(line), "#") {
					t.Errorf("%s carries a comment line %q", path, line)
				}
			}
		}
	}
	story, err := factory.ParseStory([]byte(files[".satelle/stories/inbox/sto_open1.md"]))
	if err != nil || story.Member != "app" || story.Title != "Add a health endpoint" || !strings.Contains(story.Body, "Given the service, when GET /health, then 200") {
		t.Fatalf("story draft: %+v %v", story, err)
	}
	if _, err := factory.ParseStory([]byte(files[".satelle/stories/inbox/sto_open2.md"])); err != nil {
		t.Fatalf("story draft without criteria: %v", err)
	}

	project := filepath.Join(t.TempDir(), ".satelle")
	for path, body := range withSuggested(p) {
		writeFile(t, filepath.Join(filepath.Dir(project), path), body)
	}
	pol, err := policy.Load(filepath.Dir(project), "")
	if err != nil {
		t.Fatalf("the written substrate does not load: %v", err)
	}
	auth := kernel.Authority{"claude": {Roles: []string{"planner", "developer"}}, "grok": {Roles: []string{"reviewer"}}, "gemini": {Roles: []string{"reviewer"}}}
	if ds := pol.Diagnose(auth); ds.HasErrors() {
		t.Fatalf("the written substrate does not validate: %v", ds.Errors())
	}
	if pol.Members["app"].Commands["test"] == "" || pol.Workflows["delivery"].Start != "backlog" || pol.Workflows["substrate"].Kind != "story" {
		t.Fatalf("policy: %+v", pol.Members)
	}
}

func TestRepoRefusesARepositoryNotOnSatelle1AC4(t *testing.T) {
	f := newFixture(t)
	writeFile(t, filepath.Join(f.app, ".satelle", "satelle.toml"), "name = \"app\"\nmode = \"observe\"\n")
	if err := os.Remove(filepath.Join(f.app, ".claude", "settings.json")); err != nil {
		t.Fatal(err)
	}
	_, err := Repo{Root: f.app}.Plan()
	var refusal *Refusal
	if !errors.As(err, &refusal) || !strings.Contains(err.Error(), "not governed by Satelle 1.x") {
		t.Fatalf("plan in a Satelle 2 repository: %v", err)
	}
}

func TestRepoApplyBranchPullRequestAndStoryDraftsAC3AC5(t *testing.T) {
	f := newFixture(t)
	f.packShipped()
	writeFile(t, filepath.Join(f.root, "stories.json"), storiesJSON)
	bareMain := runGit(t, f.root, "-C", filepath.Join(f.remotes, "acme-factory.git"), "rev-parse", "main")
	localMain := runGit(t, f.control, "rev-parse", "main")
	m := f.repoMigrator()
	p, err := m.Plan()
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Loss) != 0 || len(p.Refused) != 0 || p.Refusal() != nil {
		t.Fatalf("AC3: a pack-shipped process counted as the factory's own: %+v", p.Loss)
	}
	before := tree(t, f.control, f.app)
	var out bytes.Buffer
	res, err := m.Apply(p, &out)
	if err != nil {
		t.Fatalf("apply: %v\n%s", err, out.String())
	}
	if d := diff(before, tree(t, f.control, f.app)); len(d) != 0 {
		for _, line := range d {
			if !strings.Contains(line, string(filepath.Separator)+".git"+string(filepath.Separator)) {
				t.Errorf("the checkout's files changed: %s", line)
			}
		}
	}
	bare := filepath.Join(f.remotes, "acme-factory.git")
	if got := runGit(t, f.root, "-C", bare, "rev-parse", "main"); got != bareMain {
		t.Fatal("the default branch of origin was written")
	}
	if got := runGit(t, f.control, "rev-parse", "main"); got != localMain {
		t.Fatal("the local default branch was written")
	}
	if got := runGit(t, f.control, "rev-parse", "--abbrev-ref", "HEAD"); got != "main" {
		t.Fatalf("the checkout left main: %s", got)
	}
	listing := runGit(t, f.root, "-C", bare, "ls-tree", "-r", "--name-only", p.Branch)
	contains(t, "branch tree", listing, ".satelle/satelle.toml", ".satelle/workflows/delivery.toml", ".satelle/stories/inbox/sto_open1.md", ".satelle/stories/inbox/sto_open2.md", ".claude/settings.json")
	for _, gone := range []string{".satelle/repos.toml", ".satelle/queues/release-app.toml", ".cursor/hooks.json", ".pi/extensions/satelle.ts"} {
		if strings.Contains(listing, gone) {
			t.Errorf("the branch still holds 1.x file %s", gone)
		}
	}
	settings := runGit(t, f.root, "-C", bare, "show", p.Branch+":.claude/settings.json")
	if strings.Contains(settings, "satelle hook") || !strings.Contains(settings, "Bash(go test *)") {
		t.Errorf("the branch's .claude/settings.json:\n%s", settings)
	}
	appListing := runGit(t, f.root, "-C", filepath.Join(f.remotes, "app.git"), "ls-tree", "-r", "--name-only", p.Branch)
	if strings.Contains(appListing, ".satelle/") || !strings.Contains(appListing, "go.mod") {
		t.Errorf("member branch:\n%s", appListing)
	}
	gh, _ := os.ReadFile(f.ghLog)
	contains(t, "gh calls", string(gh), "pr create --head "+p.Branch+" --base main --title Move acme-factory from Satelle 1.x to Satelle 2", "--title Remove the Satelle 1.x files of app")
	if len(res.PRs) != 2 {
		t.Fatalf("pull requests: %v", res.PRs)
	}
	contains(t, "output", out.String(), "pull request https://github.com/acme/pr/1", "satelle init --first-ledger", "satelle story new FILE")
}

func TestRepoPlanSingleRepositoryValidatesAC4(t *testing.T) {
	f := newFixture(t)
	p, err := Repo{Root: f.app}.Plan()
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Members) != 1 || p.Members[0].Name != "self" || p.Members[0].Workflow != "delivery" || p.Members[0].Suggest["test"] != "go test -race -count=1 ./..." || p.Members[0].Commands["test"] != "" || p.Members[0].Commands["land"] == "" {
		t.Fatalf("members: %+v", p.Members)
	}
	var out bytes.Buffer
	p.Print(&out)
	contains(t, "plan", out.String(), ".satelle/satelle.toml\n", ".claude/settings.json: 2 1.x hook entries removed", "open 1.x stories: no Satelle 1.x binary")
	dir := t.TempDir()
	for path, body := range withSuggested(p) {
		writeFile(t, filepath.Join(dir, path), body)
	}
	pol, err := policy.Load(dir, "")
	if err != nil {
		t.Fatal(err)
	}
	auth := kernel.Authority{"claude": {Roles: []string{"planner", "developer"}}, "grok": {Roles: []string{"reviewer"}}, "gemini": {Roles: []string{"reviewer"}}}
	if ds := pol.Diagnose(auth); ds.HasErrors() {
		t.Fatalf("the single-repository substrate does not validate: %v", ds.Errors())
	}
}

func TestRepoRemovesSettingsThatHeldOnlyV1HooksAC4AC5(t *testing.T) {
	f := newFixture(t)
	writeFile(t, filepath.Join(f.app, ".claude", "settings.json"), `{"hooks": {"PreToolUse": [{"matcher": "Edit|Write", "hooks": [{"type": "command", "command": "satelle hook gate --harness claude"}]}]}}`)
	runGit(t, f.app, "commit", "-q", "-am", "hooks only")
	runGit(t, f.app, "push", "-q", "origin", "main")
	runGit(t, f.app, "update-ref", "refs/remotes/origin/main", "HEAD")
	p, err := Repo{Root: f.app}.Plan()
	if err != nil {
		t.Fatal(err)
	}
	if !slicesContains(p.Remove, ".claude/settings.json") {
		t.Fatalf("a settings file of only 1.x hooks is not removed: remove %v edit %+v", p.Remove, p.Edit)
	}
}

func TestRepoEditedSettingsKeepNoMatcherWithoutHooksAC4(t *testing.T) {
	f := newFixture(t)
	p, err := Repo{Root: f.app}.Plan()
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Edit) != 1 {
		t.Fatalf("edits: %+v", p.Edit)
	}
	body := string(p.Edit[0].Body)
	if strings.Contains(body, "matcher") || strings.Contains(body, "PreToolUse") || !strings.Contains(body, "Bash(go test *)") {
		t.Fatalf("edited settings:\n%s", body)
	}
}

func TestRepoWithoutVetDeclaresNoVetGateAC4AC7(t *testing.T) {
	for _, c := range []struct {
		name  string
		files map[string]string
	}{
		{"rust", map[string]string{"Cargo.toml": "[package]\nname = \"app\"\n"}},
		{"python", map[string]string{"pyproject.toml": "[project]\nname = \"app\"\n"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newFixture(t)
			if err := os.Remove(filepath.Join(f.app, "go.mod")); err != nil {
				t.Fatal(err)
			}
			for rel, body := range c.files {
				writeFile(t, filepath.Join(f.app, rel), body)
			}
			for _, root := range []string{f.app, f.control} {
				p, err := Repo{Root: root}.Plan()
				if err != nil {
					t.Fatal(err)
				}
				files := map[string]string{}
				for _, w := range p.Write {
					files[w.Path] = string(w.Body)
				}
				if strings.Contains(files[".satelle/gates.toml"], "vet") || strings.Contains(files[".satelle/workflows/delivery.toml"], "vet") {
					t.Fatalf("vet is required of members without it:\n%s\n%s", files[".satelle/gates.toml"], files[".satelle/workflows/delivery.toml"])
				}
				dir := t.TempDir()
				for path, body := range withSuggested(p) {
					writeFile(t, filepath.Join(dir, path), body)
				}
				pol, err := policy.Load(dir, "")
				if err != nil {
					t.Fatal(err)
				}
				auth := kernel.Authority{"claude": {Roles: []string{"planner", "developer"}}, "grok": {Roles: []string{"reviewer"}}, "gemini": {Roles: []string{"reviewer"}}}
				if ds := pol.Diagnose(auth); ds.HasErrors() {
					t.Fatalf("the substrate of %s does not validate: %v", root, ds.Errors())
				}
			}
		})
	}
}

func TestRepoMixedLanguageFactoryKeepsVetOffDeliveryAC7(t *testing.T) {
	f := newFixture(t)
	writeFile(t, filepath.Join(f.control, ".satelle", "repos.toml"), "[repos]\n[repos.app]\norigin = \"https://github.com/acme/app.git\"\nbase = \"main\"\n[repos.tool]\norigin = \"https://github.com/acme/tool.git\"\n")
	tool := filepath.Join(f.root, "work", "tool")
	f.repo(tool, "tool", map[string]string{"Cargo.toml": "[package]\nname = \"tool\"\n"})
	writeFile(t, filepath.Join(f.control, ".satelle", "repos.local.toml"), "[repos]\n[repos.app]\npath = \""+f.app+"\"\n[repos.tool]\npath = \""+tool+"\"\n")
	p, err := f.repoMigrator().Plan()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	for path, body := range withSuggested(p) {
		writeFile(t, filepath.Join(dir, path), body)
	}
	pol, err := policy.Load(dir, "")
	if err != nil {
		t.Fatal(err)
	}
	auth := kernel.Authority{"claude": {Roles: []string{"planner", "developer"}}, "grok": {Roles: []string{"reviewer"}}, "gemini": {Roles: []string{"reviewer"}}}
	if ds := pol.Diagnose(auth); ds.HasErrors() {
		t.Fatalf("the mixed-language substrate does not validate: %v", ds.Errors())
	}
	if p.Members[1].Name != "app" || p.Members[1].Suggest["vet"] == "" || p.Members[1].Commands["vet"] != "" {
		t.Fatalf("the Go member's vet command is not a suggestion only: %+v", p.Members[1])
	}
}

func withSuggested(p *RepoPlan) map[string]string {
	files := map[string]string{}
	for _, w := range p.Write {
		files[w.Path] = string(w.Body)
	}
	members := make([]Member, len(p.Members))
	for i, m := range p.Members {
		cmds := map[string]string{}
		for k, v := range m.Suggest {
			cmds[k] = v
		}
		for k, v := range m.Commands {
			cmds[k] = v
		}
		m.Commands = cmds
		members[i] = m
	}
	files[".satelle/satelle.toml"] = settingsTOML(p.Name, members)
	return files
}

func slicesContains(s []string, v string) bool {
	for _, x := range s {
		if x == v {
			return true
		}
	}
	return false
}

func endsInFlagWithoutValue(command string) bool {
	fields := strings.Fields(command)
	if len(fields) == 0 {
		return true
	}
	last := fields[len(fields)-1]
	return strings.HasPrefix(last, "-") && !strings.Contains(last, "=")
}

func TestRepoWritesCompleteMemberCommandsAC4(t *testing.T) {
	for _, incomplete := range []string{"satelle validate --rev", "sh land.sh --pr", ""} {
		if !endsInFlagWithoutValue(incomplete) {
			t.Fatalf("the check passes the incomplete command %q", incomplete)
		}
	}
	f := newFixture(t)
	for _, root := range []string{f.control, f.app} {
		p, err := Repo{Root: root}.Plan()
		if err != nil {
			t.Fatal(err)
		}
		dir := t.TempDir()
		for _, w := range p.Write {
			writeFile(t, filepath.Join(dir, w.Path), string(w.Body))
		}
		pol, err := policy.Load(dir, "")
		if err != nil {
			t.Fatal(err)
		}
		for name, m := range pol.Members {
			for key, command := range m.Commands {
				if endsInFlagWithoutValue(command) {
					t.Errorf("members.%s.commands.%s = %q ends in a flag without its value", name, key, command)
				}
				for _, word := range strings.Fields(command) {
					if rel, ok := strings.CutPrefix(word, policy.ScriptsPlaceholder+"/"); ok {
						if _, err := os.Stat(filepath.Join(dir, ".satelle", "scripts", rel)); err != nil {
							t.Errorf("members.%s.commands.%s names a script the migration does not write: %v", name, key, err)
						}
					}
				}
			}
		}
		if got := pol.Members["self"].Commands["validate"]; got != "satelle validate --rev HEAD" {
			t.Errorf("validate = %q: the check runs in a checkout of the revision, so it validates HEAD", got)
		}
		land := pol.Members["self"].Commands["land"]
		if land != "sh {scripts}/land.sh" {
			t.Fatalf("land = %q", land)
		}
		scripts := filepath.Join(dir, ".satelle", "scripts")
		run := func(item string) (string, error) {
			if err := os.Remove(f.ghLog); err != nil && !os.IsNotExist(err) {
				t.Fatal(err)
			}
			cmd := exec.Command("sh", "-c", strings.ReplaceAll(land, policy.ScriptsPlaceholder, policy.ShellQuote(scripts)), "satelle-land", item)
			cmd.Env = append(os.Environ(), "SATELLE_ITEM="+item)
			out, err := cmd.CombinedOutput()
			gh, _ := os.ReadFile(f.ghLog)
			return string(out) + string(gh), err
		}
		if out, err := run("sto_1a2b3c4d"); err != nil || !strings.Contains(out, "pr merge story/sto_1a2b3c4d --merge") {
			t.Fatalf("the land command with the item satelle land passes: %v\n%s", err, out)
		}
		if out, err := run(""); err == nil || !strings.Contains(out, "usage: land.sh") {
			t.Fatalf("the land command without an item: %v\n%s", err, out)
		}
	}
}
