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
	said string
}

func (f *failing) Helper() {}

func (f *failing) Fatalf(format string, args ...any) {
	f.said = fmt.Sprintf(format, args...)
	panic(f)
}

func waited(often time.Duration, what string, done func() bool, said func() string) (fault string) {
	f := &failing{}
	defer func() {
		if r := recover(); r != nil && r != any(f) {
			panic(r)
		}
		fault = f.said
	}()
	Until(f, often, what, done, said)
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
