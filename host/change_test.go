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
	if !r.ends.Load() || r.Change == nil || r.Next != "satelle 2.9.2" || r.Until == nil {
		t.Fatalf("serve does not wait to change its program: %+v", r.Change)
	}
	raise("sto_2")
	r.until("the time is over", func() bool {
		must(t, r.step(r.ctx))
		return r.Change == nil
	})
	if r.ends.Load() || r.done != loop || w.counts("sto_1")[engine.OpLapsed] != 0 || len(w.held()) == 0 {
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
	if r.Change != nil || r.ends.Load() || !strings.Contains(r.said.String(), "stays satelle 2.9.1") {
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
