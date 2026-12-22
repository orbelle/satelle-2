package host

import (
	"errors"
	"fmt"
	"path/filepath"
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
