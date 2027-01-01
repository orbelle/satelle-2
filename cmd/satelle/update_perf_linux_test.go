//go:build perf

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host"
	"github.com/orbelle/satelle/v2/ledger"
)

func (w *world) inLedger(do func(*host.Store)) {
	w.t.Helper()
	store, err := host.OpenStore(w.path("runtime/ledger.db"))
	w.must(err)
	defer store.Close()
	do(store)
}

func (w *world) startedAt(after uint64, id string) (at time.Time) {
	w.t.Helper()
	w.inLedger(func(store *host.Store) {
		events, err := store.Read(after)
		w.must(err)
		for _, e := range events {
			if e.Operation == engine.OpStarted && e.Subject == id && at.IsZero() {
				at, err = time.Parse(time.RFC3339Nano, e.At)
				w.must(err)
			}
		}
	})
	return at
}

func (w *world) grownBy(server *cloudStandIn, size int, others ...*world) (last uint64) {
	w.t.Helper()
	const each, batch = 3 << 10, 1000
	evidence := `{"Added":[],"Reason":"` + strings.Repeat("y", each) + `"}`
	w.inLedger(func(store *host.Store) {
		all, err := store.Read(0)
		w.must(err)
		head := all[len(all)-1]
		for added := 0; added < size; added += batch * each {
			more := []ledger.Event{head}
			for i := range batch {
				more = ledger.Append(more, ledger.Event{At: head.At, Actor: "ann", ActorKind: ledger.KindPerson, Host: "before", Operation: engine.OpTagged, Subject: fmt.Sprintf("sto_%08d", i), Station: "last", Evidence: evidence})
			}
			w.must(store.Append(more[1:]))
			for _, other := range others {
				other.inLedger(func(store *host.Store) { w.must(store.Append(more[1:])) })
			}
			server.mu.Lock()
			server.events["long"] = append(server.events["long"], more[1:]...)
			server.mu.Unlock()
			head = more[batch]
		}
		last = head.Sequence
	})
	return last
}

func TestTheLeadStartsReadyWorkWithinAMinuteAfterAnUpdateWithALargeLedger(t *testing.T) {
	const size, old = 1_450_000_000, 12000
	w, server := newOlderWorld(t), newCloud(t)
	w.ok("login", server.URL)
	w.setting("linger")
	w.shell(w.shellPath())
	f := w.small("long", "name = \"small\"\nstart = \"first\"\n[steps.first]\ncommand = \"hold\"\npass = \"last\"\n[steps.last]\nend = true\n",
		"satelle.toml", "name = \"long\"\n[repositories.own]\npath = \".\"\nbranch = \"main\"\n")
	open := filepath.Join(w.stage, "open")
	f.script(f.path("scripts/hold"), "while [ ! -e '"+open+"' ]; do sleep 1; done\n")
	f.commit(f.factory, "A step that waits")
	remote := filepath.Join(w.stage, "long.git")
	f.git(w.stage, "clone", "--quiet", "--bare", f.factory, remote)
	f.git(f.factory, "remote", "add", "origin", remote)
	f.ok("apply")
	f.agesTo(old)
	f.ok("join", "--as", "lead")
	last := f.grownBy(server, size)
	info, err := os.Stat(f.path("runtime/ledger.db"))
	w.must(err)
	if info.Size() < leastLedger {
		t.Fatalf("the ledger has only %d bytes", info.Size())
	}
	f.losesItsState()
	works := func() int { return strings.Count(w.read(serviceLog), f.factory+": the service works for this factory") }
	w.boot()
	f.until("the lead keeps its state", f.keepsState)
	held, ready := f.story("The first", "a text", `repository = "own"`), f.story("The second", "a text", `repository = "own"`)
	f.until("the first story is at work", func() bool { return !f.startedAt(last, held).IsZero() })
	if n := works(); n != 1 || !f.startedAt(last, ready).IsZero() {
		t.Fatalf("the service began %d times, or the second story has a place, so this shows nothing", n)
	}

	began := time.Now()
	w.ok("update")
	f.until("the new program works for the factory", func() bool { return works() == 2 })
	w.write(open, "")
	f.until("the second story is at work", func() bool { return !f.startedAt(last, ready).IsZero() })
	took := f.startedAt(last, ready).Sub(began)
	t.Logf("with a ledger of %d bytes and %d events, the next step began %s after the update", info.Size(), last, took.Round(100*time.Millisecond))
	if took > time.Minute {
		t.Errorf("after the update no work began for %s", took)
	}
}

const leastLedger = 1_100_000_000

func (w *world) longStarts(after uint64) (at []time.Time) {
	w.t.Helper()
	w.inLedger(func(store *host.Store) {
		events, err := store.Read(after)
		w.must(err)
		for _, e := range events {
			if e.Operation == engine.OpStarted {
				began, err := time.Parse(time.RFC3339Nano, e.At)
				w.must(err)
				at = append(at, began)
			}
		}
	})
	return at
}

func (w *world) serves(version string) bool {
	data, _ := os.ReadFile(w.path("runtime/serve.json"))
	return strings.Contains(string(data), `"Version":"`+line(version)+`"`)
}

func (w *world) makesStateIn(at *time.Duration) (said string) {
	w.t.Helper()
	began := time.Now()
	said = w.ok("status")
	*at = max(*at, time.Since(began))
	return said
}

func TestReadyWorkStartsWithinAMinuteThroughoutAnUpdateThatMakesTheStateAgain(t *testing.T) {
	for _, c := range []struct {
		name     string
		machines int
	}{{"one machine", 1}, {"two machines", 2}} {
		t.Run(c.name, func(t *testing.T) { updatesAllAtOnce(t, c.machines) })
	}
}

func updatesAllAtOnce(t *testing.T, machines int) {
	const size, old, ready = 850_000_000, 6000, 60
	server := newCloud(t)
	remote := ""
	var all []*world
	for i := range machines {
		w := newWorldTo(t, trial, "")
		w.ok("login", server.URL)
		w.setting("linger")
		w.shell(w.shellPath())
		f := w.small("long", "name = \"small\"\nstart = \"first\"\n[steps.first]\ncommand = \"small\"\npass = \"last\"\n[steps.last]\nend = true\n",
			"satelle.toml", "name = \"long\"\n[repositories.own]\npath = \".\"\nbranch = \"main\"\n")
		if i == 0 {
			f.script(f.path("scripts/small"), "sleep 5\n")
			f.commit(f.factory, "A step that takes its time")
			remote = filepath.Join(w.stage, "long.git")
			f.git(w.stage, "clone", "--quiet", "--bare", f.factory, remote)
			f.git(f.factory, "remote", "add", "origin", remote)
			f.ok("apply")
			f.agesTo(old)
			for n := range ready {
				f.story(fmt.Sprintf("Ready %d", n), "a text", "")
			}
		} else {
			w.must(os.RemoveAll(f.factory))
			f.git(w.stage, "clone", "--quiet", remote, f.factory)
		}
		f.ok("join", "--as", "lead")
		f.inLedger(func(store *host.Store) {
			events, err := store.Read(0)
			w.must(err)
			server.mu.Lock()
			server.events["long"] = events
			server.mu.Unlock()
		})
		all = append(all, f)
	}
	last := all[0].grownBy(server, size, all[1:]...)
	info, err := os.Stat(all[0].path("runtime/ledger.db"))
	all[0].must(err)
	if info.Size() < leastLedger {
		t.Fatalf("the ledger has only %d bytes", info.Size())
	}
	for _, f := range all {
		f.ok("keep-state", f.factory)
		f.boot()
	}
	lead := all[0]
	lead.until("the stories are worked on", func() bool { return len(lead.longStarts(last)) != 0 })
	for _, f := range all {
		f.until("serve works for the factory", func() bool { return f.serves(older) })
	}

	began := time.Now()
	var updates sync.WaitGroup
	for _, f := range all {
		updates.Go(func() {
			if out, err := f.run("update"); err != nil {
				t.Errorf("update: %v\n%s", err, out)
			}
		})
	}
	updates.Wait()
	var longest time.Duration
	shown, heard := 0, 0
	lead.until("every machine runs the new program", func() bool {
		if said := lead.makesStateIn(&longest); strings.Contains(said, "this machine makes its state for "+line(trial)) {
			shown++
		}
		server.mu.Lock()
		for _, h := range server.hosts {
			if p := h.Prepares(); p != nil && p.Done != 0 {
				heard++
			}
		}
		server.mu.Unlock()
		for _, f := range all {
			if !f.serves(trial) {
				return false
			}
		}
		return true
	})
	changed := time.Now()
	lead.until("work is started under the new program", func() bool {
		starts := lead.longStarts(last)
		return starts[len(starts)-1].After(changed)
	})
	if shown == 0 || heard == 0 {
		t.Errorf("status said %d times that the state is made, and the server heard it %d times", shown, heard)
	}
	gap, from, n := time.Duration(0), began, 0
	for _, at := range lead.longStarts(last) {
		if at.After(began) {
			gap, from, n = max(gap, at.Sub(from)), at, n+1
		}
	}
	t.Logf("with a ledger of %d bytes and %d events on %d machines, the change took %s, %d steps began from the update on, at most %s apart, and status took at most %s",
		info.Size(), last, machines, changed.Sub(began).Round(100*time.Millisecond), n, gap.Round(100*time.Millisecond), longest.Round(100*time.Millisecond))
	if gap > time.Minute {
		t.Errorf("no work began for %s", gap)
	}
}
