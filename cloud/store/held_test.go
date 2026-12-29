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
	"github.com/orbelle/satelle/v2/internal/whole"
)

func twoFactories(t *testing.T) (s stage, north, south int64) {
	t.Helper()
	s = open(t)
	s.ann(t)
	cloudtest.Exec(t, s.Owner, "INSERT INTO cloud.factories (account, name) SELECT id, name FROM cloud.accounts, unnest(ARRAY['north', 'south']) name")
	conn := connect(t, s.Owner)
	return s, count(t, conn, "SELECT id FROM cloud.factories WHERE name = 'north'"), count(t, conn, "SELECT id FROM cloud.factories WHERE name = 'south'")
}

func stateItem(id, body string, place int, held bool) store.StateItem {
	return store.StateItem{ID: id, Place: place, Held: held, Ended: !held, Brief: []byte{}, Body: []byte(body), Side: []byte("beside " + body), Stays: []byte{}, Entered: time.Unix(1, 0), Raised: time.Unix(1, 0), First: time.Unix(1, 0), Stood: time.Unix(1, 0)}
}

func TestTheOpenStoriesAreReadAsTheyStandWhoeverWroteThem(t *testing.T) {
	t.Parallel()
	s, north, south := twoFactories(t)
	another := s.Open(t, cloudtest.Ann, silent)
	t.Cleanup(another.Close)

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

	writes(s.server, north, "new", nil, stateItem("sto_1", "one", 1, true))
	same("after a story opened", north, "new", "one")
	writes(s.server, north, "new", nil, stateItem("sto_1", "one", 1, true), stateItem("sto_2", "two", 2, true))
	same("after another opened", north, "new", "one", "two")
	writes(s.server, north, "new", nil, stateItem("sto_1", "uno", 1, true))
	same("after a change", north, "new", "uno", "two")
	writes(s.server, north, "new", nil, stateItem("sto_2", "two", 2, false))
	same("after an end", north, "new", "uno")
	writes(s.server, north, "new", nil, stateItem("sto_2", "two", 2, true))
	same("after it opened again", north, "new", "uno", "two")
	writes(another, north, "new", nil, stateItem("sto_1", "eins", 1, true))
	same("after another copy wrote", north, "new", "eins", "two")

	cut := errors.New("cut off")
	writes(s.server, north, "new", cut, stateItem("sto_1", "lost", 1, true))
	same("after a turn that was rolled back", north, "new", "eins", "two")
	writes(s.server, north, "new", cut, stateItem("sto_1", "lost", 1, true))
	writes(another, north, "new", nil, stateItem("sto_1", "kept", 1, true))
	same("after a turn that was rolled back and one that was not", north, "new", "kept", "two")

	writes(s.server, south, "new", nil, stateItem("sto_1", "of the south", 1, true))
	writes(s.server, north, "before", nil, stateItem("sto_1", "of the form before", 1, true))
	for range 2 {
		same("beside another factory and form", north, "new", "kept", "two")
		same("beside another factory", south, "new", "of the south")
		same("beside another form", north, "before", "of the form before")
	}
}

func TestAServerKeepsTheOpenStoriesOfEachFactoryAndFormUntilTheFormIsReplacedOrTheLimitIsReached(t *testing.T) {
	t.Parallel()
	s, north, south := twoFactories(t)
	must(t, s.server.KeepForm(t.Context(), "before", &whole.Layout{}))
	writes := func(factory int64, form string, made bool) {
		t.Helper()
		o, err := s.server.StateOf(t.Context(), factory, form)
		must(t, err)
		defer o.Close()
		_, err = o.Forward(time.Second, func(o *store.State) error {
			return o.Write(store.StateChange{StateHead: store.StateHead{Sequence: 1, Made: made}, Items: []store.StateItem{stateItem("sto_1", "one", 1, true)}})
		})
		must(t, err)
	}
	type at struct {
		factory int64
		form    string
	}
	last := map[at]*byte{}
	reads := func(when string, of at, kept bool) {
		t.Helper()
		o, err := s.server.StateOf(t.Context(), of.factory, "new")
		must(t, err)
		defer o.Close()
		if of.form == "before" {
			o, err = o.Former()
			must(t, err)
		}
		rows, err := o.Held()
		must(t, err)
		if len(rows) != 1 || len(rows[0].Data) == 0 {
			t.Fatalf("%s %v has %d open stories, and not one with its body", when, of, len(rows))
		}
		body := &rows[0].Data[0]
		if got := body == last[of]; got != kept {
			t.Errorf("%s the body of %v comes from what was kept: %t, and not %t", when, of, got, kept)
		}
		last[of] = body
	}
	northern, former, southern := at{north, "new"}, at{north, "before"}, at{south, "new"}

	writes(north, "before", true)
	writes(north, "new", false)
	writes(south, "new", true)
	for _, of := range []at{northern, former, southern} {
		reads("at first", of, false)
	}
	for _, of := range []at{northern, former, southern} {
		reads("while the new form is made", of, true)
	}
	writes(north, "new", true)
	reads("once the new form is made", northern, true)
	reads("once the new form is made", former, false)
	reads("once another factory has its new form", southern, true)

	cloudtest.Exec(t, s.Owner, "UPDATE cloud.state_items SET body = convert_to(repeat('x', 65 << 20), 'UTF8') WHERE form = 'new'")
	reads("after a change to 65 MiB", northern, false)
	reads("below 128 MiB", northern, true)
	reads("after a change to 65 MiB", southern, false)
	reads("below 128 MiB", southern, true)
	reads("above 128 MiB", northern, false)
}
