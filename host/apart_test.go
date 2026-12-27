package host

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/engine"
)

const apartGates = "[gates.left]\ncommand = \"left\"\napart = true\n[gates.right]\ncommand = \"right\"\napart = true\n[gates.third]\ncommand = \"third\"\napart = true\n[gates.usual]\ncommand = \"usual\"\n"

func apartFlow(gates string) map[string]string {
	return map[string]string{
		"workflows/small.toml": "name = \"small\"\nstart = \"first\"\n[steps.first]\ngates = [[" + gates + "]]\npass = \"last\"\n[steps.last]\nend = true\n",
		"workflows/gates.toml": apartGates,
		"scripts/left":         "#!/bin/sh\n",
		"scripts/right":        "#!/bin/sh\n",
		"scripts/third":        "#!/bin/sh\n",
		"scripts/usual":        "#!/bin/sh\n",
	}
}

func (w *trial) withRevision(id string) {
	w.t.Helper()
	must(w.t, w.Book.Create(id, engine.Created{Title: id, Repository: "child", Revision: engine.Revision{ID: "r1"}}, ann))
	w.pushed.Store(id, "r1")
}

func (m *member) results(id string) int {
	m.t.Helper()
	it, err := m.item(id)
	must(m.t, err)
	return len(it.Results)
}

func (w *trial) gate(id, name string) engine.Action {
	w.t.Helper()
	due, err := w.Book.Due()
	must(w.t, err)
	i := slices.IndexFunc(due, func(a engine.Action) bool { return a.Item == id && a.Gate == name })
	if i < 0 {
		w.t.Fatalf("gate %s of %s is not due: %+v", name, id, due)
	}
	return due[i]
}

func (w *trial) beginGate(id, name, who string) engine.Action {
	w.t.Helper()
	a := w.gate(id, name)
	must(w.t, w.Book.Do(a, satelle, who))
	return a
}

func TestMarkedGatesRunOnDifferentMachinesAndOnlyTheOneOfAMachineThatIsGoneStartsAnew(t *testing.T) {
	t.Parallel()
	s := newSite(t, cloudtest.Migrated(t))
	s.grace = noGrace
	const waits = "git rev-parse HEAD > $stage/%[1]s-$SATELLE_ATTEMPT.part\nmv $stage/%[1]s-$SATELLE_ATTEMPT.part $stage/%[1]s-$SATELLE_ATTEMPT\nwhile [ ! -e $stage/open-%[1]s ]; do sleep 0.1; done\n"
	fl := s.fleet(2, "", map[string]string{
		"small.toml": strings.Replace(twoSteps, "command = \"small\"\ngates = [\"seen\"]", "gates = [[\"left\", \"right\"]]", 1),
		"rules.toml": apartGates + "[[workflows.rule]]\nworkflow = \"small\"\n",
	}, map[string]string{"hold": hold, "left": fmt.Sprintf(waits, "left"), "right": fmt.Sprintf(waits, "right"), "third": "", "usual": ""})
	a, b := fl.hosts[0], fl.hosts[1]
	fl.ready()
	write(t, filepath.Join(fl.stage, "open-sto_1"), "")
	a.raise("sto_1")
	ran := func(name string) func() bool {
		return func() bool { return exists(filepath.Join(fl.stage, name)) }
	}
	a.until("the first gate runs", ran("left-1"))
	a.until("the second gate runs beside it", ran("right-1"))
	starts := func(gate string) (who []string) {
		for _, start := range a.did("sto_1", engine.OpStarted) {
			if start.Gate == gate {
				who = append(who, fmt.Sprintf("%d on %s", start.Attempt, start.Worker))
			}
		}
		return who
	}
	if left, right := starts("left"), starts("right"); !slices.Equal(left, []string{"1 on host 1"}) || !slices.Equal(right, []string{"1 on host 2"}) {
		t.Fatalf("the gates run as %v and %v", left, right)
	}

	write(t, filepath.Join(fl.stage, "open-left"), "")
	a.until("the first gate has passed", func() bool { return a.results("sto_1") == 1 })
	b.cutOff()
	cloudtest.Exec(t, s.Owner, "UPDATE cloud.leases SET until = clock_timestamp()", "UPDATE cloud.hosts SET serves = clock_timestamp() WHERE host = 2")
	a.until("the second gate starts anew", ran("right-2"))
	it, err := a.item("sto_1")
	must(t, err)
	if it.Step != "second" {
		t.Errorf("the item went on to %s before all gates had passed", it.Step)
	}
	for _, name := range []string{"left-1", "right-1", "right-2"} {
		if got := strings.TrimSpace(read(t, fl.stage, name)); got == "" || got != it.Revision.ID {
			t.Errorf("%s judged %q, and the ledger names %q", name, got, it.Revision.ID)
		}
	}
	write(t, filepath.Join(fl.stage, "open-right"), "")
	a.until("the item ends", func() bool { return a.ended("sto_1") })
	if left, right := starts("left"), starts("right"); !slices.Equal(left, []string{"1 on host 1"}) || !slices.Equal(right, []string{"1 on host 2", "2 on host 1"}) {
		t.Errorf("the gates ran as %v and %v", left, right)
	}
}

func TestAMarkedGateGoesToAMachineWithoutOneWhileOneHasAFreePlace(t *testing.T) {
	t.Parallel()
	w := newSmall(t)
	files := apartFlow(`"left", "right", "third", "usual"`)
	files[machinesFile] = "max_stories = 1\n"
	w.put(files)
	for _, id := range []string{"sto_1", "sto_2"} {
		w.withRevision(id)
	}
	w.begin("sto_2", "host 1")
	const load = "the load is past its limit"
	beside := func(attic, desk offer) {
		t.Helper()
		attic.Type = engine.Dedicated
		w.joinedBy(map[string]offer{"attic": attic, "desk": desk})
	}
	busy := offer{Items: 2, Full: load}

	beside(offer{Items: 2}, offer{Items: 2})
	w.goes("the first marked gate", w.gate("sto_1", "left"), "host 2", "")
	left := w.beginGate("sto_1", "left", "host 2")
	right, usual := w.gate("sto_1", "right"), w.gate("sto_1", "usual")
	w.goes("the next one, beside a dedicated machine that holds the item,", right, "host 3", "")
	w.goes("a gate without the mark", usual, "host 2", "")

	beside(offer{Items: 2}, busy)
	w.goes("with a second place only where the first runs, the next one", right, "host 2", "")
	beside(offer{Items: 1}, busy)
	w.goes("with no free place the next one", right, "", "it works on 1 of 1 items")
	w.goes("with no free place a gate without the mark", usual, "host 2", "")
	beside(busy, busy)
	w.goes("past the load of the machine the next one", right, "", load)
	w.goes("past the load of the machine a gate without the mark", usual, "host 2", "")

	beside(offer{Items: 2}, busy)
	w.beginGate("sto_1", "right", "host 2")
	third := w.gate("sto_1", "third")
	w.goes("beside two on a machine with two places a third", third, "", "it uses 2 of 2 places")
	must(t, w.Book.Finish(left.Answer(engine.Passed, ""), satelle))
	w.goes("once one has ended a third", third, "host 2", "")
}

func TestAMarkedGateWaitsForItsCommitOnlyWhileAMachineWithoutOneHasAFreePlace(t *testing.T) {
	t.Parallel()
	begin := func(t *testing.T) (w *trial, bare string) {
		w = newSmall(t)
		files := apartFlow(`"left", "right"`)
		files[machinesFile] = "max_stories = 2\n"
		w.put(files)
		bare = filepath.Join(t.TempDir(), "child.git")
		git(t, w.child, "clone", "--quiet", "--bare", w.child, bare)
		git(t, w.child, "remote", "add", "origin", bare)
		w.story("sto_1", "child")
		must(t, w.Book.Revise("sto_1", w.revision("sto_1"), ann))
		w.joinedBy(map[string]offer{"attic": {Items: 1}})
		w.beginGate("sto_1", "left", "host 1")
		return w, bare
	}
	share := func(w *trial) { w.shareWork(t.Context(), func(string) {}, func(do func()) { do() }) }
	const way = "is not at the git remote yet"
	t.Run("sent", func(t *testing.T) {
		t.Parallel()
		w, _ := begin(t)
		w.goes("before the push it", w.gate("sto_1", "right"), "", way)
		share(w)
		w.goes("after the push it", w.gate("sto_1", "right"), "host 2", "")
	})
	t.Run("not sent", func(t *testing.T) {
		t.Parallel()
		w, bare := begin(t)
		must(t, os.Rename(bare, bare+".gone"))
		w.goes("before the push it", w.gate("sto_1", "right"), "", way)
		share(w)
		w.goes("after the push has failed it", w.gate("sto_1", "right"), "host 1", "")
	})
	t.Run("no free place", func(t *testing.T) {
		t.Parallel()
		w, _ := begin(t)
		w.withRevision("sto_2")
		w.begin("sto_2", "host 2")
		w.goes("with the other machine full it", w.gate("sto_1", "right"), "host 1", "")
	})
}

func TestMarkedGatesRunOneAfterAnotherOnTheOnlyMachineWithOnePlace(t *testing.T) {
	t.Parallel()
	s := newSite(t, cloudtest.Migrated(t))
	const logs = "echo %[1]s starts >> $stage/log\nwhile [ ! -e $stage/open-%[1]s ]; do sleep 0.1; done\necho %[1]s ends >> $stage/log\n"
	fl := s.fleet(1, "", map[string]string{
		"small.toml": apartFlow(`"left", "right"`)["workflows/small.toml"],
		"rules.toml": apartGates + "[[workflows.rule]]\nworkflow = \"small\"\n",
	}, map[string]string{"left": fmt.Sprintf(logs, "left") + "exit 1\n", "right": fmt.Sprintf(logs, "right"), "third": "", "usual": ""})
	a := fl.hosts[0]
	a.raise("sto_1")
	a.until("the first gate runs", func() bool { return exists(filepath.Join(fl.stage, "log")) })
	a.lists("sto_1", func(s Status) []Line { return s.Places }, "this machine works on 1 of 1 items")
	write(t, filepath.Join(fl.stage, "open-left"), "")
	write(t, filepath.Join(fl.stage, "open-right"), "")
	a.until("both gates have a result", func() bool { return a.results("sto_1") == 2 })
	if got, want := read(t, fl.stage, "log"), "left starts\nleft ends\nright starts\nright ends\n"; got != want {
		t.Errorf("the gates ran as %q, and not %q", got, want)
	}
}
