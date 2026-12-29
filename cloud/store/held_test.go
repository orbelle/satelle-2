package store_test

import (
	"bytes"
	"cmp"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/cloud/store"
)

func TestTheOpenStoriesAreReadAsTheyStandWhoeverWroteThem(t *testing.T) {
	t.Parallel()
	s := open(t)
	s.ann(t)
	cloudtest.Exec(t, s.Owner, "INSERT INTO cloud.factories (account, name) SELECT id, name FROM cloud.accounts, unnest(ARRAY['north', 'south']) name")
	conn := connect(t, s.Owner)
	north, south := count(t, conn, "SELECT id FROM cloud.factories WHERE name = 'north'"), count(t, conn, "SELECT id FROM cloud.factories WHERE name = 'south'")
	another := s.Open(t, cloudtest.Ann, silent)
	t.Cleanup(another.Close)

	story := func(id, body string, place int, held bool) store.StateItem {
		return store.StateItem{ID: id, Place: place, Held: held, Ended: !held, Brief: []byte{}, Body: []byte(body), Side: []byte("beside " + body), Stays: []byte{}, Entered: time.Unix(1, 0), Raised: time.Unix(1, 0), First: time.Unix(1, 0), Stood: time.Unix(1, 0)}
	}
	held := func(o *store.State) []store.StateRow {
		t.Helper()
		rows, err := o.Held()
		must(t, err)
		slices.SortFunc(rows, func(a, b store.StateRow) int { return cmp.Compare(a.ID, b.ID) })
		return rows
	}
	reads := func(server *store.Server, factory int64, form string) []store.StateRow {
		t.Helper()
		o, err := server.StateOf(t.Context(), factory, form)
		must(t, err)
		defer o.Close()
		return held(o)
	}
	writes := func(server *store.Server, factory int64, form string, end error, items ...store.StateItem) {
		t.Helper()
		o, err := server.StateOf(t.Context(), factory, form)
		must(t, err)
		defer o.Close()
		_, err = o.Forward(time.Second, func(o *store.State) error {
			held(o)
			if err := o.Write(store.StateChange{StateHead: store.StateHead{Sequence: 1, Made: true}, Items: items}); err != nil {
				return err
			}
			held(o)
			return end
		})
		if !errors.Is(err, end) {
			t.Fatalf("a turn ends with %v, and not with %v", err, end)
		}
	}
	same := func(when string, factory int64, form string, bodies ...string) {
		t.Helper()
		anew := s.Open(t, cloudtest.Ann, silent)
		defer anew.Close()
		got, want := reads(s.server, factory, form), reads(anew, factory, form)
		says := func(rows []store.StateRow) (all []string) {
			for _, r := range rows {
				all = append(all, r.ID+": "+string(r.Data)+", "+string(r.Side))
			}
			return all
		}
		if !slices.EqualFunc(got, want, func(a, b store.StateRow) bool {
			return a.ID == b.ID && a.Small == b.Small && bytes.Equal(a.Data, b.Data) && bytes.Equal(a.Side, b.Side)
		}) {
			t.Errorf("%s the server reads %q, and one that has read nothing before %q", when, says(got), says(want))
		}
		if !slices.EqualFunc(got, bodies, func(r store.StateRow, body string) bool { return string(r.Data) == body }) {
			t.Errorf("%s the server reads %q, and not %q", when, says(got), bodies)
		}
	}

	writes(s.server, north, "new", nil, story("sto_1", "one", 1, true))
	same("after a story opened", north, "new", "one")
	writes(s.server, north, "new", nil, story("sto_1", "one", 1, true), story("sto_2", "two", 2, true))
	same("after another opened", north, "new", "one", "two")
	writes(s.server, north, "new", nil, story("sto_1", "uno", 1, true))
	same("after a change", north, "new", "uno", "two")
	writes(s.server, north, "new", nil, story("sto_2", "two", 2, false))
	same("after an end", north, "new", "uno")
	writes(s.server, north, "new", nil, story("sto_2", "two", 2, true))
	same("after it opened again", north, "new", "uno", "two")
	writes(another, north, "new", nil, story("sto_1", "eins", 1, true))
	same("after another copy wrote", north, "new", "eins", "two")

	cut := errors.New("cut off")
	writes(s.server, north, "new", cut, story("sto_1", "lost", 1, true))
	same("after a turn that was rolled back", north, "new", "eins", "two")
	writes(s.server, north, "new", cut, story("sto_1", "lost", 1, true))
	writes(another, north, "new", nil, story("sto_1", "kept", 1, true))
	same("after a turn that was rolled back and one that was not", north, "new", "kept", "two")

	writes(s.server, south, "new", nil, story("sto_1", "of the south", 1, true))
	writes(s.server, north, "before", nil, story("sto_1", "of the form before", 1, true))
	for range 2 {
		same("beside another factory and form", north, "new", "kept", "two")
		same("beside another factory", south, "new", "of the south")
		same("beside another form", north, "before", "of the form before")
	}
}
