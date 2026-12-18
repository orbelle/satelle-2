package integration

import (
	"encoding/json"
	"fmt"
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
		filepath.Join(h.home, ".satelle") + " -> ", "synced with their store (1):\n    factory acme (" + h.control + ")\n", h.control + ": .claude/settings.json, .cursor/hooks.json",
		h.app + ": .claude/settings.json", "Nothing was changed (--plan)"} {
		if !strings.Contains(out, want) {
			t.Errorf("plan lacks %q:\n%s", want, out)
		}
	}
	if d := diffStates(before, treeState(t, false, h.home, filepath.Join(h.root, "host"))); len(d) != 0 {
		t.Fatalf("--plan changed the host: %v", d)
	}
}

func (h *v1Host) v1Story() {
	h.t.Helper()
	at := time.Date(2026, 5, 1, 9, 0, 0, 0, time.UTC)
	it := v1x.Item{Summary: v1x.Summary{ID: "sto_v1open"}, Events: []v1x.Event{
		{ID: "e1", Kind: "item.created", Actor: "ada", At: at, Payload: json.RawMessage(`{"kind":"story","title":"Serve a health page","body":"As an operator, I want a health page, so that probes pass.","criteria":["Given the app, when GET /health, then 200"],"status":"backlog","category":"feature","workflow":"delivery","repo":"app"}`)},
		{ID: "e2", Kind: "item.transitioned", Actor: "claude", At: at.Add(time.Hour), Payload: json.RawMessage(`{"from":"backlog","to":"code"}`)},
	}}
	if err := it.Seal(); err != nil {
		h.t.Fatal(err)
	}
	var b strings.Builder
	for _, e := range it.Events {
		line, err := json.Marshal(e)
		if err != nil {
			h.t.Fatal(err)
		}
		b.Write(line)
		b.WriteByte('\n')
	}
	ledger := filepath.Join(h.home, ".satelle", "acme-1", "ledger")
	if err := os.Remove(filepath.Join(ledger, "sto_1.jsonl")); err != nil {
		h.t.Fatal(err)
	}
	writeFile(h.t, filepath.Join(ledger, "sto_v1open.jsonl"), b.String())
}

func (h *v1Host) portByHand() {
	h.t.Helper()
	h.git(h.control, "rm", "-r", "-q", "-f", ".satelle", ".claude/settings.json", ".cursor/hooks.json")
	project := filepath.Join(h.control, ".satelle")
	copyPack(h.t, "jidoka-delivery", project)
	writeFile(h.t, filepath.Join(project, "workflows", "delivery.toml"), runnableDeliveryTOML)
	overlayKaikaku(h.t, project)
	writeFile(h.t, filepath.Join(project, ".gitignore"), "/runtime/\n*.local.toml\n")
	writeFile(h.t, filepath.Join(project, "satelle.toml"), fmt.Sprintf(`name = "acme"
mode = "observe"

[members.self]
origin = %q
main = "main"
default_workflow = "substrate"

[members.self.commands]
validate = "satelle validate --rev"
land = "sh .satelle/scripts/land.sh"
riskelle = "true"

[members.app]
origin = %q
main = "main"
default_workflow = "delivery"

[members.app.commands]
test = "true"
vet = "true"
pr = "sh .satelle/scripts/pr.sh"

[hooks.claude]
mode = "observe"

[jidoka]
repeat = 2
window = "14d"
refusals = 3
correction = "substrate"
`, filepath.Join(h.remotes, "github.com", "acme", "acme.git"), filepath.Join(h.remotes, "github.com", "acme", "app.git")))
	h.git(h.control, "add", "-A")
	h.git(h.control, "commit", "-q", "-m", "Port the process to Satelle 2")
	h.git(h.control, "push", "-q", "origin", "HEAD:main")
	h.git(h.app, "rm", "-r", "-q", "-f", ".satelle", ".claude/settings.json")
	h.git(h.app, "commit", "-q", "-m", "Remove the Satelle 1.x files")
	h.git(h.app, "push", "-q", "origin", "HEAD:main")
}

func TestMigrateRepoCarriesStoriesAfterAnAgentPortsTheProcessAC1AC2AC3AC4AC6(t *testing.T) {
	h := newV1Host(t)
	h.v1Story()
	plan := h.expect(0, h.control, "migrate", "repo", "--plan")
	for _, want := range []string{"sto_v1open   code   member app   Serve a health page", "It writes and removes no process file"} {
		if !strings.Contains(plan, want) {
			t.Errorf("AC1: plan lacks %q:\n%s", want, plan)
		}
	}
	for _, process := range []string{".satelle/workflows", ".satelle/satelle.toml", ".claude/settings.json", "pull request"} {
		if strings.Contains(plan, process) {
			t.Errorf("AC1: plan names %q:\n%s", process, plan)
		}
	}

	out := h.expect(0, h.control, "migrate", "host")
	t.Logf("migrate host:\n%s", out)
	if got, err := fixtureCommand(t, filepath.Join(h.local, "satelle"), "version").Output(); err != nil || !strings.HasPrefix(string(got), "satelle 2.") {
		t.Fatalf("satelle is not Satelle 2: %q %v", got, err)
	}
	doctor := h.expect(1, h.control, "factory", "doctor")
	if !strings.Contains(doctor, "awaits migration") || !strings.Contains(doctor, "an agent ports its process") {
		t.Errorf("doctor in a checkout awaiting migration:\n%s", doctor)
	}

	h.portByHand()
	h.expect(0, h.control, "init", "--first-ledger")
	h.expect(0, h.control, "principal", "add", "claude", "--kind", "agent", "--roles", "developer,planner")
	h.expect(0, h.control, "principal", "add", "grok", "--kind", "agent", "--roles", "reviewer")
	h.expect(0, h.control, "principal", "add", "gemini", "--kind", "agent", "--roles", "reviewer")
	h.expect(0, h.control, "validate", "--rev", "HEAD")
	h.expect(0, h.control, "policy", "apply", "main")
	tracked := h.git(h.control, "status", "--porcelain")

	carried := h.expect(0, h.control, "migrate", "repo")
	t.Logf("migrate repo:\n%s", carried)
	if !strings.Contains(carried, filepath.Join(h.home, ".local", "share", "satelle", "1x-archive")) || !strings.Contains(carried, "record.json") {
		t.Errorf("AC4: not read from the archive the host record names:\n%s", carried)
	}
	if !strings.Contains(carried, "raised 1.x story sto_v1open (status code) as ") || !strings.Contains(carried, "unconfirmed in the inbox") {
		t.Fatalf("AC2: %s", carried)
	}
	if got := h.git(h.control, "status", "--porcelain"); got != tracked {
		t.Errorf("AC2: migrate repo changed the checkout:\n%s", got)
	}
	unconfirmed := h.expect(0, h.control, "story", "list", "--state", "unconfirmed")
	if !strings.Contains(unconfirmed, "Serve a health page") {
		t.Errorf("AC2: story list --state unconfirmed:\n%s", unconfirmed)
	}
	again := h.expect(0, h.control, "migrate", "repo")
	if !strings.Contains(again, "1.x story sto_v1open was already carried as sto_") || !strings.Contains(again, "raised 0, 1 already carried") {
		t.Errorf("AC3: %s", again)
	}
	if _, err := os.Stat(h.ghLog); err == nil {
		t.Error("AC6: migrate repo opened a pull request")
	}
	if branches := h.git(h.root, "-C", filepath.Join(h.remotes, "github.com", "acme", "acme.git"), "branch", "--list", "satelle-2-migration-*"); branches != "" {
		t.Errorf("AC6: migrate repo pushed %s", branches)
	}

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
	if c := report.find("v1", ""); len(c) != 1 || c[0].Status != "pass" {
		t.Errorf("v1 check: %+v", c)
	}
}

func TestMigrateHostJSONListsEveryLedgerWithItsGroupAndPathAC4(t *testing.T) {
	h := newV1Host(t)
	orphan := filepath.Join(h.home, ".satelle", "tmp-sto_1-9", "ledger")
	writeFile(t, filepath.Join(orphan, "sto_9.jsonl"), "{}\n")
	writeFile(t, filepath.Join(h.home, ".satelle", "tmp-sto_1-9", "repo.path"), filepath.Join(h.root, "tmp", "gone"))
	cmd := exec.Command(h.bin, "migrate", "host", "--json")
	cmd.Dir, cmd.Env = h.control, commandEnv(t, h.env...)
	var stdout, stderr strings.Builder
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("migrate host --json: %v\n%s\n%s", err, stdout.String(), stderr.String())
	}
	var rec struct {
		Projects []struct{ Name, Path, Group, Archived string }
		State    string `json:"state"`
	}
	if err := json.Unmarshal([]byte(stdout.String()), &rec); err != nil {
		t.Fatalf("stdout is not one JSON object: %v\n%s", err, stdout.String())
	}
	got := map[string]string{}
	for _, p := range rec.Projects {
		got[p.Path] = p.Group
	}
	if got[h.control] != "synced" || got[orphan] != "orphaned" || len(got) != 2 {
		t.Fatalf("ledgers in --json: %v", got)
	}
	if !strings.Contains(stderr.String(), "state: moved") || !strings.Contains(stderr.String(), "orphaned (1)") {
		t.Errorf("progress is not on stderr:\n%s", stderr.String())
	}
	if _, err := os.Stat(filepath.Join(h.home, ".satelle")); !os.IsNotExist(err) {
		t.Error("the state directory is still in place")
	}
}
