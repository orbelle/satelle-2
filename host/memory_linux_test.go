package host

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/engine"
)

const sharesNone = "TEST_TELLS_NO_SHARES"

func init() {
	if os.Getenv(sharesNone) != "" {
		sharesOf = "/proc/%s/no-shares"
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
		"the limit of the machine": {machinesFile: "max_stories = 1\nrun_memory = \"64M\"\n"},
		"the limit of a step":      {"workflows/small.toml": "name = \"small\"\nstart = \"first\"\n[steps.first]\ncommand = \"small\"\nmemory = \"64M\"\n" + last},
		"the limit of a gate":      {"workflows/small.toml": "name = \"small\"\nstart = \"first\"\n[steps.first]\ngates = [\"seen\"]\n" + last + "[gates.seen]\ncommand = \"small\"\nmemory = \"64M\"\n"},
	} {
		t.Run(name, func(t *testing.T) {
			virtually(t, func(t *testing.T) {
				holdsInNeitherWay(t, files)
			})
		})
	}
}

func holdsInNeitherWay(t *testing.T, files map[string]string) {
	t.Helper()
	m := alone(t, files)
	m.serveNext(takes)
	m.raise("sto_1")
	m.until("the story ends", func() bool { return m.ended("sto_1") })
	if all := m.finished("sto_1", "first"); len(all) != 1 || all[0].Verdict != "passed" || strings.Contains(all[0].Reason, "memory") {
		t.Errorf("the run ended with %+v", all)
	}
	says := func(why string) bool {
		_, reasons, is := strings.Cut(why, "a run starts without its limit of memory: ")
		first, second, both := strings.Cut(reasons, "; ")
		return is && both && first != "" && strings.Contains(second, filepath.Join("/proc", "self", "no-shares"))
	}
	m.until("the machine says both reasons", func() bool {
		for _, l := range m.Factory.lacking() {
			if l.What == holdsRun {
				return says(l.Why)
			}
		}
		return false
	})
	if all := Doctor(t.Context(), m.Root, "dev", false); !slices.ContainsFunc(all, func(n Finding) bool { return n.What == "memory of a run" && says(n.Note) }) {
		t.Errorf("doctor says %+v", all)
	}
	c, err := m.Config(t.Context())
	must(t, err)
	var set *engine.Set
	m.Book.View(func(applied engine.Applied, _ engine.State) { set = applied.Sets[applied.Current] })
	if err := m.holdsMemory(t.Context(), c, m.memoryToHold(c, set)); err == nil || !says(err.Error()) {
		t.Errorf("tried again it says %v", err)
	}
}
