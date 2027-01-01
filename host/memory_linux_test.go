package host

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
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
	m := alone(t, map[string]string{machinesFile: "max_stories = 1\nrun_memory = \"64M\"\n"})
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
	c, err := m.Config(t.Context())
	must(t, err)
	if err := m.holdsMemory(t.Context(), c, 64<<20); err == nil || !says(err.Error()) {
		t.Errorf("tried again it says %v", err)
	}
}
