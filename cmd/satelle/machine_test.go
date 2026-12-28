package main

import (
	"encoding/json"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host"
	"github.com/orbelle/satelle/v2/ledger"
)

func (w *world) checksWith(script string) {
	w.t.Helper()
	w.edit("satelle.toml", "[machine]\n", "[machine]\ncheck = \"fit\"\n")
	w.script(w.path("scripts/fit"), script)
	w.commit(w.factory, "Name a check")
	w.ok("apply")
}

func TestMachineCheckPrintsEachPart(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.checksWith("test ! -e \"$STAGE/bad\" || { echo no database here; exit 1; }")
	machine, err := os.Hostname()
	w.must(err)
	w.refused("machine check MACHINE", "machine", "check")
	w.refused("no serve runs here", "machine", "check", machine)
	w.serve()
	w.until("serve runs", func() bool { return w.status().Serving })
	w.refused("this factory has no machine attic: it has "+machine, "machine", "check", "attic")
	lines := func(out string) string { return "\n" + out + "\n" }
	out := w.ok("machine", "check", machine)
	for _, part := range []string{"agent coder", "repository child", "script fit"} {
		if !strings.Contains(lines(out), "\n"+part+": passed\n") {
			t.Errorf("it does not say that %s has passed:\n%s", part, out)
		}
	}
	if !strings.HasSuffix(out, "the machine check of "+machine+" has passed") {
		t.Errorf("it does not say how the check ended:\n%s", out)
	}
	w.script(w.stage+"/bad", "")
	out, err = w.run("machine", "check", machine)
	if err == nil || !strings.Contains(lines(out), "\nscript fit: failed: no database here\n") || !strings.Contains(lines(out), "\nrepository child: passed\n") ||
		!strings.Contains(out, machine+" gets no work: its machine check has not passed: script fit: no database here") {
		t.Errorf("of a part that fails it says %v:\n%s", err, out)
	}
	now := w.status()
	if len(now.Unpassed) != 1 || len(now.Unpassed[0].Lacks) != 1 || now.Unpassed[0].Lacks[0] != (cloud.Lack{What: "script fit", Why: "no database here"}) {
		t.Errorf("status --json holds %+v", now.Unpassed)
	}
}

func TestStatusNamesEachMachineWhoseCheckHasNotPassed(t *testing.T) {
	t.Parallel()
	s := busy()
	s.Unpassed = []host.Unpassed{
		{Machine: "nut", State: cloud.CheckFailed, Lacks: []cloud.Lack{{What: "agent coder", Why: "Not logged in"}, {What: "tool pen", Why: "pen is not on the PATH"}}},
		{Machine: "mac", State: cloud.CheckRuns, Why: "its machine check has not ended"},
	}
	if text := printed(s); !regexp.MustCompile(`machine check not passed\n +nut +agent coder +Not logged in.*\n(.*satelle machine check nut.*\n)? +nut +tool pen +pen is not on the PATH.*\n(.*satelle machine check nut.*\n)? +mac +its machine check has not ended\n`).MatchString(text) {
		t.Errorf("status is\n%s", text)
	}
	said, err := json.Marshal(s)
	if err != nil || !strings.Contains(string(said), `{"Machine":"nut","State":"failed","Lacks":[{"What":"agent coder","Why":"Not logged in"},{"What":"tool pen","Why":"pen is not on the PATH"}]}`) {
		t.Errorf("status --json is %s, %v", said, err)
	}
	s.Unpassed = nil
	if text := printed(s); strings.Contains(text, "machine check") {
		t.Errorf("a machine that passed is named:\n%s", text)
	}
}

func TestStatusNamesTheMachineThatDoesNotGetAStepAgainAndTheCommandThatFreesIt(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.ok("apply")
	id := w.story("A pen", "It writes.")
	w.grow(func(g *grown, b *engine.Book) {
		satelle := engine.Actor{Name: "satelle", Kind: ledger.KindSatelle}
		for i, at := range []struct{ gate, worker, machine, lacks string }{{"", "host 2", "nut (host 2)", "the git server refused the push:\nno right"}, {"tests", "host 3", "", "a scanner"}} {
			g.must(b.Note(engine.OpStarted, id, engine.Action{Kind: engine.KindCommand, Gate: at.gate, Attempt: i + 1, Worker: at.worker, Machine: at.machine}, satelle))
			g.must(b.Note(engine.OpLapsed, id, engine.Action{Gate: at.gate, Attempt: i + 1, Worker: at.worker, Lacks: at.lacks}, satelle))
		}
	})
	out := w.ok("status")
	for _, want := range []string{`(?m)^kept from machines$`, `(?m)^  ` + id + ` .* nut +the git server refused the push: no right .* satelle machine changed nut ` + id + ` REASON$`, `(?m)^  ` + id + ` .*, gate tests .* a scanner .* satelle machine changed `} {
		if !regexp.MustCompile(want).MatchString(out) {
			t.Errorf("status does not say %s:\n%s", want, out)
		}
	}
	if now := w.status(); len(now.KeptFrom) != 2 || now.KeptFrom[0].Host != "nut" || now.KeptFrom[0].Item != id {
		t.Errorf("status --json holds %+v", now.KeptFrom)
	}
	w.ok("machine", "changed", "nut", id, "it", "may", "now")
	if out := w.ok("status"); strings.Contains(out, "changed nut") || !strings.Contains(out, "a scanner") {
		t.Errorf("after the change of one machine status says\n%s", out)
	}
	if out := w.ok("log", id); !regexp.MustCompile(`machine-changed nut.*it may now`).MatchString(out) {
		t.Errorf("the log does not say what changed:\n%s", out)
	}
}
