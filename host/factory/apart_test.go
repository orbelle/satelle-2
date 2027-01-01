package factory_test

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/hosttest"
	"github.com/orbelle/satelle/v2/host/work"
	"github.com/orbelle/satelle/v2/internal/testutil"
)

func TestMarkedGatesRunOnDifferentMachinesAndOnlyTheOneOfAMachineThatIsGoneStartsAnew(t *testing.T) {
	testutil.Beside(t)
	s := hosttest.NewSite(t, cloudtest.Migrated(t))
	s.Grace = hosttest.NoGrace
	const waits = "git rev-parse HEAD > $stage/%[1]s-$SATELLE_ATTEMPT.part\nmv $stage/%[1]s-$SATELLE_ATTEMPT.part $stage/%[1]s-$SATELLE_ATTEMPT\nwhile [ ! -e $stage/open-%[1]s ]; do sleep 0.1; done\n"
	fl := s.Fleet(2, "", map[string]string{
		"small.toml": strings.Replace(hosttest.TwoSteps, "command = \"small\"\ngates = [\"seen\"]", "gates = [[\"left\", \"right\"]]", 1),
		"rules.toml": hosttest.ApartGates + "[[workflows.rule]]\nworkflow = \"small\"\n",
	}, map[string]string{"hold": hosttest.Hold, "left": fmt.Sprintf(waits, "left"), "right": fmt.Sprintf(waits, "right"), "third": "", "usual": ""})
	a, b := fl.Hosts[0], fl.Hosts[1]
	fl.Ready()
	hosttest.Write(t, filepath.Join(fl.Folder, "open-sto_1"), "")
	a.RaiseAt("sto_1")
	ran := func(name string) func() bool {
		return func() bool { return factory.Exists(filepath.Join(fl.Folder, name)) }
	}
	a.Until("the first gate runs", ran("left-1"))
	a.Until("the second gate runs beside it", ran("right-1"))
	starts := func(gate string) (who []string) {
		for _, start := range a.Did("sto_1", engine.OpStarted) {
			if start.Gate == gate {
				who = append(who, fmt.Sprintf("%d on %s", start.Attempt, start.Worker))
			}
		}
		return who
	}
	if left, right := starts("left"), starts("right"); !slices.Equal(left, []string{"1 on host 1"}) || !slices.Equal(right, []string{"1 on host 2"}) {
		t.Fatalf("the gates run as %v and %v", left, right)
	}

	hosttest.Write(t, filepath.Join(fl.Folder, "open-left"), "")
	a.Until("the first gate has passed", func() bool { return a.Results("sto_1") == 1 })
	b.CutOff()
	cloudtest.Exec(t, s.Owner, "UPDATE cloud.leases SET until = clock_timestamp()", "UPDATE cloud.hosts SET serves = clock_timestamp() WHERE host = 2")
	a.Until("the second gate starts anew", ran("right-2"))
	it, err := a.Item("sto_1")
	hosttest.Must(t, err)
	if it.Step != "second" {
		t.Errorf("the item went on to %s before all gates had passed", it.Step)
	}
	for _, name := range []string{"left-1", "right-1", "right-2"} {
		if got := strings.TrimSpace(hosttest.Read(t, fl.Folder, name)); got == "" || got != it.Revision.ID {
			t.Errorf("%s judged %q, and the ledger names %q", name, got, it.Revision.ID)
		}
	}
	hosttest.Write(t, filepath.Join(fl.Folder, "open-right"), "")
	a.Until("the item ends", func() bool { return a.Ended("sto_1") })
	if left, right := starts("left"), starts("right"); !slices.Equal(left, []string{"1 on host 1"}) || !slices.Equal(right, []string{"1 on host 2", "2 on host 1"}) {
		t.Errorf("the gates ran as %v and %v", left, right)
	}
}

func TestAMarkedGateGoesToAMachineWithoutOneWhileOneHasAFreePlace(t *testing.T) {
	testutil.Beside(t)
	w := hosttest.NewSmall(t)
	files := hosttest.ApartFlow(`"left", "right", "third", "usual"`)
	files[factory.MachinesFile] = "max_stories = 1\n"
	w.Put(files)
	for _, id := range []string{"sto_1", "sto_2"} {
		w.WithRevision(id)
	}
	w.Begin("sto_2", "host 1")
	const load = "the load is past its limit"
	beside := func(attic, desk factory.Offer) {
		t.Helper()
		attic.Type = engine.Dedicated
		w.JoinedBy(map[string]factory.Offer{"attic": attic, "desk": desk})
	}
	busy := factory.Offer{Items: 2, Full: load}

	beside(factory.Offer{Items: 2}, factory.Offer{Items: 2})
	w.GoesAs("the first marked gate", w.Gate("sto_1", "left"), "host 2", "")
	left := w.BeginGate("sto_1", "left", "host 2")
	right, usual := w.Gate("sto_1", "right"), w.Gate("sto_1", "usual")
	w.GoesAs("the next one, beside a dedicated machine that holds the item,", right, "host 3", "")
	w.GoesAs("a gate without the mark", usual, "host 2", "")

	beside(factory.Offer{Items: 2}, busy)
	w.GoesAs("with a second place only where the first runs, the next one", right, "host 2", "")
	beside(factory.Offer{Items: 1}, busy)
	w.GoesAs("with no free place the next one", right, "", "it works on 1 of 1 items")
	w.GoesAs("with no free place a gate without the mark", usual, "host 2", "")
	beside(busy, busy)
	w.GoesAs("past the load of the machine the next one", right, "", load)
	w.GoesAs("past the load of the machine a gate without the mark", usual, "host 2", "")

	beside(factory.Offer{Items: 2}, busy)
	w.BeginGate("sto_1", "right", "host 2")
	third := w.Gate("sto_1", "third")
	w.GoesAs("beside two on a machine with two places a third", third, "", "it uses 2 of 2 places")
	hosttest.Must(t, w.Book.Finish(left.Answer(engine.Passed, ""), factory.Satelle))
	w.GoesAs("once one has ended a third", third, "host 2", "")
}

func TestAMarkedGateWaitsForItsCommitOnlyWhileAMachineWithoutOneHasAFreePlace(t *testing.T) {
	testutil.Beside(t)
	begin := func(t *testing.T) (w *hosttest.Trial, bare string) {
		w = hosttest.NewSmall(t)
		files := hosttest.ApartFlow(`"left", "right"`)
		files[factory.MachinesFile] = "max_stories = 2\n"
		w.Put(files)
		bare = filepath.Join(t.TempDir(), "child.git")
		hosttest.Git(t, w.Child, "clone", "--quiet", "--bare", w.Child, bare)
		hosttest.Git(t, w.Child, "remote", "add", "origin", bare)
		w.Story("sto_1", "child")
		hosttest.Must(t, w.Book.Revise("sto_1", w.RevisionOf("sto_1"), hosttest.Ann))
		w.JoinedBy(map[string]factory.Offer{"attic": {Items: 1}})
		w.BeginGate("sto_1", "left", "host 1")
		return w, bare
	}
	share := func(w *hosttest.Trial) { w.ShareWork(t.Context(), func(string) {}, func(do func()) { do() }) }
	const way = "is not at the git remote yet"
	t.Run("sent", func(t *testing.T) {
		testutil.Beside(t)
		w, _ := begin(t)
		w.GoesAs("before the push it", w.Gate("sto_1", "right"), "", way)
		share(w)
		w.GoesAs("after the push it", w.Gate("sto_1", "right"), "host 2", "")
	})
	t.Run("not sent", func(t *testing.T) {
		testutil.Beside(t)
		w, bare := begin(t)
		hosttest.Must(t, os.Rename(bare, bare+".gone"))
		w.GoesAs("before the push it", w.Gate("sto_1", "right"), "", way)
		share(w)
		w.GoesAs("after the push has failed it", w.Gate("sto_1", "right"), "host 1", "")
	})
	t.Run("no free place", func(t *testing.T) {
		testutil.Beside(t)
		w, _ := begin(t)
		w.WithRevision("sto_2")
		w.Begin("sto_2", "host 2")
		w.GoesAs("with the other machine full it", w.Gate("sto_1", "right"), "host 1", "")
	})
}

func TestMarkedGatesRunOneAfterAnotherOnTheOnlyMachineWithOnePlace(t *testing.T) {
	testutil.Beside(t)
	s := hosttest.NewSite(t, cloudtest.Migrated(t))
	const logs = "echo %[1]s starts >> $stage/log\nwhile [ ! -e $stage/open-%[1]s ]; do sleep 0.1; done\necho %[1]s ends >> $stage/log\n"
	fl := s.Fleet(1, "", map[string]string{
		"small.toml": hosttest.ApartFlow(`"left", "right"`)["workflows/small.toml"],
		"rules.toml": hosttest.ApartGates + "[[workflows.rule]]\nworkflow = \"small\"\n",
	}, map[string]string{"left": fmt.Sprintf(logs, "left") + "exit 1\n", "right": fmt.Sprintf(logs, "right"), "third": "", "usual": ""})
	a := fl.Hosts[0]
	a.RaiseAt("sto_1")
	a.Until("the first gate runs", func() bool { return factory.Exists(filepath.Join(fl.Folder, "log")) })
	a.Lists("sto_1", func(s work.Status) []factory.Line { return s.Places }, "this machine works on 1 of 1 items")
	hosttest.Write(t, filepath.Join(fl.Folder, "open-left"), "")
	hosttest.Write(t, filepath.Join(fl.Folder, "open-right"), "")
	a.Until("both gates have a result", func() bool { return a.Results("sto_1") == 2 })
	if got, want := hosttest.Read(t, fl.Folder, "log"), "left starts\nleft ends\nright starts\nright ends\n"; got != want {
		t.Errorf("the gates ran as %q, and not %q", got, want)
	}
}
