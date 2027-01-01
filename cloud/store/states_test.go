package store_test

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/cloud/offers/offertest"
	"github.com/orbelle/satelle/v2/cloud/store"
	"github.com/orbelle/satelle/v2/ledger"
)

func TestAStateGoesOnFromWhereItWasCutOff(t *testing.T) {
	t.Parallel()
	s := open(t)
	_, session := s.ann(t)
	events := cloudtest.Ledger(6, "{}")
	cloudtest.Exec(t, s.Owner, "INSERT INTO cloud.factories (account, name) SELECT id, 'trial' FROM cloud.accounts")
	cloudtest.Hold(t, s.Owner, count(t, connect(t, s.Owner), "SELECT id FROM cloud.factories"), events)

	item := func(id string, at uint64) store.StateItem {
		return store.StateItem{ID: id, Place: int(at), Held: true, Seq: at, Brief: []byte(id), Body: []byte(id), Side: []byte(id), Stays: []byte(id), Entered: time.Unix(1, 0), Raised: time.Unix(1, 0), First: time.Unix(1, 0), Stood: time.Unix(1, 0)}
	}
	forward := func(ctx context.Context, first uint64, id string, end func(*store.State) error) error {
		o, err := s.server.State(ctx, s.access(t, session), "a form")
		if err != nil {
			return err
		}
		defer o.Close()
		_, err = o.Forward(time.Second, func(o *store.State) error {
			batch, err := o.Events(2)
			if err != nil {
				return err
			}
			if len(batch) != 2 || batch[0].Sequence != first || o.Head != 6 {
				t.Errorf("the work goes on with %+v of %d", batch, o.Head)
			}
			last := batch[len(batch)-1]
			if err := o.Write(store.StateChange{StateHead: store.StateHead{Sequence: last.Sequence, Hash: last.Hash}, Items: []store.StateItem{item(id, last.Sequence)}}); err != nil {
				return err
			}
			return end(o)
		})
		return err
	}
	holds := func(sequence uint64, items int) {
		t.Helper()
		o, err := s.server.State(t.Context(), s.access(t, session), "a form")
		must(t, err)
		defer o.Close()
		rows, err := o.Held()
		if err != nil || o.Sequence != sequence || len(rows) != items {
			t.Errorf("the state is at %d with %d items, and not at %d with %d: %v", o.Sequence, len(rows), sequence, items, err)
		}
	}
	whole := func(*store.State) error { return nil }

	must(t, forward(t.Context(), 1, "sto_1", whole))
	holds(2, 1)
	cut := errors.New("cut off")
	if err := forward(t.Context(), 3, "sto_2", func(*store.State) error { return cut }); !errors.Is(err, cut) {
		t.Errorf("work that is cut off says %v", err)
	}
	holds(2, 1)
	ctx, stop := context.WithCancel(t.Context())
	if err := forward(ctx, 3, "sto_2", func(*store.State) error { stop(); return ctx.Err() }); !errors.Is(err, context.Canceled) {
		t.Errorf("work whose program ends says %v", err)
	}
	holds(2, 1)
	must(t, forward(t.Context(), 3, "sto_2", whole))
	must(t, forward(t.Context(), 5, "sto_3", whole))
	holds(6, 3)
}

func TestACopyThatIsLateLeavesANewerStateAndItsNumbers(t *testing.T) {
	t.Parallel()
	s := open(t)
	ann, session := s.ann(t)
	events := cloudtest.Ledger(4, "{}")
	cloudtest.Exec(t, s.Owner, "INSERT INTO cloud.factories (account, name) SELECT id, 'trial' FROM cloud.accounts")
	factory := count(t, connect(t, s.Owner), "SELECT id FROM cloud.factories")
	cloudtest.Hold(t, s.Owner, factory, events)
	state := func() *store.State {
		o, err := s.server.State(t.Context(), s.access(t, session), "a form")
		must(t, err)
		t.Cleanup(o.Close)
		return o
	}
	reaches := func(e ledger.Event) {
		_, err := state().Forward(time.Second, func(o *store.State) error {
			if err := o.Write(store.StateChange{StateHead: store.StateHead{Sequence: e.Sequence, Hash: e.Hash, Made: true}}); err != nil {
				return err
			}
			said := []byte(fmt.Sprint("at ", e.Sequence))
			rows := slices.Repeat([]store.ShownRow{{Key: "sto_1", Body: said}}, int(5-e.Sequence))
			return o.Show(store.Shown{Menu: said, Numbers: said, Rows: map[string][]store.ShownRow{"a list": rows}})
		})
		must(t, err)
	}
	reaches(events[1])
	late := state()
	reaches(events[3])
	must(t, late.MakeAgain())
	if all, err := s.server.Numbers(t.Context(), ann, "a form"); err != nil || len(all) != 1 || !all[0].Made || string(all[0].Numbers) != "at 4" {
		t.Errorf("after a late copy the state has %+v %v", all, err)
	}
	for o, want := range map[*store.State]struct {
		said string
		rows int
	}{late: {"at 2", 3}, state(): {"at 4", 1}} {
		rows, err := o.RowsOf("sto_1")
		if err != nil || string(o.Menu) != want.said || len(rows) != want.rows || string(rows[0].Body) != want.said {
			t.Errorf("a page that began %s has the menu %s and %d rows: %+v %v", want.said, o.Menu, len(rows), rows, err)
		}
	}
	cloudtest.Exec(t, s.Owner, "INSERT INTO cloud.forms (form, layout) VALUES ('a form', '{}')")
	for form, made := range map[string]bool{"a form": true, "the next form": false} {
		want := store.Reached{Sequence: 4, Form: "a form", Made: made}
		if head, got, _, err := s.server.Look(t.Context(), ann, s.access(t, session), form); err != nil || head != 4 || got != want {
			t.Errorf("a look with %s finds %+v of %d events, and not %+v: %v", form, got, head, want, err)
		}
	}
	must(t, state().MakeAgain())
	if _, got, _, err := s.server.Look(t.Context(), ann, s.access(t, session), "a form"); err != nil || got.Made {
		t.Errorf("a state that is damaged now is not made again: %+v %v", got, err)
	}
}

func TestNumbersAreCountedAgainOnlyWhenWhatTheyShowChanged(t *testing.T) {
	t.Parallel()
	s := open(t)
	ann, session := s.ann(t)
	events, who := cloudtest.Ledger(3, "{}"), s.host(t, ann)
	_, err := s.hub.Join(t.Context(), who, "trial", events[0], "")
	must(t, err)
	_, err = s.hub.Add(t.Context(), who, "trial", 0, events[1:])
	must(t, err)
	beats := func(offer string) {
		t.Helper()
		_, err := s.hub.Beat(t.Context(), who, "trial", cloud.Beat{Offer: offertest.Of(offer)})
		must(t, err)
	}
	behind := func() store.Behind {
		t.Helper()
		all, err := s.server.Behind(t.Context(), "a form", "v1")
		if err != nil || len(all) != 1 {
			t.Fatalf("%+v %v", all, err)
		}
		return all[0]
	}
	beats(`{"items":1}`)
	o, err := s.server.State(t.Context(), s.access(t, session), "a form")
	must(t, err)
	defer o.Close()
	_, err = o.Forward(time.Second, func(o *store.State) error {
		return o.Write(store.StateChange{StateHead: store.StateHead{Sequence: 2, Hash: events[1].Hash, Made: true, Stopped: 3, Fault: "it cannot be read", Program: "v1"}})
	})
	must(t, err)
	until := time.Now().Add(time.Hour).Truncate(time.Second)
	_, err = o.Forward(time.Second, func(o *store.State) error { return o.Show(store.Shown{Digest: o.Stamp(), Until: until}) })
	must(t, err)
	beats(`{"items":2}`)
	if got := behind(); got.Sequence != got.Head || !got.Counted || got.Digest != got.Now || !got.Until.Equal(until) {
		t.Errorf("with nothing new behind an event that cannot be read, the numbers are to be counted again: %+v", got)
	}
	changes := func(what string, do func()) {
		t.Helper()
		before := behind().Now
		if do(); behind().Now == before {
			t.Errorf("%s leaves what is shown as it is", what)
		}
	}
	changes("a machine that is switched off", func() { beats(`{"items":2,"stops":true}`) })
	for _, c := range [][2]string{
		{"a machine that leads no more", "UPDATE cloud.primes SET until = 'epoch'"},
		{"an answer that waits", `INSERT INTO cloud.acts (factory, id, account, principal, subject, act) SELECT id, 'act_1', account, 'ann', 'sto_1', '{}' FROM cloud.factories`},
		{"an answer that a machine took", "UPDATE cloud.acts SET handed = true"},
		{"a member", "INSERT INTO cloud.members (factory, account, name, role) SELECT id, account, 'ann', 'admin' FROM cloud.factories"},
		{"a machine that is silent", "UPDATE cloud.hosts SET seen = clock_timestamp() - interval '1 hour'"},
	} {
		changes(c[0], func() { cloudtest.Exec(t, s.Owner, c[1]) })
	}
}

func TestTheNumbersOfAFactoryAreNotThoseOfAnotherWithItsName(t *testing.T) {
	t.Parallel()
	s := open(t)
	ann, _ := s.ann(t)
	cloudtest.Exec(t, s.Owner,
		"INSERT INTO cloud.accounts (namespace, subject, email, principal) VALUES ('stand-in', 'sub-eve', 'eve@example.com', 'eve')",
		"INSERT INTO cloud.factories (account, name) SELECT id, 'north' FROM cloud.accounts WHERE principal = 'ann'",
		"INSERT INTO cloud.factories (account, name) SELECT id, 'alpha' FROM cloud.accounts WHERE principal = 'eve'",
		"INSERT INTO cloud.factories (account, name) SELECT id, 'north' FROM cloud.accounts WHERE principal = 'eve'",
		`INSERT INTO cloud.described (factory, sequence, roles, people) SELECT f.id, 1, '{"admin": ["see"]}', '{}' FROM cloud.factories f JOIN cloud.accounts a ON a.id = f.account WHERE a.principal = 'eve'`,
		"INSERT INTO cloud.members (factory, account, name, role) SELECT f.id, m.id, 'ann', 'admin' FROM cloud.factories f JOIN cloud.accounts a ON a.id = f.account, cloud.accounts m WHERE a.principal = 'eve' AND m.principal = 'ann'",
		"INSERT INTO cloud.states (factory, form, made, numbers) SELECT f.id, 'a form', true, convert_to(a.principal, 'UTF8') FROM cloud.factories f JOIN cloud.accounts a ON a.id = f.account WHERE a.principal = 'eve'")
	shows := func(when string, want map[string]string) {
		t.Helper()
		all, err := s.server.Numbers(t.Context(), ann, "a form")
		must(t, err)
		got := map[string]string{}
		for _, n := range all {
			got[n.Factory] += string(n.Numbers)
		}
		if !maps.Equal(got, want) {
			t.Errorf("%s the numbers are of %v, and not %v", when, got, want)
		}
	}
	shows("before its own state is made", map[string]string{"alpha": "eve"})
	cloudtest.Exec(t, s.Owner, "INSERT INTO cloud.states (factory, form, made, numbers) SELECT f.id, 'a form', true, convert_to(a.principal, 'UTF8') FROM cloud.factories f JOIN cloud.accounts a ON a.id = f.account WHERE a.principal = 'ann'")
	shows("with its own state", map[string]string{"alpha": "eve", "north": "ann"})
}

func TestTheLineOfAnAnswerIsWorkedOutAgainWhenItIsTakenBack(t *testing.T) {
	t.Parallel()
	s := open(t)
	_, session := s.ann(t)
	cloudtest.Exec(t, s.Owner, "INSERT INTO cloud.factories (account, name) SELECT id, 'trial' FROM cloud.accounts",
		`INSERT INTO cloud.acts (factory, id, account, principal, subject, act, event) SELECT id, 'act_1', account, 'ann', 'sto_1', '{"what":"reply"}', 1 FROM cloud.factories`)
	cloudtest.Hold(t, s.Owner, count(t, connect(t, s.Owner), "SELECT id FROM cloud.factories"), cloudtest.Ledger(4, "{}"))
	works := func(when string, want ...string) {
		t.Helper()
		o, err := s.server.State(t.Context(), s.access(t, session), "a form")
		must(t, err)
		defer o.Close()
		_, err = o.Forward(time.Second, func(o *store.State) error {
			got, err := o.OpenLines()
			if err != nil || !slices.Equal(got, want) {
				t.Errorf("%s the lines %q are worked out again, and not %q: %v", when, got, want, err)
			}
			if err := o.Write(store.StateChange{StateHead: store.StateHead{Sequence: 2, Made: true}}); err != nil {
				return err
			}
			return o.Show(store.Shown{Menu: []byte{}, Numbers: []byte{}, Lines: []store.ShownLine{{Act: "act_1", About: "sto_1", Body: []byte("a line")}}})
		})
		must(t, err)
	}
	works("before there is any,")
	works("while nobody takes the answer back,")
	cloudtest.Exec(t, s.Owner, `INSERT INTO cloud.acts (factory, id, account, principal, subject, act) SELECT id, 'act_2', account, 'ann', 'sto_1', '{"what":"`+cloud.ActTakeBack+`","to":"act_1"}' FROM cloud.factories`)
	works("while a machine is to take it back,", "act_1")
	cloudtest.Exec(t, s.Owner, "UPDATE cloud.acts SET event = 3 WHERE id = 'act_2'")
	works("once a machine answered,", "act_1")
	cloudtest.Exec(t, s.Owner, "UPDATE cloud.acts SET event = 2 WHERE id = 'act_2'")
	works("once that was worked in,")
}

func TestAStateOfAnotherFormGoesOnlyAfterTheNewOneOfItsFactoryIsReady(t *testing.T) {
	t.Parallel()
	s := open(t)
	s.ann(t)
	conn := connect(t, s.Owner)
	ready := "made = true, remake = false, numbers = 'numbers'"
	cloudtest.Exec(t, s.Owner, "INSERT INTO cloud.factories (account, name) SELECT id, name FROM cloud.accounts, unnest(ARRAY['north', 'south']) name",
		"INSERT INTO cloud.states (factory, form, made, numbers, changed) SELECT id, 'before', true, 'numbers', clock_timestamp() - interval '2 days' FROM cloud.factories",
		"INSERT INTO cloud.forms (form, layout, since) VALUES ('new', '{}', clock_timestamp() - interval '2 days')")
	for _, step := range []struct {
		when, does string
		left       int
	}{
		{"with no new state", "SELECT 1", 2},
		{"with a new state that is not made", "INSERT INTO cloud.states (factory, form) SELECT id, 'new' FROM cloud.factories WHERE name = 'north'", 2},
		{"with one that has no numbers", "UPDATE cloud.states SET made = true WHERE form = 'new'", 2},
		{"with one that is to be made again", "UPDATE cloud.states SET numbers = 'numbers', remake = true WHERE form = 'new'", 2},
		{"with a form that is in use for an hour", "WITH young AS (UPDATE cloud.forms SET since = clock_timestamp() - interval '1 hour' WHERE form = 'new') UPDATE cloud.states SET " + ready + " WHERE form = 'new'", 2},
		{"with a state before that changed today", "WITH old AS (UPDATE cloud.forms SET since = clock_timestamp() - interval '2 days' WHERE form = 'new') UPDATE cloud.states SET changed = clock_timestamp() WHERE form = 'before'", 2},
		{"with a new state that is ready", "UPDATE cloud.states SET changed = clock_timestamp() - interval '2 days' WHERE form = 'before'", 1},
	} {
		cloudtest.Exec(t, s.Owner, step.does)
		must(t, s.server.DropStates(t.Context(), "new", 24*time.Hour))
		if n := count(t, conn, "SELECT count(*) FROM cloud.states WHERE form = 'before'"); n != int64(step.left) {
			t.Errorf("%s %d states of the form before are left, and not %d", step.when, n, step.left)
		}
	}
	if n := count(t, conn, "SELECT count(*) FROM cloud.states s JOIN cloud.factories f ON f.id = s.factory WHERE s.form = 'before' AND f.name = 'south'"); n != 1 {
		t.Error("the factory whose new state is not ready lost its state before")
	}
	south := func(when string, left int64) {
		t.Helper()
		must(t, s.server.DropStates(t.Context(), "new", 24*time.Hour))
		if n := count(t, conn, "SELECT count(*) FROM cloud.states WHERE form = 'before'"); n != left {
			t.Errorf("%s %d states of the form before are left, and not %d", when, n, left)
		}
	}
	cloudtest.Exec(t, s.Owner, "INSERT INTO cloud.states (factory, form, made) SELECT id, 'new', true FROM cloud.factories WHERE name = 'south'",
		"INSERT INTO cloud.live (factory, sequence, hash, at, version, places, placed, worked, crowd, state, written_by, turned, turned_to) SELECT id, 0, '', clock_timestamp(), '', 0, 0, 0, 0, '{}', 40, '{}', 0 FROM cloud.factories WHERE name = 'south'")
	south("with a new state without numbers, and live rows that are being filled,", 1)
	cloudtest.Exec(t, s.Owner, "UPDATE cloud.live SET filled = clock_timestamp()")
	south("with a new state without numbers, and live rows that are filled,", 0)
}
