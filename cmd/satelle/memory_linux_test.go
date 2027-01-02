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
	"github.com/orbelle/satelle/v2/internal/testutil"
)

func TestARunAboveItsMemoryEndsAloneAndGoesWhereATimeLimitLeads(t *testing.T) {
	t.Parallel()
	if managerGroup("memory") == "" {
		t.Skip("no systemd of the user limits the memory of its services here")
	}
	endsAlone(t, func(f *world) { f.startWith(ofTest("memory")+".scope", "busctl", "systemctl") }, func(f *world) {
		weight, err := managed("show", "satelle.slice", "--property=CPUWeight", "--value")
		if group := f.read("group"); err != nil || weight != "10" || !strings.Contains(group, "/satelle.slice/") {
			t.Errorf("a run with a limit has the weight %s in %s: %v", weight, group, err)
		}
	})
}

func TestARunAboveItsMemoryEndsAloneWithoutASystemdOfTheUser(t *testing.T) {
	t.Parallel()
	endsAlone(t, (*world).serve, func(*world) {})
}

func endsAlone(t *testing.T, serve, beside func(*world)) {
	t.Helper()
	const ends = "pass = \"last\"\nfail = \"wrong\"\n[steps.last]\nend = true\n[steps.wrong]\nend = true\n[steps.stuck]\nend = true\n"
	f := newWorld(t).small("small", "name = \"small\"\nstuck = \"stuck\"\nstart = \"first\"\n[steps.first]\nagent = \"coder\"\nskill = \"coder\"\n"+ends,
		"workflows/script.toml", "name = \"script\"\nstuck = \"stuck\"\nstart = \"first\"\n[steps.first]\ncommand = \"small\"\n"+ends,
		"workflows/rules.toml", "[[workflows.rule]]\ncategory = \"script\"\nworkflow = \"script\"\n[[workflows.rule]]\nworkflow = \"small\"\n",
		"machines.toml", "max_stories = 8\nrun_memory = \"128M\"\n",
		"agents.toml", "[agents.coder]\nprogram = \"claude\"\nmodel = \"one\"\nfamily = \"claude\"\nlimit = \"5m\"\n")
	testutil.Reap(t, filepath.Dir(f.stage))
	const does = ". \"$STAGE/does-$SATELLE_ITEM\"\n"
	f.script(f.path("scripts/small"), does)
	f.commit(f.factory, "Do what each story says")
	f.ok("apply")
	bin := filepath.Join(f.stage, "bin")
	f.script(filepath.Join(bin, "claude"), works+`echo '{"type":"system","subtype":"init","session_id":"one"}'`+"\n"+does+passes)
	path := bin + ":" + f.shellPath()
	f.shell(path)
	f.env = append(slices.Clone(f.env), "PATH="+path)

	const holds = `{ head -c 80M /dev/zero; sleep 600; } | tail > /dev/null`
	const grows = `while test ! -e "$STAGE/group"; do sleep 0.1; done
echo $$ >> "$STAGE/pids-$SATELLE_ITEM"
setsid sh -c 'echo $$ >> "$STAGE/pids-$SATELLE_ITEM"
` + holds + `' &
` + holds + "\n"
	const fills = `while test ! -e "$STAGE/group"; do sleep 0.1; done
echo $$ >> "$STAGE/pids-$SATELLE_ITEM"
{ head -c 1G /dev/zero; sleep 600; } | sh -c 'echo $$ >> "$STAGE/pids-$SATELLE_ITEM"; exec tail' > /dev/null
`
	const waits = `cat /proc/self/cgroup > "$STAGE/part"
mv "$STAGE/part" "$STAGE/group"
while test ! -e "$STAGE/open"; do sleep 0.1; done
`
	script := `category = "script"`
	raise := func(what, does, more string) string {
		id := f.story(what, "a text", more)
		f.write(filepath.Join(f.stage, "does-"+id), does)
		return id
	}
	above := []string{raise("An agent that grows", grows, ""), raise("A script that grows", grows, script), raise("A script that grows quickly", fills, script)}
	waiting := raise("An agent that waits", waits, "")
	killed := raise("A script that is killed", "kill -9 $$\n", script)
	serve(f)

	result := func(id string) (r engine.Result) {
		t.Helper()
		all := f.entries(id, "finished")
		if len(all) != 1 {
			t.Fatalf("%s has the results %+v", id, all)
		}
		f.must(json.Unmarshal(all[0].Evidence, &r))
		return r
	}
	name, err := os.Hostname()
	f.must(err)
	f.at("stuck", above...)
	for i, id := range above {
		want := []string{"claude", "small", "small"}[i] + " was ended: the limit of 128M of memory for one run ended it on " + name
		if r := result(id); r.Verdict != engine.Cannot || r.Reason != want {
			t.Errorf("the ledger says %s: %s, and not %s", r.Verdict, r.Reason, want)
		}
		pids := strings.Fields(f.read("pids-" + id))
		if len(pids) != 2 {
			t.Errorf("%s started %v", id, pids)
		}
		for _, text := range pids {
			pid, err := strconv.Atoi(text)
			f.must(err)
			if syscall.Kill(pid, 0) == nil {
				t.Errorf("process %d of %s is not ended", pid, id)
			}
		}
	}
	f.at("wrong", killed)
	if r := result(killed); r.Verdict != engine.Failed || strings.Contains(r.Reason, "memory") {
		t.Errorf("of a run that was killed the ledger says %s: %s", r.Verdict, r.Reason)
	}
	if it := f.items()[waiting]; it.Ended {
		t.Errorf("the run beside them has ended at %s", it.Step)
	}
	beside(f)
	f.write(filepath.Join(f.stage, "open"), "")
	f.at("last", waiting)
	f.stop()
}

func TestAMachineWithoutASystemdOfTheUserHoldsTheMemoryOfARun(t *testing.T) {
	t.Parallel()
	f := newWorld(t).small("small", oneCommand, "machines.toml", "max_stories = 1\nrun_memory = \"64M\"\n")
	f.ok("apply")
	f.serve()
	f.end(f.story("One", "a text", ""))
	if step := f.entries("", "finished"); len(step) != 1 || strings.Contains(string(step[0].Evidence), "memory") {
		t.Errorf("the run ended with %+v", step)
	}
	machine, err := os.Hostname()
	f.must(err)
	f.ok("machine", "check", machine)
	for _, when := range []string{"beside serve", "alone"} {
		if out, err := f.run("doctor"); !strings.Contains(out, "memory of a run") || strings.Contains(out, "a run starts without its limit of memory") {
			t.Errorf("%s doctor does not say that the limit holds: %v\n%s", when, err, out)
		}
		if text := f.ok("status"); !strings.Contains(text, "\nmemory of one run: at most 64M, from machines.toml\n") || strings.Contains(text, "limit of memory of a run") {
			t.Errorf("%s status does not name the limit, or says that it is lacking:\n%s", when, text)
		}
		if when == "beside serve" {
			f.stop()
		}
	}
}
