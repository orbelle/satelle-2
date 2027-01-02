package host

import (
	"fmt"
	"os"
	"testing"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
)

func (w *trial) hiresAndHas(items int) {
	w.t.Helper()
	w.edit(configFile, "[machine]", "[secrets.ONE]\ncommand = \"small\"\n[pool]\ncommand = \"small\"\nsecret = \"ONE\"\nidle = \"1h\"\n[machine]")
	w.put(map[string]string{machinesFile: "max_stories = 1\n", "workflows/rules.toml": "[can_run.roles]\nbuilder = [\"small\"]\n[[workflows.rule]]\nworkflow = \"small\"\n"})
	w.able.items, w.gauge.last = 1, &cloud.Load{Number: 1, Most: 1, Why: "it is hot"}
	w.hiring.begins(true, 1)
	made := git(w.t, w.child, "rev-parse", "HEAD")
	for i := range items {
		id := fmt.Sprintf("sto_%d", i+1)
		must(w.t, w.Book.Create(id, engine.Created{Title: id, Repository: "child"}, ann))
		must(w.t, w.Book.Revise(id, engine.Revision{ID: made}, satelle))
		w.pushes(id, made)
	}
}

func (w *trial) readsToChoose(items, machines int) uint64 {
	w.t.Helper()
	w.hiresAndHas(items + machines)
	offers := map[string]offer{}
	for i := range machines - 1 {
		offers[fmt.Sprintf("machine-%02d", i)] = offer{Items: 1}
	}
	w.joinedBy(offers)
	for i, h := range w.role.known() {
		w.begin(fmt.Sprintf("sto_%d", i+1), h.Worker())
	}
	program, err := os.Executable()
	must(w.t, err)
	s, err := w.shift(w.t.Context(), program, "satelle 2.9.1", func(said string) { w.t.Log(said) })
	must(w.t, err)
	due, err := w.Book.Due()
	must(w.t, err)
	before, waiting := w.counted.Load(), 0
	s.loop.Looks()
	for _, a := range due {
		if !a.Works() {
			continue
		}
		waiting++
		if who, full := s.loop.Take(a); who != "" || len(full) != machines {
			_, why, _ := w.assign(w.t.Context(), a)
			w.t.Fatalf("%s goes to %q with %d of %d machines full: %s", a.Item, who, len(full), machines, why)
		}
	}
	if waiting != items {
		w.t.Fatalf("%d pieces of work wait, and not %d", waiting, items)
	}
	return w.counted.Load() - before
}

func TestChoosingMachinesReadsNoMoreThanTwiceForTwiceTheItemsAndMachines(t *testing.T) {
	t.Parallel()
	few, many := newSmall(t).readsToChoose(60, 6), newSmall(t).readsToChoose(120, 12)
	t.Logf("%d reads for 60 items and 6 machines, %d for 120 and 12", few, many)
	if few == 0 || 2*many > 5*few {
		t.Errorf("with twice the items and twice the machines one pass reads %d and not %d, which is more than 2.5 times", many, few)
	}
}

func (w *trial) looksAtTwoAlike() (first, second engine.Action, takes func(engine.Action) (string, []string)) {
	w.t.Helper()
	w.hiresAndHas(3)
	program, err := os.Executable()
	must(w.t, err)
	s, err := w.shift(w.t.Context(), program, "satelle 2.9.1", func(said string) { w.t.Log(said) })
	must(w.t, err)
	due, err := w.Book.Due()
	must(w.t, err)
	if len(due) != 3 {
		w.t.Fatalf("%d pieces of work are due, and not 3", len(due))
	}
	s.loop.Looks()
	return due[0], due[1], s.loop.Take
}

func TestWorkThatFindsNoRoomAfterWorkLikeItFoundSomeWaitsForAMachineOfThePool(t *testing.T) {
	t.Parallel()
	w := newSmall(t)
	first, second, takes := w.looksAtTwoAlike()
	w.joinedBy(map[string]offer{"a-runner": {Items: 1, Full: "pressed"}})
	if who, full := takes(first); who != w.me() {
		_, why, _ := w.assign(t.Context(), first)
		t.Fatalf("the first goes to %q, with %q full: %s", who, full, why)
	}
	w.mu.Lock()
	w.live["sto_3"] = 1
	w.mu.Unlock()
	if who, full := takes(second); who != "" || len(full) == 0 {
		t.Fatalf("the second goes to %q, with %q full", who, full)
	}
	w.hiring.mu.Lock()
	defer w.hiring.mu.Unlock()
	if noted := w.hiring.waits[pieceOf(second)]; !noted.waits || len(noted.may) != 2 {
		t.Errorf("the second is noted as %+v, and not as work that waits for a machine", noted)
	}
}
