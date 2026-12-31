package integration

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestAFactorySeesWhatItsMachineHasAndOnlyTheWorkThatNeedsItWaits(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.serveThePages()
	m := w.machine("one", w.newer)
	m.makeFactory("trial", map[string]string{
		"satelle.toml": settings("trial", "") + "[checks.\"a compiler\"]\nscript = \"has-compiler\"\n" +
			"[checks.\"a scanner\"]\nscript = \"has-scanner\"\nsteps = { small = [\"second\"] }\nrepositories = [\"trial\"]\n",
		"scripts/has-compiler": "#!/bin/sh\necho a compiler of version 12\n",
		"scripts/has-scanner":  "#!/bin/sh\n[ -e ../scanner ] || { echo no scanner is here; exit 1; }\necho a scanner of version 3\n",
	})
	m.works()
	w.await("the machine is prime", func() bool { return m.status().prime() })
	id := m.raise("A letter", "Dear reader\nmake letter kind | kinder")

	w.await("status says that no machine can do the step, with the check and what the machine said", func() bool {
		said := m.ok("status")
		return strings.Contains(said, "no machine can do it") && strings.Contains(said, "it has not got check a scanner: no scanner is here")
	})
	if log := m.log(); log.times(id, "started", "first") == 0 || log.times(id, "started", "second") != 0 {
		t.Errorf("the first step was started %d times, and the one that needs the scanner %d times", log.times(id, "started", "first"), log.times(id, "started", "second"))
	}
	shows := func(what string, parts ...string) {
		t.Helper()
		w.await("the page of the machine shows "+what, func() bool {
			page := w.opened("machines", m.shownAs())
			for _, part := range append(parts, "Check passed at", "a compiler: passed a compiler of version 12") {
				if !strings.Contains(page, part) {
					return false
				}
			}
			return strings.Contains(shown(w.open("/f/trial/machines")), "check :passed")
		})
	}
	shows("one check that passed and one that failed", "a scanner: failed no scanner is here")

	writeFile(t, filepath.Join(filepath.Dir(m.factory), "scanner"), "")
	if said := m.ok("machine", "check", strings.Replace(m.shownAs(), "-", " ", 1)); !strings.Contains(said, "a scanner: passed: a scanner of version 3\n") || !strings.Contains(said, "a compiler: passed: a compiler of version 12\n") {
		t.Errorf("machine check says\n%s", said)
	}
	w.await("the story ends", func() bool { return m.ended(id) })
	w.endedOnce(m.log(), id)
	shows("that both passed", "a scanner: passed a scanner of version 3")
}
