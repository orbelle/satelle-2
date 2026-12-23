package testutil

import (
	"fmt"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"
)

type failing struct {
	testing.TB
	said  string
	limit time.Time
}

func (f *failing) Deadline() (time.Time, bool) { return f.limit, !f.limit.IsZero() }

func (f *failing) Helper() {}

func (f *failing) Fatalf(format string, args ...any) {
	f.said = fmt.Sprintf(format, args...)
	panic(f)
}

func waited(often time.Duration, what string, done func() bool, said func() string) (fault string) {
	return faultOf(&failing{}, func(f *failing) { Until(f, often, what, done, said) })
}

func faultOf(f *failing, wait func(*failing)) (fault string) {
	defer func() {
		if r := recover(); r != nil && r != any(f) {
			panic(r)
		}
		fault = f.said
	}()
	wait(f)
	return ""
}

func TestAC2WhatComesLateIsWaitedFor(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var came sync.Map
		time.AfterFunc(4*time.Minute, func() { came.Store("late", true) })
		began := time.Now()
		if fault := waited(100*time.Millisecond, "the late one", func() bool { _, ok := came.Load("late"); return ok }, nil); fault != "" {
			t.Errorf("AC2: what comes after 4 minutes is not waited for: %s", fault)
		}
		if now := time.Now(); now.Before(began.Add(4*time.Minute)) || now.After(began.Add(4*time.Minute+time.Second)) {
			t.Errorf("AC2: the wait began at %s and ended at %s", began, now)
		}
		fault := waited(time.Second, "the other one", func() bool { return false }, func() string { return "what serve said" })
		if !strings.Contains(fault, "it never came to this: the other one\nwhat serve said") {
			t.Errorf("AC2: a wait for what never comes ends with %q", fault)
		}
		if fault := waited(time.Second, "the last one", func() bool { return false }, nil); fault != "it never came to this: the last one" {
			t.Errorf("AC2: a wait with nothing to add ends with %q", fault)
		}
	})
}

func TestAWaitForAPathGivesUpAtItsLimitAndSaysHowLongAndForWhat(t *testing.T) {
	const own = 20 * time.Minute
	withItsOwn := func(t Limited, what string, done func() bool, said func() string, programs ...*Program) {
		AwaitFor(t, own, what, done, said, programs...)
	}
	for name, c := range map[string]struct {
		run, limit time.Duration
		wait       func(Limited, string, func() bool, func() string, ...*Program)
	}{
		"in a run with no limit":           {0, Patience, Await},
		"in a run with a later limit":      {time.Hour, Patience, Await},
		"in a run that ends before it":     {3 * time.Minute, 3*time.Minute - Reserve, Await},
		"with a limit given at that place": {time.Hour, own, withItsOwn},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				fault := func(comes time.Time) string {
					f := &failing{}
					if c.run != 0 {
						f.limit = time.Now().Add(c.run)
					}
					return faultOf(f, func(f *failing) {
						c.wait(f, "the late one", func() bool { return !time.Now().Before(comes) }, func() string { return "what serve said" })
					})
				}
				comes := time.Now().Add(c.limit - time.Second)
				if said := fault(comes); said != "" || time.Now().Before(comes) {
					t.Errorf("what comes a second before the limit of %s is not waited for: %q", c.limit, said)
				}
				end := time.Now().Add(c.limit)
				said := fault(end.Add(1000 * time.Hour))
				if want := fmt.Sprintf("after %s it never came to this: the late one\nwhat serve said", c.limit); said != want {
					t.Errorf("a wait in vain ends with %q, want %q", said, want)
				}
				if now := time.Now(); now.Before(end) || now.After(end.Add(time.Second)) {
					t.Errorf("a wait in vain has until %s, and it ended at %s", end, now)
				}
			})
		})
	}
}
