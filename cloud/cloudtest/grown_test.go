package cloudtest_test

import (
	"encoding/json"
	"testing"

	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/ledger"
)

func TestTheGrownFactoryIsOfARealisticSizeAndMadeOnce(t *testing.T) {
	t.Parallel()
	events := cloudtest.Grown()
	if again := cloudtest.Grown(); &again[0] != &events[0] || cap(again) != len(events) {
		t.Error("the events are made again, or a caller can write behind them")
	}
	if err := ledger.Verify(events); err != nil {
		t.Fatal(err)
	}
	_, state, err := engine.Fold(events)
	if err != nil {
		t.Fatal(err)
	}
	size := map[string]int{}
	for _, e := range events {
		text, err := json.Marshal(e)
		if err != nil {
			t.Fatal(err)
		}
		size[e.Subject] += len(text)
	}
	open := 0
	for id, it := range state.Items {
		if it.Ended {
			continue
		}
		if open++; size[id] < 63_000 || size[id] > 77_000 {
			t.Errorf("the open story %s has %d bytes of events", id, size[id])
		}
	}
	if len(events) < 100_000 || len(state.Items) < 2_000 || open != 200 {
		t.Errorf("the factory has %d events and %d items, and %d of them are open", len(events), len(state.Items), open)
	}
}
