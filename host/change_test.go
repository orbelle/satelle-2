package host

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/engine"
)

type replaceable struct {
	*shift
	t    *testing.T
	ctx  context.Context
	said cloudtest.Log
	next string
}

func (w *trial) replaceable(runs int) *replaceable {
	w.t.Helper()
	dir := w.t.TempDir()
	program := filepath.Join(dir, "satelle")
	write(w.t, program, "the program that runs")
	r := &replaceable{t: w.t, next: program + ".next"}
	write(w.t, r.next, fmt.Sprintf("#!/bin/sh\necho x >> %q\ntest $(wc -l < %q) -le %d && echo satelle 2.9.2\n", dir+"/asked", dir+"/asked", runs))
	must(w.t, os.Chmod(r.next, 0o755))
	var cancel context.CancelFunc
	r.ctx, cancel = context.WithCancel(context.Background())
	var err error
	r.shift, err = w.shift(r.ctx, program, "satelle 2.9.1", once(func(s string) { r.said.Write([]byte(s + "\n")) }))
	must(w.t, err)
	w.t.Cleanup(func() { cancel(); r.halt() })
	return r
}

func (r *replaceable) replace() {
	r.t.Helper()
	must(r.t, os.Rename(r.next, r.Program))
}

func (r *replaceable) until(what string, done func() bool) {
	r.t.Helper()
	for end := time.Now().Add(40 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		if done() {
			return
		}
	}
	r.t.Fatalf("it never came to this: %s\n%s", what, r.said.String())
}

func (w *trial) holds(open string) {
	w.t.Helper()
	write(w.t, filepath.Join(w.Root, folder, "scripts", "small"), fmt.Sprintf("#!/bin/sh\nwhile [ ! -e %q ]; do sleep 0.05; done\necho it is so\n", open))
}

func (w *trial) counts(id string) map[string]int {
	w.t.Helper()
	events, err := w.store.Read(0)
	must(w.t, err)
	n := map[string]int{}
	for _, did := range operations(events, id) {
		n[did]++
	}
	return n
}

func TestAC2AProgramThatBreaksDuringTheWaitLapsesNothing(t *testing.T) {
	t.Parallel()
	w := newSmall(t)
	open := filepath.Join(t.TempDir(), "open")
	w.holds(open)
	w.edit(configFile, "items = 2", "items = 2\nchange_wait = \"1s\"")
	git(t, w.Root, "commit", "--quiet", "--all", "-m", "Hold")
	w.apply()
	raise := func(id string) {
		must(t, w.Book.Create(id, engine.Created{Title: id, Repository: "child"}, ann))
	}
	ended := func(id string) func() bool {
		return func() bool { it, err := w.item(id); return err == nil && it.Ended }
	}
	raise("sto_1")
	r := w.replaceable(1)
	r.turn(r.ctx)
	r.until("the step is at work", func() bool { return w.counts("sto_1")[engine.OpStarted] == 1 })
	loop := r.done
	r.replace()
	must(t, r.step(r.ctx))
	if !r.f.ends.Load() || r.Change == nil || r.Next != "satelle 2.9.2" || r.Until == nil {
		t.Fatalf("serve does not wait to change its program: %+v", r.Change)
	}
	raise("sto_2")
	r.until("the time is over", func() bool {
		must(t, r.step(r.ctx))
		return r.Change == nil
	})
	if r.f.ends.Load() || r.done != loop || w.counts("sto_1")[engine.OpLapsed] != 0 || len(w.held()[worker])+len(w.held()[w.me()]) == 0 {
		t.Fatalf("the wait was not taken back whole: %v\n%s", w.counts("sto_1"), r.said.String())
	}
	if said := r.said.String(); !strings.Contains(said, "does not run") || !strings.Contains(said, "stays satelle 2.9.1") {
		t.Errorf("serve says\n%s", said)
	}
	write(t, open, "")
	r.until("both are done", func() bool { return ended("sto_1")() && ended("sto_2")() })
	for _, id := range []string{"sto_1", "sto_2"} {
		if n := w.counts(id); n[engine.OpStarted] != 1 || n[engine.OpFinished] != 1 || n[engine.OpLapsed] != 0 {
			t.Errorf("the record of %s is %v", id, n)
		}
	}
	must(t, r.step(r.ctx))
	if r.Change != nil {
		t.Error("a program that was found not to run is asked again")
	}
}

func TestAC2ALoopThatEndedForAProgramThatThenBreaksIsBegunAgain(t *testing.T) {
	t.Parallel()
	w := newSmall(t)
	w.apply()
	r := w.replaceable(1)
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	r.replace()
	r.turn(ctx)
	go func() { done <- r.run(ctx) }()
	r.until("serve says that it stays", func() bool { return strings.Contains(r.said.String(), "stays satelle 2.9.1") })
	must(t, w.Book.Create("sto_1", engine.Created{Title: "a", Repository: "child"}, ann))
	r.until("what is raised later is done", func() bool { it, err := w.item("sto_1"); return err == nil && it.Ended })
	cancel()
	must(t, <-done)
}

func TestAC5AHostThatStandsByBeginsNothingWhenTheChangeIsTakenBack(t *testing.T) {
	t.Parallel()
	s := newSite(t, cloudtest.Migrated(t))
	a, b := s.pair()
	a.serve()
	a.says("this host is prime under number")
	r := b.replaceable(1)
	b.role.set(true, true, 0, time.Time{})
	stands := func() {
		t.Helper()
		if _, may := b.role.may(); may || r.done != nil {
			t.Errorf("a host that stands by works: %t %v\n%s", may, r.done, r.said.String())
		}
	}
	r.turn(r.ctx)
	stands()
	r.replace()
	must(t, r.step(r.ctx))
	if r.Change != nil || r.f.ends.Load() || !strings.Contains(r.said.String(), "stays satelle 2.9.1") {
		t.Errorf("the change is not taken back: %+v\n%s", r.Change, r.said.String())
	}
	stands()
	r.turn(r.ctx)
	stands()
	hosts, err := a.askHosts(t.Context(), a.server, "trial")
	must(t, err)
	if i := slices.IndexFunc(hosts, func(h cloud.Host) bool { return h.Prime }); i < 0 || !hosts[i].This {
		t.Errorf("the prime lost its role: %+v", hosts)
	}

	left := b.clone().replaceable(9)
	left.replace()
	if err := left.step(left.ctx); !errors.As(err, new(Replaced)) {
		t.Errorf("a host where nothing runs does not go on at once: %v", err)
	}
	var kept served
	must(t, json.Unmarshal([]byte(read(t, left.f.runtime(), "serve.json")), &kept))
	if kept.Change == nil || kept.Next != "satelle 2.9.2" {
		t.Errorf("what serve waits for is written as %+v", kept)
	}
}

func (m *member) serveReplaceable() (replace func(), over chan error) {
	m.t.Helper()
	m.stop()
	must(m.t, m.Close())
	var err error
	m.Factory, err = Open(m.Root)
	must(m.t, err)
	program := filepath.Join(m.t.TempDir(), "satelle")
	write(m.t, program, "the program that runs")
	write(m.t, program+".next", "#!/bin/sh\necho satelle 2.9.2\n")
	must(m.t, os.Chmod(program+".next", 0o755))
	ctx, cancel := context.WithCancel(context.Background())
	over = make(chan error, 1)
	ended := make(chan struct{})
	go func() {
		defer close(ended)
		over <- m.serveAs(ctx, program, "satelle 2.9.1", func(s string) { m.said.Write([]byte(s + "\n")) })
	}()
	m.stop = func() { cancel(); <-ended }
	m.t.Cleanup(m.stop)
	return func() { must(m.t, os.Rename(program+".next", program)) }, over
}

func (m *member) goesOn(over chan error) {
	m.t.Helper()
	var err error
	m.until("serve goes on as the new program", func() bool {
		select {
		case err = <-over:
			return true
		default:
			return false
		}
	})
	if !errors.As(err, new(Replaced)) {
		m.t.Fatalf("serve ended with %v\n%s", err, m.said.String())
	}
	m.stop()
	must(m.t, m.Close())
	m.Factory, err = Open(m.Root)
	must(m.t, err)
	m.serve()
}

func (fl *fleet) shares() (a, b *member, replace func(), over chan error) {
	fl.t.Helper()
	a, b = fl.hosts[0], fl.hosts[1]
	replace, over = b.serveReplaceable()
	fl.ready()
	a.raise("sto_1")
	a.until("the prime works on the first", a.started("sto_1"))
	a.raise("sto_2")
	a.until("the other host works on the second", func() bool { return exists(filepath.Join(fl.stage, "sto_2")) })
	if who := []string{a.runs("sto_1"), a.runs("sto_2")}; !slices.Equal(who, []string{"host 1", "host 2"}) {
		fl.t.Fatalf("the work is with %v", who)
	}
	b.until("the other host knows of its work", b.started("sto_2"))
	return a, b, replace, over
}

func (m *member) starts(id, step string) (n int) {
	m.t.Helper()
	for _, a := range m.did(id, engine.OpStarted) {
		if a.Step == step && a.Gate == "" {
			n++
		}
	}
	return n
}

func TestAC2AHostThatStandsByEndsTheWorkItWasGivenBeforeItChangesItsProgram(t *testing.T) {
	t.Parallel()
	s := newSite(t, cloudtest.Migrated(t))
	fl := s.fleet(2, "", map[string]string{"small.toml": twoSteps, "rules.toml": seen}, map[string]string{"hold": hold, "look": "test -e made-$SATELLE_ITEM\n"})
	a, b, replace, over := fl.shares()
	replace()
	b.until("serve waits", func() bool { now, err := b.Status(t.Context()); return err == nil && now.Change != nil })
	a.raise("sto_3")
	a.lists("sto_3", func(s Status) []Line { return s.Places }, "(host 1): this machine works on 1 of 1 items", "(host 2): it starts nothing new until it has changed its program")
	select {
	case err := <-over:
		t.Fatalf("serve did not wait for the work it was given: %v\n%s", err, b.said.String())
	default:
	}
	write(t, filepath.Join(fl.stage, "open-sto_2"), "")
	b.goesOn(over)
	a.until("the new program is given the third", func() bool { return a.runs("sto_3") == "host 2" })
	for _, id := range []string{"sto_1", "sto_3"} {
		write(t, filepath.Join(fl.stage, "open-"+id), "")
	}
	for _, id := range []string{"sto_1", "sto_2", "sto_3"} {
		a.until(id+" ends", func() bool { return a.ended(id) })
		if n := a.starts(id, "first"); n != 1 || len(a.did(id, engine.OpLapsed)) != 0 {
			t.Errorf("the first step of %s was started %d times, and lapsed as %+v", id, n, a.did(id, engine.OpLapsed))
		}
	}
}

func TestAC3WhatAHostThatStandsByCutsOffLapsesAndIsStartedAgain(t *testing.T) {
	t.Parallel()
	s := newSite(t, cloudtest.Migrated(t))
	fl := s.fleet(2, "", map[string]string{"small.toml": twoSteps, "rules.toml": seen}, map[string]string{"hold": hold, "look": "test -e made-$SATELLE_ITEM\n"})
	a := fl.hosts[0]
	a.edit(configFile, "items = 1", "items = 1\nchange_wait = \"1s\"")
	git(t, a.Root, "commit", "--quiet", "--all", "-m", "Wait")
	a.apply()
	a, b, replace, over := fl.shares()
	replace()
	b.goesOn(over)
	a.until("what was cut off has lapsed", func() bool { return len(a.did("sto_2", engine.OpLapsed)) == 1 })
	for _, id := range []string{"sto_1", "sto_2"} {
		write(t, filepath.Join(fl.stage, "open-"+id), "")
	}
	for i, id := range []string{"sto_1", "sto_2"} {
		a.until(id+" ends", func() bool { return a.ended(id) })
		if n := a.starts(id, "first"); n != i+1 || len(a.did(id, engine.OpLapsed)) != i {
			t.Errorf("the first step of %s was started %d times, and lapsed as %+v", id, n, a.did(id, engine.OpLapsed))
		}
	}
}

func TestAC4AProgramThatIsStillHeldOpenIsAskedAgain(t *testing.T) {
	t.Parallel()
	path := installed(t, "satelle 2.9.2")
	open, err := os.OpenFile(path, os.O_WRONLY, 0)
	must(t, err)
	defer open.Close()
	time.AfterFunc(5*between, func() { open.Close() })
	if said, err := versionOf(t.Context(), path); said != "satelle 2.9.2" || err != nil {
		t.Errorf("it says %q, %v", said, err)
	}
}
