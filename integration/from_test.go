package integration

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
)

func TestAPersonStartsAFactoryFromOneThatWorksAndItsFirstStoryEnds(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	m := w.machine("laptop", w.newer)
	m.makeFactory("works", map[string]string{"workflows/small.toml": strings.Replace(small, `gates = ["neat"]`, `gates = ["neat", "liked"]`, 1)})

	m.factory = ""
	trial := filepath.Join(m.home, "trial")
	git(t, m.home, "init", "-q", "-b", "main", trial)
	m.factory = trial
	const lacks = "gate liked is for reader"
	if said := m.ok("init", "--from", filepath.Join(w.remotes, "works.git")); !strings.Contains(said, lacks) {
		t.Errorf("init does not name who is missing:\n%s", said)
	}
	if said, _ := m.satelle("check"); !strings.Contains(said, lacks) {
		t.Errorf("before it is filled in check does not name who is missing:\n%s", said)
	}
	config := filepath.Join(trial, ".satelle", "satelle.toml")
	writeFile(t, config, strings.Replace(readIf(t, config), " = []", ` = ["reader"]`, 1))
	if said := m.ok("check"); strings.Contains(said, lacks) {
		t.Errorf("after it is filled in check says:\n%s", said)
	}
	git(t, trial, "add", "--all")
	git(t, trial, "commit", "-q", "-m", "Start")
	m.ok("apply")
	m.serve()
	lack := m.lackIsListed()
	id := m.raise("A letter", "Dear reader\nmake letter kind | kinder")
	w.await("the person is asked", func() bool {
		_, actions, _ := strings.Cut(m.ok("status"), fmt.Sprintf("\nActions %d\n", 1+lack))
		return strings.HasPrefix(actions, "  "+id+" ")
	})
	m.ok("answer", id, "liked", "yes", "it reads well")
	w.await("the first story ends", func() bool { return m.ended(id) })
	w.endedOnce(m.log(), id)
}
