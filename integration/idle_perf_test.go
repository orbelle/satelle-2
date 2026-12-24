//go:build perf && linux

package integration

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host"
	"github.com/orbelle/satelle/v2/ledger"
)

const (
	longLedger = 35000
	measured   = 10 * time.Minute
	atWork     = 10
	resting    = "name = \"small\"\nstart = \"first\"\n[steps.first]\ncommand = \"rest\"\npass = \"second\"\n[steps.second]\ncommand = \"look\"\npass = \"last\"\n[steps.last]\nend = true\n"
)

type inMemory struct{ events []ledger.Event }

func (m *inMemory) Read(after uint64) ([]ledger.Event, error) {
	return slices.Clone(m.events[after:]), nil
}

func (m *inMemory) Append(events []ledger.Event) error {
	m.events = append(m.events, events...)
	return nil
}

func (m *machine) agesTo(length int) {
	t := m.w.t
	t.Helper()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	store, err := host.OpenStore(filepath.Join(m.factory, ".satelle", "runtime", "ledger.db"))
	must(err)
	defer store.Close()
	events, err := store.Read(0)
	must(err)
	kept, clock := &inMemory{events}, time.Now().AddDate(-1, 0, 0)
	book, err := engine.Open(kept, "before", func() time.Time { clock = clock.Add(time.Minute); return clock })
	must(err)
	ann, satelle := engine.Actor{Name: "ann", Kind: ledger.KindPerson, Roles: []string{"reader"}}, engine.Actor{Name: "satelle", Kind: ledger.KindSatelle}
	tip := git(t, m.factory, "rev-parse", "HEAD")
	said := strings.Repeat("It was done as the story asks, and this says how. ", 20)
	for i := 0; len(kept.events) < length; i++ {
		id := fmt.Sprintf("sto_%08d", i)
		must(book.Create(id, engine.Created{Title: "an old story", Text: said, Repository: "trial"}, ann))
		must(book.Revise(id, engine.Revision{ID: tip, Base: tip}, satelle))
		for over := false; !over; {
			due, err := book.Due()
			must(err)
			for _, a := range due {
				must(book.Do(a, satelle, "local"))
				if a.Kind != engine.KindMove {
					must(book.Finish(a.Answer(engine.Passed, said), satelle))
				}
			}
			book.View(func(_ engine.Applied, state engine.State) { over = state.Items[id].Ended })
		}
	}
	must(store.Append(kept.events[len(events):]))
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
	w := newWorld(t)
	w.serveThePages()
	program := w.newer.program
	if other := os.Getenv("MEASURED_SATELLE"); other != "" {
		data, err := os.ReadFile(other)
		if err != nil {
			t.Fatal(err)
		}
		program = filepath.Join(w.stage, "satelle")
		if err := os.WriteFile(program, data, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	m := w.machine("one", release{program: program})
	m.stage = m.home
	shell := filepath.Join(m.home, "shell")
	writeFile(t, shell, "#!/bin/sh\nPATH='"+m.path+"'\nexport PATH\nwhile test \"$1\" != -c; do shift; done\neval \"$2\"\n")
	m.env = append(m.env, "STAGE="+m.stage, "SHELL="+shell)
	writeFile(t, filepath.Join(m.home, ".gitconfig"), "[user]\n\tname = Ann\n\temail = ann@example.com\n")
	m.login()
	open := filepath.Join(m.home, "open")
	var factories []string
	for _, name := range []string{"trial", "second", "third"} {
		m.makeFactory(name, map[string]string{
			"satelle.toml":         settings(name, fmt.Sprintf("items = %d", atWork)),
			"workflows/small.toml": resting,
			"scripts/rest":         "#!/bin/sh\nwhile [ ! -e '" + open + "' ]; do sleep 1; done\n",
		})
		if name == "trial" {
			m.agesTo(longLedger)
		}
		m.ok("join", "--as", "lead")
		factories = append(factories, m.factory)
	}
	m.boot()
	service := w.runs[len(w.runs)-1].Cmd.Process.Pid
	for _, factory := range factories {
		m.factory = factory
		w.await("the service works for "+factory, func() bool {
			s := m.status()
			return s.Serving && s.prime() && s.Joined.Unsent == 0
		})
	}
	m.factory = factories[0]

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
		ids = append(ids, m.raise(fmt.Sprintf("story %d", i), "Rest a while"))
	}
	w.await("all of them are at work", func() bool { return len(m.status().Runs) == atWork })
	var waits []time.Duration
	raised := map[string]time.Time{}
	for _, e := range m.log() {
		switch {
		case !slices.Contains(ids, e.Item):
		case e.Did == "created":
			raised[e.Item] = e.At
		case e.Did == "started" && e.Step == "first":
			waits = append(waits, e.At.Sub(raised[e.Item]))
		}
	}
	slices.Sort(waits)
	t.Logf("from raising a story to the start of its step: %v", waits)
	uses(fmt.Sprintf("with %d items at work", atWork), 10)
	writeFile(t, open, "")
	w.await("all of them end", func() bool { return m.ended(ids...) })
}
