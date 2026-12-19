package factory

import (
	"sync"
	"testing"
)

func TestReadersOfTheViewRunBesideCommandsAndAnotherWriter(t *testing.T) {
	f, store, v, ids := viewedLedger(t)
	other := &Factory{Store: NewCachedLedger(store)}
	stop := make(chan struct{})
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			for {
				select {
				case <-stop:
					return
				default:
				}
				s, err := v.Current()
				if err != nil {
					t.Error(err)
					return
				}
				renewed := 0
				for _, it := range s.Items {
					renewed += len(it.Fields["renewed"])
				}
				for _, r := range s.Drivers {
					renewed += int(r.At)
				}
				if HeadOf(s.Events).Seq != s.Sequence || renewed < 0 {
					t.Errorf("a read saw a state at sequence %d with head %d", s.Sequence, HeadOf(s.Events).Seq)
					return
				}
			}
		})
	}
	for i := range 60 {
		writer := f
		if i%7 == 0 {
			writer = other
		}
		if err := renewItem(writer, ids[i%len(ids)], i); err != nil {
			t.Fatal(err)
		}
		if i%5 == 0 {
			if err := writer.update(func(s *State) error {
				if s.Drivers == nil {
					s.Drivers = map[string]*DriverReport{}
				}
				s.Drivers["host-a"] = &DriverReport{Host: "host-a", Holder: "bob", MaxParallel: 2, At: int64(i)}
				s.record("bob", OpDriverReport, DriverLeaseSubject, "", "{}")
				return nil
			}); err != nil {
				t.Fatal(err)
			}
		}
	}
	close(stop)
	wg.Wait()
	got, err := v.Current()
	if err != nil {
		t.Fatal(err)
	}
	if withoutEvents(t, got) != withoutEvents(t, storedState(t, store)) {
		t.Fatal("after readers ran beside the commands the view does not hold the state the store holds")
	}
}
