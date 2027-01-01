package factory_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"

	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/hosttest"
	"github.com/orbelle/satelle/v2/internal/testutil"
)

func TestWhatAStepLeftRunningHasEndedWhenItsResultIsRecorded(t *testing.T) {
	testutil.Beside(t)
	at := t.TempDir()
	const id = "sto_left"
	m := hosttest.Alone(t, hosttest.AgentWork(
		factory.ConfigFile, "name = \"trial\"\n[machine]\n[secrets.ONE]\ncommand = \"one\"\n[repositories.child]\npath = \"../child\"\nbranch = \"main\"\nsecrets = [\"ONE\"]\n",
		"workflows/small.toml", strings.Replace(hosttest.Works, "pass = \"last\"\n", "pass = \"second\"\n[steps.second]\ncommand = \"small\"\nsecrets = [\"ONE\"]\ngates = [\"seen\"]\npass = \"last\"\n", 1),
		"workflows/rules.toml", hosttest.Seen,
		"scripts/one", "#!/bin/sh\nleave "+at+"/secret\necho the-value-of-one-5513\n",
		"scripts/small", "#!/bin/sh\nleave "+at+"/script\n",
		"scripts/look", "#!/bin/sh\nleave "+at+"/gate\n",
	))
	m.ServeNext(hosttest.Takes)
	hosttest.Must(t, m.Book.Create(id, engine.Created{Title: id, Text: "behave leave", Repository: "child"}, hosttest.Ann))
	m.Until("the work of the agent is recorded", func() bool { return len(m.Finished(id, "first")) != 0 })
	if left := hosttest.PidsIn(t, filepath.Join(os.Getenv("STAGE"), "left-"+id)); !hosttest.AllDead(left) {
		t.Errorf("AC1: something that the agent left is not dead: %v", left)
	}
	m.Until("the story ends", func() bool { return m.Ended(id) })
	for _, of := range []string{"secret", "script", "gate"} {
		if left := hosttest.PidsIn(t, filepath.Join(at, of)); !hosttest.AllDead(left) {
			t.Errorf("AC4: something that the %s left is not dead: %v", of, left)
		}
	}
	if files := m.RunningFiles(); len(files) != 0 {
		t.Errorf("these are still registered: %v", files)
	}
}

func TestOnlyWhatTheStepStartedIsEnded(t *testing.T) {
	testutil.Beside(t)
	at := t.TempDir()
	m := hosttest.Alone(t, map[string]string{
		"scripts/small": "#!/bin/sh\nleave " + at + "/$SATELLE_ITEM\nwhile [ ! -e " + at + "/open-$SATELLE_ITEM ]; do sleep 0.1; done\n",
	})
	m.ServeNext(hosttest.Takes)
	stranger := exec.Command("leave", filepath.Join(at, "stranger"))
	stranger.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	hosttest.Must(t, stranger.Run())
	left := map[string][]int{"stranger": hosttest.PidsIn(t, filepath.Join(at, "stranger"))}
	for _, id := range []string{"sto_1", "sto_2"} {
		m.RaiseAt(id)
		m.Until(id+" has started its programs", func() bool { return factory.Exists(filepath.Join(at, id)) })
		left[id] = hosttest.PidsIn(t, filepath.Join(at, id))
	}
	hosttest.Write(t, filepath.Join(at, "open-sto_1"), "")
	m.Until("the first ends", func() bool { return m.Ended("sto_1") })
	if !hosttest.AllDead(left["sto_1"]) {
		t.Errorf("AC6: something of the step that ended is not dead: %v", left["sto_1"])
	}
	for _, of := range []string{"stranger", "sto_2"} {
		if slices.ContainsFunc(left[of], hosttest.Dead) {
			t.Errorf("AC6: a program of %s was ended: %v", of, left[of])
		}
	}
	hosttest.Write(t, filepath.Join(at, "open-sto_2"), "")
	m.Until("the second ends", func() bool { return m.Ended("sto_2") })
	if !hosttest.AllDead(left["sto_2"]) || slices.ContainsFunc(left["stranger"], hosttest.Dead) {
		t.Errorf("AC6: %v should be dead, and %v not", left["sto_2"], left["stranger"])
	}
}
