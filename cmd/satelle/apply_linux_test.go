package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
)

func (w *world) inPerson(args ...string) (string, error) {
	w.t.Helper()
	s := w.terminal()
	cmd := w.command(args...)
	cmd.Stdin, cmd.Stdout = s.pts, s.pts
	fault := filepath.Join(w.stage, "fault")
	file, err := os.Create(fault)
	w.must(err)
	defer file.Close()
	cmd.Stderr = file
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true}
	err = cmd.Run()
	return w.read("fault"), err
}

func TestTheOwnerAppliesInPersonAtATerminal(t *testing.T) {
	t.Parallel()
	w := newRuledWorld(t)
	w.must(os.RemoveAll(w.path("runtime")))
	no := func(want string, args ...string) {
		t.Helper()
		if out, err := w.inPerson(args...); err == nil || !strings.Contains(out, want) {
			t.Fatalf("AC4: %q: %v, and %q does not hold %q", args, err, out, want)
		}
	}
	both := func(as, id string, args ...string) {
		t.Helper()
		was := w.env
		for _, mark := range []string{"CLAUDECODE=1", "SATELLE_ITEM=" + id} {
			w.env = append(slices.Clone(was), mark)
			no("is not that person", args...)
		}
		w.env = append(slices.Clone(was), "SATELLE_SESSION=s")
		no("this is an agent's session", args...)
		w.env = was
		w.refused("it is for a person at a terminal", args...)
		if out, err := w.inPerson(args...); err != nil {
			t.Fatalf("AC4: %q: %v\n%s", args, err, out)
		}
		e, said := w.lastApplied()
		if e.Kind != "person" || said.Brought.As != as || said.Brought.Reason != args[2] || said.Set.Source != w.head() {
			t.Errorf("AC4: %+v by %s", said, e.Actor)
		}
		if out := w.ok("log"); !strings.Contains(out, args[2]) {
			t.Errorf("AC4: the log says %s", out)
		}
	}
	no("the first one is applied in person, with --first REASON", "apply")
	both("first", "sto_1", "apply", "--first", "a new factory")
	no("so this is not the first one", "apply", "--first", "once more")

	id := w.substrate("Change the plan", "make .satelle/skills/plan.md none | Plan it well.")
	w.edit("skills/plan.md", "", "Plan. ")
	w.commit(w.factory, "Mended by hand")
	no("there is nothing to repair", "apply", "--repair", "it is broken")
	no("does not stand still", "apply", "--repair", "it is broken", "--story", id)
	w.ok("hold", id, "the workflow is broken")
	both("repair", id, "apply", "--repair", "it is broken", "--story", id)
	if _, said := w.lastApplied(); !strings.Contains(said.Brought.Cannot, "the workflow is broken") {
		t.Errorf("AC4: the evidence is %q", said.Brought.Cannot)
	}
	if got := w.ok("status"); !strings.Contains(got, "brought by no story, but in person as a repair: it is broken") {
		t.Errorf("AC6: status says %s", got)
	}
}

func TestAPersonRepairsTheSubstrateWhileNoMachinePasses(t *testing.T) {
	t.Parallel()
	w := newRuledWorld(t)
	w.edit("satelle.toml", "[machine]\n", "[machine]\ncheck = \"fit\"\n")
	w.script(w.path("scripts/fit"), "echo no database here\nexit 1")
	w.commit(w.factory, "Name a check that is wrong")
	id := w.substrate("Change the plan", "make .satelle/skills/plan.md none | Plan it well.")
	w.ok("hold", id, "the check is new")
	if out, err := w.inPerson("apply", "--repair", "it needs a check", "--story", id); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	w.serve()
	other := w.story("Part one", part("one", "2", "2"))
	w.until("no machine passes", func() bool { return strings.Contains(w.ok("status"), "no database here") })
	w.script(w.path("scripts/fit"), "true")
	w.commit(w.factory, "Mend the check")
	if out, err := w.inPerson("apply", "--repair", "the check is broken", "--story", id); err != nil {
		t.Fatalf("while no machine passes the repair is refused: %v: %s", err, out)
	}
	if _, said := w.lastApplied(); said.Brought.As != "repair" || said.Set.Source != w.head() {
		t.Errorf("what is in force is %+v", said)
	}
	w.at("done", other)
}
