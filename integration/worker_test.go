package integration

import (
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/internal/browsertest"
	"github.com/orbelle/satelle/v2/internal/release"
	"github.com/orbelle/satelle/v2/internal/testutil"
)

const (
	steadyAgent = "[agents.steady]\nprogram = \"claude\"\nmodel = \"steady\"\nfamily = \"claude\"\nlimit = \"60s\"\n"
	sshStandIn  = `#!/bin/sh
echo "$*" >> SSH/calls
test ! -e SSH/down || { echo "ssh: connect to host nuc port 22: Connection refused" >&2; exit 255; }
while test "$1" != --; do shift; done
shift 2
tee -a SSH/stdin | env -i HOME=HOMEDIR SHELL=HOMEDIR/shell STAGE=HOMEDIR/stage PATH=HOMEDIR/tools:/usr/bin:/bin REAP sh -c "$*"
`
	shellStandIn = `#!/bin/sh
PATH=$HOME/agents:$PATH
XDG_CONFIG_HOME=$HOME/settings
export PATH XDG_CONFIG_HOME
echo welcome
while test "$1" != -c; do shift; done
eval "$2"
`
	claudeStandIn = `#!/bin/sh
case "$*" in *"--model keyed"*) test -n "${KEYRING:-}" || { echo "Not logged in" >&2; exit 1; } ;; esac
exec STAND/claude "$@"
`
	agyStandIn = `#!/bin/sh
case "$*" in *"--model signed-out"*) echo "please sign in" >&2; exit 1 ;; esac
grep -qF "\"$PWD\"" "$HOME/.gemini/antigravity-cli/settings.json" 2> /dev/null || { echo "this workspace is not open to it" >&2; exit 1; }
exec STAND/agy "$@"
`
)

type remote struct {
	*installed
	release builtRelease
	server  string
	browser *browsertest.Browser
	home    string
	ssh     string
	remotes string
	works   *program
	serves  *program
}

func newRemote(t *testing.T, agents string) *remote {
	t.Helper()
	built := fixtureRelease(t)
	shelf := serveRelease(t, built)
	i := install(t)
	r := &remote{installed: i, release: built, home: filepath.Join(testutil.TempDir(t), "nuc"), ssh: t.TempDir(), remotes: t.TempDir()}
	at := filepath.Join(i.bin, "satelle")
	if err := os.Remove(at); err != nil {
		t.Fatal(err)
	}
	script := func(path, text string) {
		t.Helper()
		writeFile(t, path, text)
		if err := os.Chmod(path, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	script(at, string(readBytes(t, filepath.Join(built.dir, release.Asset(fixturePlatform(t))))))
	stand := filepath.Join(repoRoot(t), "cmd", "satelle", "testdata", "bin")
	i.env = append(i.env, "PATH="+r.ssh+":"+stand+":"+os.Getenv("PATH"), "SATELLE_RELEASE_BASE="+shelf.URL+"/releases")
	fill := strings.NewReplacer("SSH", r.ssh, "HOMEDIR", r.home, "STAND", stand, "REAP", strings.Join(reapNamed(), " "))
	script(filepath.Join(r.ssh, "ssh"), fill.Replace(sshStandIn))
	script(filepath.Join(r.home, "shell"), shellStandIn)
	script(filepath.Join(r.home, "agents", "claude"), fill.Replace(claudeStandIn))
	script(filepath.Join(r.home, "agents", "agy"), fill.Replace(agyStandIn))
	for _, name := range []string{"systemctl", "loginctl"} {
		script(filepath.Join(r.home, "tools", name), "#!/bin/sh\nexec "+filepath.Join(stand, name)+" \"$@\"\n")
	}
	r.stage("system/linger", "")
	r.stage("system/looks-in", filepath.Join(r.home, ".config", "systemd", "user")+"\n")

	r.server, r.browser = i.signInService()
	i.factory = filepath.Join(i.home, "work", "trial")
	child := filepath.Join(i.home, "work", "child")
	writeFile(t, filepath.Join(child, "README"), "a child\n")
	git(t, child, "init", "-q", "-b", "trunk")
	git(t, child, "add", "--all")
	git(t, child, "commit", "-q", "-m", "Start")
	git(t, child, "branch", "kept")
	i.makeFactory()
	config := filepath.Join(i.factory, ".satelle", "satelle.toml")
	writeFile(t, config, mustRead(t, config)+"[repositories.child]\npath = \"../child\"\nbranch = \"kept\"\n")
	writeFile(t, filepath.Join(i.factory, ".satelle", "agents.toml"), agents)
	git(t, i.factory, "add", "--all")
	git(t, i.factory, "commit", "-q", "-m", "Agents")
	for name, dir := range map[string]string{"factory": i.factory, "child": child} {
		git(t, r.remotes, "clone", "-q", "--bare", dir, name+".git")
		git(t, dir, "remote", "add", "origin", filepath.Join(r.remotes, name+".git"))
	}
	i.ok("apply")
	i.login(r.server, r.browser)
	i.ok("join")
	r.serve()
	return r
}

func (r *remote) serve() {
	r.t.Helper()
	r.serves = r.installed.serve()
	r.until("the ledger is sent", func() bool { s := r.status(); return s.Serving && s.Joined.Unsent == 0 })
}

func (r *remote) stage(name, text string) {
	r.t.Helper()
	writeFile(r.t, filepath.Join(r.home, "stage", name), text)
}

func (r *remote) root() string { return filepath.Join(r.home, "work", "trial") }

func (r *remote) unit() string {
	return filepath.Join(r.home, ".config", "systemd", "user", "satelle.service")
}

func (r *remote) signIn() string {
	return filepath.Join(r.home, "settings", "satelle", "sign-ins", url.PathEscape(r.server)+".json")
}

func there(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func (r *remote) boot() {
	r.t.Helper()
	unit := mustRead(r.t, r.unit())
	exe := regexp.MustCompile(`(?m)^ExecStart="(.*)" service run$`).FindStringSubmatch(unit)
	if exe == nil {
		r.t.Fatalf("the unit starts nothing:\n%s", unit)
	}
	cmd := exec.Command(exe[1], "service", "run")
	cmd.Dir = r.home
	cmd.Env = append(reapNamed(), "HOME="+r.home, "STAGE="+filepath.Join(r.home, "stage"), "PATH=/usr/bin:/bin", "KEYRING=open")
	for _, e := range regexp.MustCompile(`(?m)^Environment="(.*)"$`).FindAllStringSubmatch(unit, -1) {
		cmd.Env = append(cmd.Env, e[1])
	}
	r.works = r.start(cmd)
}

func (r *remote) worker(confirm bool, in string, more ...string) (string, error) {
	r.t.Helper()
	cmd := r.command("satelle")(append([]string{"worker", "nuc"}, more...)...)
	cmd.Dir = r.factory
	cmd.Stdin = strings.NewReader(in)
	var p *program
	if confirm {
		p, _ = r.confirmed(r.server, r.browser, cmd)
	} else {
		p = r.start(cmd)
	}
	done, late := make(chan error, 1), time.After(testutil.Patience)
	go func() { done <- p.wait() }()
	for {
		select {
		case err := <-done:
			return p.log.String(), err
		case <-late:
			r.t.Fatalf("satelle worker does not end:\n%s", p.log.String())
		case <-time.After(50 * time.Millisecond):
			if r.works == nil && there(filepath.Join(r.home, "stage", "system", "active")) {
				r.boot()
			}
		}
	}
}

func (r *remote) whole(out string, err error) string {
	r.t.Helper()
	if err != nil || strings.Contains(out, "fault") {
		r.t.Fatalf("%v\n%s", err, out)
	}
	return out
}

func (r *remote) says(ac, out string, want ...string) {
	r.t.Helper()
	for _, text := range want {
		if !strings.Contains(out, text) {
			r.t.Errorf("%s: it does not say %q:\n%s", ac, text, out)
		}
	}
}

func (r *remote) host() cloud.Host {
	r.t.Helper()
	hosts := r.status().Joined.Hosts
	i := slices.IndexFunc(hosts, func(h cloud.Host) bool { return !h.This })
	if i < 0 {
		return cloud.Host{}
	}
	return hosts[i]
}

func TestAC1AC8OneCommandMakesARemoteMachineAWorker(t *testing.T) {
	t.Parallel()
	r := newRemote(t, steadyAgent)
	r.whole(r.worker(true, ""))
	program := filepath.Join(r.home, ".local", "bin", "satelle")
	if got, err := fixtureCommand(t, program, "version").Output(); err != nil || strings.TrimSpace(string(got)) != r.release.line {
		t.Errorf("AC1: the program there is %q, %v", got, err)
	}
	head := git(t, r.factory, "rev-parse", "HEAD")
	if got := git(t, r.root(), "rev-parse", "HEAD"); got != head {
		t.Errorf("AC1: the factory there is at %s", got)
	}
	if got := git(t, filepath.Join(r.home, "work", "child"), "rev-parse", "refs/heads/kept"); got != git(t, filepath.Join(r.installed.home, "work", "child"), "rev-parse", "kept") {
		t.Errorf("AC1: the child there is at %s", got)
	}
	r.says("AC1", mustRead(t, filepath.Join(r.root(), ".satelle", "runtime", "joined.json")), r.server, `"trial"`)
	r.says("AC1", mustRead(t, filepath.Join(r.home, "settings", "satelle", "factories", "list.json")), r.root())
	r.says("AC1", mustRead(t, r.unit()), program, "XDG_CONFIG_HOME="+filepath.Join(r.home, "settings"))
	if there(filepath.Join(r.home, "settings", "systemd")) {
		t.Error("AC1: a unit was written where the manager of the services does not look")
	}
}

func TestAC2TheSignInIsADeviceAndNoSecretPassesThroughSsh(t *testing.T) {
	t.Parallel()
	r := newRemote(t, steadyAgent)
	out := r.whole(r.worker(true, ""))
	r.says("AC2", out, "open "+r.server+"/device", "has the code ")
	r.until("the hub knows it as a device", func() bool { return r.host().Signed == cloud.ByDevice })
	for _, file := range []string{r.signIn(), filepath.Join(r.installed.home, ".config", "satelle", "sign-ins", url.PathEscape(r.server)+".json")} {
		var kept struct{ Token string }
		if err := json.Unmarshal(readBytes(t, file), &kept); err != nil || len(kept.Token) < 8 {
			t.Fatalf("AC2: %s keeps no sign-in: %v", file, err)
		}
		for what, text := range map[string]string{"the arguments of ssh": mustRead(t, filepath.Join(r.ssh, "calls")), "what went through ssh": mustRead(t, filepath.Join(r.ssh, "stdin")),
			"what was printed": out, "a log": r.said.String()} {
			if text == "" || strings.Contains(text, kept.Token) {
				t.Errorf("AC2: %s is empty or holds the sign-in", what)
			}
		}
	}
}

func TestAC3EachAgentIsCheckedAsTheServiceRunsIt(t *testing.T) {
	t.Parallel()
	agents := ""
	for name, program := range map[string]string{"keyed": "claude", "limited": "claude", "gone": "grok", "signed-out": "agy", "outside": "agy"} {
		agents += fmt.Sprintf("[agents.%s]\nprogram = %q\nmodel = %q\nfamily = \"one\"\nlimit = \"60s\"\n", name, program, name)
	}
	r := newRemote(t, agents)
	until := time.Now().Add(3 * time.Hour).Truncate(time.Second)
	r.stage("limits/limited", fmt.Sprint(until.Unix()))
	out, err := r.worker(true, "no\n")
	if err == nil {
		t.Errorf("AC3: with agents that do not work it ends well:\n%s", out)
	}
	shell := filepath.Join(r.home, "shell")
	r.says("AC3", out, "ok     agent keyed: works\n",
		"ok     agent limited: works, and is at its limit until "+until.Local().Format(time.DateTime)+"\n",
		"fault  agent gone: grok is missing\n       fix: ssh -t nuc 'curl -fsSL https://x.ai/cli/install.sh | bash'\n",
		"fault  agent signed-out: agy is not signed in: ", "fix: ssh -t nuc 'systemd-run --user --pty --quiet "+shell+` -lic '\''agy login'\'''`+"\n",
		"fault  agent outside: agy does not trust the folder "+r.root()+": ", "fix: satelle worker nuc --trust\n",
		"ok     worker: ")
	if n := strings.Count(out, " agent "); n != 5 {
		t.Errorf("AC3: %d agents are named:\n%s", n, out)
	}
	asked := func(model string) int {
		return strings.Count(mustRead(t, filepath.Join(r.home, "stage", "checks")), "claude "+model+"\n")
	}
	limited, keyed := asked("limited"), asked("keyed")
	out, _ = r.worker(false, "")
	r.says("AC3", out, "agent limited: works, and is at its limit", "agent keyed: works\n")
	if asked("limited") != limited || asked("keyed") == keyed {
		t.Errorf("AC3: the one at its limit is asked again, or the other is not:\n%s", out)
	}
}

func TestAC4TrustIsSetOnlyAfterAYesOrWithTheFlag(t *testing.T) {
	t.Parallel()
	r := newRemote(t, "[agents.careful]\nprogram = \"agy\"\nmodel = \"careful\"\nfamily = \"one\"\nlimit = \"60s\"\n")
	settings := filepath.Join(r.home, ".gemini", "antigravity-cli", "settings.json")
	const before = "{\n  \"trustedWorkspaces\": [\"/elsewhere\"],\n  \"theme\": \"dark\"\n}\n"
	after := strings.Replace(before, `"/elsewhere"`, `"/elsewhere", "`+r.root()+`"`, 1)
	asked := "asks   trust of agy: may agy on nuc trust the folder " + r.root() + ", and no other? yes or no\n"
	for n, c := range []struct {
		in   string
		more []string
		set  bool
	}{{"no\n", nil, false}, {"", nil, false}, {"yes\n", nil, true}, {"", []string{"--trust"}, true}} {
		writeFile(t, settings, before)
		out, err := r.worker(n == 0, c.in, c.more...)
		want := before
		if c.set {
			want = after
		}
		if got := mustRead(t, settings); got != want || (err == nil) != c.set {
			t.Errorf("AC4: after %q and %q, %v, the settings are\n%s\n%s", c.in, c.more, err, got, out)
		}
		if strings.Contains(out, asked) != (c.more == nil) {
			t.Errorf("AC4: with %q it asks, or does not:\n%s", c.more, out)
		}
	}
}

func TestAC5RunAgainItMendsOnlyWhatIsWrong(t *testing.T) {
	t.Parallel()
	r := newRemote(t, steadyAgent)
	r.whole(r.worker(true, ""))
	calls := filepath.Join(r.home, "stage", "system", "calls")
	settled := func() map[string]string {
		kept := map[string]string{"unit": mustRead(t, r.unit()), "sign-in": mustRead(t, r.signIn()), "head": git(t, r.root(), "rev-parse", "HEAD")}
		for path, text := range filesOf(t, filepath.Join(r.home, ".local", "bin")) {
			kept[path] = text
		}
		return kept
	}
	before, called := settled(), mustRead(t, calls)
	mine := filepath.Join(r.root(), "mine")
	writeFile(t, mine, "not committed\n")
	out := r.whole(r.worker(false, ""))
	if now := settled(); fmt.Sprint(now) != fmt.Sprint(before) || strings.Contains(out, "did    ") {
		t.Errorf("AC5: the second run changed something:\n%s", out)
	}
	if again := strings.TrimPrefix(mustRead(t, calls), called); regexp.MustCompile(`(?m) (enable|start|restart|daemon-reload)\b`).MatchString(again) {
		t.Errorf("AC5: the second run touched the service:\n%s", again)
	}
	r.says("AC5", out, "what is not committed in it is left as it is: 1")
	for _, gone := range []string{r.unit(), filepath.Join(r.home, "stage", "system", "enabled")} {
		if err := os.Remove(gone); err != nil {
			t.Fatal(err)
		}
	}
	out = r.whole(r.worker(false, ""))
	r.says("AC5", out, "did    service: wrote "+r.unit())
	if strings.Count(out, "did    ") != 1 || mustRead(t, mine) != "not committed\n" {
		t.Errorf("AC5: it mended more than the service:\n%s", out)
	}
	config := filepath.Join(r.root(), ".satelle", "satelle.toml")
	other := strings.Replace(mustRead(t, config), `"trial"`, `"another"`, 1)
	writeFile(t, config, other)
	out, err := r.worker(false, "")
	if err == nil || mustRead(t, config) != other {
		t.Errorf("AC5: a factory of another name: %v\n%s", err, out)
	}
	r.says("AC5", out, "fault  factory: "+r.root()+" is the factory another there and not trial, and it is left as it is")
}

func TestAC6AFailedStepIsNamedAndTheNextRunGoesOn(t *testing.T) {
	t.Parallel()
	r := newRemote(t, steadyAgent)
	down := filepath.Join(r.ssh, "down")
	writeFile(t, down, "")
	out, err := r.worker(false, "")
	if err == nil {
		t.Error("AC6: with no way to the machine it ends well")
	}
	r.says("AC6", out, "fault  ssh: ", "Connection refused", "fix: ssh nuc once", "ssh-copy-id nuc")
	child := filepath.Join(r.remotes, "child.git")
	r.stop(r.serves)
	story := filepath.Join(r.installed.home, "story.toml")
	writeFile(t, story, "title = \"one\"\ntext = \"a text\"\n")
	r.ok("story", "new", story)
	if out, err = r.worker(false, ""); err == nil || there(r.root()) {
		t.Error("AC6: with a ledger that is not sent it goes on")
	}
	r.says("AC6", out, "fault  this machine: the server does not have ", " events of the ledger yet", "fix: satelle service install")
	r.serve()
	for _, err := range []error{os.Remove(down), os.Rename(child, child+".away")} {
		if err != nil {
			t.Fatal(err)
		}
	}
	if out, err = r.worker(false, ""); err == nil {
		t.Error("AC6: without a repository it ends well")
	}
	r.says("AC6", out, "did    program: ", "did    factory: ", "fault  repository child: git clone", "fix: give nuc access to "+child+", and run satelle worker nuc")
	if strings.Contains(out, "sign-in") || !there(filepath.Join(r.root(), ".satelle", "satelle.toml")) {
		t.Errorf("AC6: it goes on after the fault, or takes the factory away:\n%s", out)
	}
	if err := os.Rename(child+".away", child); err != nil {
		t.Fatal(err)
	}
	out = r.whole(r.worker(true, ""))
	r.says("AC6", out, "ok     program: ", "ok     factory: ", "did    repository child: ", "did    join: ", "did    service: ", "ok     worker: ")
}

func TestAC7ThePageAndStatusShowTheWorkerWithItsAgents(t *testing.T) {
	t.Parallel()
	r := newRemote(t, steadyAgent)
	r.whole(r.worker(true, ""))
	r.until("status shows the worker with its agents", func() bool {
		h := r.host()
		return h.Serves && len(h.Agents) == 1 && h.Agents[0].State == cloud.Working
	})
	name := r.host().Name()
	r.says("AC7", r.ok("status"), name, "its agents: steady working")
	shown := cloud.NameOf(r.status().Joined.Hosts, r.host().ID)
	page := r.browser.Open(r.server + "/f/trial/agents?open=agent-steady")
	r.says("AC7", r.browser.Open(r.server+"/f/trial/machines").Body, `aria-expanded="false">`+shown+"</button>")
	r.says("AC7", page.Body, `aria-expanded="true">steady</button>`, "<dt>"+shown+"</dt><dd>works, checked")
}
