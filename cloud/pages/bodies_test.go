package pages_test

import (
	"bytes"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/engine"
)

func TestOnlyTheBodiesOfStoriesThatChangedAreRead(t *testing.T) {
	t.Parallel()
	const stories, asking = 300, 5
	w := newWorld(t)
	word := func(id string) string { return "the words of " + id + " end" }
	for i := range stories {
		id := fmt.Sprintf("sto_%d", i)
		w.create(id, engine.Created{Title: "Ode", Text: word(id)})
		if i >= stories-asking {
			_, err := w.book.Ask(id, choosing, keeper)
			w.must(err)
		}
	}
	w.must(w.source.settled(t.Context()))
	address, sent := cloudtest.Rows(t, database.Server)
	w.source.reopens(t, address)
	bodies := func() (ids []string) {
		for _, row := range sent.Take() {
			id := string(row[0])
			if strings.HasPrefix(id, "sto_") && slices.ContainsFunc(row[1:], func(column []byte) bool { return bytes.Contains(column, []byte(word(id))) }) {
				ids = append(ids, id)
			}
		}
		return ids
	}
	w.page(home + "status")
	if got := bodies(); len(got) != stories {
		t.Fatalf("a first page reads %d bodies, and not those of %d open stories", len(got), stories)
	}
	for _, path := range []string{listed, listed + "/sto_1", home + "status"} {
		w.page(path)
		if got := bodies(); len(got) != 0 {
			t.Errorf("with nothing new %s reads the bodies of %q", path, got)
		}
	}
	w.must(w.book.Describe("sto_1", "prose", nil, patron))
	w.shows(listed+"/sto_1", "category :prose")
	w.page(listed)
	if got := bodies(); !slices.Equal(got, []string{"sto_1"}) {
		t.Errorf("an event about sto_1 leads to the bodies of %q", got)
	}
}
