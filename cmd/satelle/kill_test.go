package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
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

	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/internal/testutil"
)

var points = []string{"agent-before", "agent-after", "gate-review", "test-unit-tests", "pr-before", "pr-after", "merge-between", "integration",
	"find-cause", "land-before", "land-after", "publish-before", "publish-after", "deploy", "kept", "kept-big"}

func TestServeKilledAnywhereComesToTheSameEndAndDoesNothingTwice(t *testing.T) {
	for _, group := range [][]string{points[:5], points[5:10], points[10:], points, nil} {
		t.Run(fmt.Sprintf("%d points", len(group)), func(t *testing.T) {
			t.Parallel()
			killed(t, group)
		})
	}
}

func (w *world) wrapGit(script string) {
	w.t.Helper()
	real, err := exec.LookPath("git")
	w.must(err)
	bin := filepath.Join(w.stage, "bin")
	w.write(filepath.Join(bin, "git"), "#!/bin/sh\nreal="+real+"\n"+script)
	w.must(os.Chmod(filepath.Join(bin, "git"), 0o755))
	i := slices.IndexFunc(w.env, func(e string) bool { return strings.HasPrefix(e, "PATH=") })
	w.env = slices.Clone(w.env)
	w.env[i] = "PATH=" + bin + ":" + strings.TrimPrefix(w.env[i], "PATH=")
}

func (w *world) watchGit() {
	w.t.Helper()
	w.wrapGit(`"$real" "$@"
code=$?
case "$*" in
*"update-ref -d refs/satelle/start/"*)
	point=kept
	"$real" -C "$2" cat-file -e HEAD:parts/big 2>/dev/null && point=kept-big
	mv "$STAGE/kill/$point" "$STAGE/kill/took.$$" 2>/dev/null && kill -9 "$(cat "$STAGE/serve.pid")" ;;
esac
exit $code
`)
}

func (w *world) dead() bool {
	if !gone(w.serving.Process.Pid) {
		return false
	}
	w.serving.Wait()
	w.log.Close()
	return true
}

func TestTheAuthorIsKnownWhenServeIsKilledBetweenTheCommitAndItsRecord(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "agents.toml", `family = "grok"`, `family = "claude"`)
	w.watchGit()
	w.write(filepath.Join(w.stage, "kill", "kept"), "")
	w.edit("workflows/delivery.toml", "start = \"backlog\"", "start = \"code\"")
	w.commit(w.factory, "Start with the code")
	w.ok("apply")
	id := w.story("Part one", part("one", "2", "2"))
	w.serve()
	w.until("serve is killed", w.dead)
	if n := len(w.entries(id, "finished")); n != 0 {
		t.Fatalf("%d results were recorded before the kill", n)
	}
	if got := w.git(w.child, "show", "satelle/"+id+":parts/one"); got != "2" {
		t.Fatalf("the work was not committed before the kill: %s", got)
	}
	w.serve()
	w.at("blocked", id)
	if why := w.status().Person[0].What; !strings.Contains(why, "asks for another model family than claude") {
		t.Fatal(why)
	}
	w.stop()
}

func killed(t *testing.T, group []string) {
	w := newWorld(t, "workflows/factory.toml", "min = 1", "min = 2")
	w.watchGit()
	for _, point := range group {
		w.write(filepath.Join(w.stage, "kill", point), "")
	}
	small := w.story("Part small", part("small", "9", "2"))
	big := w.story("Part big", "make parts/big 50 | 4\nmake tests/big.sh test -s parts/big | test -s parts/big")
	w.write(filepath.Join(w.stage, "does-code"), `case $prompt in
*"only 10 fit"*) ;;
*) prompt=$(printf '%s\n' "$prompt" | sed 's/^make parts\/big 50 | 4$/make parts\/big 50 | 50/') ;;
esac
`)
	other := ""
	died := 0
	items := w.items()
	state := func() string {
		text := fmt.Sprint(died)
		for _, id := range slices.Sorted(maps.Keys(items)) {
			text += " " + id + " " + items[id].Step
		}
		return text
	}
	w.serve()
	w.goesOn("both stories are done", state, func() bool {
		if w.dead() {
			died++
			w.serve()
		}
		items = w.items()
		if other == "" && items[small].Step == "done" && items[big].Step == "approved" {
			other = w.story("Part other", part("other", "1", "1"))
		}
		return other != "" && items[small].Step == "done" && items[big].Step == "done" && items[other].Step == "done"
	})
	w.goesOn("the release ends", state, func() bool {
		items = w.items()
		for _, it := range items {
			if !it.Ended {
				return false
			}
		}
		return true
	})
	if left, _ := filepath.Glob(filepath.Join(w.stage, "kill", "took.*")); len(left) != len(group) || died > len(group) || died == 0 && len(group) != 0 {
		t.Fatalf("serve died %d times, and %d of %d points were reached", died, len(left), len(group))
	}
	for line := range strings.Lines(w.read("stranded")) {
		pid, began, _ := strings.Cut(strings.TrimSpace(line), " ")
		if id, _ := strconv.Atoi(pid); !gone(id) && (began == "" || began == beganAt(id)) {
			t.Errorf("process %s outlived the serve that started it", pid)
		}
	}
	if got := w.onMain("parts/small") + w.onMain("parts/big") + w.onMain("parts/other"); got != "241" {
		t.Errorf("main holds %s", got)
	}
	log := w.git(w.child, "log", "--format=%s", "main")
	for _, id := range []string{small, big, other} {
		if n := strings.Count(log, "Merge "+id); n != 1 {
			t.Errorf("%s was merged %d times:\n%s", id, n, log)
		}
	}
	tasks := 0
	for _, it := range w.items() {
		if it.Queue != "" {
			tasks++
		}
	}
	if tags := len(strings.Fields(w.git(w.child, "tag"))); tasks != 2 || tags != 2 || strings.Count(w.read("notes"), "published ") != 2 {
		t.Errorf("%d releases, %d tags, and these notes:\n%s", tasks, tags, w.read("notes"))
	}
	type pass struct {
		item, step, gate string
		part, visit      int
	}
	visits := map[pass]int{}
	for _, e := range w.entries("", "finished") {
		if strings.Contains(string(e.Evidence), `"passed"`) {
			var of engine.Result
			w.must(json.Unmarshal(e.Evidence, &of))
			key := pass{e.Item, e.Step, of.Gate, of.Part, of.Visit}
			if visits[key]++; visits[key] > 1 {
				t.Errorf("%s passed %s twice: %s", e.Item, e.Step, e.Evidence)
			}
		}
	}
	w.stop()
}

const dying = `#!/bin/sh
case "$*" in
version) echo "satelle 2.9.2 commit 0123abcd release" ;;
"version --takes") echo 1 2 ;;
serve) kill -9 $$ ;;
esac
`

func TestServeKilledInTheMiddleOfTheChangeLosesNothing(t *testing.T) {
	t.Parallel()
	w := newWorldWith(t, dying)
	id := w.story("Part one", part("one", "2", "2"))
	goOn := w.pause(id)
	w.serve()
	w.works(id, "plan")
	before := w.program
	w.ok("update")
	w.until("serve is killed", w.dead)
	data, err := os.ReadFile(w.path("runtime/handed.json"))
	w.must(err)
	var handed struct {
		Work []struct {
			Item    string
			Process struct{ ID int }
		}
	}
	w.must(json.Unmarshal(data, &handed))
	if len(handed.Work) != 1 || handed.Work[0].Item != id || gone(handed.Work[0].Process.ID) {
		t.Fatalf("this was handed over: %s", data)
	}
	built, err := stamped()
	w.must(err)
	w.must(os.Remove(before))
	w.must(os.Link(built[newer], before))
	w.serve()
	w.until("the old agent has ended", func() bool { return gone(handed.Work[0].Process.ID) })
	w.until("the work is started again", func() bool { return w.times(id, "started", "plan") == 2 })
	if said := w.read("serve.log"); !strings.Contains(said, "the session of "+id+" at plan, attempt 1, is not taken over: another serve started it") {
		t.Errorf("serve says\n%s", said)
	}
	goOn()
	w.at("done", id)
	if started, lapsed := w.times(id, "started", "plan"), len(w.entries("", "lapsed")); started != 2 || lapsed != 1 {
		t.Errorf("the ledger holds %d starts and %d lapses", started, lapsed)
	}
	if _, err := os.Stat(w.path("runtime/handed.json")); err == nil {
		t.Error("the record of the change is still there")
	}
	w.stop()
}

func (w *world) left(id string) (pids []int) {
	w.t.Helper()
	w.until("the agent has started its programs", func() bool { return w.read("left-"+id) != "" })
	for word := range strings.FieldsSeq(w.read("left-" + id)) {
		pid, err := strconv.Atoi(word)
		w.must(err)
		pids = append(pids, pid)
	}
	w.t.Cleanup(func() {
		for _, pid := range pids {
			if !gone(pid) {
				syscall.Kill(pid, syscall.SIGKILL)
			}
		}
	})
	return pids
}

func allGone(pids []int) bool {
	return !slices.ContainsFunc(pids, func(pid int) bool { return !gone(pid) })
}

func (w *world) agentOf(id, step string) (pid string) {
	w.t.Helper()
	w.until("an agent works on "+id+" at "+step, func() bool {
		agent := regexp.MustCompile(`session \w+ ` + id + ` ` + step + `/ .*\nbegin ` + id + ` \w+ (\d+)\n`).FindStringSubmatch(w.read("notes"))
		if agent != nil {
			pid = agent[1]
		}
		return agent != nil
	})
	return pid
}

func (w *world) temporaryOf(pid string) string {
	w.t.Helper()
	data, err := os.ReadFile(filepath.Join("/proc", pid, "environ"))
	w.must(err)
	for _, e := range strings.Split(string(data), "\x00") {
		if dir, ok := strings.CutPrefix(e, "TMPDIR="); ok {
			return filepath.Dir(dir)
		}
	}
	w.t.Fatalf("%s has no TMPDIR", pid)
	return ""
}

func TestServeThatWasKilledLeavesNothingOfAStep(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	id := w.story("Part one", part("one", "2", "2")+"\nbehave leave")
	goOn := w.pause("left-" + id)
	w.serve()
	left := w.left(id)
	temporary := w.temporaryOf(w.agentOf(id, "code"))
	w.kill()
	if slices.ContainsFunc(left, gone) {
		t.Fatal("the programs ended with serve, and this shows nothing")
	}
	if _, err := os.Stat(temporary); err != nil {
		t.Fatalf("the temporary folder went with serve, and this shows nothing: %v", err)
	}
	w.serve()
	w.until("what the step started has ended", func() bool { return allGone(left) })
	w.until("its temporary folder is gone", func() bool { _, err := os.Stat(temporary); return os.IsNotExist(err) })
	goOn()
	w.at("done", id)
	w.stop()
}

func TestAWorktreeWhoseMakingWasCutOffWithServeIsClearedAndItsStoryGoesOn(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		ends    func(w *world, git int)
		cut     bool
		cleared bool
	}{
		"serve is stopped": {func(w *world, _ int) { w.stop() }, true, true},
		"the machine is lost": {func(w *world, git int) {
			w.kill()
			w.must(syscall.Kill(-git, syscall.SIGKILL))
			w.until("git has ended", func() bool { return gone(git) })
		}, true, false},
		"serve is killed and git goes on": {func(w *world, _ int) { w.kill() }, false, false},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := newWorld(t, "workflows/factory.toml", "min = 1", "min = 2")
			stop, reached := filepath.Join(w.stage, "stop"), filepath.Join(w.stage, "reached")
			w.write(stop, "")
			w.write(filepath.Join(w.child, ".git", "info", "attributes"), "check.sh filter=halts\n")
			w.git(w.child, "config", "filter.halts.smudge", "echo $$ > '"+reached+".part'; mv '"+reached+".part' '"+reached+"'; while [ -e '"+stop+"' ]; do sleep 0.05; done; cat")
			id := w.story("Part one", part("one", "2", "2"))
			w.serve()
			w.until("git writes the files of the worktree", func() bool { return w.read("reached") != "" })
			filter, err := strconv.Atoi(strings.TrimSpace(w.read("reached")))
			w.must(err)
			group, err := syscall.Getpgid(filter)
			w.must(err)
			entry := filepath.Join(w.child, ".git", "worktrees", id)
			if c.cut {
				w.write(filepath.Join(entry, "commondir"), "")
			}
			c.ends(w, group)
			if _, err := os.Stat(entry); os.IsNotExist(err) != c.cleared {
				t.Errorf("git holds the worktree when serve has ended: %v", err)
			}
			if c.cut {
				w.must(os.Remove(stop))
				w.serve()
			} else {
				w.serve()
				w.until("serve works again", func() bool { return w.status().Serving })
				w.must(os.Remove(stop))
			}
			w.at("approved", id)
			if n := strings.Count(w.read("serve.log"), "the worktree of "+id+" in repository child at "+w.child+" was half made since "); n != 1 && c.cut || n != 0 && !c.cut {
				t.Errorf("serve said %d times that it removed the worktree", n)
			}
			w.stop()
		})
	}
}

func gone(pid int) bool {
	data, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		return syscall.Kill(pid, 0) != nil
	}
	_, state, _ := strings.Cut(string(data), ") ")
	return strings.HasPrefix(state, "Z")
}

func beganAt(pid int) string {
	data, _ := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	fields := strings.Fields(string(data[bytes.LastIndexByte(data, ')')+1:]))
	if len(fields) < 20 {
		return ""
	}
	return fields[19]
}

func TestARunThatIsToBeKilled(t *testing.T) {
	if !testutil.ToBeKilled() {
		return
	}
	w := newWorld(t)
	w.pause("plan")
	id := w.story("Part one", part("one", "2", "2"))
	w.serve()
	agent := w.agentOf(id, "plan")
	f := newWorld(t).small("small", oneAgent)
	f.ok("apply")
	f.install()
	b := f.boot()
	f.until("the service works", func() bool { return f.status().Serving })
	testutil.Started(t, fmt.Sprintln(w.serving.Process.Pid, agent, b.cmd.Process.Pid, w.temporaryOf(agent)))
}

func TestAKilledRunLeavesNothingRunning(t *testing.T) {
	t.Parallel()
	for _, sig := range []syscall.Signal{syscall.SIGKILL, syscall.SIGTERM} {
		t.Run(sig.String(), func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			run := exec.Command(os.Args[0], "-test.run=^TestARunThatIsToBeKilled$", "-test.count=1", "-test.timeout=10m")
			run.Env = append(os.Environ(), "TMPDIR="+dir)
			pids := strings.Fields(testutil.Killed(t, run, sig))
			if len(pids) != 4 {
				t.Fatalf("the run started %v", pids)
			}
			temporary := pids[3]
			pids = pids[:3]
			t.Cleanup(func() { os.RemoveAll(temporary) })
			testutil.Until(t, 100*time.Millisecond, "AC5: serve, its agent and the service end with the run", func() bool {
				return len(testutil.ProcessesUnder(dir)) == 0 && !slices.ContainsFunc(pids, func(pid string) bool { id, _ := strconv.Atoi(pid); return !gone(id) })
			}, func() string { return fmt.Sprintf("%v were started, and %v run", pids, testutil.ProcessesUnder(dir)) })
		})
	}
}
