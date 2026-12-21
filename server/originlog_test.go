package server

import (
	"testing"
	"time"
)

// A mismatch logs at most once a period for each key, and the next line
// says how many it held back.
func TestOriginLogRateLimited(t *testing.T) {
	now := time.Date(2026, 12, 21, 9, 0, 0, 0, time.UTC)
	l := &originLog{every: time.Minute, now: func() time.Time { return now }}
	if n, ok := l.allow("a"); !ok || n != 0 {
		t.Fatalf("first: %d %v", n, ok)
	}
	for range 5 {
		if _, ok := l.allow("a"); ok {
			t.Fatal("logged again within the minute")
		}
	}
	if _, ok := l.allow("b"); !ok {
		t.Fatal("another key held back")
	}
	now = now.Add(time.Minute)
	if n, ok := l.allow("a"); !ok || n != 5 {
		t.Fatalf("after the minute: %d %v, want 5 held back", n, ok)
	}
}
