//go:build perf

package engine

import "testing"

func TestDecideWorksOutEachItemOnce(t *testing.T) {
	w := newWorld(t, loaded(t, factoryDir))
	for _, id := range []string{"sto_1", "sto_2", "sto_3", "sto_4"} {
		w.create(id, Created{Tags: []string{"after:sto_9"}})
	}
	applied, state := w.fold()
	d := deciding(applied, state, w.now())
	each := testing.AllocsPerRun(100, func() {
		for _, id := range state.Order {
			d.item(state.Items[id])
		}
	})
	all := testing.AllocsPerRun(100, func() { Decide(applied, state, w.now()) })
	if all > each*1.5 {
		t.Fatalf("Decide allocates %.0f times, and its items once each %.0f", all, each)
	}
}
