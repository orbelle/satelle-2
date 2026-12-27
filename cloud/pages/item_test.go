package pages_test

import (
	"slices"
	"testing"

	"github.com/orbelle/satelle/v2/cloud/pages"
)

func TestAnUnreadableLedgerIsNamedAndTheItemStillComesFromTheOthers(t *testing.T) {
	w := filled(t)
	w.source.factories = slices.Insert(w.source.factories, 0, pages.Factory{ID: "fac_3", Name: "Broken"})
	var unread []string
	found, err := w.answers().Item(t.Context(), "sto_1", func(factory string, err error) {
		if err != nil {
			unread = append(unread, factory)
		}
	})
	w.must(err)
	if len(found) != 1 || found[0].Factory != "fac_1" || found[0].Title != "Ode to rain" || !slices.Equal(unread, []string{"fac_3"}) {
		t.Errorf("the item comes as %+v, and %q could not be read", found, unread)
	}
}
