package factory_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/hosttest"
)

func TestTheLowerLimitOfMemoryOfARunCounts(t *testing.T) {
	file := filepath.Join(hosttest.OwnFolder(t), factory.OwnFile)
	w := hosttest.NewTrial(t)
	w.Put(map[string]string{factory.MachinesFile: "run_memory = \"8G\"\n[machines.nut]\nrun_memory = \"16G\"\n"})
	made := func(gigs int64) factory.RunMemory {
		return factory.RunMemory{Most: gigs << 30, From: factory.MachinesFile}
	}
	user := func(megs int64) factory.RunMemory { return factory.RunMemory{Most: megs << 20, From: factory.OwnFile} }
	for own, want := range map[string]struct {
		nut, another factory.RunMemory
		fault        string
	}{
		"":                                   {made(16), made(8), ""},
		"run_memory = \"12G\"\n":             {user(12 << 10), made(8), ""},
		"items = 2\nrun_memory = \"512M\"\n": {user(512), user(512), ""},
		"run_memory = \"much\"\n":            {made(16), made(8), `machine.toml: run_memory is "much", and it is a whole number above 0`},
		"run_memory = \n":                    {made(16), made(8), "machine.toml: "},
	} {
		hosttest.Write(t, file, own)
		for machine, most := range map[string]factory.RunMemory{"nut": want.nut, "another": want.another} {
			got := w.RunMemory(w.On(machine))
			fault := got.Fault
			if got.Fault = ""; got != most || (fault == "") != (want.fault == "") || !strings.HasPrefix(fault, want.fault) {
				t.Errorf("with %q a run on %s has %+v with the fault %q, and not %+v with %q", own, machine, got, fault, most, want.fault)
			}
		}
	}
	hosttest.Write(t, file, "run_memory = \"512M\"\n")
	if got := w.RunMemory(factory.Config{}); got != user(512) {
		t.Errorf("with only a limit of the user a run has %+v", got)
	}
	if limits, err := factory.ReadOwnLimits(); limits != nil || err != nil {
		t.Errorf("a file with only run_memory sets the places %+v: %v", limits, err)
	}
	hosttest.Write(t, file, "items = 0\nrun_memory = \"512M\"\n")
	_, err := factory.ReadOwnLimits()
	hosttest.Holds(t, err, "items is missing")
	hosttest.Write(t, file, "items = 3\nrun_memory = \"much\"\n")
	if limits, err := factory.ReadOwnLimits(); err != nil || limits.Items != 3 {
		t.Errorf("a wrong run_memory changes the places to %+v: %v", limits, err)
	}
	hosttest.Must(t, os.Remove(file))
	if got := w.RunMemory(factory.Config{}); got != (factory.RunMemory{}) {
		t.Errorf("without a limit a run has %+v", got)
	}
}

func TestEveryKindOfRunThatItsMemoryEndedCouldNotDoIt(t *testing.T) {
	w := hosttest.NewTrial(t)
	const says = " was ended: the limit of 8G of memory for one run ended it on "
	for name, a := range map[string]engine.Action{
		"a session":  {Kind: engine.KindAgent},
		"a step":     {Kind: engine.KindCommand, Command: "small"},
		"a gate":     {Kind: engine.KindAsk, Command: "small", Gate: "seen"},
		"a question": {Kind: engine.KindCheck, Command: "small", Gate: "asked"},
	} {
		for _, handed := range []bool{false, true} {
			c := &factory.Child{File: filepath.Join(t.TempDir(), "agent-x"+factory.ByKeeper), Scratch: t.TempDir(), Exited: true, Status: (factory.Signals + 9) << 8}
			hosttest.Write(t, c.File, "0\n\n8589934592\n")
			program := "small"
			if a.Kind == engine.KindAgent {
				c.Session, c.Agent, program = factory.NewUUID(), factory.Agent{Program: "claude"}, "claude"
				hosttest.Must(t, os.MkdirAll(w.SessionDir(c.Session), 0o755))
			}
			if handed {
				p, err := c.Recorded(w.Base(), &factory.Loans{})
				hosttest.Must(t, err)
				text, err := json.Marshal(p)
				hosttest.Must(t, err)
				hosttest.Must(t, os.Remove(c.File))
				var read factory.Process
				hosttest.Must(t, json.Unmarshal(text, &read))
				c, err = read.Child(w.Base())
				hosttest.Must(t, err)
			}
			c.GoOn()
			<-c.Over
			ctx, stop := context.WithTimeout(context.WithValue(t.Context(), factory.InHand{}, &factory.Hand{F: w.Base(), Child: c, Done: func() {}}), time.Minute)
			var r engine.Report
			if a.Kind == engine.KindAgent {
				r = w.AskAgent(ctx, c.Agent, factory.AgentSession{ID: c.Session}, nil)
			} else {
				var err error
				r, err = w.RunCommand(ctx, a)
				hosttest.Must(t, err)
			}
			stop()
			if want := program + says + w.FullName(); r.Verdict != engine.Cannot || r.Reason != want || r.Barred != (a.Kind == engine.KindCheck) {
				t.Errorf("%s, handed over %v, gives %+v, and not %q", name, handed, r, want)
			}
		}
	}
}
