package integration

import (
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

func TestAStepWaitsForTheWordThatItsMachineHasChanged(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.serveThePages()
	first := w.machine("one", w.newer)
	first.makeFactory("trial", map[string]string{
		"satelle.toml": settings("trial", ""),
		"scripts/add":  "#!/bin/sh\nset -eu\nhas=$(dirname \"$SATELLE_FACTORY\")/scanner\n[ -e \"$has\" ] || { echo a scanner > \"$SATELLE_LACKS\"; echo nothing is scanned; exit 75; }\necho scanned >> added\ngit add added\ngit commit -q -m added\n",
	})
	first.works()
	w.await("the first machine is prime", func() bool { return first.status().prime() })
	second := w.joins("two", w.newer)
	id := first.raise("A letter", "Dear reader\nmake letter kind | kinder")

	type kept struct {
		KeptFrom []struct{ Item, Step, What, Host, Do string }
	}
	from := func(m *machine) (now kept) { m.reads(&now, "status"); return now }
	w.await("the step is kept from both machines", func() bool { return len(from(first).KeptFrom) == 2 })
	w.await("status says that no machine can do it, and the orchestrator has a blocker", func() bool {
		said := first.ok("status")
		return strings.Contains(said, "no machine can do it") && regexp.MustCompile(`orchestrator +blocker: A letter`).MatchString(said)
	})
	workers := func(m *machine) (all []string) {
		for _, e := range m.log() {
			if e.Item == id && e.Did == "started" && e.Step == "second" {
				all = append(all, e.Evidence.Worker)
			}
		}
		return all
	}
	was := workers(first)
	if len(was) != 2 || was[0] == was[1] {
		t.Fatalf("the step was started on %q", was)
	}
	said := first.ok("status")
	var freed string
	for _, k := range from(first).KeptFrom {
		if k.Item != id || k.Step != "second" || k.What != "a scanner" || !strings.Contains(said, "satelle "+k.Do) {
			t.Errorf("status holds %+v and says\n%s", k, said)
		}
		freed = k.Host
	}

	w.stop(first.serving)
	w.await("the other machine is prime, and says that no machine can do it", func() bool {
		return second.status().prime() && strings.Contains(second.ok("status"), "no machine can do it")
	})
	first.serve()
	w.await("the first machine is prime again, and both serve", func() bool {
		if second.status().prime() {
			return false
		}
		now := first.status()
		return now.prime() && len(now.Joined.Hosts) == 2 && now.Joined.Hosts[0].Serves && now.Joined.Hosts[1].Serves
	})
	w.await("it says that no machine can do it", func() bool { return strings.Contains(first.ok("status"), "no machine can do it") })
	if now := workers(first); !slices.Equal(now, was) {
		t.Errorf("after another machine became prime and serve was started again the step was started on %q", now)
	}

	for _, m := range []*machine{first, second} {
		writeFile(t, filepath.Join(filepath.Dir(m.factory), "scanner"), "")
	}
	first.ok("machine", "changed", freed, id, "the scanner is there")
	w.await("the story ends", func() bool { return first.ended(id) })
	if now := workers(first); len(now) != 3 || !strings.HasSuffix(freed, strings.Replace(now[2], "host", "(machine", 1)+")") {
		t.Errorf("after the word the step was started on %q", now)
	}
	w.endedOnce(first.log(), id)
	if left := from(first).KeptFrom; len(left) != 0 {
		t.Errorf("of a story that has ended status still says %+v", left)
	}
}
