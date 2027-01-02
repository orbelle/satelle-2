package share_test

import (
	"fmt"
	"testing"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/offers/offertest"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/hosttest"
	"github.com/orbelle/satelle/v2/internal/testutil"
)

func TestAHostThatSaysNothingIsNamedWithTheProgramOfThePrime(t *testing.T) {
	testutil.Beside(t)
	shelf := hosttest.NewShelf()
	w := hosttest.NewTrial(t)
	w.ApplyNow()
	w.Role.Know([]cloud.Host{{ID: 1, Machine: "nut", Prime: true, This: true, Offer: offertest.Of(fmt.Sprintf(`{"runs":{"version":"%d.9.2","commit":"4567cdef","build":"release"}}`, shelf.Major))}, {ID: 2, Machine: "attic", Serves: true}})
	want := "it does not say what it can do, nor which satelle it runs, and the lead runs " + shelf.Newer
	if why, _ := w.Unfit(t.Context(), w.Role.Known()[1], engine.Action{}, "child", nil); why != want {
		t.Errorf("it says %q", why)
	}
}
