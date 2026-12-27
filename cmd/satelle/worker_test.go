package main

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/staff"
)

func TestWorkerRefusesWhatItCannotDo(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	bin := filepath.Join(w.stage, "bin")
	w.script(filepath.Join(bin, "ssh"), "touch \"$STAGE/ssh-ran\"\nexit 255\n")
	w.env = append(w.env, "PATH="+bin+":"+w.shellPath())
	w.refused("satelle COMMAND", "worker")
	w.refused("satelle COMMAND", "worker", "one", "two")
	w.refused("satelle COMMAND", "worker", "--trust")
	w.refused("satelle COMMAND", "worker", "--tools")
	for _, name := range []string{"-oProxyCommand=x", "", "a b", "a\n"} {
		w.refused("is not the ssh name of a machine", "worker", name)
	}
	w.refused("is run over ssh by satelle worker MACHINE", "worker", "--here")
	const neither = "a worker cannot start: neither SATELLE_AGENT_SIGNIN_KEY nor a pass on the standard input was given; set SATELLE_FACTORY, SATELLE_FACTORY_URL, SATELLE_SERVER"
	w.refused(neither, "worker", "--start")
	plain := w.env
	w.env = append(slices.Clone(plain), "SATELLE_AGENT_SIGNIN_PASS=a-pass-in-the-environment")
	w.refused(neither, "worker", "--start")
	w.env = append(slices.Clone(plain), "SATELLE_AGENT_SIGNIN_KEY=a-key")
	w.refused("a worker cannot start: set SATELLE_FACTORY, SATELLE_FACTORY_URL, SATELLE_SERVER", "worker", "--start")
	for _, port := range []string{"x", "0", "65536"} {
		w.env = append(slices.Clone(plain), "SATELLE_HEALTH_PORT="+port)
		w.refused(`a worker cannot start: SATELLE_HEALTH_PORT is "`+port+`", which is not a port`, "worker", "--start")
	}
	for _, more := range []string{"", "SATELLE_HEALTH_PORT=1", "SATELLE_AGENT_SIGNIN_KEY=a-key"} {
		w.env = append(slices.Clone(plain), "SATELLE_MACHINE_TYPE=fast", more)
		w.refused(`a worker cannot start: SATELLE_MACHINE_TYPE is "fast", and it can only be dedicated, balanced, off or empty`, "worker", "--start")
	}
	for _, known := range []string{"dedicated", "balanced", "off", ""} {
		w.env = append(slices.Clone(plain), "SATELLE_MACHINE_TYPE="+known)
		w.refused(neither, "worker", "--start")
	}
	w.env = plain
	given := w.command("worker", "--start")
	given.Stdin = strings.NewReader("\na-pass-on-the-input\n")
	if said, err := given.CombinedOutput(); err == nil || strings.TrimSpace(string(said)) != "satelle: a worker cannot start: set SATELLE_FACTORY, SATELLE_FACTORY_URL, SATELLE_REMOTE, SATELLE_SERVER" {
		t.Errorf("with a pass and nothing else it says %v:\n%s", err, said)
	}
	w.env = append(slices.Clone(plain), "SATELLE_DOES=work", "SATELLE_AGENT_SIGNIN_KEY=a-key")
	w.refused(`a worker cannot start: SATELLE_DOES is "work", and it can only be lead`, "worker", "--start")
	w.env = append(slices.Clone(plain), "SATELLE_DOES=lead")
	leads := w.command("worker", "--start")
	leads.Stdin = strings.NewReader("a-pass-on-the-input\n")
	if said, err := leads.CombinedOutput(); err == nil || strings.TrimSpace(string(said)) != "satelle: a worker cannot start: a pass signs in only for work and cannot lead, so SATELLE_DOES=lead needs SATELLE_AGENT_SIGNIN_KEY" {
		t.Errorf("with a pass and told to lead it says %v:\n%s", err, said)
	}
	w.env = plain
	out, err := w.run("worker", "nuc")
	if err == nil {
		t.Error("a build that is no release makes a worker")
	}
	for _, want := range []string{"this program is no release", "fix: satelle update", "this factory has not joined a server", "fix: satelle login URL && satelle join",
		w.child + " has no git remote", "fix: git -C " + w.child + " remote add origin ADDRESS", "nuc is not a whole worker yet"} {
		if !strings.Contains(out, want) {
			t.Errorf("it does not say %q:\n%s", want, out)
		}
	}
	w.git(w.child, "remote", "add", "origin", "https://ann:hidden-word@git.example/child.git")
	base := w.env
	w.env = append(w.env, "SATELLE_RELEASE_BASE=https://ann:hidden-word@mirror.example")
	out, _ = w.run("worker", "nuc")
	if !strings.Contains(out, "the address of repository child holds a sign-in") || !strings.Contains(out, "the address of SATELLE_RELEASE_BASE holds a sign-in") || strings.Contains(out, "hidden-word") {
		t.Errorf("of an address with a sign-in it says:\n%s", out)
	}
	w.env = append(base, "SATELLE_ITEM=sto_1", "SATELLE_SESSION=s")
	w.refused("worker is refused: this is an agent's session", "worker", "nuc")
	w.refused("worker is refused: this is an agent's session", "worker", "--here")
	w.refused("worker is refused: this is an agent's session", "worker", "--start")
	if _, err := os.Stat(filepath.Join(w.stage, "ssh-ran")); err == nil {
		t.Error("ssh was run before all of this was right")
	}
	w.factory = w.stage
	w.env = base
	w.refused("is not in a factory", "worker", "nuc")
}

const (
	steadyAgent = "[agents.steady]\nprogram = \"claude\"\nmodel = \"steady\"\nfamily = \"claude\"\nlimit = \"60s\"\n"
	sshStandIn  = `echo "$*" >> SSH/calls
test ! -e SSH/down || { echo "ssh: connect to host nuc port 22: Connection refused" >&2; exit 255; }
while test "$1" != --; do shift; done
shift 2
tee -a SSH/stdin | env -i HOME=HOMEDIR SHELL=HOMEDIR/shell STAGE=HOMEDIR/stage PATH=HOMEDIR/tools:SYSTEM REAP sh -c "$*"`
	shellStandIn = `PATH=$HOME/agents:$PATH
XDG_CONFIG_HOME=$HOME/settings
export PATH XDG_CONFIG_HOME
echo welcome
while test "$1" != -c; do shift; done
eval "$2"`
	claudeStandIn = `case "$*" in *"--model keyed"*) test -n "${KEYRING:-}" || { echo "Not logged in" >&2; exit 1; } ;; esac
exec STAND/claude "$@"`
	agyStandIn = `case "$*" in *"--model signed-out"*) echo "please sign in" >&2; exit 1 ;; esac
grep -qF "\"$PWD\"" "$HOME/.gemini/antigravity-cli/settings.json" 2> /dev/null || { echo "this workspace is not open to it" >&2; exit 1; }
exec STAND/agy "$@"`
)

type releaseWorld struct {
	*world
	server  string
	home    string
	ssh     string
	remotes string
	works   *testutil.Program
}

func newReleaseWorld(t *testing.T, agents string) *releaseWorld {
	t.Helper()
	base := newWorldWith(t, "")
	built, err := stamped()
	base.must(err)
	base.must(os.Remove(base.program))
	base.must(os.Link(built[newer], base.program))
	w := base.small("trial", oneCommand, "agents.toml", agents,
		"satelle.toml", "name = \"trial\"\n[machine]\n[repositories.child]\npath = \"../child\"\nbranch = \"kept\"\n")
	work := filepath.Join(w.stage, "work")
	w.must(os.Mkdir(work, 0o755))
	for _, dir := range []*string{&w.factory, &w.child} {
		to := filepath.Join(work, filepath.Base(*dir))
		w.must(os.Rename(*dir, to))
		*dir = to
	}
	root := filepath.Dir(w.stage)
	r := &releaseWorld{world: w, server: newCloud(t).URL, home: filepath.Join(root, "nuc"), ssh: filepath.Join(root, "ssh"), remotes: filepath.Join(root, "remotes")}
	stand, err := filepath.Abs("testdata/bin")
	w.must(err)
	fill := strings.NewReplacer("SSH", r.ssh, "HOMEDIR", r.home, "STAND", stand, "SYSTEM", testutil.SystemPath(), "REAP", testutil.ReapEnv+"="+os.Getenv(testutil.ReapEnv)+" "+testutil.CoverEnv+"="+os.Getenv(testutil.CoverEnv)).Replace
	w.script(filepath.Join(r.ssh, "ssh"), fill(sshStandIn))
	w.script(filepath.Join(r.home, "shell"), shellStandIn)
	w.script(filepath.Join(r.home, "agents", "claude"), fill(claudeStandIn))
	w.script(filepath.Join(r.home, "agents", "agy"), fill(agyStandIn))
	for _, name := range []string{"systemctl", "loginctl"} {
		w.script(filepath.Join(r.home, "tools", name), "exec "+filepath.Join(stand, name)+" \"$@\"")
	}
	r.there("system/linger", "")
	r.there("system/looks-in", filepath.Join(r.home, ".config", "systemd", "user")+"\n")
	w.env = append(w.env, "PATH="+r.ssh+":"+w.shellPath())

	w.git(w.child, "branch", "kept")
	w.must(os.Mkdir(r.remotes, 0o755))
	for _, dir := range []string{w.factory, w.child} {
		bare := filepath.Join(r.remotes, filepath.Base(dir)+".git")
		w.git(r.remotes, "clone", "--quiet", "--bare", dir, bare)
		w.git(dir, "remote", "add", "origin", bare)
	}
	w.ok("apply")
	w.ok("login", r.server)
	w.ok("join", "--as", "lead", "--no-service")
	r.serves()
	t.Cleanup(func() {
		if w.serving != nil {
			w.kill()
		}
	})
	return r
}

func (r *releaseWorld) serves() {
	r.t.Helper()
	r.serve()
	r.until("the ledger is sent", func() bool { s := r.status(); return s.Serving && s.Joined.Unsent == 0 })
}

func (r *releaseWorld) there(name, text string) {
	r.t.Helper()
	r.write(filepath.Join(r.home, "stage", name), text)
}

func (r *releaseWorld) holds(path string) string {
	r.t.Helper()
	data, err := os.ReadFile(path)
	r.must(err)
	return string(data)
}

func (r *releaseWorld) root() string { return filepath.Join(r.home, "work", "trial") }

func (r *releaseWorld) unitThere() string {
	return filepath.Join(r.home, ".config", "systemd", "user", "satelle.service")
}

func (r *releaseWorld) signIn() string {
	return filepath.Join(r.home, "settings", "satelle", "sign-ins", url.PathEscape(r.server)+".json")
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func (r *releaseWorld) bootThere() {
	r.t.Helper()
	unit := r.holds(r.unitThere())
	exe := regexp.MustCompile(`(?m)^ExecStart="(.*)" service run$`).FindStringSubmatch(unit)
	if exe == nil {
		r.t.Fatalf("the unit starts nothing:\n%s", unit)
	}
	cmd := exec.Command(exe[1], "service", "run")
	cmd.Dir = r.home
	cmd.Env = []string{"HOME=" + r.home, "STAGE=" + filepath.Join(r.home, "stage"), "PATH=" + testutil.SystemPath(), "KEYRING=open", testutil.ReapEnv + "=" + os.Getenv(testutil.ReapEnv), testutil.CoverEnv + "=" + os.Getenv(testutil.CoverEnv)}
	for _, e := range regexp.MustCompile(`(?m)^Environment="(.*)"$`).FindAllStringSubmatch(unit, -1) {
		cmd.Env = append(cmd.Env, e[1])
	}
	r.works = testutil.Start(r.t, cmd)
}

func (r *releaseWorld) worker(in string, more ...string) (string, error) {
	r.t.Helper()
	cmd := r.command(append([]string{"worker", "nuc"}, more...)...)
	cmd.Stdin = strings.NewReader(in)
	p := testutil.Start(r.t, cmd)
	r.until("satelle worker ends", func() bool {
		if r.works == nil && exists(filepath.Join(r.home, "stage", "system", "active")) {
			r.bootThere()
		}
		return p.Ended()
	})
	return p.Said(), p.Wait()
}

func (r *releaseWorld) whole(out string, err error) string {
	r.t.Helper()
	if err != nil || strings.Contains(out, "fault") {
		r.t.Fatalf("%v\n%s", err, out)
	}
	return out
}

func (r *releaseWorld) host() cloud.Host {
	r.t.Helper()
	hosts := r.status().Joined.Hosts
	i := slices.IndexFunc(hosts, func(h cloud.Host) bool { return !h.This })
	if i < 0 {
		return cloud.Host{}
	}
	return hosts[i]
}

func TestOneCommandMakesARemoteMachineAWorker(t *testing.T) {
	t.Parallel()
	r := newReleaseWorld(t, steadyAgent)
	r.whole(r.worker(""))
	program := filepath.Join(r.home, ".local", "bin", "satelle")
	if got, err := exec.Command(program, "version").Output(); err != nil || strings.TrimSpace(string(got)) != line(newer) {
		t.Errorf("AC1: the program there is %q, %v", got, err)
	}
	if got := r.git(r.root(), "rev-parse", "HEAD"); got != r.git(r.factory, "rev-parse", "HEAD") {
		t.Errorf("AC1: the factory there is at %s", got)
	}
	if got := r.git(filepath.Join(r.home, "work", "child"), "rev-parse", "refs/heads/kept"); got != r.git(r.child, "rev-parse", "kept") {
		t.Errorf("AC1: the child there is at %s", got)
	}
	r.tells(r.holds(filepath.Join(r.root(), ".satelle", "runtime", "joined.json")), r.server, `"trial"`)
	r.tells(r.holds(filepath.Join(r.home, "settings", "satelle", "factories", "list.json")), r.root())
	r.tells(r.holds(r.unitThere()), program, "XDG_CONFIG_HOME="+filepath.Join(r.home, "settings"))
	if exists(filepath.Join(r.home, "settings", "systemd")) {
		t.Error("AC1: a unit was written where the manager of the services does not look")
	}
}

func TestTheSignInIsADeviceAndNoSecretPassesThroughSsh(t *testing.T) {
	t.Parallel()
	r := newReleaseWorld(t, steadyAgent)
	out := r.whole(r.worker(""))
	r.tells(out, "open "+r.server+"/device", "has the code ")
	r.until("the hub knows it as a device", func() bool { return r.host().Signed == cloud.ByDevice })
	for _, file := range []string{r.signIn(), filepath.Join(r.stage, ".config", "satelle", "sign-ins", url.PathEscape(r.server)+".json")} {
		var kept struct{ Token string }
		if err := json.Unmarshal([]byte(r.holds(file)), &kept); err != nil || len(kept.Token) < 8 {
			t.Fatalf("AC2: %s keeps no sign-in: %v", file, err)
		}
		for what, text := range map[string]string{"the arguments of ssh": r.holds(filepath.Join(r.ssh, "calls")), "what went through ssh": r.holds(filepath.Join(r.ssh, "stdin")),
			"what was printed": out, "the log here": r.read("serve.log"), "the log there": r.works.Said()} {
			if text == "" || strings.Contains(text, kept.Token) {
				t.Errorf("AC2: %s is empty or holds the sign-in", what)
			}
		}
	}
}

func TestEachAgentIsCheckedAsTheServiceRunsIt(t *testing.T) {
	t.Parallel()
	agents := ""
	for name, program := range map[string]string{"keyed": "claude", "limited": "claude", "gone": "grok", "signed-out": "agy", "outside": "agy"} {
		agents += fmt.Sprintf("[agents.%s]\nprogram = %q\nmodel = %q\nfamily = \"one\"\nlimit = \"60s\"\n", name, program, name)
	}
	for name, fallback := range map[string]string{"signed-out-spared": "keyed", "signed-out-left": "gone"} {
		agents += fmt.Sprintf("[agents.%s]\nprogram = \"agy\"\nmodel = %q\nfamily = \"one\"\nlimit = \"60s\"\nfallback = %q\n", name, name, fallback)
	}
	for name, fallback := range map[string]string{"gone-spared": "keyed", "gone-left": "signed-out"} {
		agents += fmt.Sprintf("[agents.%s]\nprogram = \"grok\"\nmodel = %q\nfamily = \"one\"\nlimit = \"60s\"\nfallback = %q\n", name, name, fallback)
	}
	r := newReleaseWorld(t, agents)
	until := time.Now().Add(3 * time.Hour).Truncate(time.Second)
	r.there("limits/limited", fmt.Sprint(until.Unix()))
	out, err := r.worker("no\n")
	if err == nil {
		t.Errorf("AC3: with agents that do not work it ends well:\n%s", out)
	}
	shell := filepath.Join(r.home, "shell")
	r.tells(out, "ok     agent keyed: works\n",
		"ok     agent limited: works, and is at its limit until "+until.Local().Format(time.DateTime)+"\n",
		"fault  agent gone: grok is not installed\n       fix: ssh -t nuc 'curl -fsSL https://x.ai/cli/install.sh | bash'\n",
		"ok     agent gone-spared: grok is not installed, and its fallback keyed does its work here\n",
		"fault  agent gone-left: grok is not installed\n",
		"fault  agent signed-out: agy is not signed in: ", "fix: ssh -t nuc 'systemd-run --user --pty --quiet "+shell+` -lic '\''agy login'\'''`+"\n",
		"fault  agent outside: agy does not trust the folder "+r.root()+": ", "fix: satelle worker nuc --trust\n",
		"ok     agent signed-out-spared: agy is not signed in, and its fallback keyed does its work here\n",
		"fault  agent signed-out-left: agy is not signed in: ",
		"ok     worker: ")
	if n := strings.Count(out, " agent "); n != 9 {
		t.Errorf("AC3: %d agents are named:\n%s", n, out)
	}
	asked := func(model string) int {
		return strings.Count(r.holds(filepath.Join(r.home, "stage", "checks")), "claude "+model+"\n")
	}
	limited, keyed := asked("limited"), asked("keyed")
	out, _ = r.worker("")
	r.tells(out, "agent limited: works, and is at its limit", "agent keyed: works\n")
	if asked("limited") != limited || asked("keyed") == keyed {
		t.Errorf("AC3: the one at its limit is asked again, or the other is not:\n%s", out)
	}
}

func (r *releaseWorld) lists(tools string) {
	r.t.Helper()
	r.write(r.path("tools.toml"), tools)
	r.commit(r.factory, "The tools")
	r.git(r.factory, "push", "--quiet", "origin", "HEAD")
	r.ok("apply")
}

func toolOf(name, version, url, sum, more string) string {
	return fmt.Sprintf("[tools.%s]\nversion = %q\nurl = %q\nsha256 = \"%x\"\n%s\n", name, version, url, sha256.Sum256([]byte(sum)), more)
}

func TestAWorkerIsToldEachToolThatIsMissingOrOfAnotherVersion(t *testing.T) {
	t.Parallel()
	r := newReleaseWorld(t, steadyAgent)
	at := filepath.Join(r.home, "agents")
	r.script(filepath.Join(at, "quill"), "echo quill 1.2")
	r.script(filepath.Join(at, "nib"), "echo nib 1.9")
	r.script(filepath.Join(at, "ink"), "test \"$*\" = \"say version\" && echo ink 4")
	const from = "https://tools.example/"
	r.lists(toolOf("quill", "1.2", from+"quill", "", "") + toolOf("nib", "2.0", from+"nib", "", "") + toolOf("pen", "3", from+"pen", "", "") + toolOf("ink", "4", from+"ink", "", "check = [\"say\", \"version\"]"))
	out, err := r.worker("")
	if err == nil {
		t.Errorf("without two of its tools it ends well:\n%s", out)
	}
	r.tells(out, "ok     tool quill 1.2: "+filepath.Join(at, "quill")+"\n", "ok     tool ink 4: "+filepath.Join(at, "ink")+"\n",
		"fault  tool nib 2.0: "+filepath.Join(at, "nib")+" is not the right one: nib --version does not say 2.0: nib 1.9\n       fix: satelle worker nuc --tools\n",
		"fault  tool pen 3: pen is not on the PATH\n       fix: satelle worker nuc --tools\n",
		"ok     agent steady: works\n",
		" has joined trial, and lacks tools: it gets no work until it has nib, pen as the list has it")
	if strings.Contains(out, "works for trial") {
		t.Errorf("it says that the machine works for the factory:\n%s", out)
	}
}

func TestToolsAreInstalledOnlyAfterAYesOrWithTheFlag(t *testing.T) {
	t.Parallel()
	r := newReleaseWorld(t, steadyAgent)
	const right, other = "#!/bin/sh\necho quill 1.2\n", "#!/bin/sh\necho quill 1.2 of another\n"
	var shelf atomic.Pointer[string]
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, *shelf.Load()) }))
	t.Cleanup(server.Close)
	ca := filepath.Join(r.ssh, "ca.pem")
	r.write(ca, string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw})))
	ssh := filepath.Join(r.ssh, "ssh")
	r.must(os.WriteFile(ssh, []byte(strings.Replace(r.holds(ssh), "env -i ", "env -i SSL_CERT_FILE="+ca+" ", 1)), 0o755))
	own := filepath.Join(r.home, "agents", "quill")
	r.script(own, "echo quill 1.1")
	before := r.holds(own)
	r.lists(toolOf("quill", "1.2", server.URL+"/quill", right, ""))
	tools := filepath.Join(r.root(), ".satelle", "runtime", "tools")
	asked := "may Satelle install quill 1.2 from " + server.URL + "/quill on nuc, for its own use? yes or no\n"
	for _, c := range []struct {
		in, file string
		more     []string
		set      bool
	}{{"no\n", right, nil, false}, {"", right, nil, false}, {"yes\n", other, nil, false}, {"yes\n", right, nil, true}, {"", right, []string{"--tools"}, true}} {
		r.must(os.RemoveAll(tools))
		shelf.Store(&c.file)
		out, err := r.worker(c.in, c.more...)
		made := filepath.Join(tools, "bin", "quill")
		if exists(made) != c.set || (err == nil) != c.set || c.set && r.holds(made) != right {
			t.Errorf("after %q and %q, %v, the tool is there: %v\n%s", c.in, c.more, err, exists(made), out)
		}
		if r.holds(own) != before {
			t.Errorf("after %q and %q the program of the owner is another", c.in, c.more)
		}
		if strings.Contains(out, asked) != (c.more == nil) || strings.Contains(out, "works for trial") != c.set || strings.Contains(out, "the sha256 of ") != (c.file == other) {
			t.Errorf("after %q and %q it says:\n%s", c.in, c.more, out)
		}
	}
}

func TestTrustIsSetOnlyAfterAYesOrWithTheFlag(t *testing.T) {
	t.Parallel()
	r := newReleaseWorld(t, "[agents.careful]\nprogram = \"agy\"\nmodel = \"careful\"\nfamily = \"one\"\nlimit = \"60s\"\n")
	settings := filepath.Join(r.home, ".gemini", "antigravity-cli", "settings.json")
	const before = "{\n  \"trustedWorkspaces\": [\"/elsewhere\"],\n  \"theme\": \"dark\"\n}\n"
	after := strings.Replace(before, `"/elsewhere"`, `"/elsewhere", "`+r.root()+`"`, 1)
	asked := "asks   trust of agy: may agy on nuc trust the folder " + r.root() + ", and no other? yes or no\n"
	for _, c := range []struct {
		in   string
		more []string
		set  bool
	}{{"no\n", nil, false}, {"", nil, false}, {"yes\n", nil, true}, {"", []string{"--trust"}, true}} {
		r.write(settings, before)
		out, err := r.worker(c.in, c.more...)
		want := before
		if c.set {
			want = after
		}
		if got := r.holds(settings); got != want || (err == nil) != c.set {
			t.Errorf("AC4: after %q and %q, %v, the settings are\n%s\n%s", c.in, c.more, err, got, out)
		}
		if strings.Contains(out, asked) != (c.more == nil) {
			t.Errorf("AC4: with %q it asks, or does not:\n%s", c.more, out)
		}
	}
}

func TestRunAgainItMendsOnlyWhatIsWrong(t *testing.T) {
	t.Parallel()
	r := newReleaseWorld(t, steadyAgent)
	r.whole(r.worker(""))
	calls := filepath.Join(r.home, "stage", "system", "calls")
	settled := func() map[string]string {
		kept := map[string]string{"unit": r.holds(r.unitThere()), "sign-in": r.holds(r.signIn()), "head": r.git(r.root(), "rev-parse", "HEAD")}
		programs, err := filepath.Glob(filepath.Join(r.home, ".local", "bin", "*"))
		r.must(err)
		for _, path := range programs {
			kept[path] = r.holds(path)
		}
		return kept
	}
	before, called := settled(), r.holds(calls)
	mine := filepath.Join(r.root(), "mine")
	r.write(mine, "not committed\n")
	out := r.whole(r.worker(""))
	if strings.Contains(out, "tool") {
		t.Errorf("a factory without a list is asked for a tool:\n%s", out)
	}
	if !maps.Equal(settled(), before) || strings.Contains(out, "did    ") {
		t.Errorf("AC5: the second run changed something:\n%s", out)
	}
	if again := strings.TrimPrefix(r.holds(calls), called); regexp.MustCompile(`(?m) (enable|start|restart|daemon-reload)\b`).MatchString(again) {
		t.Errorf("AC5: the second run touched the service:\n%s", again)
	}
	r.tells(out, "what is not committed in it is left as it is: 1")
	for _, gone := range []string{r.unitThere(), filepath.Join(r.home, "stage", "system", "enabled")} {
		r.must(os.Remove(gone))
	}
	out = r.whole(r.worker(""))
	r.tells(out, "did    service: wrote "+r.unitThere())
	if strings.Count(out, "did    ") != 1 || r.holds(mine) != "not committed\n" {
		t.Errorf("AC5: it mended more than the service:\n%s", out)
	}
	config := filepath.Join(r.root(), ".satelle", "satelle.toml")
	other := strings.Replace(r.holds(config), `"trial"`, `"another"`, 1)
	r.write(config, other)
	out, err := r.worker("")
	if err == nil || r.holds(config) != other {
		t.Errorf("AC5: a factory of another name: %v\n%s", err, out)
	}
	r.tells(out, "fault  factory: "+r.root()+" is the factory another there and not trial, and it is left as it is")
}

func TestAFailedStepIsNamedAndTheNextRunGoesOn(t *testing.T) {
	t.Parallel()
	r := newReleaseWorld(t, steadyAgent)
	down := filepath.Join(r.ssh, "down")
	r.write(down, "")
	out, err := r.worker("")
	if err == nil {
		t.Error("AC6: with no way to the machine it ends well")
	}
	r.tells(out, "fault  ssh: ", "Connection refused", "fix: ssh nuc once", "ssh-copy-id nuc")
	child := filepath.Join(r.remotes, "child.git")
	r.stop()
	r.story("one", "a text")
	if out, err = r.worker(""); err == nil || exists(r.root()) {
		t.Error("AC6: with a ledger that is not sent it goes on")
	}
	r.tells(out, "fault  this machine: the server does not have ", " events of the ledger yet", "fix: satelle service install")
	r.serves()
	r.must(os.Remove(down))
	r.must(os.Rename(child, child+".away"))
	if out, err = r.worker(""); err == nil {
		t.Error("AC6: without a repository it ends well")
	}
	r.tells(out, "did    program: ", "did    factory: ", "fault  repository child: git clone", "fix: give nuc access to "+child+", and run satelle worker nuc")
	if strings.Contains(out, "sign-in") || !exists(filepath.Join(r.root(), ".satelle", "satelle.toml")) {
		t.Errorf("AC6: it goes on after the fault, or takes the factory away:\n%s", out)
	}
	r.must(os.Rename(child+".away", child))
	out = r.whole(r.worker(""))
	r.tells(out, "ok     program: ", "ok     factory: ", "did    repository child: ", "did    join: ", "did    service: ", "ok     worker: ")
}

func TestStatusShowsTheWorkerWithItsAgents(t *testing.T) {
	t.Parallel()
	r := newReleaseWorld(t, steadyAgent)
	r.whole(r.worker(""))
	r.until("status shows the worker with its agents", func() bool {
		h := r.host()
		return h.Serves && len(h.Agents) == 1 && h.Agents[0].State == cloud.Working
	})
	r.tells(r.ok("status"), cloud.NameOf(r.status().Joined.Hosts, r.host().ID), "its agents: steady working")
}

func TestAWrongKeyIsNamed(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	server := newCloud(t)
	server.newKey(t, "worker")
	stranger := base64.StdEncoding.EncodeToString([]byte(rand.Text() + "012345"))
	from := w.factory
	w.factory = w.stage
	named := func(value string, in io.Reader, more ...string) {
		t.Helper()
		cmd := w.command("worker", "--start")
		cmd.Env = append(append(slices.Clone(cmd.Env), "SATELLE_SERVER="+server.URL, "SATELLE_FACTORY="+filepath.Join(w.stage, "new"), "SATELLE_FACTORY_URL="+from), more...)
		cmd.Stdin = in
		p := testutil.Start(t, cmd)
		defer p.Kill()
		w.until("the log names the step and the cause", func() bool {
			p.Alive()
			return strings.Contains(p.Said(), "start: sign in failed, and is tried again in ") && strings.Contains(p.Said(), "the sign-in was refused")
		})
		w.until("status names the step and the cause", func() bool {
			p.Alive()
			return regexp.MustCompile(`this machine still starts: sign in\nthat failed, and is tried again: .*the sign-in was refused`).MatchString(w.ok("status"))
		})
		if strings.Contains(p.Said(), value) || exists(filepath.Join(w.stage, "new")) {
			t.Errorf("AC4: it says what it signs in with, or goes on without a sign-in:\n%s", p.Said())
		}
	}
	named(stranger, nil, "SATELLE_AGENT_SIGNIN_KEY="+stranger)
	const pass = "a-pass-that-is-not-good"
	named(pass, w.open(pass+"\n"), "SATELLE_REMOTE=rem_1")
}

func TestAContainerWhosePersonMayNotManageSaysSoAndDoesNotLead(t *testing.T) {
	t.Parallel()
	w, c := newWorld(t), newCloud(t)
	w.ok("login", c.URL)
	w.ok("join", "--as", "lead", "--no-service")
	key := c.newKey(t, "container")
	c.mu.Lock()
	c.rights = []string{staff.Change, staff.See}
	c.mu.Unlock()
	from := w.factory
	w.factory = w.stage
	cmd := w.command("worker", "--start")
	cmd.Env = append(slices.Clone(cmd.Env), "SATELLE_DOES=lead", "SATELLE_AGENT_SIGNIN_KEY="+key, "SATELLE_SERVER="+c.URL,
		"SATELLE_FACTORY="+filepath.Join(w.stage, "new"), "SATELLE_FACTORY_URL="+from)
	p := testutil.Start(t, cmd)
	defer p.Kill()
	const cause = "lead needs the right manage"
	w.until("the log names the step and the cause", func() bool {
		p.Alive()
		return regexp.MustCompile(`start: join failed, and is tried again in .*` + cause).MatchString(p.Said())
	})
	w.until("status names the step and the cause", func() bool {
		p.Alive()
		return regexp.MustCompile(`this machine still starts: join\nthat failed, and is tried again: .*` + cause).MatchString(w.ok("status"))
	})
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.prime != 0 {
		t.Errorf("machine %d is prime", c.prime)
	}
}

func (w *world) open(said string) (in *os.File) {
	w.t.Helper()
	in, on, err := os.Pipe()
	w.must(err)
	w.t.Cleanup(func() { on.Close(); in.Close() })
	_, err = on.WriteString(said)
	w.must(err)
	return in
}

func TestAWorkerThatWaitsForItsPassEndsWhenItIsStopped(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.factory = w.stage
	in, on, err := os.Pipe()
	w.must(err)
	defer on.Close()
	cmd := w.command("worker", "--start")
	cmd.Stdin = in
	p := testutil.Start(t, cmd)
	w.must(in.Close())
	w.must(on.SetWriteDeadline(time.Now().Add(testutil.Patience)))
	const moreThanAPipeHolds = 1 << 20
	if _, err := on.WriteString(strings.Repeat("\n", moreThanAPipeHolds)); err != nil {
		t.Fatalf("it does not read its input: %v\n%s", err, p.Said())
	}
	p.Alive()
	w.must(p.Cmd.Process.Signal(syscall.SIGTERM))
	w.until("it ends", p.Ended)
	if err := p.Wait(); err != nil || p.Said() != "" {
		t.Errorf("it was stopped while it waited: %v\n%s", err, p.Said())
	}
}
