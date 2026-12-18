package integration

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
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
story) echo '[{"id":"sto_v1open","kind":"story","title":"Serve a health page","body":"As an operator, I want a health page, so that probes pass.","criteria":["Given the app, when GET /health, then 200"],"status":"backlog","category":"feature","repo":"app"}]' ;;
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

func TestMigrateRepoRefusesAFactorysOwnProcessWithExit2AC1(t *testing.T) {
	h := newV1Host(t)
	writeFile(t, filepath.Join(h.control, ".satelle", "skills", "release", "SKILL.md"), "release the factory\n")
	writeFile(t, filepath.Join(h.control, ".satelle", "queues", "release.toml"), "name = \"release\"\n")
	h.git(h.control, "add", "-A")
	h.git(h.control, "commit", "-q", "-m", "Own process")
	h.git(h.control, "push", "-q", "origin", "HEAD:main")
	before := treeState(t, false, h.home, filepath.Join(h.root, "host"))
	out := h.expect(2, h.control, "migrate", "repo")
	for _, want := range []string{"changed nothing, pushed nothing and opened no pull request", "self: 0 workflows, 1 queue, 1 skill, 0 scripts, 0 tests",
		"list them with: satelle migrate repo --plan " + h.control, "--accept-loss queues,skills"} {
		if !strings.Contains(out, want) {
			t.Errorf("refusal lacks %q:\n%s", want, out)
		}
	}
	if d := diffStates(before, treeState(t, false, h.home, filepath.Join(h.root, "host"))); len(d) != 0 {
		t.Fatalf("a refused migrate repo changed the host: %v", d)
	}
	if _, err := os.Stat(h.ghLog); err == nil {
		t.Fatal("a refused migrate repo opened a pull request")
	}
	if branches := h.git(h.root, "-C", filepath.Join(h.remotes, "github.com", "acme", "acme.git"), "branch", "--list", "satelle-2-migration-*"); branches != "" {
		t.Fatalf("a refused migrate repo pushed %s", branches)
	}
	plan := h.expect(0, h.control, "migrate", "repo", "--plan")
	if !strings.Contains(plan, "Applying is refused until --accept-loss names queues, skills.") {
		t.Errorf("plan:\n%s", plan)
	}
	h.expect(0, h.control, "migrate", "repo", "--accept-loss", "queues,skills")
	if gh, _ := os.ReadFile(h.ghLog); !strings.Contains(string(gh), "Removed with no Satelle 2 counterpart") || !strings.Contains(string(gh), ".satelle/skills/release/SKILL.md") {
		t.Fatalf("the pull request does not list the accepted loss:\n%s", gh)
	}
}

func TestMigratedHostAndRepositoryPassSetupAndDoctorAC6AC7(t *testing.T) {
	h := newV1Host(t)
	out := h.expect(0, h.control, "migrate", "host")
	t.Logf("migrate host:\n%s", out)
	if got, err := exec.Command(filepath.Join(h.local, "satelle"), "version").Output(); err != nil || !strings.HasPrefix(string(got), "satelle 2.") {
		t.Fatalf("satelle is not Satelle 2: %q %v", got, err)
	}

	doctor := h.expect(1, h.control, "factory", "doctor")
	if !strings.Contains(doctor, "awaits migration") || !strings.Contains(doctor, "satelle migrate repo --plan") {
		t.Errorf("AC6: doctor in a checkout awaiting migration:\n%s", doctor)
	}
	if data, _ := os.ReadFile(filepath.Join(h.app, ".claude", "settings.json")); !strings.Contains(string(data), "Satelle 1.x hook stub") {
		t.Fatalf("AC6: the member's hooks were not stubbed:\n%s", data)
	}

	out = h.expect(0, h.control, "migrate", "repo")
	t.Logf("migrate repo:\n%s", out)
	gh, _ := os.ReadFile(h.ghLog)
	if strings.Count(string(gh), "pr create") != 2 {
		t.Fatalf("pull requests opened: %s", gh)
	}
	branch := ""
	for _, line := range strings.Split(out, "\n") {
		if _, after, ok := strings.Cut(line, ": committed on branch "); ok {
			branch = strings.TrimSpace(after)
		}
	}
	if branch == "" {
		t.Fatalf("no branch named:\n%s", out)
	}
	for _, c := range []struct{ checkout, bare string }{{h.control, "acme.git"}, {h.app, "app.git"}} {
		bare := filepath.Join(h.remotes, "github.com", "acme", c.bare)
		h.git(h.root, "-C", bare, "update-ref", "refs/heads/main", "refs/heads/"+branch)
		h.git(c.checkout, "checkout", "--", ".")
		h.git(c.checkout, "pull", "-q", "--ff-only")
	}
	if _, err := os.Stat(filepath.Join(h.control, ".satelle", "stories", "inbox", "sto_v1open.md")); err != nil {
		t.Fatalf("no story draft in the inbox: %v", err)
	}
	settingsPath := filepath.Join(h.control, ".satelle", "satelle.toml")
	settings, err := os.ReadFile(settingsPath)
	if err != nil || strings.Contains(string(settings), "go test") {
		t.Fatalf("satelle.toml carries a command inferred from go.mod: %v\n%s", err, settings)
	}
	writeFile(t, settingsPath, strings.Replace(string(settings), "[members.app.commands]\n", "[members.app.commands]\ntest = \"go test ./...\"\n", 1))
	h.git(h.control, "commit", "-q", "-am", "Declare app's test command")

	h.expect(0, h.control, "init", "--first-ledger")
	h.expect(0, h.control, "principal", "add", "claude", "--kind", "agent", "--roles", "developer,planner")
	h.expect(0, h.control, "principal", "add", "grok", "--kind", "agent", "--roles", "reviewer")
	h.expect(0, h.control, "principal", "add", "gemini", "--kind", "agent", "--roles", "reviewer")
	h.expect(0, h.control, "validate", "--rev", "HEAD")
	h.expect(0, h.control, "policy", "apply", "main")
	code, setup := h.satelle(h.control, "factory", "setup")
	t.Logf("factory setup (exit %d):\n%s", code, setup)
	if code == 1 {
		t.Fatalf("factory setup did not complete:\n%s", setup)
	}
	got, raw := h.satelle(h.control, "factory", "doctor", "--json")
	var report doctorJSON
	if err := json.Unmarshal([]byte(raw), &report); err != nil {
		t.Fatalf("doctor --json (exit %d): %v\n%s", got, err, raw)
	}
	for _, c := range report.Checks {
		if c.Status == "fail" && (c.Check == "v1" || c.Check == "install" || c.Check == "binary" || strings.Contains(c.Detail, "1.x")) {
			t.Errorf("a failure caused by a 1.x leftover: %+v", c)
		}
	}
	if c := report.find("v1", ""); len(c) != 1 || c[0].Status != "pass" {
		t.Errorf("v1 check: %+v", c)
	}
	if c := report.find("binary", ""); len(c) != 1 || c[0].Status != "pass" {
		t.Errorf("binary check: %+v", c)
	}
}

func TestMigrateHostJSONListsEveryLedgerWithItsGroupAndPathAC4(t *testing.T) {
	h := newV1Host(t)
	state := filepath.Join(h.home, ".satelle")
	gone := filepath.Join(h.root, "gone", "scratch")
	writeFile(t, filepath.Join(state, "scratch-3", "repo.path"), gone)
	writeFile(t, filepath.Join(state, "scratch-3", "ledger", "sto_3.jsonl"), "{}\n")
	cmd := exec.Command(h.bin, "migrate", "host", "--json")
	cmd.Dir, cmd.Env = h.control, cleanEnv(h.env...)
	var stdout, stderr strings.Builder
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("AC4: migrate host --json: %v\n%s\n%s", err, stdout.String(), stderr.String())
	}
	var rec struct {
		Archive  string `json:"archive"`
		Projects []struct {
			Group string `json:"group"`
			Path  string `json:"path"`
		} `json:"projects"`
	}
	if err := json.Unmarshal([]byte(stdout.String()), &rec); err != nil {
		t.Fatalf("AC4: stdout is not one JSON object: %v\n%s", err, stdout.String())
	}
	got := map[string]string{}
	for _, p := range rec.Projects {
		got[p.Path] = p.Group
	}
	if got[h.control] != "synced" || got[gone] != "orphaned" || len(got) != 2 {
		t.Fatalf("AC4: ledgers by path: %v\n%s", got, stdout.String())
	}
	if !strings.Contains(stderr.String(), "orphaned (1): 1.x ledgers naming a checkout") {
		t.Errorf("AC4: the apply's report is not on stderr:\n%s", stderr.String())
	}
	if _, err := os.Stat(filepath.Join(rec.Archive, "record.json")); err != nil {
		t.Errorf("AC4: no record beside the JSON: %v", err)
	}
}
