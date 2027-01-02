package hosttest

import (
	"database/sql/driver"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"modernc.org/sqlite"

	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/ledger"
)

func (w *Trial) CountsEvents() {
	w.T.Helper()
	rows, err := w.Store.DB.Query("SELECT name, sql FROM sqlite_schema WHERE type = 'index' AND tbl_name = 'events' AND sql IS NOT NULL")
	Must(w.T, err)
	var change, counts []string
	for rows.Next() {
		var name, made string
		Must(w.T, rows.Scan(&name, &made))
		counted := strings.Replace(strings.Replace(made, "ON events", "ON kept", 1), "(event,", "(counted(event) COLLATE BINARY,", 1)
		if counted == strings.Replace(made, "ON events", "ON kept", 1) {
			w.T.Fatalf("the reads through %s are not counted: %s", name, made)
		}
		change, counts = append(change, "DROP INDEX "+name), append(counts, counted)
	}
	Must(w.T, rows.Err())
	change = append(append(change, "ALTER TABLE events RENAME TO kept"), counts...)
	for _, do := range append(change, "CREATE VIEW events AS SELECT sequence, counted(event) AS event FROM kept",
		"CREATE TRIGGER passed_on INSTEAD OF INSERT ON events BEGIN INSERT INTO kept VALUES (new.sequence, new.event); END") {
		_, err := w.Store.DB.Exec(do)
		Must(w.T, err)
	}
}

type inMemory struct{ events []ledger.Event }

func (m *inMemory) Read(after uint64) ([]ledger.Event, error) {
	return slices.Clone(m.events[after:]), nil
}

func (m *inMemory) Append(events []ledger.Event) error {
	m.events = append(m.events, events...)
	return nil
}

func (w *Trial) HasFinished(n int) {
	w.T.Helper()
	events, err := w.Store.Read(0)
	Must(w.T, err)
	m, clock := &inMemory{events}, time.Now().AddDate(-1, 0, 0)
	book, err := engine.Open(m, "before", func() time.Time { clock = clock.Add(time.Second); return clock })
	Must(w.T, err)
	tip := Git(w.T, w.Child, "rev-parse", "HEAD")
	for i := range n {
		id := fmt.Sprintf("sto_old%05d", i)
		Must(w.T, book.Create(id, engine.Created{Title: "an old story", Repository: "child"}, Ann))
		Must(w.T, book.Revise(id, engine.Revision{ID: tip, Base: tip}, factory.Satelle))
		for over := false; !over; {
			due, err := book.Due()
			Must(w.T, err)
			for _, a := range due {
				if a.Item != id {
					continue
				}
				Must(w.T, book.Do(a, factory.Satelle, factory.Worker))
				if a.Kind != engine.KindMove {
					Must(w.T, book.Finish(a.Answer(engine.Passed, "it is done"), factory.Satelle))
				}
			}
			book.View(func(_ engine.Applied, state engine.State) { over = state.Items[id].Ended })
		}
	}
	Must(w.T, w.Store.Append(m.events[len(events):]))
	Must(w.T, w.Book.Follow())
}

func CountsGit(t *testing.T) (started func() []string) {
	t.Helper()
	real, err := exec.LookPath("git")
	Must(t, err)
	bin := t.TempDir()
	list := filepath.Join(bin, "started")
	Write(t, list, "")
	Write(t, filepath.Join(bin, "git"), fmt.Sprintf("#!/bin/sh\necho \"$*\" >> '%s'\nexec '%s' \"$@\"\n", list, real))
	Must(t, os.Chmod(filepath.Join(bin, "git"), 0o755))
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	return func() []string {
		t.Helper()
		data, err := os.ReadFile(list)
		Must(t, err)
		Must(t, os.WriteFile(list, nil, 0o644))
		return strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")[:strings.Count(string(data), "\n")]
	}
}

var eventsRead atomic.Int64

var sequenceRead atomic.Pointer[func(sequence uint64)]

func init() {
	sqlite.MustRegisterDeterministicScalarFunction("counted", 1, func(_ *sqlite.FunctionContext, args []driver.Value) (driver.Value, error) {
		eventsRead.Add(1)
		if sees := sequenceRead.Load(); sees != nil {
			var e struct{ Sequence uint64 }
			if err := json.Unmarshal([]byte(args[0].(string)), &e); err != nil {
				return nil, err
			}
			(*sees)(e.Sequence)
		}
		return args[0], nil
	})
}

func EventsBy(do func()) int64 {
	before := eventsRead.Load()
	do()
	return eventsRead.Load() - before
}

func SequencesBy(do func()) (read map[uint64]int) {
	read = map[uint64]int{}
	var mu sync.Mutex
	sees := func(sequence uint64) {
		mu.Lock()
		defer mu.Unlock()
		read[sequence]++
	}
	sequenceRead.Store(&sees)
	defer sequenceRead.Store(nil)
	do()
	mu.Lock()
	defer mu.Unlock()
	return maps.Clone(read)
}

const FewStories, MoreStories = 2, 60
