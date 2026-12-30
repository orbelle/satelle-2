package main

import (
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"unsafe"

	"golang.org/x/sys/unix"
)

const neverBegan = "the program that peek starts did not begin within 30 seconds"

const peek = `reads() {
	case $2 in
	mem) { ! head -c 1 <&3 > /dev/null; } 3< "/proc/$1/mem" ;;
	*) test "$(head -c 1 < "/proc/$1/$2" | wc -c)" = 1 ;;
	esac 2> /dev/null
}
looks() {
	for what in environ maps mem; do
		if reads "$2" "$what"; then echo "$1 $what read"; else echo "$1 $what closed"; fi
	done
}
sleep 60 &
tries=0
until test "$(tr '\0' ' ' < "/proc/$!/cmdline")" = "sleep 60 "; do
	tries=$((tries + 1))
	if test $tries = 300; then
		echo "` + neverBegan + `"
		kill $!
		exit
	fi
	sleep 0.1
done
looks own $!
kill $!
while test $# != 0; do
	pid=$(cat "$STAGE/$1.pid" 2> /dev/null) && kill -0 "$pid" 2> /dev/null && looks "$1" "$pid"
	shift
done`

func (w *world) peeks() string {
	w.t.Helper()
	path := filepath.Join(w.stage, "peek")
	w.script(path, "set +e\n"+peek)
	return path
}

func (w *world) peeked() string {
	w.t.Helper()
	said := w.read("peeked")
	if strings.Contains(said, neverBegan) {
		w.t.Fatal(neverBegan)
	}
	return said
}

func (w *world) looksMore(of ...string) {
	w.t.Helper()
	seen := func() (n []int) {
		said := w.peeked()
		for _, name := range append(of, "own") {
			n = append(n, strings.Count(said, name+" environ "))
		}
		return n
	}
	before := seen()
	w.until(fmt.Sprintf("%v are looked at three times more", of), func() bool {
		for i, n := range seen() {
			if n < before[i]+3 {
				return false
			}
		}
		return true
	})
}

func (w *world) nothingWasRead(open ...string) {
	w.t.Helper()
	open = append(open, "own")
	seen := map[string]bool{}
	for line := range strings.Lines(w.peeked()) {
		line = strings.TrimSpace(line)
		name, _, _ := strings.Cut(line, " ")
		if !seen[line] && !slices.Contains(open, name) && strings.HasSuffix(line, " read") {
			w.t.Errorf("this was allowed: %s", line)
		}
		seen[line] = true
	}
	must := []string{"own maps", "own mem"}
	for _, name := range open {
		must = append(must, name+" environ")
	}
	for _, what := range must {
		if !seen[what+" read"] {
			w.t.Errorf("%s was not read, so nothing shows that it can be", what)
		}
	}
}

func (w *world) readsWithoutAPause(pid int) (stop func() (times int)) {
	over, read := make(chan struct{}), make(chan int)
	go func() {
		times := 0
		for {
			select {
			case <-over:
				read <- times
				return
			default:
			}
			if data, _ := os.ReadFile(fmt.Sprintf("/proc/%d/environ", pid)); len(data) != 0 {
				times++
			}
		}
	}()
	return func() int { close(over); return <-read }
}

func landlockLacks() error {
	version, _, refused := unix.Syscall(unix.SYS_LANDLOCK_CREATE_RULESET, 0, 0, unix.LANDLOCK_CREATE_RULESET_VERSION)
	if refused != 0 {
		return fmt.Errorf("landlock_create_ruleset: %w", refused)
	}
	if version < 2 {
		return fmt.Errorf("landlock_create_ruleset: version %d cannot be used", version)
	}
	return nil
}

func TestAnAgentReadsNoSecretOfServeOrOfWhatRunsBesideIt(t *testing.T) {
	t.Parallel()
	w := newOlderWorld(t)
	w.edit("satelle.toml", "[repositories.child]", `[secrets.READY]
command = "vault"

[secrets.SLOW]
command = "vault"

[repositories.child]
secrets = ["READY", "SLOW"]`)
	const end = "pass = \"done\"\n[steps.done]\nend = true\n"
	for name, text := range map[string]string{
		"peeks":  "[steps.run]\nagent = \"coder\"\nskill = \"coder\"\nwrites = [\"**\"]\n" + end,
		"step":   "[steps.run]\ncommand = \"held\"\nsecrets = [\"READY\"]\n" + end,
		"gate":   "[steps.run]\ncommand = \"quick\"\ngates = [\"held\"]\n" + end + "[gates.held]\ncommand = \"held\"\nsecrets = [\"READY\"]\n",
		"secret": "[steps.run]\ncommand = \"quick\"\nsecrets = [\"SLOW\"]\n" + end,
	} {
		w.edit("workflows/factory.toml", "[depends]", "[[workflows.rule]]\ncategory = \""+name+"\"\nworkflow = \""+name+"\"\n\n[depends]")
		w.write(w.path("workflows/"+name+".toml"), "name = \""+name+"\"\nstart = \"run\"\n"+text)
	}
	const holds = "while test -e \"$STAGE/pause-held\"; do sleep 0.1; done"
	w.script(w.path("scripts/vault"), "if test \"$SATELLE_SECRET\" = SLOW; then\n\techo $$ > \"$STAGE/secret.pid\"\n\t"+holds+"\nfi\necho "+builderValue)
	w.script(w.path("scripts/held"), "test \"$READY\" = "+builderValue+"\necho $$ > \"$STAGE/${SATELLE_GATE:+gate}${SATELLE_GATE:-step}.pid\"\n"+holds)
	w.script(w.path("scripts/quick"), "true")
	w.commit(w.factory, "Name the secrets")
	w.ok("apply")
	w.write(filepath.Join(w.stage, "does-run"), "while test -e \"$STAGE/pause-peeks\"; do \""+w.peeks()+"\" serve secret step gateheld >> \"$STAGE/peeked\"; done\n")
	w.env = append(w.env, "TRIAL_AMBIENT_TOKEN="+ambientValue)
	letGo, goOn := w.pause("held"), w.pause("peeks")
	var ids []string
	for _, name := range []string{"step", "gate", "secret", "peeks"} {
		ids = append(ids, w.story("Story "+name, "a text", `category = "`+name+`"`, `repository = "child"`))
	}
	w.serve()
	of := []string{"serve", "secret", "step", "gateheld"}
	lacks := landlockLacks()
	if lacks != nil {
		of = of[:1]
	}
	w.looksMore(of...)
	w.ok("update")
	w.runsAs(newer)
	w.looksMore(of...)
	goOn()
	letGo()
	w.at("done", ids...)
	w.stop()
	if lacks != nil {
		w.nothingWasRead("secret", "step", "gateheld")
		t.Skipf("this machine does not let an agent be set apart: %v", lacks)
	}
	w.nothingWasRead()
}

func TestAScriptWithoutASecretReadsOtherProcessesButNotServe(t *testing.T) {
	t.Parallel()
	w := newOlderWorld(t)
	w.edit("workflows/factory.toml", "[depends]", "[[workflows.rule]]\ncategory = \"look\"\nworkflow = \"look\"\n\n[depends]")
	w.write(w.path("workflows/look.toml"), "name = \"look\"\nstart = \"run\"\n[steps.run]\ncommand = \"look\"\npass = \"done\"\n[steps.done]\nend = true\n")
	w.script(w.path("scripts/look"), "while test -e \"$STAGE/pause-look\"; do \""+w.peeks()+"\" serve other >> \"$STAGE/peeked\"; done")
	w.commit(w.factory, "Look at processes")
	w.ok("apply")
	other := exec.Command("sleep", "600")
	w.must(other.Start())
	t.Cleanup(func() { other.Process.Kill(); other.Wait() })
	w.write(filepath.Join(w.stage, "other.pid"), strconv.Itoa(other.Process.Pid))
	goOn := w.pause("look")
	id := w.story("Look", "a text", `category = "look"`, `repository = "child"`)
	w.serve()
	w.looksMore("serve", "other")
	stopped := w.readsWithoutAPause(w.serving.Process.Pid)
	w.ok("update")
	w.runsAs(newer)
	if times := stopped(); times != 0 {
		t.Errorf("while serve handed over its environment was read %d times", times)
	}
	w.looksMore("serve", "other")
	goOn()
	w.at("done", id)
	w.stop()
	w.nothingWasRead("other")
}

func TestNoCommandReadsAWorkerThatSignsIn(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	p, address := w.signingIn()
	parent := strconv.Itoa(p.Cmd.Process.Pid)
	child, err := exec.Command("ps", "-o", "pid=", "--ppid", parent).Output()
	w.must(err)
	w.write(filepath.Join(w.stage, "parent.pid"), parent)
	w.write(filepath.Join(w.stage, "child.pid"), strings.TrimSpace(string(child)))
	cmd := exec.Command(w.peeks(), "parent", "child")
	cmd.Env = w.env
	said, err := cmd.CombinedOutput()
	w.must(err)
	if want := "own environ read\nown maps read\nown mem read\nparent environ closed\nparent maps closed\nparent mem closed\nchild environ closed\nchild maps closed\nchild mem closed\n"; string(said) != want {
		t.Errorf("a command says\n%s", said)
	}
	w.answersWith(address, http.StatusOK, signingIn)
	w.must(p.Stop())
}

func refusesToSetApart() error {
	const refuses = unix.SECCOMP_RET_ERRNO | uint32(unix.EPERM)
	load := func(at uint32) unix.SockFilter {
		return unix.SockFilter{Code: unix.BPF_LD | unix.BPF_W | unix.BPF_ABS, K: at}
	}
	is := func(value uint32, yes, no uint8) unix.SockFilter {
		return unix.SockFilter{Code: unix.BPF_JMP | unix.BPF_JEQ | unix.BPF_K, K: value, Jt: yes, Jf: no}
	}
	filter := []unix.SockFilter{
		load(0),
		is(unix.SYS_LANDLOCK_CREATE_RULESET, 3, 0),
		is(unix.SYS_PRCTL, 0, 3),
		load(16),
		is(unix.PR_SET_DUMPABLE, 0, 1),
		{Code: unix.BPF_RET | unix.BPF_K, K: refuses},
		{Code: unix.BPF_RET | unix.BPF_K, K: unix.SECCOMP_RET_ALLOW},
	}
	program := unix.SockFprog{Len: uint16(len(filter)), Filter: &filter[0]}
	return errors.Join(unix.Prctl(unix.PR_SET_NO_NEW_PRIVS, 1, 0, 0, 0),
		unix.Prctl(unix.PR_SET_SECCOMP, unix.SECCOMP_MODE_FILTER, uintptr(unsafe.Pointer(&program)), 0, 0))
}

func TestAMachineThatCannotKeepAgentsApartDoesTheWorkAndStatusNamesIt(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	id := w.story("Part one", part("one", "2", "2"))
	started := make(chan error, 1)
	go func() {
		runtime.LockOSThread()
		defer close(started)
		if err := refusesToSetApart(); err != nil {
			started <- err
			return
		}
		w.serve()
	}()
	if err := <-started; errors.Is(err, syscall.EINVAL) || errors.Is(err, syscall.EPERM) {
		t.Skipf("this machine lets a test refuse no call: %v", err)
	} else if err != nil {
		t.Fatal(err)
	}
	if t.Failed() {
		return
	}
	w.at("done", id)
	names := regexp.MustCompile(`(?s)machines lack\n +this machine +agents kept from secrets +.*prctl\(PR_SET_DUMPABLE\): operation not permitted.*landlock_create_ruleset: operation not permitted`)
	w.until("status names what the machine does not allow", func() bool { return names.MatchString(w.ok("status")) })
	w.stop()
}
