//go:build perf

package pages_test

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/orbelle/satelle/v2/engine"
)

func TestAnItemOfALongListIsBuiltWithNoMoreThanItsListAndItsPage(t *testing.T) {
	w := newWorld(t)
	for i := range 5000 {
		w.create(fmt.Sprintf("sto_%04d", i), engine.Created{Title: "Ode", Category: "verse"})
	}
	w.must(w.source.settled(t.Context()))
	of := func(path string) float64 {
		return testing.AllocsPerRun(20, func() {
			if code := w.get(path).Code; code != http.StatusOK {
				t.Errorf("%s answers %d", path, code)
			}
		})
	}
	of(listed + "?q=ode")
	list, bare, item := of(listed+"?q=ode"), of(listed+"/sto_2500"), of(listed+"/sto_2500?in=stories%3Fq%3Dode")
	t.Logf("the list takes %.0f allocations, the page of the story %.0f, and the story opened from the list %.0f", list, bare, item)
	if item > list+bare {
		t.Errorf("the story opened from the list takes %.0f allocations, and the list and the page together %.0f", item, list+bare)
	}
}
