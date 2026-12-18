package integration

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/internal/v1x"
)

type v1Host struct {
	*hostFixture
	home, local, control, app, ghLog, sysLog string
}

func newV1Host(t *testing.T) *v1Host {
	t.Helper()
	f := newHostFixture(t)
	h := &v1Host{hostFixture: f, home: filepath.Join(f.root, "home")}
	h.local = filepath.Join(h.home, ".local", "bin")
	tools := filepath.Join(f.root, "bin")
	h.ghLog, h.sysLog = filepath.Join(f.root, "gh.log"), filepath.Join(f.root, "systemctl.log")
	writeExec := func(path, body string) {
		writeFile(t, path, body)
		if err := os.Chmod(path, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	writeExec(filepath.Join(tools, "gh"), "#!/bin/sh\nprintf '%s\\n' \"$*\" >> "+h.ghLog+"\necho https://github.com/acme/pull/7\n")
	writeExec(filepath.Join(tools, "systemctl"), "#!/bin/sh\necho \"$*\" >> "+h.sysLog+"\n")
	writeExec(filepath.Join(h.local, "satelle"), `#!/bin/sh
case "$1" in
version) echo "satelle 1.0.332 (commit b7dd431, built 2026-12-14T23:44:22Z)" ;;
ledger) echo '[{"item":"sto_1","local":3,"store":3,"state":"in sync"}]' ;;
init) [ "$2" = "--print" ] && [ "$3" = ".satelle/workflows/default.toml" ] && printf 'name = "default"\n' && exit 0; exit 1 ;;
*) exit 1 ;;
esac
`)
	writeExec(filepath.Join(h.local, "satelled"), "#!/bin/sh\nexit 0\n")
	gitPath, _ := exec.LookPath("git")
	f.env = append(f.env, "PATH="+h.local+string(os.PathListSeparator)+tools+string(os.PathListSeparator)+filepath.Dir(gitPath)+string(os.PathListSeparator)+"/usr/bin:/bin",
		"XDG_DATA_HOME="+filepath.Join(h.home, ".local", "share"), "XDG_CACHE_HOME="+filepath.Join(h.home, ".cache"))
	writeFile(t, filepath.Join(h.home, ".gitconfig"), "[user]\n\tname = Fixture\n\temail = fixture@example.com\n[commit]\n\tgpgsign = false\n")

	remotes := filepath.Join(f.remotes, "github.com", "acme")
	hostDir := filepath.Join(f.root, "host")
	repo := func(name string, files map[string]string) string {
		bare := filepath.Join(remotes, name+".git")
		f.git(f.root, "init", "-q", "--bare", "-b", "main", bare)
		seed := filepath.Join(f.root, "seed-"+name)
		f.git(f.root, "clone", "-q", bare, seed)
		for rel, body := range files {
			writeFile(t, filepath.Join(seed, rel), body)
		}
		f.git(seed, "add", "-A")
		f.git(seed, "commit", "-q", "-m", "Satelle 1.x")
		f.git(seed, "push", "-q", "origin", "HEAD:main")
		checkout := filepath.Join(hostDir, name)
		f.git(f.root, "clone", "-q", bare, checkout)
		return checkout
	}
	claudeHooks := `{"hooks":{"PreToolUse":[{"matcher":"Edit|Write|Bash","hooks":[{"type":"command","command":"satelle hook gate --harness claude"}]}]}}`
	h.control = repo("acme", map[string]string{
		".satelle/satelle.toml":           "[workflows]\ndefault = \"default\"\n\n[repo]\norigin = \"" + filepath.Join(remotes, "acme.git") + "\"\n",
		".satelle/repos.toml":             "[repos]\n[repos.app]\norigin = \"" + filepath.Join(remotes, "app.git") + "\"\nbase = \"main\"\n",
		".satelle/principles/small.md":    "---\ntitle: Small stories\ndescription: One behaviour per story.\n---\n\nKeep stories small.\n",
		".satelle/workflows/default.toml": "name = \"default\"\n",
		".claude/settings.json":           claudeHooks,
		".cursor/hooks.json":              `{"hooks":{"stop":[{"command":"satelle hook stopcheck --harness cursor"}]},"version":1}`,
		"README.md":                       "acme factory\n",
	})
	h.app = repo("app", map[string]string{
		"go.mod":                "module example.com/app\n\ngo 1.25\n",
		"main.go":               "package main\n\nfunc main() {}\n",
		".satelle/satelle.toml": "[workflows]\ndefault = \"delivery\"\n",
		".claude/settings.json": claudeHooks,
	})
	state := filepath.Join(h.home, ".satelle")
	writeFile(t, filepath.Join(state, "config.toml"), "[projects]\npaths = [\""+h.control+"\"]\n")
	writeFile(t, filepath.Join(state, "acme-1", "repo.path"), h.control)
	writeFile(t, filepath.Join(state, "app-2", "repo.path"), h.app)
	writeFile(t, filepath.Join(state, "acme-1", "ledger", "sto_1.jsonl"), "{}\n")
	for _, unit := range []string{"satelle.service", "satelle-sync.service", "satelle-sync.timer", "satelle-follow.service"} {
		writeFile(t, filepath.Join(h.home, ".config", "systemd", "user", unit), "[Unit]\n")
	}
	writeFile(t, filepath.Join(h.home, ".cache", "satelle-tmp-sto_1", "x"), "x")
	writeFile(t, filepath.Join(h.home, ".claude", "settings.json"), `{"model":"opus","hooks":{"Stop":[{"hooks":[{"type":"command","command":"satelle hook stopcheck --harness claude"}]}]}}`)
	return h
}

func TestMigrateHostPlanThroughTheCLIChangesNothingAC1(t *testing.T) {
	h := newV1Host(t)
	before := treeState(t, false, h.home, filepath.Join(h.root, "host"))
	out := h.expect(0, h.control, "migrate", "host", "--plan")
	for _, want := range []string{filepath.Join(h.local, "satelle") + "   satelle 1.0.332", filepath.Join(h.local, "satelled"), "satelle-follow.service",
		filepath.Join(h.home, ".claude", "settings.json"), "hook: satelle hook stopcheck --harness claude", filepath.Join(h.home, ".cache", "satelle-tmp-sto_1"),
		filepath.Join(h.home, ".satelle") + " -> ", "factory acme (" + h.control + "): synced", h.control + ": .claude/settings.json, .cursor/hooks.json",
		h.app + ": .claude/settings.json", "Nothing was changed (--plan)"} {
		if !strings.Contains(out, want) {
			t.Errorf("plan lacks %q:\n%s", want, out)
		}
	}
	if d := diffStates(before, treeState(t, false, h.home, filepath.Join(h.root, "host"))); len(d) != 0 {
		t.Fatalf("--plan changed the host: %v", d)
	}
}

func v1StoryLedger(t *testing.T, id string, events ...v1x.Event) string {
	t.Helper()
	it := v1x.Item{Summary: v1x.Summary{ID: id}, Events: events}
	if err := it.Seal(); err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	for _, e := range it.Events {
		line, err := json.Marshal(e)
		if err != nil {
			t.Fatal(err)
		}
		b.Write(append(line, '\n'))
	}
	return b.String()
}

func (h *v1Host) carriedStories(t *testing.T) []map[string]any {
	t.Helper()
	var out []map[string]any
	raw := h.expect(0, h.control, "story", "list", "--state", "unconfirmed", "--json")
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		t.Fatalf("story list --json: %v\n%s", err, raw)
	}
	return out
}

func trackedChanges(h *v1Host, dir string) string {
	var keep []string
	for _, line := range strings.Split(h.git(dir, "status", "--porcelain", "--untracked-files=all"), "\n") {
		if line != "" && !strings.Contains(line, ".satelle/runtime/") {
			keep = append(keep, line)
		}
	}
	return strings.Join(keep, "\n")
}

func TestMigrateRepoCarriesOpenStoriesIntoTheInboxAC1AC2AC3AC4AC5AC6(t *testing.T) {
	h := newV1Host(t)
	at := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	created, _ := json.Marshal(map[string]any{"kind": "story", "title": "Serve a health page", "status": "backlog", "repo": "app",
		"body": "As an operator, I want a health page, so that probes pass.", "criteria": []string{"Given the app, when GET /health, then 200"}})
	moved, _ := json.Marshal(map[string]any{"from": "backlog", "to": "in_progress"})
	ledger := filepath.Join(h.home, ".satelle", "acme-1", "ledger")
	writeFile(t, filepath.Join(ledger, "sto_1.jsonl"), v1StoryLedger(t, "sto_v1open",
		v1x.Event{ID: "e1", Kind: "item.created", Actor: "s1", At: at, Payload: created},
		v1x.Event{ID: "e2", Kind: "item.transitioned", Actor: "s1", At: at.Add(time.Hour), Payload: moved}))

	h.expect(0, h.control, "migrate", "host")
	if data, _ := os.ReadFile(filepath.Join(h.app, ".claude", "settings.json")); !strings.Contains(string(data), "Satelle 1.x hook stub") {
		t.Fatalf("the member's hooks were not stubbed:\n%s", data)
	}
	doctor := h.expect(1, h.control, "factory", "doctor")
	if !strings.Contains(doctor, "awaits migration") || !strings.Contains(doctor, "an agent ports its process") || !strings.Contains(doctor, "satelle migrate repo --plan") {
		t.Errorf("AC6: doctor in a checkout awaiting migration:\n%s", doctor)
	}

	before := treeState(t, false, h.home, filepath.Join(h.root, "host"))
	plan := h.expect(0, h.control, "migrate", "repo", "--plan")
	for _, want := range []string{"sto_v1open   in_progress   member app   Serve a health page", "archived by satelle migrate host in " + filepath.Join(h.home, ".local", "share", "satelle", "1x-archive"),
		"It writes and removes no process file", "Nothing was changed (--plan)"} {
		if !strings.Contains(plan, want) {
			t.Errorf("AC1 AC4: plan lacks %q:\n%s", want, plan)
		}
	}
	if d := diffStates(before, treeState(t, false, h.home, filepath.Join(h.root, "host"))); len(d) != 0 {
		t.Fatalf("AC1: --plan changed the host: %v", d)
	}

	stubbed := trackedChanges(h, h.control)
	out := h.expect(0, h.control, "migrate", "repo")
	draft := filepath.Join(h.control, ".satelle", "runtime", "migrate", "1x-stories", "sto_v1open.md")
	if !strings.Contains(out, "draft: "+draft) || !strings.Contains(out, "the process must be ported and applied") {
		t.Errorf("AC5: migrate repo without a policy:\n%s", out)
	}
	if data, err := os.ReadFile(draft); err != nil || !strings.Contains(string(data), "v1:sto_v1open") {
		t.Fatalf("AC5: draft %v\n%s", err, data)
	}
	if changed := trackedChanges(h, h.control); changed != stubbed {
		t.Fatalf("AC5: migrate repo changed files outside .satelle/runtime:\n%s\nbefore:\n%s", changed, stubbed)
	}
	if _, err := os.Stat(h.ghLog); err == nil {
		t.Fatal("AC6: migrate repo opened a pull request")
	}
	if branches := h.git(h.root, "-C", filepath.Join(h.remotes, "github.com", "acme", "acme.git"), "branch", "--list", "satelle-2-migration-*"); branches != "" {
		t.Fatalf("AC6: migrate repo pushed %s", branches)
	}

	h.git(h.control, "rm", "-r", "-q", "-f", "--", ".satelle", ".claude/settings.json", ".cursor/hooks.json")
	h.git(h.control, "commit", "-q", "-m", "Port the process by hand")
	writeFile(t, filepath.Join(h.control, ".satelle", ".gitignore"), "/runtime/\n*.local.toml\n")
	writeFile(t, filepath.Join(h.control, ".satelle", "satelle.toml"), "name = \"acme\"\nmode = \"observe\"\n\n[members.self]\norigin = \""+
		filepath.Join(h.remotes, "github.com", "acme", "acme.git")+"\"\n\n[members.app]\norigin = \""+filepath.Join(h.remotes, "github.com", "acme", "app.git")+"\"\n")
	h.git(h.control, "add", "-A", ".satelle")
	h.git(h.control, "commit", "-q", "-m", "The ported Satelle 2 substrate")
	h.expect(0, h.control, "init", "--first-ledger")
	h.expect(0, h.control, "policy", "apply", "main")

	out = h.expect(0, h.control, "migrate", "repo")
	if !strings.Contains(out, "carried sto_v1open (\"Serve a health page\") as ") || !strings.Contains(out, "unconfirmed in the inbox") {
		t.Fatalf("AC2: migrate repo with the policy applied:\n%s", out)
	}
	stories := h.carriedStories(t)
	if len(stories) != 1 || stories[0]["member"] != "app" || stories[0]["inbox"] != "unconfirmed" {
		t.Fatalf("AC2: unconfirmed stories %v", stories)
	}
	id, _ := stories[0]["id"].(string)
	show := h.expect(0, h.control, "show", id, "--json")
	for _, want := range []string{"Serve a health page", "Carried from Satelle 1.x story sto_v1open, status in_progress", "backlog to in_progress"} {
		if !strings.Contains(show, want) {
			t.Errorf("AC2: the carried story lacks %q:\n%s", want, show)
		}
	}
	if changed := trackedChanges(h, h.control); changed != "" {
		t.Fatalf("AC2: migrate repo changed files outside .satelle/runtime:\n%s", changed)
	}

	again := h.expect(0, h.control, "migrate", "repo")
	if !strings.Contains(again, "sto_v1open already carried as "+id) {
		t.Fatalf("AC3: a second migrate repo:\n%s", again)
	}
	if stories := h.carriedStories(t); len(stories) != 1 {
		t.Fatalf("AC3: the story was raised twice: %v", stories)
	}
}
