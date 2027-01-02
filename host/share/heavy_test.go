package share_test

import (
	"testing"

	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/hosttest"
	"github.com/orbelle/satelle/v2/internal/testutil"
)

func TestAMachineStartsNoMoreHeavyGatesThanItsNumberWhicheverStoriesTheyBelongTo(t *testing.T) {
	testutil.Beside(t)
	w := hosttest.NewSmall(t)
	w.Put(hosttest.WithHeavy(`"whole", "other", "light"`, "[machines.attic]\nalias = \"a\"\n"))
	w.Able.Items = 9
	w.SentStories("sto_1", "sto_2", "sto_3")
	hosttest.Must(t, w.TakeSettings(t.Context()))
	w.JoinedBy(map[string]factory.Offer{"attic": {Items: 9, Type: engine.Server}})
	first := w.BeginGate("sto_1", "whole", "host 2")
	w.GoesAs("without a number the gate of another story", w.Gate("sto_2", "whole"), "host 2", "")

	w.Sets("", "heavy_gates=1")
	w.GoesAs("a gate without the mark", w.Gate("sto_2", "light"), "host 2", "")
	w.GoesAs("the gate of another story", w.Gate("sto_2", "whole"), "host 1", "")
	w.GoesAs("another gate of the same story", w.Gate("sto_1", "other"), "host 1", "")
	w.BeginGate("sto_2", "whole", "host 1")
	const both = "m1: it waits for its turn: 1 of 1 heavy gates run there, of sto_2; m2: it waits for its turn: 1 of 1 heavy gates run there, of sto_1"
	third := w.Gate("sto_3", "whole")
	if who, why, full := w.Assign(t.Context(), third); who != "" || why != both || len(full) != 0 {
		t.Errorf("with both at their number the gate goes to %q, and %v are full: %s", who, full, why)
	}
	w.GoesAs("with both at their number a gate without the mark", w.Gate("sto_3", "light"), "host 2", "")

	w.Sets("attic", "heavy_gates=2")
	w.GoesAs("with a higher number of one machine the gate", third, "host 2", "")
	w.Sets("attic", "heavy_gates=")
	w.GoesAs("with the number of all again the gate", third, "", "it waits for its turn")
	hosttest.Must(t, w.Book.Finish(first.Answer(engine.Passed, ""), factory.Satelle))
	w.GoesAs("once one has ended the gate", third, "host 2", "")
}
