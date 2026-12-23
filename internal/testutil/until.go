package testutil

import (
	"testing"
	"time"
)

const (
	Patience = 5 * time.Minute
	Reserve  = time.Minute

	awaits = 200 * time.Millisecond
)

func Until(t testing.TB, often time.Duration, what string, done func() bool, said func() string) {
	t.Helper()
	for end := time.Now().Add(Patience); !done(); time.Sleep(often) {
		if time.Now().Before(end) {
			continue
		}
		if said != nil {
			what += "\n" + said()
		}
		t.Fatalf("it never came to this: %s", what)
	}
}

type Limited interface {
	testing.TB
	Deadline() (time.Time, bool)
}

func Await(t Limited, what string, done func() bool, said func() string, programs ...*Program) {
	t.Helper()
	limit, limited := t.Deadline()
	for ; !done(); time.Sleep(awaits) {
		for _, p := range programs {
			p.Alive()
		}
		if !limited || time.Now().Before(limit.Add(-Reserve)) {
			continue
		}
		if said != nil {
			what += "\n" + said()
		}
		t.Fatalf("the run is about to reach its limit, and it never came to this: %s", what)
	}
}
