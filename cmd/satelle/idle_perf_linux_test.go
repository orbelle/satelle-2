//go:build perf

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/ledger"
)

const (
	longLedger = 35000
	measured   = 10 * time.Minute
	atWork     = 10
	resting    = "name = \"small\"\nstart = \"first\"\n[steps.first]\ncommand = \"rest\"\npass = \"second\"\n[steps.second]\ncommand = \"small\"\npass = \"last\"\n[steps.last]\nend = true\n"
)

type inMemory struct{ events []ledger.Event }

func (m *inMemory) Read(after uint64) ([]ledger.Event, error) {
	return slices.Clone(m.events[after:]), nil
}

func (m *inMemory) Append(events []ledger.Event) error {
	m.events = append(m.events, events...)
	return nil
}

func (w *world) agesTo(length int) {
	w.t.Helper()
	store, err := factory.OpenStore(w.path("runtime/ledger.db"))
	w.must(err)
	defer store.Close()
	events, err := store.Read(0)
	w.must(err)
	kept, clock := &inMemory{events}, time.Now().AddDate(-1, 0, 0)
	book, err := engine.Open(kept, "before", func() time.Time { clock = clock.Add(time.Second); return clock })
	w.must(err)
	ann, satelle := engine.Actor{Name: "ann", Kind: ledger.KindPerson}, engine.Actor{Name: "satelle", Kind: ledger.KindSatelle}
	tip := w.git(w.factory, "rev-parse", "HEAD")
	said := strings.Repeat("It was done as the story asks, and this says how. ", 20)
	for i := 0; len(kept.events) < length; i++ {
		id := fmt.Sprintf("sto_%08d", i)
		w.must(book.Create(id, engine.Created{Title: "an old story", Text: said, Repository: "own"}, ann))
		w.must(book.Revise(id, engine.Revision{ID: tip, Base: tip}, satelle))
		for over := false; !over; {
			due, err := book.Due()
			w.must(err)
			for _, a := range due {
				w.must(book.Do(a, satelle, "local"))
				if a.Kind != engine.KindMove {
					w.must(book.Finish(a.Answer(engine.Passed, said), satelle))
				}
			}
			book.View(func(_ engine.Applied, state engine.State) { over = state.Items[id].Ended })
		}
	}
	w.must(store.Append(kept.events[len(events):]))
}

func processorOf(t *testing.T, pid int) time.Duration {
	t.Helper()
	data, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		t.Fatal(err)
	}
	fields := strings.Fields(string(data[strings.LastIndexByte(string(data), ')')+1:]))
	var ticks int64
	for _, field := range fields[11:13] {
		n, err := strconv.ParseInt(field, 10, 64)
		if err != nil {
			t.Fatal(err)
		}
		ticks += n
	}
	return time.Duration(ticks) * 10 * time.Millisecond
}

func TestAPrimeOfThreeFactoriesLeavesTheProcessorToItsMachine(t *testing.T) {
	w, _ := readyToJoin(t)
	if other := os.Getenv("MEASURED_SATELLE"); other != "" {
		w.program = other
	}
	w.setting("linger")
	w.shell(w.shellPath())
	open := filepath.Join(w.stage, "open")
	var factories []*world
	for _, name := range []string{"long", "second", "third"} {
		f := w.small(name, resting, "satelle.toml", fmt.Sprintf("name = %q\n[repositories.own]\npath = \".\"\nbranch = \"main\"\n", name), "machines.toml", fmt.Sprintf("max_stories = %d\n", atWork))
		f.script(f.path("scripts/rest"), "while [ ! -e '"+open+"' ]; do sleep 1; done\n")
		f.commit(f.factory, "A step that rests")
		remote := filepath.Join(w.stage, name+".git")
		f.git(w.stage, "clone", "--quiet", "--bare", f.factory, remote)
		f.git(f.factory, "remote", "add", "origin", remote)
		f.ok("apply")
		if name == "long" {
			f.agesTo(longLedger)
		}
		f.ok("join", "--as", "lead")
		factories = append(factories, f)
	}
	service := w.boot().cmd.Process.Pid
	for _, f := range factories {
		f.until("the service is prime of "+f.factory, func() bool {
			s := f.status()
			return s.Serving && s.Joined != nil && s.Joined.Unsent == 0 && slices.ContainsFunc(s.Joined.Hosts, func(h cloud.Host) bool { return h.This && h.Prime })
		})
	}
	long := factories[0]

	uses := func(what string, most float64) {
		t.Helper()
		before, began := processorOf(t, service), time.Now()
		time.Sleep(measured)
		used := 100 * float64(processorOf(t, service)-before) / float64(time.Since(began))
		t.Logf("%s the service uses %.2f%% of one processor over %s", what, used, measured)
		if used > most {
			t.Errorf("%s the service uses more than %.0f%% of one processor", what, most)
		}
	}
	uses("with nothing to do", 2)
	var ids []string
	for i := range atWork {
		ids = append(ids, long.story(fmt.Sprintf("story %d", i), "Rest a while", `repository = "own"`))
	}
	long.until("all of them are at work", func() bool { return len(long.status().Runs) == atWork })
	var waits []time.Duration
	at := func(id, did string) time.Time {
		t.Helper()
		said, err := time.Parse(time.RFC3339Nano, long.entries(id, did)[0].At)
		long.must(err)
		return said
	}
	for _, id := range ids {
		waits = append(waits, at(id, "started").Sub(at(id, "created")))
	}
	slices.Sort(waits)
	t.Logf("from raising a story to the start of its step: %v", waits)
	uses(fmt.Sprintf("with %d items at work", atWork), 10)
	long.write(open, "")
	for _, id := range ids {
		long.end(id)
	}
}
