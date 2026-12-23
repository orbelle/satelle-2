package testutil

import (
	"testing"
	"time"
)

const Patience = 5 * time.Minute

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
