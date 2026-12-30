package host

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/engine"
)

func TestTheLowerLimitOfMemoryOfARunCounts(t *testing.T) {
	file := filepath.Join(ownFolder(t), ownFile)
	w := newTrial(t)
	w.put(map[string]string{machinesFile: "run_memory = \"8G\"\n[machines.nut]\nrun_memory = \"16G\"\n"})
	factory := func(gigs int64) RunMemory { return RunMemory{Most: gigs << 30, From: machinesFile} }
	user := func(megs int64) RunMemory { return RunMemory{Most: megs << 20, From: ownFile} }
	for own, want := range map[string]struct {
		nut, another RunMemory
		fault        string
	}{
		"":                                   {factory(16), factory(8), ""},
		"run_memory = \"12G\"\n":             {user(12 << 10), factory(8), ""},
		"items = 2\nrun_memory = \"512M\"\n": {user(512), user(512), ""},
		"run_memory = \"much\"\n":            {factory(16), factory(8), `machine.toml: run_memory is "much", and it is a whole number above 0`},
		"run_memory = \n":                    {factory(16), factory(8), "machine.toml: "},
	} {
		write(t, file, own)
		for machine, most := range map[string]RunMemory{"nut": want.nut, "another": want.another} {
			got := w.runMemory(w.on(machine))
			fault := got.Fault
			if got.Fault = ""; got != most || (fault == "") != (want.fault == "") || !strings.HasPrefix(fault, want.fault) {
				t.Errorf("with %q a run on %s has %+v with the fault %q, and not %+v with %q", own, machine, got, fault, most, want.fault)
			}
		}
	}
	write(t, file, "run_memory = \"512M\"\n")
	if got := w.runMemory(Config{}); got != user(512) {
		t.Errorf("with only a limit of the user a run has %+v", got)
	}
	if limits, err := readOwnLimits(); limits != nil || err != nil {
		t.Errorf("a file with only run_memory sets the places %+v: %v", limits, err)
	}
	write(t, file, "items = 0\nrun_memory = \"512M\"\n")
	_, err := readOwnLimits()
	holds(t, err, "items is missing")
	write(t, file, "items = 3\nrun_memory = \"much\"\n")
	if limits, err := readOwnLimits(); err != nil || limits.Items != 3 {
		t.Errorf("a wrong run_memory changes the places to %+v: %v", limits, err)
	}
	must(t, os.Remove(file))
	if got := w.runMemory(Config{}); got != (RunMemory{}) {
		t.Errorf("without a limit a run has %+v", got)
	}
}

func TestEveryKindOfRunThatItsMemoryEndedCouldNotDoIt(t *testing.T) {
	w := newTrial(t)
	const says = " was ended: the limit of 8G of memory for one run ended it on "
	for name, a := range map[string]engine.Action{
		"a session":  {Kind: engine.KindAgent},
		"a step":     {Kind: engine.KindCommand, Command: "small"},
		"a gate":     {Kind: engine.KindAsk, Command: "small", Gate: "seen"},
		"a question": {Kind: engine.KindCheck, Command: "small", Gate: "asked"},
	} {
		for _, handed := range []bool{false, true} {
			c := &child{file: filepath.Join(t.TempDir(), "agent-x"+byKeeper), scratch: t.TempDir(), exited: true, status: (signals + 9) << 8}
			write(t, c.file, "0\n\n8589934592\n")
			program := "small"
			if a.Kind == engine.KindAgent {
				c.session, c.agent, program = newUUID(), Agent{Program: "claude"}, "claude"
				must(t, os.MkdirAll(w.sessionDir(c.session), 0o755))
			}
			if handed {
				p, err := c.recorded(w.Factory, &loans{})
				must(t, err)
				text, err := json.Marshal(p)
				must(t, err)
				must(t, os.Remove(c.file))
				var read process
				must(t, json.Unmarshal(text, &read))
				c, err = read.child(w.Factory)
				must(t, err)
			}
			c.goOn()
			<-c.over
			ctx, stop := context.WithTimeout(context.WithValue(t.Context(), inHand{}, &hand{f: w.Factory, child: c, done: func() {}}), time.Minute)
			var r engine.Report
			if a.Kind == engine.KindAgent {
				r = w.ask(ctx, c.agent, session{id: c.session}, nil)
			} else {
				var err error
				r, err = w.command(ctx, a)
				must(t, err)
			}
			stop()
			if want := program + says + w.fullName(); r.Verdict != engine.Cannot || r.Reason != want || r.Barred != (a.Kind == engine.KindCheck) {
				t.Errorf("%s, handed over %v, gives %+v, and not %q", name, handed, r, want)
			}
		}
	}
}
