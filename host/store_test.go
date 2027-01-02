package host

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/ledger"
	"github.com/orbelle/satelle/v2/staff"
)

func TestTheLoserOfTwoWritersIsToldThatTheLedgerMoved(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ledger.db")
	var won, moved atomic.Int64
	var all sync.WaitGroup
	for range 4 {
		all.Go(func() {
			s, err := OpenStore(path)
			if err != nil {
				t.Error(err)
				return
			}
			defer s.Close()
			for range 25 {
				events, err := s.Read(0)
				if err != nil {
					t.Error(err)
					return
				}
				n := len(events)
				events = ledger.Append(events, ledger.Event{Actor: "a", ActorKind: ledger.KindSatelle, Operation: "x"})
				events = ledger.Append(events, ledger.Event{Actor: "a", ActorKind: ledger.KindSatelle, Operation: "y"})
				switch err := s.Append(events[n:]); {
				case err == nil:
					won.Add(1)
				case errors.Is(err, engine.ErrMoved):
					moved.Add(1)
				default:
					t.Error(err)
				}
			}
		})
	}
	all.Wait()
	s, err := OpenStore(path)
	must(t, err)
	defer s.Close()
	events, err := s.Read(0)
	must(t, err)
	must(t, ledger.Verify(events))
	if won.Load()+moved.Load() != 100 || int64(len(events)) != 2*won.Load() {
		t.Fatalf("%d won, %d lost, and there are %d events", won.Load(), moved.Load(), len(events))
	}
	must(t, s.Append(ledger.Append(events, ledger.Event{Operation: "z", Actor: "a", ActorKind: ledger.KindSatelle})[len(events):]))
	if err := s.Append(events[len(events)-1:]); !errors.Is(err, engine.ErrMoved) {
		t.Fatalf("an event that is there was written again: %v", err)
	}
	later, err := s.Read(uint64(len(events)))
	if err != nil || len(later) != 1 || later[0].Operation != "z" {
		t.Fatalf("%v %v", later, err)
	}
}

func TestTheLedgerIsOnlyAddedToAndHoldsNothingButEvents(t *testing.T) {
	s, err := OpenStore(filepath.Join(t.TempDir(), "ledger.db"))
	must(t, err)
	defer s.Close()
	must(t, s.Append(ledger.Append(nil, ledger.Event{Operation: "x", Actor: "a", ActorKind: ledger.KindSatelle})))
	for _, change := range []string{"DELETE FROM events", "UPDATE events SET event = '{}'"} {
		_, err := s.db.Exec(change)
		holds(t, err, "append only")
	}
	var tables string
	must(t, s.db.QueryRow("SELECT group_concat(name) FROM sqlite_schema WHERE type = 'table'").Scan(&tables))
	if tables != "events" {
		t.Fatal(fmt.Sprintf("the ledger file holds the tables %s", tables))
	}
}

func TestTheEventsOfOneStoryAreFoundInALedgerThatAnEarlierProgramBegan(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ledger.db")
	write(t, path, "")
	earlier, err := openStore(path, "rw")
	must(t, err)
	defer earlier.Close()
	_, err = earlier.db.Exec("CREATE TABLE events (sequence INTEGER PRIMARY KEY, event TEXT NOT NULL) STRICT; " +
		"CREATE TRIGGER events_kept BEFORE DELETE ON events BEGIN SELECT RAISE(ABORT, 'the ledger is append only'); END;")
	must(t, err)
	var all []ledger.Event
	adds := func(s *Store, subjects ...string) {
		t.Helper()
		n := len(all)
		for _, of := range subjects {
			all = ledger.Append(all, ledger.Event{Operation: "x", Subject: of, Actor: "a", ActorKind: ledger.KindSatelle})
		}
		must(t, s.Append(all[n:]))
	}
	rules := func(s *Store, by, version, member string) {
		t.Helper()
		n := len(all)
		for _, e := range []ledger.Event{
			{Operation: engine.OpApplied, Subject: version, Evidence: `{"Version":"` + version + `","Set":{"Source":"` + version + `"}}`},
			{Operation: staff.Joined, Evidence: `{"Who":"` + member + `","Role":"user"}`},
			{Operation: engine.OpCreated, Subject: "sto_of_" + by, Evidence: `{"For":"` + member + `"}`},
			{Operation: engine.OpCreated + "-not", Subject: "sto_of_" + by, Evidence: `{"For":"nobody"}`},
			{Operation: "members", Evidence: `{"Who":"nobody"}`},
		} {
			e.At, e.Actor, e.ActorKind = "2026-12-29T01:16:00Z", by, ledger.KindPerson
			all = ledger.Append(all, e)
		}
		must(t, s.Append(all[n:]))
	}
	adds(earlier, "sto_1", "sto_2", "", "sto_1")
	rules(earlier, "ann", "one", "cy")
	now, err := OpenStore(path)
	must(t, err)
	defer now.Close()
	finds := func(when string) {
		t.Helper()
		for _, id := range []string{"sto_1", "sto_2", "sto_3", "sto"} {
			want := slices.DeleteFunc(slices.Clone(all), func(e ledger.Event) bool { return e.Subject != id })
			got, err := now.about(id)
			must(t, err)
			first, err := now.born(id)
			must(t, err)
			if !slices.Equal(got, want) || len(want) != 0 && first != want[0] || len(want) == 0 && first != (ledger.Event{}) {
				t.Errorf("%s the events of %s are %+v, the first %+v, and not %+v", when, id, got, first, want)
			}
		}
	}
	looksUp := func(when, version string, members string, by ...string) {
		t.Helper()
		applied, err := now.applied(uint64(len(all)))
		must(t, err)
		if got := fmt.Sprint(applied.Members); applied.Current != version || applied.Sets[version] == nil || applied.Sets[version].Source != version || got != members {
			t.Errorf("%s %s is applied, with the members %s", when, applied.Current, got)
		}
		for _, who := range []string{"ann", "bob"} {
			raised, found, err := now.raised("sto_of_" + who)
			must(t, err)
			if want := slices.Contains(by, who); found != want || want && (raised.By != who || raised.Kind != ledger.KindPerson || raised.For == "nobody") {
				t.Errorf("%s the story of %s was raised by %+v, %v", when, who, raised, found)
			}
		}
	}
	finds("at first")
	looksUp("at first", "one", "[{cy user false false}]", "ann")
	adds(earlier, "sto_3", "sto_1")
	rules(earlier, "bob", "two", "di")
	finds("after the earlier program wrote")
	looksUp("after the earlier program wrote", "two", "[{cy user false false} {di user false false}]", "ann", "bob")
	if before, err := now.applied(9); err != nil || before.Current != "one" || len(before.Members) != 1 {
		t.Errorf("as of an earlier event %+v is applied, %v", before, err)
	}
	common := all[:9]
	taken := ledger.Append(slices.Clone(common), ledger.Event{Operation: "y", Subject: "sto_2", Actor: "b", ActorKind: ledger.KindSatelle})
	must(t, now.TakeOver(uint64(len(all)), uint64(len(common)), taken[len(common):]))
	all = taken
	finds("after another machine took over")
	looksUp("after another machine took over", "one", "[{cy user false false}]", "ann")
}

func TestACopyOfALedgerIsReadAndNothingIsWrittenBesideIt(t *testing.T) {
	folder := t.TempDir()
	path := filepath.Join(folder, "copy.db")
	s, err := OpenStore(path)
	must(t, err)
	want := ledger.Append(nil, ledger.Event{Operation: "x", Actor: "a", ActorKind: ledger.KindSatelle})
	want = ledger.Append(want, ledger.Event{Operation: "y", Subject: "sto_1", Evidence: `{"Reason":"<b>&</b>"}`, Actor: "a", ActorKind: ledger.KindSatelle})
	must(t, s.Append(want))
	must(t, s.Close())
	before, err := os.ReadFile(path)
	must(t, err)
	beside, err := filepath.Glob(filepath.Join(folder, "*"))
	must(t, err)
	must(t, os.Chmod(path, 0o440))
	must(t, os.Chmod(folder, 0o550))
	t.Cleanup(func() { os.Chmod(folder, 0o700) })
	got, err := ReadCopy(path)
	must(t, err)
	if !slices.Equal(got, want) {
		t.Errorf("the copy holds %+v, and not %+v", got, want)
	}
	after, err := os.ReadFile(path)
	must(t, err)
	now, err := os.Stat(path)
	must(t, err)
	files, err := filepath.Glob(filepath.Join(folder, "*"))
	must(t, err)
	if !slices.Equal(after, before) || now.Mode() != 0o440 || !slices.Equal(files, beside) {
		t.Errorf("reading changed the copy: it has the mode %s, and its folder holds %v", now.Mode(), files)
	}

	must(t, os.Chmod(folder, 0o700))
	write(t, path+"-wal", "events that the copy lacks")
	_, err = ReadCopy(path)
	holds(t, err, ".backup")
}

func TestAPartOfALedgerIsNotTakenForTheWhole(t *testing.T) {
	t.Parallel()
	s := newSite(t, cloudtest.Migrated(t))
	m := s.member(newSmall(t), false)
	m.apply()
	_, err := m.Join(t.Context(), m.server, "")
	must(t, err)
	must(t, m.send(t.Context()))
	events, err := m.store.Read(0)
	must(t, err)
	for _, file := range []string{"ledger.db", "ledger.db-wal", "ledger.db-shm", stateFile} {
		must(t, os.RemoveAll(m.runtime(file)))
	}
	part, err := OpenStore(m.runtime("ledger.db"))
	must(t, err)
	defer part.Close()
	half := len(events) / 2
	for _, some := range [][]ledger.Event{events[:half], events[half:]} {
		must(t, part.appendsPart(some))
		if _, err := Open(m.Root); !errors.As(err, new(NotWhole)) {
			t.Errorf("before the reading has ended the factory opens with %v", err)
		}
	}
	must(t, part.isWhole())
	f, err := Open(m.Root)
	must(t, err)
	must(t, f.Close())
}
