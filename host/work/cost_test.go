package work_test

import (
	"slices"
	"testing"

	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/hosttest"
)

func TestOneMoreEventCostsTheSameWithALongLedger(t *testing.T) {
	cost := map[int][]int64{}
	for _, old := range []int{hosttest.FewStories, hosttest.MoreStories} {
		w := hosttest.NewSmall(t)
		w.Put(hosttest.AgentWork())
		w.HasFinished(old)
		w.Story("sto_1", "child")
		w.Recorded("sto_1")
		w.CountsEvents()
		if all := hosttest.EventsBy(func() { w.Store.Read(0) }); all < int64(4*old) {
			t.Fatalf("the ledger of %d old stories counts %d events", old, all)
		}
		var a engine.Action
		for _, does := range []func(){
			func() { a = w.Begin("sto_1", factory.Worker) },
			func() {
				a.Family = "one"
				_, _, _, err := w.Session(t.Context(), a)
				hosttest.Must(t, err)
			},
			func() {
				_, err := w.Fixed("sto_1")
				hosttest.Must(t, err)
			},
			func() { hosttest.Must(t, w.Book.Finish(a.Answer(engine.Passed, "done"), factory.Satelle)) },
			func() { w.Begin("sto_1", factory.Worker) },
		} {
			cost[old] = append(cost[old], hosttest.EventsBy(does))
		}
		if it, err := w.Item("sto_1"); err != nil || !it.Ended {
			t.Error("the story has not ended")
		}
	}
	if !slices.Equal(cost[hosttest.FewStories], cost[hosttest.MoreStories]) {
		t.Errorf("the start, the session, the renewal, the finish and the move read %d events after %d old stories, and %d after %d", cost[hosttest.FewStories], hosttest.FewStories, cost[hosttest.MoreStories], hosttest.MoreStories)
	}
}
