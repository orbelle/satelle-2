package host

import (
	"database/sql/driver"
	"encoding/json"
	"errors"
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

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/ledger"
)

var (
	eventsRead   atomic.Int64
	sequenceRead atomic.Pointer[func(sequence uint64)]
)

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

func (w *trial) countsEvents() {
	w.t.Helper()
	rows, err := w.store.db.Query("SELECT name, sql FROM sqlite_schema WHERE type = 'index' AND tbl_name = 'events' AND sql IS NOT NULL")
	must(w.t, err)
	var change, counts []string
	for rows.Next() {
		var name, made string
		must(w.t, rows.Scan(&name, &made))
		counted := strings.Replace(strings.Replace(made, "ON events", "ON kept", 1), "(event,", "(counted(event) COLLATE BINARY,", 1)
		if counted == strings.Replace(made, "ON events", "ON kept", 1) {
			w.t.Fatalf("the reads through %s are not counted: %s", name, made)
		}
		change, counts = append(change, "DROP INDEX "+name), append(counts, counted)
	}
	must(w.t, rows.Err())
	change = append(append(change, "ALTER TABLE events RENAME TO kept"), counts...)
	for _, do := range append(change, "CREATE VIEW events AS SELECT sequence, counted(event) AS event FROM kept",
		"CREATE TRIGGER passed_on INSTEAD OF INSERT ON events BEGIN INSERT INTO kept VALUES (new.sequence, new.event); END") {
		_, err := w.store.db.Exec(do)
		must(w.t, err)
	}
}

func eventsBy(do func()) int64 {
	before := eventsRead.Load()
	do()
	return eventsRead.Load() - before
}

func sequencesBy(do func()) (read map[uint64]int) {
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

type inMemory struct{ events []ledger.Event }

func (m *inMemory) Read(after uint64) ([]ledger.Event, error) {
	return slices.Clone(m.events[after:]), nil
}

func (m *inMemory) Append(events []ledger.Event) error {
	m.events = append(m.events, events...)
	return nil
}

func (w *trial) hasFinished(n int) {
	w.t.Helper()
	events, err := w.store.Read(0)
	must(w.t, err)
	m, clock := &inMemory{events}, time.Now().AddDate(-1, 0, 0)
	book, err := engine.Open(m, "before", func() time.Time { clock = clock.Add(time.Second); return clock })
	must(w.t, err)
	tip := git(w.t, w.child, "rev-parse", "HEAD")
	for i := range n {
		id := fmt.Sprintf("sto_old%05d", i)
		must(w.t, book.Create(id, engine.Created{Title: "an old story", Repository: "child"}, ann))
		must(w.t, book.Revise(id, engine.Revision{ID: tip, Base: tip}, satelle))
		for over := false; !over; {
			due, err := book.Due()
			must(w.t, err)
			for _, a := range due {
				if a.Item != id {
					continue
				}
				must(w.t, book.Do(a, satelle, worker))
				if a.Kind != engine.KindMove {
					must(w.t, book.Finish(a.Answer(engine.Passed, "it is done"), satelle))
				}
			}
			book.View(func(_ engine.Applied, state engine.State) { over = state.Items[id].Ended })
		}
	}
	must(w.t, w.store.Append(m.events[len(events):]))
	must(w.t, w.Book.Follow())
}

const few, more = 2, 60

func TestOneMoreEventCostsTheSameWithALongLedger(t *testing.T) {
	cost := map[int][]int64{}
	for _, old := range []int{few, more} {
		w := newSmall(t)
		w.put(agentWork())
		w.hasFinished(old)
		w.story("sto_1", "child")
		w.recorded("sto_1")
		w.countsEvents()
		if all := eventsBy(func() { w.store.Read(0) }); all < int64(4*old) {
			t.Fatalf("the ledger of %d old stories counts %d events", old, all)
		}
		var a engine.Action
		for _, does := range []func(){
			func() { a = w.begin("sto_1", worker) },
			func() {
				a.Family = "one"
				_, _, _, err := w.session(t.Context(), a)
				must(t, err)
			},
			func() {
				_, err := w.fixed("sto_1")
				must(t, err)
			},
			func() { must(t, w.Book.Finish(a.Answer(engine.Passed, "done"), satelle)) },
			func() { w.begin("sto_1", worker) },
		} {
			cost[old] = append(cost[old], eventsBy(does))
		}
		if it, err := w.item("sto_1"); err != nil || !it.Ended {
			t.Error("the story has not ended")
		}
	}
	if !slices.Equal(cost[few], cost[more]) {
		t.Errorf("the start, the session, the renewal, the finish and the move read %d events after %d old stories, and %d after %d", cost[few], few, cost[more], more)
	}
}

func countsGit(t *testing.T) (started func() []string) {
	t.Helper()
	real, err := exec.LookPath("git")
	must(t, err)
	bin := t.TempDir()
	list := filepath.Join(bin, "started")
	write(t, list, "")
	write(t, filepath.Join(bin, "git"), fmt.Sprintf("#!/bin/sh\necho \"$*\" >> '%s'\nexec '%s' \"$@\"\n", list, real))
	must(t, os.Chmod(filepath.Join(bin, "git"), 0o755))
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	return func() []string {
		t.Helper()
		data, err := os.ReadFile(list)
		must(t, err)
		must(t, os.WriteFile(list, nil, 0o644))
		return strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")[:strings.Count(string(data), "\n")]
	}
}

func TestAPrimeStartsNoGitForFilesThatItHolds(t *testing.T) {
	started := countsGit(t)
	w := newSmall(t)
	w.apply()
	p := w.story("sto_1", "")
	write(t, filepath.Join(p.dir, "a.txt"), "x\n")
	made := w.revision("sto_1")
	past, err := engine.Open(w.store, "nut", func() time.Time { return time.Now().Add(-time.Hour) })
	must(t, err)
	must(t, past.Revise("sto_1", made, satelle))
	must(t, w.Book.Follow())
	w.role.know([]cloud.Host{{ID: 1, Machine: "nut", This: true, Prime: true}})
	offers := func() offer { return w.offerWith(t.Context(), nil).Said() }
	testutil.Until(t, fileTick, "files that are there are not asked for again", func() bool {
		started()
		if o := offers(); len(o.Files) != 0 {
			t.Fatalf("the prime lacks %v", o.Files)
		}
		return !slices.ContainsFunc(started(), func(did string) bool { return strings.Contains(did, made.ID) })
	}, func() string { return "git is asked each time" })
	object := filepath.Join(p.gitDir, "objects", made.ID[:2], made.ID[2:])
	must(t, os.Rename(object, filepath.Join(t.TempDir(), "object")))
	before := time.Now().Add(-time.Hour)
	must(t, os.Chtimes(filepath.Dir(object), before, before))
	if o := offers(); !slices.Equal(o.Files, []string{"sto_1"}) {
		t.Errorf("once they are gone the prime lacks %v", o.Files)
	}
}

func TestAnIdleTurnDoesTheSameWorkWithALongLedger(t *testing.T) {
	started := countsGit(t)
	type work struct {
		events int64
		git    int
	}
	cost := map[int][]work{}
	for _, old := range []int{few, more} {
		s := newSite(t, cloudtest.Migrated(t))
		w := newSmall(t)
		w.edit(configFile, "[machine]", "[secrets.ONE]\ncommand = \"one\"\n[machine]")
		w.edit(configFile, "[repositories.child]\n", "[repositories.child]\nsecrets = [\"ONE\"]\n")
		w.put(map[string]string{
			"workflows/rests.toml": "name = \"rests\"\nstart = \"wait\"\n[steps.wait]\n[steps.last]\nend = true\n[[route]]\nfrom = [\"wait\"]\nto = \"last\"\n",
			"workflows/lacks.toml": "name = \"lacks\"\nstart = \"first\"\n[steps.first]\ncommand = \"small\"\nsecrets = [\"ONE\"]\npass = \"last\"\n[steps.last]\nend = true\n",
			"scripts/one":          "#!/bin/sh\nexit 1\n",
		})
		w.upstream("origin", "main")
		w.hasFinished(old)
		m, _ := s.pairOf(w)
		j, err := m.joined()
		must(t, err)
		m.role.know(append(j.Hosts, cloud.Host{ID: j.Hosts[0].ID + 100, Machine: "another"}))
		m.role.set(false, true, 1, time.Now().Add(time.Hour))
		for _, workflow := range []string{"rests", "lacks"} {
			id := "sto_" + workflow
			must(t, m.Book.Create(id, engine.Created{Title: workflow, Repository: "child", Workflow: workflow}, ann))
			p, err := m.made(t.Context(), id)
			must(t, err)
			m.commit(p, workflow)
		}
		m.countsEvents()
		tell := func(s string) { t.Logf("with %d old stories: %s", old, s) }
		turn, err := m.shift(t.Context(), os.Args[0], m.line, tell)
		must(t, err)
		rounds := m.rounds(os.Args[0], tell, func(do func()) { do() })
		parts := []func(){
			func() { must(t, turn.loop.Settle(t.Context())) },
			func() { must(t, m.take(t.Context(), nil)) },
			func() {
				must(t, (&watch{f: m.Factory, began: time.Now(), tell: tell, asking: map[string]bool{}}).look(t.Context()))
			},
		}
		for _, r := range rounds {
			parts = append(parts, func() { r.do(t.Context()) })
		}
		for range 3 {
			for _, does := range parts {
				does()
			}
		}
		m.Book.View(func(_ engine.Applied, state engine.State) {
			for id, it := range state.Items {
				if it.Ended {
					state.Items[id] = nil
				}
			}
		})
		m.compared, m.swept = time.Time{}, time.Time{}
		started()
		for _, does := range parts {
			events := eventsBy(does)
			cost[old] = append(cost[old], work{events, len(started())})
		}
		for _, id := range []string{"sto_rests", "sto_lacks"} {
			if it, err := m.item(id); err != nil || it.Ended || it.Revision.ID == "" || it.Tries[""] != 0 {
				t.Errorf("%s does not wait: %+v %v", id, it, err)
			}
		}
		if n := cost[old][0].git; n != 0 {
			t.Errorf("a look at two worktrees in which nothing changed starts git %d times", n)
		}
	}
	if !slices.Equal(cost[few], cost[more]) {
		t.Errorf("the parts of an idle turn read these events and start git so often: %v after %d old stories, and %v after %d", cost[few], few, cost[more], more)
	}
}

func TestALookAtFiveHundredOpenItemsWithoutCommitsStartsNoGit(t *testing.T) {
	started := countsGit(t)
	w := newSmall(t)
	w.put(map[string]string{"workflows/small.toml": "name = \"small\"\nstart = \"wait\"\n[steps.wait]\n[steps.last]\nend = true\n[[route]]\nfrom = [\"wait\"]\nto = \"last\"\n"})
	const items = 500
	ids := make(chan string, items)
	for i := range items {
		id := fmt.Sprintf("sto_%d", i)
		must(t, w.Book.Create(id, engine.Created{Title: id}, ann))
		ids <- id
	}
	close(ids)
	var all sync.WaitGroup
	for range 8 {
		all.Go(func() {
			for id := range ids {
				p, err := w.made(t.Context(), id)
				if err == nil {
					err = os.WriteFile(filepath.Join(p.dir, "paper"), []byte(id+"\n"), 0o644)
				}
				var r engine.Revision
				if err == nil {
					r, err = w.Revision(t.Context(), id)
				}
				if err == nil {
					err = w.Book.Revise(id, r, satelle)
				}
				if err != nil {
					t.Errorf("%s: %v", id, err)
				}
			}
		})
	}
	all.Wait()
	turn, err := w.shift(t.Context(), os.Args[0], "2.0.0", func(s string) { t.Log(s) })
	must(t, err)
	looks := func() { must(t, turn.loop.Settle(t.Context())) }
	startsNone(t, started, looks)
	w.tidy(t.Context(), func(s string) { t.Error(s) })
	if left, err := filepath.Glob(w.workDir("*")); err != nil || len(left) != 0 {
		t.Errorf("these folders stay: %v %v", left, err)
	}
	startsNone(t, started, looks)
	for i := range items {
		if it, err := w.item(fmt.Sprintf("sto_%d", i)); err != nil || it.Ended || it.Revision.ID == "" {
			t.Fatalf("it is not open with its revision: %+v %v", it, err)
		}
	}
}

func TestAServeWithAStateThatFitsReadsOnlyTheLaterEventsUntilItsFirstStep(t *testing.T) {
	for what, member := range map[string]func(*trial) *member{
		"alone": func(w *trial) *member { return &member{trial: w, line: "satelle test", stop: func() {}} },
		"as the lead that has joined": func(w *trial) *member {
			m := newSite(t, cloudtest.Migrated(t)).member(w, false)
			_, err := m.Join(t.Context(), m.server, "")
			must(t, err)
			m.serve()
			m.says("this machine is prime under number")
			m.sentAll()
			m.stop()
			return m
		},
	} {
		t.Run(what, func(t *testing.T) {
			w := newSmall(t)
			w.apply()
			w.hasFinished(more)
			m := member(w)
			f, err := Read(w.Root, &Opener{Form: "mine"})
			must(t, errors.Join(err, f.Close()))
			kept, err := w.keptAt()
			must(t, err)
			m.raise("sto_1")
			must(t, m.Close())
			f = newFactory(m.Root)
			store, err := OpenStore(f.runtime("ledger.db"))
			must(t, err)
			f.store = store
			m.Factory = f
			m.countsEvents()
			if all := sequencesBy(func() { store.newest(1) }); all[kept.sequence+1] == 0 {
				t.Fatalf("what is read is not counted: %v", all)
			}
			read := sequencesBy(func() {
				m.Factory, err = f.opened(store, goesOnOrReads(&Opener{Form: "mine"}))
				must(t, err)
				m.serve()
				m.until("it works", func() bool { return m.ended("sto_1") })
				m.stop()
			})
			for sequence, times := range read {
				if sequence < kept.sequence {
					t.Errorf("event %d is read %d times, and the state is of event %d", sequence, times, kept.sequence)
				}
			}
			if read[kept.sequence+1] == 0 {
				t.Errorf("no later event is read: %v", read)
			}
		})
	}
}
