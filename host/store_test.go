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

	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/ledger"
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
	adds(earlier, "sto_1", "sto_2", "", "sto_1")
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
	finds("at first")
	adds(earlier, "sto_3", "sto_1")
	finds("after the earlier program wrote")
	common := all[:3]
	taken := ledger.Append(slices.Clone(common), ledger.Event{Operation: "y", Subject: "sto_2", Actor: "b", ActorKind: ledger.KindSatelle})
	must(t, now.TakeOver(uint64(len(all)), uint64(len(common)), taken[len(common):]))
	all = taken
	finds("after another machine took over")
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
