package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"

	"github.com/orbelle/satelle/v2/engine"
)

func growsTwice(by string) string {
	holds := "{ head -c " + by + " /dev/zero; sleep 600; } | tail > /dev/null"
	return `echo $$ >> "$STAGE/pids-$SATELLE_ITEM"
setsid sh -c 'echo $$ >> "$STAGE/pids-$SATELLE_ITEM"
` + holds + `' &
` + holds + "\n"
}

func (w *world) lastResult(id string, of int) (r engine.Result) {
	w.t.Helper()
	all := w.entries(id, "finished")
	if len(all) != of {
		w.t.Fatalf("%s has the results %+v", id, all)
	}
	w.must(json.Unmarshal(all[of-1].Evidence, &r))
	return r
}

func (w *world) endedBothOf(id string) {
	w.t.Helper()
	pids := strings.Fields(w.read("pids-" + id))
	if len(pids) != 2 {
		w.t.Errorf("%s started %v", id, pids)
	}
	for _, text := range pids {
		pid, err := strconv.Atoi(text)
		w.must(err)
		if syscall.Kill(pid, 0) == nil {
			w.t.Errorf("process %d of %s is not ended", pid, id)
		}
	}
}

func TestARunAboveItsMemoryEndsAloneAndGoesWhereATimeLimitLeads(t *testing.T) {
	t.Parallel()
	if managerGroup("memory") == "" {
		t.Skip("no systemd of the user limits the memory of its services here")
	}
	const ends = "pass = \"last\"\nfail = \"wrong\"\n[steps.last]\nend = true\n[steps.wrong]\nend = true\n[steps.stuck]\nend = true\n"
	f := newWorld(t).small("small", "name = \"small\"\nstuck = \"stuck\"\nstart = \"first\"\n[steps.first]\nagent = \"coder\"\nskill = \"coder\"\n"+ends,
		"workflows/script.toml", "name = \"script\"\nstuck = \"stuck\"\nstart = \"first\"\n[steps.first]\ncommand = \"small\"\n"+ends,
		"workflows/rules.toml", "[[workflows.rule]]\ncategory = \"script\"\nworkflow = \"script\"\n[[workflows.rule]]\nworkflow = \"small\"\n",
		"machines.toml", "max_stories = 8\nrun_memory = \"128M\"\n",
		"agents.toml", "[agents.coder]\nprogram = \"claude\"\nmodel = \"one\"\nfamily = \"claude\"\nlimit = \"5m\"\n")
	const does = ". \"$STAGE/does-$SATELLE_ITEM\"\n"
	f.script(f.path("scripts/small"), does)
	f.commit(f.factory, "Do what each story says")
	f.ok("apply")
	bin := filepath.Join(f.stage, "bin")
	f.script(filepath.Join(bin, "claude"), works+`echo '{"type":"system","subtype":"init","session_id":"one"}'`+"\n"+does+passes)
	path := bin + ":" + f.shellPath()
	f.shell(path)
	f.env = append(slices.Clone(f.env), "PATH="+path)

	const waits = `cat /proc/self/cgroup > "$STAGE/part"
mv "$STAGE/part" "$STAGE/group"
while test ! -e "$STAGE/open"; do sleep 0.1; done
`
	grows := `while test ! -e "$STAGE/group"; do sleep 0.1; done` + "\n" + growsTwice("80M")
	script := `category = "script"`
	raise := func(what, does, more string) string {
		id := f.story(what, "a text", more)
		f.write(filepath.Join(f.stage, "does-"+id), does)
		return id
	}
	above := []string{raise("An agent that grows", grows, ""), raise("A script that grows", grows, script)}
	waiting := raise("An agent that waits", waits, "")
	killed := raise("A script that is killed", "kill -9 $$\n", script)
	f.startWith(ofTest("memory")+".scope", "busctl", "systemctl")

	name, err := os.Hostname()
	f.must(err)
	f.at("stuck", above...)
	for i, id := range above {
		want := []string{"claude", "small"}[i] + " was ended: the limit of 128M of memory for one run ended it on " + name
		if r := f.lastResult(id, 1); r.Verdict != engine.Cannot || r.Reason != want {
			t.Errorf("the ledger says %s: %s, and not %s", r.Verdict, r.Reason, want)
		}
		f.endedBothOf(id)
	}
	f.at("wrong", killed)
	if r := f.lastResult(killed, 1); r.Verdict != engine.Failed || strings.Contains(r.Reason, "memory") {
		t.Errorf("of a run that was killed the ledger says %s: %s", r.Verdict, r.Reason)
	}
	if it := f.items()[waiting]; it.Ended {
		t.Errorf("the run beside them has ended at %s", it.Step)
	}
	weight, err := managed("show", "satelle.slice", "--property=CPUWeight", "--value")
	if group := f.read("group"); err != nil || weight != "10" || !strings.Contains(group, "/satelle.slice/") {
		t.Errorf("a run with a limit has the weight %s in %s: %v", weight, group, err)
	}
	f.write(filepath.Join(f.stage, "open"), "")
	f.at("last", waiting)
	f.stop()
}

func TestAScriptAboveTheMemoryOfItsGateOrStepEndsWithAllItsProcesses(t *testing.T) {
	t.Parallel()
	if managerGroup("memory") == "" {
		t.Skip("no systemd of the user limits the memory of its services here")
	}
	const own = "memory = \"64M\"\n"
	flow := func(name, first string) string {
		return "name = \"" + name + "\"\nstuck = \"stuck\"\nstart = \"first\"\n[steps.first]\n" + first + "pass = \"last\"\n[steps.last]\nend = true\n[steps.stuck]\nend = true\n"
	}
	kinds := []struct {
		category, first, at string
		results             int
	}{
		{"step", "command = \"grow\"\n" + own, "step first: grow", 1},
		{"gate", "gates = [\"seen\"]\n", "gate seen at step first: grow", 1},
		{"ask", "gates = [\"asked\"]\n", "gate asked at step first: grow", 1},
		{"answer", "gates = [\"looked\"]\n", "gate looked at step first: grow", 2},
	}
	rules := "[gates.seen]\ncommand = \"grow\"\n" + own + "[gates.asked]\nask = \"grow\"\nanswer = \"reply\"\n" + own + "[gates.looked]\nask = \"send\"\nanswer = \"grow\"\n" + own
	files := []string{"machines.toml", "max_stories = 8\nrun_memory = \"256M\"\n"}
	for _, k := range kinds {
		files = append(files, "workflows/"+k.category+".toml", flow(k.category, k.first))
		rules += "[[workflows.rule]]\ncategory = \"" + k.category + "\"\nworkflow = \"" + k.category + "\"\n"
	}
	f := newWorld(t).small("small", oneCommand, append(files, "workflows/rules.toml", rules+"[[workflows.rule]]\nworkflow = \"small\"\n")...)
	f.script(f.path("scripts/grow"), growsTwice("40M"))
	f.commit(f.factory, "Grow")
	f.ok("apply")
	f.shell(f.shellPath())
	var ids []string
	for _, k := range kinds {
		ids = append(ids, f.story("Grows in "+k.category, "a text", "category = \""+k.category+"\""))
	}
	f.startWith(ofTest("own-memory")+".scope", "busctl", "systemctl")
	f.at("stuck", ids...)
	name, err := os.Hostname()
	f.must(err)
	for i, id := range ids {
		want := kinds[i].at + " was ended: the limit of 64M of memory for one run ended it on " + name
		if r := f.lastResult(id, kinds[i].results); r.Verdict != engine.Cannot || r.Reason != want {
			t.Errorf("the ledger says %s: %s, and not %s", r.Verdict, r.Reason, want)
		}
		f.endedBothOf(id)
	}
	f.stop()
}

func TestAMachineThatCannotHoldTheMemoryOfARunDoesTheWorkAndSaysSo(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct{ flow, machines, shown string }{
		"the limit of the machine": {oneCommand, "max_stories = 1\nrun_memory = \"64M\"\n", "at most 64M, from machines.toml"},
		"the limit of a step":      {strings.Replace(oneCommand, "pass =", "memory = \"64M\"\npass =", 1), "max_stories = 1\n", ""},
		"the limit of a gate":      {strings.Replace(oneCommand, "command = \"small\"", "gates = [\"seen\"]", 1) + "[gates.seen]\ncommand = \"small\"\nmemory = \"64M\"\n", "max_stories = 1\n", ""},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			cannotHold(t, c.flow, c.machines, c.shown)
		})
	}
}

func cannotHold(t *testing.T, flow, machines, shown string) {
	t.Helper()
	f := newWorld(t).small("small", flow, "machines.toml", machines)
	f.ok("apply")
	f.serve()
	f.end(f.story("One", "a text", ""))
	if step := f.entries("", "finished"); len(step) != 1 || strings.Contains(string(step[0].Evidence), "memory") {
		t.Errorf("the run ended with %+v", step)
	}
	const why = "a run starts without its limit of memory: "
	says := func(command, what string) bool {
		out, _ := f.run(command)
		return strings.Contains(out, what) && strings.Contains(out, why) && strings.Contains(out, "Failed to connect to bus")
	}
	f.until("status says why there is no limit", func() bool { return says("status", "limit of memory of a run") })
	for _, when := range []string{"beside serve", "alone"} {
		if !says("doctor", "memory of a run") {
			out, err := f.run("doctor")
			t.Errorf("%s doctor does not say why there is no limit: %v\n%s", when, err, out)
		}
		if when == "beside serve" {
			f.stop()
		}
	}
	text := f.ok("status")
	_, line, _ := strings.Cut(text, "\nmemory of one run: ")
	if line, _, _ = strings.Cut(line, "\n"); line != shown {
		t.Errorf("status says of the memory of one run %q, and not %q:\n%s", line, shown, text)
	}
}
