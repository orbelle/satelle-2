package factory_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/hosttest"
)

const sharesNone = "TEST_TELLS_NO_SHARES"

func init() {
	if os.Getenv(sharesNone) != "" {
		factory.SharesOf = "/proc/%s/no-shares"
	}
}

func TestAMachineThatHoldsTheMemoryOfARunInNeitherWayDoesTheWorkAndSaysWhy(t *testing.T) {
	for _, name := range []string{"XDG_RUNTIME_DIR", "DBUS_SESSION_BUS_ADDRESS"} {
		t.Setenv(name, "")
		os.Unsetenv(name)
	}
	t.Setenv(sharesNone, "1")
	const last = "pass = \"last\"\n[steps.last]\nend = true\n"
	for name, files := range map[string]map[string]string{
		"the limit of the machine": {factory.MachinesFile: "max_stories = 1\nrun_memory = \"64M\"\n"},
		"the limit of a step":      {"workflows/small.toml": "name = \"small\"\nstart = \"first\"\n[steps.first]\ncommand = \"small\"\nmemory = \"64M\"\n" + last},
		"the limit of a gate":      {"workflows/small.toml": "name = \"small\"\nstart = \"first\"\n[steps.first]\ngates = [\"seen\"]\n" + last + "[gates.seen]\ncommand = \"small\"\nmemory = \"64M\"\n"},
	} {
		t.Run(name, func(t *testing.T) { holdsInNeitherWay(t, files) })
	}
}

func holdsInNeitherWay(t *testing.T, files map[string]string) {
	t.Helper()
	m := hosttest.Alone(t, files)
	m.ServeNext(hosttest.Takes)
	m.RaiseAt("sto_1")
	m.Until("the story ends", func() bool { return m.Ended("sto_1") })
	if all := m.Finished("sto_1", "first"); len(all) != 1 || all[0].Verdict != "passed" || strings.Contains(all[0].Reason, "memory") {
		t.Errorf("the run ended with %+v", all)
	}
	says := func(why string) bool {
		_, reasons, is := strings.Cut(why, "a run starts without its limit of memory: ")
		first, second, both := strings.Cut(reasons, "; ")
		return is && both && first != "" && strings.Contains(second, filepath.Join("/proc", "self", "no-shares"))
	}
	m.Until("the machine says both reasons", func() bool {
		for _, l := range m.Factory.Lacking() {
			if l.What == factory.HoldsRun {
				return says(l.Why)
			}
		}
		return false
	})
	if all := factory.Doctor(t.Context(), m.Root, "dev", false); !slices.ContainsFunc(all, func(n factory.Finding) bool { return n.What == "memory of a run" && says(n.Note) }) {
		t.Errorf("doctor says %+v", all)
	}
	c, err := m.Config(t.Context())
	hosttest.Must(t, err)
	var set *engine.Set
	m.Book.View(func(applied engine.Applied, _ engine.State) { set = applied.Sets[applied.Current] })
	if err := m.HoldsMemory(t.Context(), c, m.MemoryToHold(c, set)); err == nil || !says(err.Error()) {
		t.Errorf("tried again it says %v", err)
	}
}
