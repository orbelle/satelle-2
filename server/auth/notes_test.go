package auth

import (
	"sync"
	"testing"
	"time"
)

type noteBody struct {
	Value string `json:"value"`
}

func contractNotesAC5(t *testing.T, s *Store, c *clock) {
	now := c.now()
	key := stateKey("a state")
	if err := s.PutNote(NoteFlow, key, noteBody{"kept"}, now.Add(time.Minute), now); err != nil {
		t.Fatal(err)
	}
	var got noteBody
	if ok, err := s.Note(NoteFlow, key, &got, now); err != nil || !ok || got.Value != "kept" {
		t.Fatalf("AC5: read a note: %v %v %+v", ok, err, got)
	}
	if ok, _ := s.Note(NoteConsent, key, &got, now); ok {
		t.Fatal("AC5: a note is read under another kind")
	}
	if ok, err := s.TakeNote(NoteFlow, key, &got, now); err != nil || !ok {
		t.Fatalf("AC5: take a note: %v %v", ok, err)
	}
	if ok, _ := s.TakeNote(NoteFlow, key, &got, now); ok {
		t.Fatal("AC5: a note is taken twice")
	}
	if err := s.PutNote(NoteFlow, key, noteBody{"lapses"}, now.Add(time.Minute), now); err != nil {
		t.Fatal(err)
	}
	if ok, _ := s.Note(NoteFlow, key, &got, now.Add(time.Minute)); ok {
		t.Fatal("AC5: a lapsed note is read")
	}
	if err := s.PutNote("check", "last", noteBody{"forever"}, time.Time{}, now); err != nil {
		t.Fatal(err)
	}
	if ok, _ := s.Note("check", "last", &got, now.Add(365*24*time.Hour)); !ok || got.Value != "forever" {
		t.Fatalf("AC5: a note with no expiry lapsed: %+v", got)
	}

	const takers = 8
	if err := s.PutNote(NoteConsent, key, noteBody{"once"}, now.Add(time.Minute), now); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	var mu sync.Mutex
	taken := 0
	for range takers {
		wg.Go(func() {
			var b noteBody
			if ok, err := s.TakeNote(NoteConsent, key, &b, now); err == nil && ok {
				mu.Lock()
				taken++
				mu.Unlock()
			}
		})
	}
	wg.Wait()
	if taken != 1 {
		t.Fatalf("AC5: a note taken %d times by concurrent takers", taken)
	}
}

func contractAttemptsAC5(t *testing.T, s *Store, c *clock) {
	now := c.now()
	const max = 3
	var wg sync.WaitGroup
	var mu sync.Mutex
	allowed := 0
	for range 2 * max {
		wg.Go(func() {
			ok, err := s.Attempt(AttemptRegistration, "203.0.113.1", now, time.Hour, max)
			if err != nil {
				t.Error(err)
			}
			if ok {
				mu.Lock()
				allowed++
				mu.Unlock()
			}
		})
	}
	wg.Wait()
	if allowed != max {
		t.Fatalf("AC5: %d of %d concurrent attempts allowed, want %d", allowed, 2*max, max)
	}
	if ok, _ := s.Attempt(AttemptRegistration, "203.0.113.2", now, time.Hour, max); !ok {
		t.Fatal("AC5: another source is refused")
	}
	if ok, _ := s.Attempt(AttemptRegistration, "203.0.113.1", now.Add(time.Hour), time.Hour, max); !ok {
		t.Fatal("AC5: attempts outside the window still count")
	}
}
