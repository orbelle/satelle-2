package integration

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// hostFixture is a factory whose control repository and members are bare
// repositories under one temporary root, and hosts that clone them. Every
// command runs with a temporary HOME and XDG_CONFIG_HOME, no display or
// browser, stdin closed and a PATH holding git and a stand-in claude CLI.
type hostFixture struct {
	t       *testing.T
	root    string
	bin     string
	env     []string
	remotes string
	// libOrigin is member lib's declared origin.
	libOrigin string
	gates     string
	commands  string
	agents    func(string) string
	selfRoute func(string) string
}

func newHostFixture(t *testing.T) *hostFixture {
	t.Helper()
	c := newCLI(t)
	root := commandRoot(t)
	f := &hostFixture{t: t, root: root, bin: c.bin, remotes: filepath.Join(root, "remotes")}
	tools := filepath.Join(root, "bin")
	for _, cli := range []string{"claude", "agy", "grok"} { // the agents' stand-in CLIs
		writeFile(t, filepath.Join(tools, cli), "#!/bin/sh\nexit 0\n")
		if err := os.Chmod(filepath.Join(tools, cli), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	gitPath, err := exec.LookPath("git")
	if err != nil {
		t.Skip("no git")
	}
	home := filepath.Join(root, "home")
	if err := os.MkdirAll(filepath.Join(home, ".config"), 0o700); err != nil {
		t.Fatal(err)
	}
	f.env = append(gitEnv(home), "PATH="+tools+string(os.PathListSeparator)+filepath.Dir(gitPath)+string(os.PathListSeparator)+"/usr/bin:/bin",
		"DISPLAY=", "WAYLAND_DISPLAY=", "BROWSER=", "SSH_AUTH_SOCK=", "GIT_SSH_COMMAND=", "GIT_ASKPASS=", "SSH_ASKPASS=", "TERM=dumb")
	f.libOrigin = filepath.Join(f.remotes, "lib.git")
	return f
}

// git runs git with the fixture's environment and a fixed identity.
func (f *hostFixture) git(dir string, args ...string) string {
	f.t.Helper()
	cmd := exec.Command("git", append([]string{"-c", "user.name=Fixture", "-c", "user.email=fixture@example.com", "-c", "commit.gpgsign=false"}, args...)...)
	cmd.Dir, cmd.Env = dir, commandEnv(f.t, f.env...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		f.t.Fatalf("git %v in %s: %v %s", args, dir, err, out)
	}
	return strings.TrimSpace(string(out))
}

// satelle runs the binary in dir, failing the test if it waits for input
// (it must finish within the timeout with stdin closed).
func (f *hostFixture) satelle(dir string, args ...string) (int, string) {
	f.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, f.bin, args...)
	cmd.Dir, cmd.Env, cmd.Stdin = dir, commandEnv(f.t, f.env...), nil
	out, err := cmd.CombinedOutput()
	if ctx.Err() != nil {
		f.t.Fatalf("satelle %v did not finish (waiting for input?): %s", args, out)
	}
	if _, ok := err.(*exec.ExitError); err != nil && !ok {
		f.t.Fatal(err)
	}
	return cmd.ProcessState.ExitCode(), string(out)
}

func (f *hostFixture) expect(code int, dir string, args ...string) string {
	f.t.Helper()
	got, out := f.satelle(dir, args...)
	if got != code {
		f.t.Fatalf("satelle %v: exit %d, want %d\n%s", args, got, code, out)
	}
	return out
}

// settings is the factory's satelle.toml: the packs' clean policy (see
// TestKaikakuAndonThroughTheCLI) with members app and lib.
func (f *hostFixture) settings() string {
	s := f.baseSettings()
	if f.selfRoute != nil {
		s = f.selfRoute(s)
	}
	return s
}

func (f *hostFixture) baseSettings() string {
	return fmt.Sprintf(`name = "fac"
mode = "observe"

[members.self]
origin = %q
main = "main"
default_workflow = "delivery"

[members.self.commands]
test = "true"
vet = "true"
pr = "sh .satelle/scripts/pr.sh"
validate = "satelle validate --rev"
land = "sh .satelle/scripts/land.sh"
riskelle = "true"

[members.app]
origin = %q
main = "main"

[members.lib]
origin = %q
main = "main"

[principals.claude]
kind = "agent"
roles = ["developer"]

[principals.grok]
kind = "agent"
roles = ["reviewer"]

[hooks.claude]
mode = "observe"

[jidoka]
repeat = 2
window = "14d"
refusals = 3
correction = "substrate"
`, filepath.Join(f.remotes, "control.git"), filepath.Join(f.remotes, "app.git"), f.libOrigin)
}

// bare creates the bare repository NAME.git under remotes with one commit
// on main.
func (f *hostFixture) bare(name string) string {
	f.t.Helper()
	bare := filepath.Join(f.remotes, name+".git")
	f.git(f.root, "init", "-q", "--bare", "-b", "main", bare)
	seed := filepath.Join(f.root, "seed-"+name)
	f.git(f.root, "clone", "-q", bare, seed)
	writeFile(f.t, filepath.Join(seed, "README.md"), name+"\n")
	f.git(seed, "add", ".")
	f.git(seed, "commit", "-q", "-m", "seed")
	f.git(seed, "push", "-q", "origin", "HEAD:main")
	return bare
}

// hubHost is the host that created the factory: satelle init, the policy
// committed and pushed to the control remote, an agent principal and the
// first apply. Its ledger is local (this host is the hub). It returns the
// control checkout.
func (f *hostFixture) hubHost() string {
	f.t.Helper()
	f.bare("app")
	if f.libOrigin == filepath.Join(f.remotes, "lib.git") {
		f.bare("lib")
	}
	control := filepath.Join(f.remotes, "control.git")
	f.git(f.root, "init", "-q", "--bare", "-b", "main", control)
	repo := filepath.Join(f.root, "hub", "fac")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		f.t.Fatal(err)
	}
	f.git(repo, "init", "-q", "-b", "main")
	f.git(repo, "remote", "add", "origin", control)
	f.expect(0, repo, "init")
	project := filepath.Join(repo, ".satelle")
	copyPack(f.t, "jidoka-delivery", project)
	writeFile(f.t, filepath.Join(project, "workflows", "delivery.toml"), runnableDeliveryTOML)
	overlayKaikaku(f.t, project)
	writeFile(f.t, filepath.Join(project, "satelle.toml"), strings.Replace(f.settings(), "test = \"true\"\n", "test = \"true\"\n"+f.commands, 1))
	if f.gates != "" {
		writeFile(f.t, filepath.Join(project, "gates.toml"), read(f.t, filepath.Join(project, "gates.toml"))+f.gates)
	}
	if f.agents != nil {
		writeFile(f.t, filepath.Join(project, "agents.toml"), f.agents(read(f.t, filepath.Join(project, "agents.toml"))))
	}
	f.git(repo, "add", ".")
	f.git(repo, "commit", "-q", "-m", "factory")
	f.git(repo, "push", "-q", "origin", "main")
	f.expect(0, repo, "principal", "add", "claude", "--kind", "agent", "--roles", "developer,planner")
	f.expect(0, repo, "principal", "add", "grok", "--kind", "agent", "--roles", "reviewer")
	f.expect(0, repo, "policy", "apply", "main")
	return repo
}

func (f *hostFixture) substrateHost() {
	f.t.Helper()
	f.bare("app")
	f.bare("lib")
	control := filepath.Join(f.remotes, "control.git")
	f.git(f.root, "init", "-q", "--bare", "-b", "main", control)
	seed := filepath.Join(f.root, "seed-control")
	f.git(f.root, "clone", "-q", control, seed)
	project := filepath.Join(seed, ".satelle")
	copyPack(f.t, "jidoka-delivery", project)
	writeFile(f.t, filepath.Join(project, "workflows", "delivery.toml"), runnableDeliveryTOML)
	overlayKaikaku(f.t, project)
	writeFile(f.t, filepath.Join(project, "satelle.toml"), f.settings())
	writeFile(f.t, filepath.Join(project, ".gitignore"), "/runtime/\n/hooks/\n/logs/\n*.local.toml\n.env\n*.log\n")
	f.git(seed, "add", ".")
	f.git(seed, "commit", "-q", "-m", "substrate")
	f.git(seed, "push", "-q", "origin", "HEAD:main")
}

// freshHost clones the control repository to DIR/fac, as a person does on
// a new host.
func (f *hostFixture) freshHost(dir string) string {
	f.t.Helper()
	checkout := filepath.Join(f.root, dir, "fac")
	f.git(f.root, "clone", "-q", filepath.Join(f.remotes, "control.git"), checkout)
	return checkout
}

type doctorJSON struct {
	Host, OS, Arch, Version, Commit string
	Checks                          []struct{ Check, Subject, Status, Detail, Fix string }
	Boundary                        *struct {
		Control, Runtime, Scratch string
		Members                   []struct{ Name, Checkout, Worktrees string }
	}
	Containment *struct {
		Roots []string
		Shell string
	} `json:"containment"`
}

func TestAC1FactoryDoctorPrintsTheBoundary(t *testing.T) {
	f := newHostFixture(t)
	f.hubHost()
	checkout := f.freshHost("nuc")
	host := filepath.Dir(checkout)
	if got, out := f.satelle(checkout, "factory", "setup", "--clone"); got != 0 && got != 2 {
		t.Fatalf("factory setup --clone: exit %d, want 0 or 2\n%s", got, out)
	}
	local := filepath.Join(checkout, ".satelle", "members.local.toml")
	body, err := os.ReadFile(local)
	if err != nil {
		t.Fatal(err)
	}
	scratch := filepath.Join(host, "scratch")
	writeFile(t, local, fmt.Sprintf("scratch = %q\n", scratch)+string(body))
	got, out := f.satelle(checkout, "factory", "doctor", "--json")
	var report doctorJSON
	if err := json.Unmarshal([]byte(out), &report); err != nil {
		t.Fatalf("doctor --json is not one JSON object: %v\n%s", err, out)
	}
	want := 0
	for _, c := range report.Checks {
		if c.Status == statusFailText {
			want = 1
		}
	}
	if got != want {
		t.Fatalf("doctor --json: exit %d, want %d\n%s", got, want, out)
	}
	b := report.Boundary
	if b == nil || b.Control != checkout || b.Runtime != filepath.Join(checkout, ".satelle", "runtime") || b.Scratch != scratch {
		t.Fatalf("boundary: %+v", b)
	}
	members := map[string][2]string{}
	for _, m := range b.Members {
		members[m.Name] = [2]string{m.Checkout, m.Worktrees}
	}
	for _, name := range []string{"app", "lib"} {
		if got := members[name]; got != [2]string{filepath.Join(host, name), filepath.Join(host, name+"-wt")} {
			t.Errorf("member %s: %v", name, got)
		}
	}
	if c := report.Containment; c == nil || c.Shell != "tripwire" || !slices.Contains(c.Roots, checkout) || !slices.Contains(c.Roots, scratch) {
		t.Errorf("containment: %+v", c)
	}
	if c := report.find("containment", "factory"); len(c) != 1 || c[0].Status != "pass" || strings.Contains(c[0].Detail, "not enforced") || c[0].Fix != "" {
		t.Errorf("AC4 containment check: %+v", c)
	}
	_, text := f.satelle(checkout, "factory", "doctor")
	if !strings.Contains(text, "the only paths a factory session may write: ") || !strings.Contains(text, scratch) {
		t.Errorf("text form lacks the boundary:\n%s", text)
	}
}

const statusFailText = "fail"

func (f *hostFixture) doctorJSON(dir string, code int) doctorJSON {
	f.t.Helper()
	got, out := f.satelle(dir, "factory", "doctor", "--json")
	if got != code {
		f.t.Fatalf("doctor --json: exit %d, want %d\n%s", got, code, out)
	}
	var r doctorJSON
	if err := json.Unmarshal([]byte(out), &r); err != nil {
		f.t.Fatalf("doctor --json is not one JSON object: %v\n%s", err, out)
	}
	return r
}

// find returns the checks of kind check whose subject is subject ("" any).
func (r doctorJSON) find(check, subject string) []struct{ Check, Subject, Status, Detail, Fix string } {
	var out []struct{ Check, Subject, Status, Detail, Fix string }
	for _, c := range r.Checks {
		if c.Check == check && (subject == "" || c.Subject == subject) {
			out = append(out, c)
		}
	}
	return out
}

// treeState records every entry under each root: its mode, its content
// digest and, with times, its modification time. Git's lock files are left
// out, and an entry that vanishes while it is read is absent.
func treeState(t *testing.T, times bool, roots ...string) map[string]string {
	t.Helper()
	out := map[string]string{}
	for _, root := range roots {
		err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			if err != nil {
				return err
			}
			if strings.HasSuffix(p, "-shm") || gitLockFile(p) {
				return nil
			}
			v, ok, err := entryState(p, times)
			if ok {
				out[p] = v
			}
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	return out
}

func gitLockFile(p string) bool {
	return strings.HasSuffix(p, ".lock") && slices.Contains(strings.Split(filepath.ToSlash(p), "/"), ".git")
}

func entryState(p string, times bool) (string, bool, error) {
	info, err := os.Lstat(p)
	if errors.Is(err, fs.ErrNotExist) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	v := info.Mode().String()
	switch {
	case info.Mode().IsRegular():
		data, err := os.ReadFile(p)
		if errors.Is(err, fs.ErrNotExist) {
			return "", false, nil
		}
		if err != nil {
			return "", false, err
		}
		v += fmt.Sprintf(" %x", sha256.Sum256(data))
		if times {
			v += " " + info.ModTime().String()
		}
	case info.Mode()&fs.ModeSymlink != 0:
		target, _ := os.Readlink(p)
		v += " -> " + target
	}
	return v, true, nil
}

func diffStates(before, after map[string]string) []string {
	var diff []string
	for p, v := range before {
		if w, ok := after[p]; !ok {
			diff = append(diff, "removed "+p)
		} else if w != v {
			diff = append(diff, "changed "+p)
		}
	}
	for p := range after {
		if _, ok := before[p]; !ok {
			diff = append(diff, "added "+p)
		}
	}
	slices.Sort(diff)
	return diff
}

var absPath = regexp.MustCompile(`(?:^|[\s"'(=])(/[^\s"',;)\]]+)`)

func TestFactorySetupOnAFreshHost(t *testing.T) {
	f := newHostFixture(t)
	f.substrateHost()
	checkout := f.freshHost("nuc")
	host := filepath.Dir(checkout)
	f.git(checkout, "config", "user.name", "Ada Lovelace")
	controlMain := f.git(f.root, "--git-dir", filepath.Join(f.remotes, "control.git"), "rev-parse", "main")

	before := treeState(t, true, host)
	out := f.expect(1, checkout, "init")
	if !strings.Contains(out, "existing factory") || !strings.Contains(out, "satelle factory setup") || strings.Contains(out, "mv ") {
		t.Fatalf("init in a fresh clone: %s", out)
	}
	if d := diffStates(before, treeState(t, true, host)); len(d) != 0 {
		t.Fatalf("init changed the clone: %v", d)
	}

	f.env = append(f.env, "CLAUDECODE=1")
	setup := f.expect(0, checkout, "factory", "setup")
	t.Logf("setup on a fresh host:\n%s", setup)
	t.Run("AC2", func(t *testing.T) {
		for _, want := range []string{
			"ledger: done: created the first ledger of factory \"fac\" at " + filepath.Join(checkout, ".satelle", "runtime") + " from control branch main",
			"principals: done: granted claude (agent developer), grok (agent reviewer) by adalovelace",
			"policy: done: applied policy ",
			"member app: done: cloned " + filepath.Join(f.remotes, "app.git") + " at main into " + filepath.Join(host, "app"),
			"member lib: done: cloned ",
			"harness claude: done: satelle install --harness claude: rules from ",
			"doctor: done: ",
		} {
			if !strings.Contains(setup, want) {
				t.Errorf("setup output lacks %q", want)
			}
		}
		steps := regexp.MustCompile(`(?m)^(ledger|principals|policy|member \S+|harness \S+|harness files|doctor): (done|already done|to commit|skipped): `)
		if n := len(steps.FindAllString(setup, -1)); n != 11 {
			t.Errorf("%d step lines, want 11", n)
		}
		for _, name := range []string{"app", "lib"} {
			if info, err := os.Stat(filepath.Join(host, name+"-wt")); err != nil || !info.IsDir() {
				t.Errorf("worktree root for %s not created: %v", name, err)
			}
		}
		report := f.doctorJSON(checkout, 0)
		for _, kind := range []string{"substrate", "member", "agent"} {
			for _, c := range report.find(kind, "") {
				if c.Status != "pass" {
					t.Errorf("%s check did not pass: %+v", kind, c)
				}
			}
		}
		if c := report.find("control", "HEAD"); len(c) != 1 || c[0].Status != "pass" {
			t.Errorf("HEAD is not the applied revision: %+v", c)
		}
		raw, _ := json.Marshal(report)
		for _, text := range []string{setup, string(raw)} {
			for _, m := range absPath.FindAllStringSubmatch(text, -1) {
				if !strings.HasPrefix(m[1], f.root+"/") && m[1] != f.bin {
					t.Errorf("path %q is outside the temporary root %s", m[1], f.root)
				}
			}
		}
	})
	t.Run("AC4", func(t *testing.T) {
		var state struct {
			Authority map[string]struct {
				Roles  []string
				Person bool
			}
			Events []struct{ Actor, Operation, Evidence string }
		}
		if err := json.Unmarshal([]byte(f.expect(0, checkout, "status", "--raw")), &state); err != nil {
			t.Fatal(err)
		}
		owner := state.Authority["adalovelace"]
		if !owner.Person || !slices.Contains(owner.Roles, "owner") {
			t.Errorf("the owner is not the person the git identity names: %+v", state.Authority)
		}
		for name, p := range state.Authority {
			if !p.Person && slices.Contains(p.Roles, "owner") {
				t.Errorf("agent principal %s holds owner", name)
			}
		}
		init := state.Events[0]
		if init.Operation != "init" || init.Actor != "adalovelace" || !strings.Contains(init.Evidence, `"run_by":"claude"`) || !strings.Contains(init.Evidence, `"run_by_kind":"agent"`) {
			t.Errorf("init event: %+v", init)
		}
		if !strings.Contains(setup, "owner adalovelace (git identity \"Ada Lovelace\"") || !strings.Contains(setup, "run by agent claude") {
			t.Errorf("setup does not name the owner and who ran it")
		}
	})
	t.Run("AC5", func(t *testing.T) {
		want := "harness files: to commit: .claude/settings.json, .satelle/harness/claude.manifest differ from the tracked ones; commit them on a branch and open a pull request (setup never pushes to main): git switch -c setup/harness-files && git add -- .claude/settings.json .satelle/harness/claude.manifest && git commit -m \"Commit the regenerated harness files\" && git push -u origin setup/harness-files && gh pr create --base main --fill"
		if !strings.Contains(setup, want) {
			t.Errorf("setup lacks %q", want)
		}
		if after := f.git(f.root, "--git-dir", filepath.Join(f.remotes, "control.git"), "rev-parse", "main"); after != controlMain {
			t.Errorf("the control branch moved: %s -> %s", controlMain, after)
		}
		if refs := f.git(f.root, "--git-dir", filepath.Join(f.remotes, "control.git"), "for-each-ref", "--format=%(refname)"); refs != "refs/heads/main" {
			t.Errorf("setup pushed: %s", refs)
		}
	})
	t.Run("AC3", func(t *testing.T) {
		f.git(checkout, "add", "--", ".claude/settings.json", ".satelle/harness/claude.manifest")
		f.git(checkout, "commit", "-q", "-m", "harness files")
		again := f.expect(0, checkout, "factory", "setup")
		for _, step := range []string{"ledger", "principals", "policy", "member self", "member app", "member lib", "harness claude", "harness files"} {
			if !strings.Contains(again, "\n"+step+": already done: ") && !strings.HasPrefix(again, step+": already done: ") {
				t.Errorf("%s is not reported as already done:\n%s", step, again)
			}
		}
		if strings.Contains(again, ": done: ") && !strings.Contains(again, "doctor: done: ") {
			t.Errorf("a second setup did something:\n%s", again)
		}
		before := treeState(t, false, host, filepath.Join(f.root, "home"))
		f.expect(0, checkout, "factory", "setup")
		if d := diffStates(before, treeState(t, false, host, filepath.Join(f.root, "home"))); len(d) != 0 {
			t.Fatalf("a third setup changed: %v", d)
		}
	})
}

// AC1, AC7: on the host that is the hub, doctor prints one line per check
// (pass, warn or fail, the subject, the fix for a warn or fail) and writes
// nothing to the checkouts, .satelle/ (runtime/ included) or
// $XDG_CONFIG_HOME; it exits 0 with no failure and 1 with one, in both forms.
// AC10: setup runs satelle install --harness claude and prints the steps for
// a person; a second run changes nothing.
func TestFactoryDoctorOnTheHubHost(t *testing.T) {
	f := newHostFixture(t)
	repo := f.hubHost()
	host := filepath.Dir(repo)

	out := f.expect(0, repo, "factory", "setup")
	for _, want := range []string{"harness claude: done: satelle install --harness claude: rules from", "harness files: to commit: .claude/settings.json",
		"ledger: already done: this host holds the factory's ledger", "principals: already done: claude, grok hold their declared roles",
		"satelle service install", "loginctl enable-linger", "doctor: done: "} {
		if !strings.Contains(out, want) {
			t.Errorf("setup lacks %q:\n%s", want, out)
		}
	}
	if _, err := os.Stat(filepath.Join(repo, ".claude", "settings.json")); err != nil {
		t.Fatalf("install did not run: %v", err)
	}
	before := treeState(t, false, host, filepath.Join(f.root, "home"))
	f.expect(0, repo, "factory", "setup")
	if d := diffStates(before, treeState(t, false, host, filepath.Join(f.root, "home"))); len(d) != 0 {
		t.Fatalf("a second setup changed: %v", d)
	}

	xdg := filepath.Join(f.root, "home", ".config")
	writeFile(t, filepath.Join(xdg, "satelle", "keep.toml"), "# present before the doctor runs\n")
	before = treeState(t, true, host, xdg)
	text := f.expect(0, repo, "factory", "doctor")
	t.Logf("doctor on the hub host:\n%s", text)
	lines := strings.Split(strings.TrimSpace(text), "\n")
	line := regexp.MustCompile(`^(pass|warn|fail)  \S+ +\S.*: `)
	for _, l := range lines[:len(lines)-1] {
		if !line.MatchString(l) {
			t.Errorf("not a check line: %q", l)
		}
		if !strings.HasPrefix(l, "pass") && !strings.Contains(l, "  fix: ") {
			t.Errorf("a warn or fail without its fix: %q", l)
		}
	}
	if !strings.HasPrefix(lines[len(lines)-1], "factory doctor: ") || !strings.Contains(text, "pass  hub       local hub: this host is the hub") {
		t.Errorf("doctor output:\n%s", text)
	}
	report := f.doctorJSON(repo, 0)
	if d := diffStates(before, treeState(t, true, host, xdg)); len(d) != 0 {
		t.Fatalf("doctor wrote: %v", d)
	}
	if c := report.find("hub", "local hub"); len(c) != 2 || c[1].Status != "warn" || !strings.Contains(c[1].Detail, "SPEC 22.1") {
		t.Errorf("local hub: %+v", c)
	}

	// AC4: the member's origin differs from the declared one: a failure, in
	// both forms, naming member add.
	app := filepath.Join(host, "app")
	f.git(app, "remote", "set-url", "origin", filepath.Join(f.remotes, "other.git"))
	before = treeState(t, true, host, xdg)
	text = f.expect(1, repo, "factory", "doctor")
	if !strings.Contains(text, "fail  member    app: checkout "+app+" has origin "+filepath.Join(f.remotes, "other.git")) || !strings.Contains(text, "satelle member add app --checkout PATH --worktrees PATH") {
		t.Errorf("origin mismatch:\n%s", text)
	}
	f.doctorJSON(repo, 1)
	if d := diffStates(before, treeState(t, true, host, xdg)); len(d) != 0 {
		t.Fatalf("a failing doctor wrote: %v", d)
	}
	f.git(app, "remote", "set-url", "origin", filepath.Join(f.remotes, "app.git"))
	f.expect(0, repo, "factory", "doctor")

	// AC4, AC6: the two machine-local files are read apart. A corrupt
	// hub.local.toml fails the hub check alone and the members are still
	// checked; a corrupt members.local.toml fails the member check alone and
	// the hub is still checked.
	hubLocal := filepath.Join(repo, ".satelle", "hub.local.toml")
	writeFile(t, hubLocal, "hub = [not toml\n")
	report = f.doctorJSON(repo, 1)
	if c := report.find("hub", ".satelle/hub.local.toml"); len(c) != 1 || c[0].Status != "fail" || !strings.Contains(c[0].Fix, "join again") {
		t.Errorf("corrupt hub.local.toml: %+v", c)
	}
	if c := report.find("member", "app"); len(c) == 0 || c[0].Status != "pass" {
		t.Errorf("members unchecked beside a corrupt hub.local.toml: %+v", c)
	}
	if c := report.find("member", ".satelle/members.local.toml"); len(c) != 0 {
		t.Errorf("a corrupt hub.local.toml blamed members.local.toml: %+v", c)
	}
	if err := os.Remove(hubLocal); err != nil {
		t.Fatal(err)
	}
	membersLocal := filepath.Join(repo, ".satelle", "members.local.toml")
	kept, err := os.ReadFile(membersLocal)
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, membersLocal, "[members.app\n")
	report = f.doctorJSON(repo, 1)
	if c := report.find("member", ".satelle/members.local.toml"); len(c) != 1 || c[0].Status != "fail" {
		t.Errorf("corrupt members.local.toml: %+v", c)
	}
	if c := report.find("hub", "local hub"); len(c) != 2 || c[0].Status != "pass" {
		t.Errorf("hub unchecked beside a corrupt members.local.toml: %+v", c)
	}
	if c := report.find("hub", ".satelle/hub.local.toml"); len(c) != 0 {
		t.Errorf("a corrupt members.local.toml blamed hub.local.toml: %+v", c)
	}
	writeFile(t, membersLocal, string(kept))
}

// AC2: the control checkout's origin, the applied revision, HEAD and the
// substrate's uncommitted changes.
func TestFactoryDoctorControlChecks(t *testing.T) {
	f := newHostFixture(t)
	repo := f.hubHost()
	declared := filepath.Join(f.remotes, "control.git")
	control := func(dir string) map[string]struct{ Check, Subject, Status, Detail, Fix string } {
		out := map[string]struct{ Check, Subject, Status, Detail, Fix string }{}
		_, text := f.satelle(dir, "factory", "doctor", "--json")
		var r doctorJSON
		if err := json.Unmarshal([]byte(text), &r); err != nil {
			t.Fatalf("%v: %s", err, text)
		}
		for _, c := range r.find("control", "") {
			out[c.Subject] = c
		}
		return out
	}
	if c := control(repo); c["origin"].Status != "pass" || c["HEAD"].Status != "pass" || c[".satelle/"].Status != "pass" {
		t.Fatalf("a clean hub host: %+v", c)
	}
	// Userinfo and .git are ignored; another repository is a failure.
	f.git(repo, "remote", "set-url", "origin", "file://"+strings.TrimSuffix(declared, ".git"))
	if c := control(repo)["origin"]; c.Status != "fail" || c.Fix != "git remote set-url origin "+declared {
		t.Fatalf("another origin: %+v", c)
	}
	f.git(repo, "remote", "set-url", "origin", declared+"/")
	if c := control(repo)["origin"]; c.Status != "pass" {
		t.Fatalf("a trailing slash: %+v", c)
	}
	f.git(repo, "remote", "set-url", "origin", declared)
	// HEAD past the applied revision, and an uncommitted substrate file.
	writeFile(t, filepath.Join(repo, "NOTES.md"), "later\n")
	f.git(repo, "add", "NOTES.md")
	f.git(repo, "commit", "-q", "-m", "later")
	writeFile(t, filepath.Join(repo, ".satelle", "notes.md"), "draft\n")
	c := control(repo)
	if c["HEAD"].Status != "warn" || !strings.Contains(c["HEAD"].Detail, "is not the applied revision") {
		t.Fatalf("HEAD: %+v", c["HEAD"])
	}
	if c[".satelle/"].Status != "warn" || !strings.Contains(c[".satelle/"].Detail, ".satelle/notes.md") {
		t.Fatalf(".satelle/: %+v", c[".satelle/"])
	}
	// The applied revision is not a commit in a checkout that lacks it: a
	// host whose ledger names a revision it has not fetched.
	other := f.freshHost("other")
	f.git(other, "commit", "-q", "--amend", "-m", "rewritten")
	f.git(other, "update-ref", "-d", "refs/remotes/origin/main")
	f.git(other, "remote", "set-head", "origin", "-d")
	f.git(other, "reflog", "expire", "--expire=now", "--all")
	f.git(other, "gc", "-q", "--prune=now")
	copyTree(t, filepath.Join(repo, ".satelle", "runtime"), filepath.Join(other, ".satelle", "runtime"))
	if c := control(other)["applied revision"]; c.Status != "fail" || c.Fix != "git fetch origin" || !strings.Contains(c.Detail, "is not a commit in this checkout") {
		t.Fatalf("unfetched applied revision: %+v", c)
	}
}

func copyTree(t *testing.T, from, to string) {
	t.Helper()
	err := filepath.WalkDir(from, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(from, p)
		target := filepath.Join(to, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o700)
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		return os.WriteFile(target, data, 0o600)
	})
	if err != nil {
		t.Fatal(err)
	}
}

// AC3: validate's checks at the revision (HEAD before the first apply): an
// error fails and a warning warns, naming file and location; an absolute
// path in a member command that this host lacks warns, suggesting {scripts}.
func TestFactoryDoctorSubstrateChecks(t *testing.T) {
	f := newHostFixture(t)
	f.hubHost()
	checkout := f.freshHost("nuc")
	settings := filepath.Join(checkout, ".satelle", "satelle.toml")
	missing := filepath.Join(f.root, "elsewhere", ".satelle", "scripts", "land.sh")
	writeFile(t, settings, strings.Replace(f.settings(), "test = \"true\"\n", "test = \"true\"\ndeploy = \"sh "+missing+" {sha} {main} {remote}\"\n", 1))
	f.git(checkout, "commit", "-q", "-am", "deploy")
	r := f.doctorJSON(checkout, 1)
	c := r.find("substrate", ".satelle/satelle.toml:members.self.commands.deploy")
	if len(c) != 1 || c[0].Status != "warn" || !strings.Contains(c[0].Detail, missing) || !strings.Contains(c[0].Fix, "{scripts}/land.sh") {
		t.Fatalf("host path: %+v", r.find("substrate", ""))
	}
	// A station that names a missing next station: validate's error, a fail
	// naming the file; members and agents are still checked.
	flow := filepath.Join(checkout, ".satelle", "workflows", "delivery.toml")
	writeFile(t, flow, strings.Replace(runnableDeliveryTOML, `wait = "candidate", next = "done" }`, `wait = "candidate", next = "nowhere" }`, 1))
	f.git(checkout, "commit", "-q", "-am", "broken")
	r = f.doctorJSON(checkout, 1)
	failed := false
	for _, c := range r.find("substrate", "") {
		if c.Status == "fail" && strings.HasPrefix(c.Subject, ".satelle/workflows/delivery.toml:") {
			failed = true
		}
	}
	if !failed {
		t.Fatalf("no substrate failure naming the workflow file: %+v", r.find("substrate", ""))
	}
	if len(r.find("member", "app")) == 0 || len(r.find("agent", "claude")) == 0 {
		t.Fatalf("members and agents not checked under a policy error: %+v", r.Checks)
	}
}

// AC4: each member's place on this host.
func TestFactoryDoctorMemberChecks(t *testing.T) {
	f := newHostFixture(t)
	f.hubHost()
	checkout := f.freshHost("nuc")
	host := filepath.Dir(checkout)
	app, lib := filepath.Join(host, "app"), filepath.Join(host, "lib")
	f.git(f.root, "clone", "-q", filepath.Join(f.remotes, "app.git"), app)
	f.git(f.root, "clone", "-q", f.libOrigin, lib)
	local := filepath.Join(checkout, ".satelle", "members.local.toml")
	member := func(name, entry string) struct{ Check, Subject, Status, Detail, Fix string } {
		t.Helper()
		writeFile(t, local, entry)
		for _, c := range f.doctorJSON(checkout, 1).find("member", name) {
			if c.Status != "pass" {
				return c
			}
		}
		return f.doctorJSON(checkout, 1).find("member", name)[0]
	}
	entry := func(name, checkout, worktrees string) string {
		return fmt.Sprintf("[members.%s]\ncheckout = %q\nworktrees = %q\n", name, checkout, worktrees)
	}
	libOK := entry("lib", lib, lib+"-wt")
	cases := []struct {
		name, entry, status, detail, fix string
	}{
		{"no entry", libOK, "fail", "no entry in .satelle/members.local.toml", "satelle factory setup (or git clone"},
		{"missing", entry("app", filepath.Join(host, "gone"), app+"-wt") + libOK, "fail", "does not exist on this host", "git clone " + filepath.Join(f.remotes, "app.git") + " " + filepath.Join(host, "gone")},
		{"not top level", entry("app", filepath.Join(app, ".git"), app+"-wt") + libOK, "fail", "is not the top level of a Git checkout", "satelle member add app"},
		{"origin", entry("app", lib, app+"-wt") + libOK, "fail", "but the policy declares " + filepath.Join(f.remotes, "app.git"), "satelle member add app --checkout PATH --worktrees PATH"},
		{"inside", entry("app", app, filepath.Join(app, "wt")) + libOK, "fail", "is inside the checkout", "--worktrees " + app + "-wt"},
		{"ok", entry("app", app, app+"-wt") + libOK, "pass", "origin matches", ""},
	}
	for _, tc := range cases {
		c := member("app", tc.entry)
		if c.Status != tc.status || !strings.Contains(c.Detail, tc.detail) || !strings.Contains(c.Fix, tc.fix) {
			t.Errorf("%s: %+v", tc.name, c)
		}
	}
	if os.Geteuid() != 0 {
		locked := filepath.Join(host, "locked")
		if err := os.Mkdir(locked, 0o555); err != nil {
			t.Fatal(err)
		}
		defer os.Chmod(locked, 0o755)
		if c := member("app", entry("app", app, filepath.Join(locked, "wt"))+libOK); c.Status != "fail" || !strings.Contains(c.Detail, "cannot be created") {
			t.Errorf("unwritable root: %+v", c)
		}
	}
	// Warnings: uncommitted changes, and main ahead of origin's main.
	writeFile(t, filepath.Join(app, "draft.txt"), "x\n")
	writeFile(t, filepath.Join(app, "README.md"), "changed\n")
	f.git(app, "commit", "-q", "-am", "local only")
	writeFile(t, local, entry("app", app, app+"-wt")+libOK)
	var warned []string
	for _, c := range f.doctorJSON(checkout, 1).find("member", "app") {
		if c.Status == "warn" {
			warned = append(warned, c.Detail)
		}
	}
	if len(warned) != 2 || !strings.Contains(warned[0], "1 uncommitted changes") || !strings.Contains(warned[1], "main in "+app+" has 1 commits that origin's main lacks") {
		t.Fatalf("warnings: %q", warned)
	}
}

func TestFactorySetupMembers(t *testing.T) {
	var asked atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked.Add(1)
		w.Header().Set("WWW-Authenticate", `Basic realm="git"`)
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer srv.Close()
	f := newHostFixture(t)
	f.libOrigin = srv.URL + "/lib.git"
	f.hubHost()
	checkout := f.freshHost("nuc")
	host := filepath.Dir(checkout)
	app := filepath.Join(host, "app")
	f.git(f.root, "clone", "-q", filepath.Join(f.remotes, "app.git"), app)

	out := f.expect(2, checkout, "factory", "setup", "--no-clone")
	if !strings.Contains(out, "member app: done: mapped checkout "+app+", worktrees under "+app+"-wt (created)") ||
		!strings.Contains(out, "member lib: needs a person: no checkout at "+filepath.Join(host, "lib")+", and --no-clone: git clone "+f.libOrigin+" "+filepath.Join(host, "lib")) {
		t.Fatalf("setup --no-clone:\n%s", out)
	}
	if _, err := os.Stat(filepath.Join(host, "lib")); err == nil {
		t.Fatal("setup cloned with --no-clone")
	}
	if asked.Load() != 0 {
		t.Fatal("setup reached a member's origin with --no-clone")
	}

	start := time.Now()
	got, out := f.satelle(checkout, "factory", "setup")
	if got != 1 || !strings.Contains(out, "member lib: failed: the clone failed") || !strings.Contains(out, "command: git clone "+f.libOrigin+" "+filepath.Join(host, "lib")) ||
		!strings.Contains(out, "member app: already done: members.local.toml has checkout "+app) || !strings.Contains(out, "doctor: ") {
		t.Fatalf("setup with a failing origin: exit %d\n%s", got, out)
	}
	if asked.Load() == 0 || time.Since(start) > time.Minute {
		t.Fatalf("the clone did not ask the origin, or waited (%s)", time.Since(start))
	}

	writeFile(t, filepath.Join(host, "lib", "mine.txt"), "keep\n")
	asked.Store(0)
	out = f.expect(2, checkout, "factory", "setup")
	if !strings.Contains(out, "never clones into a non-empty directory") || asked.Load() != 0 {
		t.Fatalf("non-empty directory:\n%s", out)
	}
	local := filepath.Join(checkout, ".satelle", "members.local.toml")
	data, err := os.ReadFile(local)
	if err != nil {
		t.Fatal(err)
	}
	elsewhere := string(data) + fmt.Sprintf("\n[members.lib]\ncheckout = %q\nworktrees = %q\n", filepath.Join(f.root, "elsewhere", "lib"), filepath.Join(f.root, "elsewhere", "lib-wt"))
	writeFile(t, local, elsewhere)
	out = f.expect(2, checkout, "factory", "setup")
	if !strings.Contains(out, "member lib: needs a person: members.local.toml points at "+filepath.Join(f.root, "elsewhere", "lib")+", which does not exist on this host") {
		t.Fatalf("entry elsewhere:\n%s", out)
	}
	if after, _ := os.ReadFile(local); string(after) != elsewhere {
		t.Fatalf("setup changed an entry that points elsewhere:\n%s", after)
	}
}

func TestAC5FactoryDoctorAdvisesThatAMemberMainTrackingClaudeWiringIsIgnoredAndRemovedInAStory(t *testing.T) {
	f := newHostFixture(t)
	f.hubHost()
	checkout := f.freshHost("nuc")
	host := filepath.Dir(checkout)
	app, lib := filepath.Join(host, "app"), filepath.Join(host, "lib")
	f.git(f.root, "clone", "-q", filepath.Join(f.remotes, "app.git"), app)
	f.git(f.root, "clone", "-q", f.libOrigin, lib)
	writeFile(t, filepath.Join(app, ".claude", "settings.json"), `{"model":"opus","permissions":{"defaultMode":"auto"}}`)
	f.git(app, "add", "-f", ".claude/settings.json")
	f.git(app, "commit", "-q", "-m", "1.x settings")
	f.git(app, "push", "-q", "origin", "HEAD:main")
	writeFile(t, filepath.Join(checkout, ".satelle", "members.local.toml"), fmt.Sprintf("[members.app]\ncheckout = %q\nworktrees = %q\n[members.lib]\ncheckout = %q\nworktrees = %q\n", app, app+"-wt", lib, lib+"-wt"))
	r := f.doctorJSON(checkout, 1)
	var advised []struct{ Check, Subject, Status, Detail, Fix string }
	for _, c := range r.find("member", "app") {
		if strings.Contains(c.Detail, "advisory") {
			advised = append(advised, c)
		}
	}
	if len(advised) != 1 {
		t.Fatalf("AC5: want one advisory for app's tracked .claude file: %+v", r.find("member", "app"))
	}
	c := advised[0]
	for _, want := range []string{"member app", ".claude/settings.json", "sessions ignore it"} {
		if !strings.Contains(c.Detail, want) {
			t.Errorf("AC5: detail lacks %q: %s", want, c.Detail)
		}
	}
	if c.Status != "warn" || !strings.Contains(c.Fix, "remove .claude/settings.json in a story of member app") {
		t.Errorf("AC5: %+v", c)
	}
	for _, c := range r.find("member", "lib") {
		if strings.Contains(c.Detail, "advisory") {
			t.Errorf("AC5: lib tracks no .claude file but was advised: %+v", c)
		}
	}
}
