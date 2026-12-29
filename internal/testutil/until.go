package testutil

import (
	"testing"
	"time"
)

const (
	Patience = 90 * time.Second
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
	AwaitFor(t, Patience, what, done, said, programs...)
}

func AwaitFor(t Limited, limit time.Duration, what string, done func() bool, said func() string, programs ...*Program) {
	t.Helper()
	began := time.Now()
	end := began.Add(limit)
	if cut, limited := t.Deadline(); limited && cut.Add(-Reserve).Before(end) {
		end = cut.Add(-Reserve)
	}
	for ; !done(); time.Sleep(awaits) {
		for _, p := range programs {
			p.Alive()
		}
		if time.Now().Before(end) {
			continue
		}
		waited := time.Since(began).Round(time.Second)
		if said != nil {
			what += "\n" + said()
		}
		t.Fatalf("after %s it never came to this: %s", waited, what)
	}
}
