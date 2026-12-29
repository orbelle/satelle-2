package store

import (
	"maps"
	"slices"
	"testing"
)

func TestWhatIsKeptOfOpenStoriesHasALimitAndGoesWithItsStoryAndForm(t *testing.T) {
	t.Parallel()
	const each = 20
	h := &heldRows{most: 5 * each}
	stories := func(versions ...string) map[string]StateRow {
		all := map[string]StateRow{}
		for _, v := range versions {
			all[v] = StateRow{ID: "sto_" + v, Data: []byte("the body"), Side: []byte("a side")}
		}
		return all
	}
	has := func(when string, of heldKey, want ...string) {
		t.Helper()
		if got := slices.Sorted(maps.Keys(h.last(of))); !slices.Equal(got, want) {
			t.Errorf("%s %v keeps %q, and not %q", when, of, got, want)
		}
		size := 0
		for _, set := range h.sets {
			for version, r := range set.rows {
				size += len(version) + len(r.ID) + len(r.Data) + len(r.Side)
			}
		}
		if size > h.most || size != h.size {
			t.Errorf("%s %d bytes are kept and %d counted, and %d may be", when, size, h.size, h.most)
		}
	}
	north, south, former := heldKey{1, "new"}, heldKey{2, "new"}, heldKey{1, "before"}

	h.keep(north, stories("a", "b"), true)
	has("after a first read", north, "a", "b")
	h.keep(north, stories("b"), true)
	has("once a story is no longer held", north, "b")

	h.keep(former, stories("c"), false)
	h.keep(north, stories("b"), false)
	has("while the new form is made", former, "c")
	h.keep(south, stories("d"), true)
	h.keep(north, stories("b"), true)
	has("once the new form is made", former)
	has("once the new form is made", north, "b")
	has("once another factory changed its form", south, "d")

	h.keep(former, stories("c", "e"), false)
	has("before the limit", north, "b")
	h.keep(heldKey{3, "new"}, stories("f", "g"), true)
	has("above the limit", south)
	has("above the limit", north, "b")
	has("above the limit", former, "c", "e")

	h.keep(south, stories("h", "i", "j", "k", "l", "m", "n"), true)
	if n := len(h.last(south)); n != 5 {
		t.Errorf("of more than fits %d stories are kept, and not 5", n)
	}
	has("with more than fits", north)
}
