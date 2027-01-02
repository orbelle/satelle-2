package host

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"

	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/internal/testutil"
)

func pidsIn(t *testing.T, file string) (pids []int) {
	t.Helper()
	for word := range strings.FieldsSeq(read(t, filepath.Dir(file), filepath.Base(file))) {
		pid, err := strconv.Atoi(word)
		must(t, err)
		pids = append(pids, pid)
	}
	if len(pids) == 0 {
		t.Fatalf("%s names no program", file)
	}
	t.Cleanup(func() {
		for _, pid := range pids {
			if !dead(pid) {
				syscall.Kill(pid, syscall.SIGKILL)
			}
		}
	})
	return pids
}

func allDead(pids []int) bool {
	return !slices.ContainsFunc(pids, func(pid int) bool { return !dead(pid) })
}

func TestWhatAStepLeftRunningHasEndedWhenItsResultIsRecorded(t *testing.T) {
	t.Parallel()
	virtually(t, func(t *testing.T) {
		at := t.TempDir()
		const id = "sto_left"
		m := alone(t, agentWork(
			configFile, "name = \"trial\"\n[machine]\n[secrets.ONE]\ncommand = \"one\"\n[repositories.child]\npath = \"../child\"\nbranch = \"main\"\nsecrets = [\"ONE\"]\n",
			"workflows/small.toml", strings.Replace(works, "pass = \"last\"\n", "pass = \"second\"\n[steps.second]\ncommand = \"small\"\nsecrets = [\"ONE\"]\ngates = [\"seen\"]\npass = \"last\"\n", 1),
			"workflows/rules.toml", seen,
			"scripts/one", "#!/bin/sh\nleave "+at+"/secret\necho the-value-of-one-5513\n",
			"scripts/small", "#!/bin/sh\nleave "+at+"/script\n",
			"scripts/look", "#!/bin/sh\nleave "+at+"/gate\n",
		))
		m.serveNext(takes)
		must(t, m.Book.Create(id, engine.Created{Title: id, Text: "behave leave", Repository: "child"}, ann))
		m.until("the work of the agent is recorded", func() bool { return len(m.finished(id, "first")) != 0 })
		if left := pidsIn(t, filepath.Join(os.Getenv("STAGE"), "left-"+id)); !allDead(left) {
			t.Errorf("AC1: something that the agent left is not dead: %v", left)
		}
		m.until("the story ends", func() bool { return m.ended(id) })
		for _, of := range []string{"secret", "script", "gate"} {
			if left := pidsIn(t, filepath.Join(at, of)); !allDead(left) {
				t.Errorf("AC4: something that the %s left is not dead: %v", of, left)
			}
		}
		if files := m.runningFiles(); len(files) != 0 {
			t.Errorf("these are still registered: %v", files)
		}
	})
}

func TestOnlyWhatTheStepStartedIsEnded(t *testing.T) {
	testutil.OnTheRealClock(t, "it kills, starts or times real processes")
	at := t.TempDir()
	m := alone(t, map[string]string{
		"scripts/small": "#!/bin/sh\nleave " + at + "/$SATELLE_ITEM\nwhile [ ! -e " + at + "/open-$SATELLE_ITEM ]; do sleep 0.1; done\n",
	})
	m.serveNext(takes)
	stranger := exec.Command("leave", filepath.Join(at, "stranger"))
	stranger.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	must(t, stranger.Run())
	left := map[string][]int{"stranger": pidsIn(t, filepath.Join(at, "stranger"))}
	for _, id := range []string{"sto_1", "sto_2"} {
		m.raise(id)
		m.until(id+" has started its programs", func() bool { return exists(filepath.Join(at, id)) })
		left[id] = pidsIn(t, filepath.Join(at, id))
	}
	write(t, filepath.Join(at, "open-sto_1"), "")
	m.until("the first ends", func() bool { return m.ended("sto_1") })
	if !allDead(left["sto_1"]) {
		t.Errorf("AC6: something of the step that ended is not dead: %v", left["sto_1"])
	}
	for _, of := range []string{"stranger", "sto_2"} {
		if slices.ContainsFunc(left[of], dead) {
			t.Errorf("AC6: a program of %s was ended: %v", of, left[of])
		}
	}
	write(t, filepath.Join(at, "open-sto_2"), "")
	m.until("the second ends", func() bool { return m.ended("sto_2") })
	if !allDead(left["sto_2"]) || slices.ContainsFunc(left["stranger"], dead) {
		t.Errorf("AC6: %v should be dead, and %v not", left["sto_2"], left["stranger"])
	}
}
