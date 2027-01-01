package integration

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func (m *machine) didFirst(ids ...string) (agents, workers map[string]bool) {
	m.w.t.Helper()
	agents, workers = map[string]bool{}, map[string]bool{}
	for _, id := range ids {
		last := entry{}
		for _, e := range m.log() {
			if e.Item == id && e.Did == "started" && e.Step == "first" && e.Evidence.Agent != "" {
				last = e
			}
		}
		agents[last.Evidence.Agent], workers[last.Evidence.Worker] = true, true
	}
	return agents, workers
}

func TestAnAgentThatAnswersEarlyWorksAgainOnEveryMachine(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.serveThePages()
	limit := filepath.Join(w.stage, "limits", "one")
	writeFile(t, limit, fmt.Sprint(time.Now().Add(24*time.Hour).Unix()))
	one := w.machine("one", w.newer)
	one.makeFactory("trial", map[string]string{"agents.toml": coder + "again = \"5s\"\nfallback = \"spare\"\n[agents.spare]\nprogram = \"grok\"\nmodel = \"two\"\nfamily = \"grok\"\nlimit = \"2h\"\n"})
	one.works()
	w.await("the first machine is prime", func() bool { return one.status().prime() })
	w.joins("two", w.newer)
	limited := func() bool { return strings.Contains(shown(w.open("/f/trial/status")), "coder state :at its limit") }

	before := one.raise("before", "Do it\nmake before made | changed")
	w.await("the story ends", func() bool { return one.ended(before) })
	if agents, _ := one.didFirst(before); !agents["spare"] {
		t.Errorf("at the limit of the agent the story was done by %v", agents)
	}
	w.await("the page shows the agent at its limit", limited)

	if err := os.Remove(limit); err != nil {
		t.Fatal(err)
	}
	w.await("the page shows no limit", func() bool { return !limited() })
	goOn := w.pauses("first")
	ids := one.raises(2)
	w.await("each machine works on a story", func() bool { return one.status().workers() == 2 })
	goOn()
	w.await("both stories end", func() bool { return one.ended(ids...) })
	if agents, workers := one.didFirst(ids...); len(agents) != 1 || !agents["coder"] || len(workers) != 2 {
		t.Errorf("after the answer the stories were done by %v on %v", agents, workers)
	}
}
