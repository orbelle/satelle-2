//go:build perf

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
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

func (w *world) grownBy(server *cloudStandIn, size int) (last uint64) {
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
			if server != nil {
				server.mu.Lock()
				server.events["long"] = append(server.events["long"], more[1:]...)
				server.mu.Unlock()
			}
			head = more[batch]
		}
		last = head.Sequence
	})
	return last
}

func TestTheLeadStartsReadyWorkWithinAMinuteAfterAnUpdateWithALargeLedger(t *testing.T) {
	const least, size, old = 1_100_000_000, 1_450_000_000, 12000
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
	if info.Size() < least {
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
