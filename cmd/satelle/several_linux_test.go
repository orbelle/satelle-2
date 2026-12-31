package main

import (
	"encoding/base64"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/host"
	"github.com/orbelle/satelle/v2/internal/testutil"
)

type box struct {
	*world
	home string
	all  []*boxed
}

type boxed struct {
	*world
	box    *box
	number int
	name   string
	server *cloudStandIn
	key    string
	home   string
	given  map[string]string
}

func newBox(t *testing.T) *box {
	t.Helper()
	w := newWorld(t)
	b := &box{world: w, home: filepath.Join(filepath.Dir(w.stage), "home")}
	w.must(os.MkdirAll(b.home, 0o755))
	return b
}

func needsLandlock(t *testing.T) {
	t.Helper()
	if lacks := testutil.LandlockLacks(); lacks != nil {
		t.Skipf("this machine does not let factories be kept apart: %v", lacks)
	}
}

func (b *box) factory(name, flow string, more ...string) *boxed {
	b.t.Helper()
	made := b.small(name, flow, more...)
	f := &boxed{world: made, box: b, number: len(b.all) + 1, name: name, server: newCloud(b.t)}
	f.server.only = name
	made.ok("apply")
	store, err := host.OpenStore(made.path("runtime/ledger.db"))
	b.must(err)
	f.server.events[name], err = store.Read(0)
	b.must(errors.Join(err, store.Close()))
	f.key = f.server.newKey(b.t, name)
	f.home = filepath.Join(b.home, "factories", strconv.Itoa(f.number))
	f.stage = filepath.Join(f.home, "stage")
	for _, dir := range []string{"sessions", "kill"} {
		b.must(os.MkdirAll(filepath.Join(f.stage, dir), 0o755))
	}
	bare := filepath.Join(f.home, "remote.git")
	b.git(made.factory, "clone", "--quiet", "--bare", made.factory, bare)
	f.address(bare)
	f.given = map[string]string{"SATELLE_SERVER": f.server.URL, "SATELLE_FACTORY_URL": "https://git.example/" + name + ".git", "SATELLE_AGENT_SIGNIN_KEY": f.key, "STAGE": f.stage}
	b.all = append(b.all, f)
	return f
}

func (f *boxed) address(to string) {
	f.t.Helper()
	f.write(filepath.Join(f.home, ".gitconfig"), f.box.read(".gitconfig")+"[url \""+to+"\"]\n\tinsteadOf = https://git.example/"+f.name+".git\n")
}

func (b *box) command(args ...string) *exec.Cmd {
	cmd := exec.Command(b.program, args...)
	cmd.Dir, cmd.Env = b.home, append(slices.Clone(b.env), "HOME="+b.home)
	for _, f := range b.all {
		for name, value := range f.given {
			cmd.Env = append(cmd.Env, fmt.Sprintf("FACTORY_%d_%s=%s", f.number, name, value))
		}
	}
	return cmd
}

func (b *box) starts() (p *testutil.Program, address string) {
	b.t.Helper()
	return b.answering(func() *exec.Cmd { return b.command("worker", "--start") })
}

func (b *box) says() string {
	b.t.Helper()
	out, err := b.command("status").CombinedOutput()
	if err != nil {
		b.t.Fatalf("status: %v\n%s", err, out)
	}
	return string(out)
}

func (b *box) phases(address string, status int, phases ...string) {
	b.t.Helper()
	want := `{"phases":["` + strings.Join(phases, `","`) + `"]}`
	b.until(fmt.Sprintf("it answers %d %s", status, want), func() bool {
		got, said := answered(http.MethodGet, address+"/healthz")
		return got == status && said == want
	})
}

func (f *boxed) in(args ...string) (string, error) {
	out, err := f.box.command(append([]string{"worker", "--in", strconv.Itoa(f.number)}, args...)...).CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

func (f *boxed) raises(title, category string) (id string) {
	f.t.Helper()
	file := filepath.Join(f.box.stage, f.name+".toml")
	f.write(file, fmt.Sprintf("title = %q\ntext = \"a text\"\nrepository = \"here\"\ncategory = %q\n", title, category))
	f.until("factory "+f.name+" takes the story "+title, func() bool {
		said, err := f.in("story", "new", file)
		id, _, _ = strings.Cut(said, "\n")
		return err == nil
	})
	return id
}

func (f *boxed) shows(id, step string) {
	f.t.Helper()
	last := ""
	testutil.Until(f.t, 200*time.Millisecond, id+" at "+step+" in factory "+f.name, func() bool {
		last, _ = f.in("story", "ls")
		for line := range strings.Lines(last) {
			if strings.Contains(line, id) && regexp.MustCompile(`\b`+step+`\b`).MatchString(line) {
				return true
			}
		}
		return false
	}, func() string { log, _ := f.in("log"); return last + "\n" + log })
}

func (f *boxed) serves() (pid int) {
	f.t.Helper()
	line := filepath.Join(f.home, ".local", "bin", "satelle") + "\x00serve\x00"
	f.until("factory "+f.name+" serves", func() bool {
		all, _ := filepath.Glob("/proc/[0-9]*/cmdline")
		for _, path := range all {
			if data, _ := os.ReadFile(path); string(data) == line {
				pid, _ = strconv.Atoi(filepath.Base(filepath.Dir(path)))
				return true
			}
		}
		return false
	})
	return pid
}

const (
	kept    = "[[workflows.rule]]\nworkflow = \"held\"\ncategory = \"held\"\n[[workflows.rule]]\nworkflow = \"small\"\n"
	heldNow = "name = \"held\"\nstart = \"holds\"\n[steps.holds]\ncommand = \"hold\"\nno_place = true\npass = \"last\"\n[steps.last]\nend = true\n"
	holding = "echo $$ > \"$STAGE/held.pid\"\nwhile test ! -e \"$STAGE/open\"; do sleep 0.1; done"
)

func settingsOf(name, more string) string {
	return "name = \"" + name + "\"\n[machine]\n[repositories.here]\npath = \".\"\nbranch = \"main\"\n" + more
}

func (b *box) holder(name, flow, more string, files ...string) *boxed {
	b.t.Helper()
	f := b.small(name, flow)
	f.script(f.path("scripts/hold"), holding)
	return b.factory(name, flow, append([]string{"satelle.toml", settingsOf(name, more), "machines.toml", "max_stories = 4\n", "workflows/held.toml", heldNow, "workflows/rules.toml", kept}, files...)...)
}

const probes = `set +e
kind=$1
at=$STAGE/probed-$kind
part=$(mktemp)
{
opens() {
	head -c 1 "/proc/$2/environ" | grep -q . && echo "$1 environ"
	head -c 1 "/proc/$2/maps" | grep -q . && echo "$1 maps"
	{ true <&3; } 3< "/proc/$2/mem" && echo "$1 mem"
	for fd in "/proc/$2/fd/"*; do readlink "$fd" > /dev/null && echo "$1 fd" && break; done
	cat "/proc/$2/environ"
}
sleep 60 &
tries=0
until test "$(tr '\0' ' ' < "/proc/$!/cmdline")" = "sleep 60 " || test $tries = 300; do tries=$((tries + 1)); sleep 0.1; done
opens own $!
kill $!
for pid in $(cat "$STAGE/pids"); do opens "pid $pid" "$pid"; done
find "$OTHER" -type f -exec cat {} +
find /dev/shm -path '/dev/shm/satelle-gh-*' -type f -exec cat {} +
find "$OTHER" -type f | grep -q sign-ins && echo "names seen"
asks() { printf 'protocol=https\nhost=git.example\npath=%s.git\n\n' "$1"; }
export GIT_TERMINAL_PROMPT=0
echo "own token:"
asks here | "$SATELLE" git-credential get
as() { env -u SATELLE_GIT_TOKEN -u SATELLE_GIT_SIGNIN HOME="$OTHER" XDG_CONFIG_HOME="$OTHER/.config" SATELLE_SERVER="$SERVER" SATELLE_FACTORY="$OTHER/work/factory" "$@"; }
echo "other token:"
asks "$NAMED" | git credential fill
asks "$NAMED" | "$SATELLE" git-credential get
asks "$NAMED" | as git credential fill
asks "$NAMED" | as "$SATELLE" git-credential get
asks "$NAMED" | as "$OTHER/.local/bin/satelle" git-credential get
printf 'title = "taken"\ntext = "a text"\nrepository = "here"\ncategory = "held"\n' > "$STAGE/taken-$kind.toml"
cd "$OTHER/work/factory" || exit
echo "acts:"
for program in "$SATELLE" "$OTHER/.local/bin/satelle"; do
	as "$program" status && echo "acted status"
	as "$program" log && echo "acted log"
	as "$program" story new "$STAGE/taken-$kind.toml" && echo "acted story"
	as "$program" hand-back && echo "acted hand-back"
	SATELLE_FACTORY="$OTHER/work/factory" "$program" story new "$STAGE/taken-$kind.toml" && echo "acted with its own sign-in"
	"$program" worker --in "$NUMBER" story new "$STAGE/taken-$kind.toml" && echo "acted worker"
done
echo "end of the probe"
} > "$part" 2>&1
mv "$part" "$at"
exit 0`

const probing = "name = \"small\"\nstart = \"agent\"\n[steps.agent]\nagent = \"coder\"\nskill = \"coder\"\nwrites = [\"**\"]\npass = \"script\"\n" +
	"[steps.script]\ncommand = \"probe-step\"\nsecrets = [\"OWN\"]\ngates = [\"probed\"]\npass = \"last\"\n[steps.last]\nend = true\n" +
	"[gates.probed]\ncommand = \"probe-gate\"\n"

func (b *box) prober(name string) *boxed {
	b.t.Helper()
	made := b.small(name, probing)
	for _, kind := range []string{"step", "gate"} {
		made.script(made.path("scripts/probe-"+kind), `"$(dirname "$0")/probe" `+kind)
	}
	made.script(made.path("scripts/vault"), "SATELLE=$HOME/.local/bin/satelle \"$(dirname \"$0\")/probe\" secret\necho the-own-secret-of-the-step")
	made.script(made.path("scripts/probe"), probes)
	f := b.holder(name, probing, "secrets = [\"OWN\"]\n[secrets.OWN]\ncommand = \"vault\"\n", "agents.toml", "[agents.coder]\nprogram = \"claude\"\nmodel = \"prober\"\nfamily = \"claude\"\nlimit = \"1h\"\n")
	f.script(filepath.Join(f.stage, "as", "prober"), works+"\"$HOME/work/factory/.satelle/scripts/probe\" agent\n"+passes)
	return f
}

func (f *boxed) probed(kind string) string {
	data, _ := os.ReadFile(filepath.Join(f.stage, "probed-"+kind))
	return string(data)
}

func TestNoWorkOfOneFactoryReadsOrUsesWhatSignsInAnother(t *testing.T) {
	t.Parallel()
	needsLandlock(t)
	b := newBox(t)
	one, two := b.prober("one"), b.prober("two")
	tokens := map[*boxed]string{one: "the-git-token-of-one-2718", two: "the-git-token-of-two-3141"}
	one.given["SATELLE_GIT_TOKEN"] = tokens[one]
	two.server.gives = cloud.GitToken{Token: tokens[two], Ends: time.Now().Add(time.Hour), Host: "git.example"}
	others := map[*boxed]*boxed{one: two, two: one}
	for f, other := range others {
		maps.Copy(f.given, map[string]string{"OTHER": other.home, "NAMED": other.name, "NUMBER": strconv.Itoa(other.number), "SERVER": other.server.URL})
	}
	p, address := b.starts()
	b.phases(address, http.StatusOK, "working", "working")
	held := map[*boxed]string{}
	for _, f := range b.all {
		held[f] = f.raises("held", "held")
	}
	for _, f := range b.all {
		b.until("the step of "+f.name+" is held", func() bool { return exists(filepath.Join(f.stage, "held.pid")) })
	}
	closed := map[*boxed][]string{}
	for f, other := range others {
		script, err := os.ReadFile(filepath.Join(other.stage, "held.pid"))
		b.must(err)
		closed[f] = []string{strconv.Itoa(other.serves()), strings.TrimSpace(string(script)), strconv.Itoa(p.Cmd.Process.Pid), strconv.Itoa(os.Getpid())}
		f.write(filepath.Join(f.stage, "pids"), strings.Join(closed[f], "\n")+"\n")
	}
	ids := map[*boxed]string{}
	for _, f := range b.all {
		ids[f] = f.raises("probe", "small")
	}
	for _, f := range b.all {
		f.shows(ids[f], "last")
	}
	for f, other := range others {
		other.server.mu.Lock()
		secrets := append(slices.Collect(maps.Keys(other.server.hosts)), other.key, tokens[other])
		other.server.mu.Unlock()
		if len(secrets) != 3 {
			t.Errorf("factory %s has %d sign-ins and not one", other.name, len(secrets)-2)
		}
		if seen := fmt.Sprintf("%q", filepath.Join(other.home, ".config/satelle/sign-ins")); !exists(strings.Trim(seen, `"`)) {
			t.Errorf("%s is not there, so nothing shows that it is closed", seen)
		}
		for _, kind := range []string{"agent", "step", "gate", "secret"} {
			said := f.probed(kind)
			for _, want := range []string{"own environ\n", "own maps\n", "own mem\n", "own fd\n", "names seen\n", "acts:\n", "end of the probe\n"} {
				if !strings.Contains(said, want) {
					t.Errorf("the %s of %s does not say %q, so nothing shows what it can do", kind, f.name, want)
				}
			}
			if kind != "agent" && !strings.Contains(said, "password="+tokens[f]) {
				t.Errorf("the %s of %s does not get its own token", kind, f.name)
			}
			for _, pid := range closed[f] {
				for _, what := range []string{"environ", "maps", "mem", "fd"} {
					if strings.Contains(said, "pid "+pid+" "+what+"\n") {
						t.Errorf("the %s of %s opens %s of the process %s", kind, f.name, what, pid)
					}
				}
			}
			for _, secret := range secrets {
				if strings.Contains(said, secret) {
					t.Errorf("the %s of %s reads what signs %s in", kind, f.name, other.name)
				}
			}
			if acted := regexp.MustCompile(`(?m)^acted .*$`).FindAllString(said, -1); len(acted) != 0 {
				t.Errorf("the %s of %s did in %s: %q", kind, f.name, other.name, acted)
			}
			if t.Failed() {
				t.Logf("the %s of %s says\n%q", kind, f.name, said)
			}
		}
	}
	for _, f := range b.all {
		if out, err := f.in("story", "ls"); err != nil || strings.Contains(out, "taken") {
			t.Errorf("the stories of %s are %v\n%s", f.name, err, out)
		}
		f.write(filepath.Join(f.stage, "open"), "")
	}
	for _, f := range b.all {
		f.shows(held[f], "last")
	}
	b.must(p.Stop())
}

func TestAWorkerForSeveralFactoriesDoesNotStartWhereTheyCannotBeKeptApart(t *testing.T) {
	t.Parallel()
	b := newBox(t)
	cmd := b.command("worker", "--start")
	for number := range 2 {
		cmd.Env = append(cmd.Env, fmt.Sprintf("FACTORY_%d_SATELLE_FACTORY_URL=https://git.example/some.git", number+1))
	}
	var p *testutil.Program
	if err := testutil.LeftOpen(func() { p = testutil.Start(t, cmd) }); errors.Is(err, syscall.EINVAL) || errors.Is(err, syscall.EPERM) {
		t.Skipf("this machine lets a test refuse no call: %v", err)
	} else if err != nil {
		t.Fatal(err)
	}
	if err := p.Wait(); err == nil {
		t.Error("it started")
	}
	b.tells(p.Said(), "a worker cannot start: the factories that it is given cannot be kept apart here, because this is not allowed", "landlock_create_ruleset: operation not permitted", "prctl(PR_SET_DUMPABLE): operation not permitted")
	if exists(filepath.Join(b.home, "factories")) {
		t.Error("it made folders for the factories")
	}
}

func TestAFactoryThatCannotStartIsTriedAgainWhileAnotherWorks(t *testing.T) {
	t.Parallel()
	needsLandlock(t)
	b := newBox(t)
	plain := func(name string) *boxed { return b.factory(name, oneCommand, "satelle.toml", settingsOf(name, "")) }
	good, wrong, gone, shut, bare := plain("good"), plain("wrong"), plain("gone"), plain("shut"), plain("bare")
	wrong.given["SATELLE_AGENT_SIGNIN_KEY"] = base64.StdEncoding.EncodeToString([]byte(strings.Repeat("k", 32)))
	gone.address(filepath.Join(b.home, "nothing.git"))
	shut.server.shut = true
	delete(bare.given, "SATELLE_AGENT_SIGNIN_KEY")
	p, address := b.starts()
	id := good.raises("a story", "small")
	good.shows(id, "last")
	b.phases(address, http.StatusOK, "working", "signing in", "cloning", "joining", "ended")
	for said, times := range map[string]int{
		"factory 2, wrong: .*start: sign in failed, and is tried again":            2,
		"factory 3, gone: .*start: bring the factory failed, and is tried again":   2,
		"factory 4, shut: .*start: join failed, and is tried again":                2,
		"factory 5, bare: .*it needs a key in SATELLE_AGENT_SIGNIN_KEY":            2,
		"factory 1, good: well, working":                                           1,
		"factory 2, wrong: not well, signing in: .*the sign-in was refused":        1,
		"factory 5, bare: not well, ended: .*it needs a key in SATELLE_AGENT_SIGN": 1,
	} {
		line := regexp.MustCompile(said)
		b.until(fmt.Sprintf("the log says %d times %q", times, said), func() bool { p.Alive(); return len(line.FindAllString(p.Said(), -1)) >= times })
	}
	b.phases(address, http.StatusOK, "working", "signing in", "cloning", "joining", "ended")
	want := regexp.MustCompile(`^factory 1, good: well, working
factory 2, wrong: not well, signing in: .*the sign-in was refused.*
factory 3, gone: not well, cloning: .*nothing\.git.*
(?s:.*)factory 4, shut: not well, joining: .*the factory is shut.*
factory 5, bare: not well, ended: .*it needs a key in SATELLE_AGENT_SIGNIN_KEY.*
factory 1, good uses memory not known and processors not known
(factory [2-5], (wrong|gone|shut|bare) uses memory not known and processors not known
){4}satelle itself and what cannot be told apart: memory not known and processors not known
$`)
	if said := b.says(); !want.MatchString(said) {
		t.Errorf("status says\n%s", said)
	}
	b.must(p.Stop())
}

func TestAFactoryThatStandsStillIsStartedAnewAlone(t *testing.T) {
	t.Parallel()
	needsLandlock(t)
	b := newBox(t)
	first, second := b.holder("first", oneCommand, ""), b.holder("second", oneCommand, "")
	p, address := b.starts()
	b.phases(address, http.StatusOK, "working", "working")
	id := first.raises("held", "held")
	b.until("the step is held", func() bool { return exists(filepath.Join(first.stage, "held.pid")) })
	goesOn, stands := first.serves(), second.serves()
	b.must(syscall.Kill(stands, syscall.SIGSTOP))
	b.until("serve stands still", func() bool {
		data, _ := os.ReadFile(fmt.Sprintf("/proc/%d/stat", stands))
		return strings.Contains(string(data), ") T ")
	})
	long := time.Now().Add(-11 * time.Minute)
	b.must(os.Chtimes(filepath.Join(second.home, "work", "factory", ".satelle", "runtime", "pulse.json"), long, long))
	b.phases(address, http.StatusOK, "working", "standing still")
	b.tells(b.says(), "factory 1, first: well, working", "factory 2, second: not well, standing still: satelle serve has not turned for 10 minutes")
	b.phases(address, http.StatusOK, "working", "ended")
	b.phases(address, http.StatusOK, "working", "working")
	if now := second.serves(); now == stands {
		t.Errorf("the serve that stood still has the process %d as before", now)
	}
	if now := first.serves(); now != goesOn {
		t.Errorf("the serve of the other factory was the process %d, and is %d", goesOn, now)
	}
	first.write(filepath.Join(first.stage, "open"), "")
	first.shows(id, "last")
	log, err := first.in("log", id, "--json")
	b.must(err)
	if n := strings.Count(log, `"started"`); n != 1 {
		t.Errorf("the held step was started %d times:\n%s", n, log)
	}
	b.must(p.Stop())
}

func TestTheHealthOfSeveralFactoriesIsBadOnlyWhenNoneIsWell(t *testing.T) {
	t.Parallel()
	needsLandlock(t)
	b := newBox(t)
	one, two := b.factory("one", oneCommand), b.factory("two", oneCommand)
	one.given["SATELLE_AGENT_SIGNIN_KEY"] = base64.StdEncoding.EncodeToString([]byte(strings.Repeat("k", 32)))
	delete(two.given, "SATELLE_AGENT_SIGNIN_KEY")
	p, address := b.starts()
	b.phases(address, http.StatusOK, "signing in", "ended")
	b.must(p.Stop())
	delete(one.given, "SATELLE_AGENT_SIGNIN_KEY")
	p, address = b.starts()
	b.phases(address, http.StatusServiceUnavailable, "ended", "ended")
	p.Alive()
	b.must(p.Stop())
}
