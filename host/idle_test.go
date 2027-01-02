package host_test

import (
	"database/sql/driver"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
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
	"github.com/orbelle/satelle/v2/host"
	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/hosttest"
	"github.com/orbelle/satelle/v2/host/work"
	"github.com/orbelle/satelle/v2/internal/testutil"
)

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

const few, more = 2, 60

func TestOneMoreEventCostsTheSameWithALongLedger(t *testing.T) {
	cost := map[int][]int64{}
	for _, old := range []int{few, more} {
		w := hosttest.NewSmall(t)
		w.Put(hosttest.AgentWork())
		w.HasFinished(old)
		w.Story("sto_1", "child")
		w.Recorded("sto_1")
		w.CountsEvents()
		if all := eventsBy(func() { w.Store.Read(0) }); all < int64(4*old) {
			t.Fatalf("the ledger of %d old stories counts %d events", old, all)
		}
		var a engine.Action
		for _, does := range []func(){
			func() { a = w.Begin("sto_1", factory.Worker) },
			func() {
				a.Family = "one"
				_, _, _, err := w.Session(t.Context(), a)
				hosttest.Must(t, err)
			},
			func() {
				_, err := w.Fixed("sto_1")
				hosttest.Must(t, err)
			},
			func() { hosttest.Must(t, w.Book.Finish(a.Answer(engine.Passed, "done"), factory.Satelle)) },
			func() { w.Begin("sto_1", factory.Worker) },
		} {
			cost[old] = append(cost[old], eventsBy(does))
		}
		if it, err := w.Item("sto_1"); err != nil || !it.Ended {
			t.Error("the story has not ended")
		}
	}
	if !slices.Equal(cost[few], cost[more]) {
		t.Errorf("the start, the session, the renewal, the finish and the move read %d events after %d old stories, and %d after %d", cost[few], few, cost[more], more)
	}
}

func TestAPrimeStartsNoGitForFilesThatItHolds(t *testing.T) {
	started := hosttest.CountsGit(t)
	w := hosttest.NewSmall(t)
	w.ApplyNow()
	p := w.Story("sto_1", "")
	hosttest.Write(t, filepath.Join(p.Dir, "a.txt"), "x\n")
	made := w.RevisionOf("sto_1")
	past, err := engine.Open(w.Store, "nut", func() time.Time { return time.Now().Add(-time.Hour) })
	hosttest.Must(t, err)
	hosttest.Must(t, past.Revise("sto_1", made, factory.Satelle))
	hosttest.Must(t, w.Book.Follow())
	w.Role.Know([]cloud.Host{{ID: 1, Machine: "nut", This: true, Prime: true}})
	offers := func() factory.Offer { return w.OfferWith(t.Context(), nil).Said() }
	testutil.Until(t, factory.FileTick, "files that are there are not asked for again", func() bool {
		started()
		if o := offers(); len(o.Files) != 0 {
			t.Fatalf("the prime lacks %v", o.Files)
		}
		return !slices.ContainsFunc(started(), func(did string) bool { return strings.Contains(did, made.ID) })
	}, func() string { return "git is asked each time" })
	object := filepath.Join(p.GitDir, "objects", made.ID[:2], made.ID[2:])
	hosttest.Must(t, os.Rename(object, filepath.Join(t.TempDir(), "object")))
	before := time.Now().Add(-time.Hour)
	hosttest.Must(t, os.Chtimes(filepath.Dir(object), before, before))
	if o := offers(); !slices.Equal(o.Files, []string{"sto_1"}) {
		t.Errorf("once they are gone the prime lacks %v", o.Files)
	}
}

func TestAnIdleTurnDoesTheSameWorkWithALongLedger(t *testing.T) {
	started := hosttest.CountsGit(t)
	type job struct {
		events int64
		git    int
	}
	cost := map[int][]job{}
	for _, old := range []int{few, more} {
		s := hosttest.NewSite(t, cloudtest.Migrated(t))
		w := hosttest.NewSmall(t)
		w.Edit(factory.ConfigFile, "[machine]", "[secrets.ONE]\ncommand = \"one\"\n[machine]")
		w.Edit(factory.ConfigFile, "[repositories.child]\n", "[repositories.child]\nsecrets = [\"ONE\"]\n")
		w.Put(map[string]string{
			"workflows/rests.toml": "name = \"rests\"\nstart = \"wait\"\n[steps.wait]\n[steps.last]\nend = true\n[[route]]\nfrom = [\"wait\"]\nto = \"last\"\n",
			"workflows/lacks.toml": "name = \"lacks\"\nstart = \"first\"\n[steps.first]\ncommand = \"small\"\nsecrets = [\"ONE\"]\npass = \"last\"\n[steps.last]\nend = true\n",
			"scripts/one":          "#!/bin/sh\nexit 1\n",
		})
		w.Upstream("origin", "main")
		w.HasFinished(old)
		m, _ := s.PairOf(w)
		j, err := m.Membership()
		hosttest.Must(t, err)
		m.Role.Know(append(j.Hosts, cloud.Host{ID: j.Hosts[0].ID + 100, Machine: "another"}))
		m.Role.Set(false, true, 1, time.Now().Add(time.Hour))
		for _, workflow := range []string{"rests", "lacks"} {
			id := "sto_" + workflow
			hosttest.Must(t, m.Book.Create(id, engine.Created{Title: workflow, Repository: "child", Workflow: workflow}, hosttest.Ann))
			p, err := m.Made(t.Context(), id)
			hosttest.Must(t, err)
			m.Commit(p, workflow)
		}
		m.CountsEvents()
		tell := func(s string) { t.Logf("with %d old stories: %s", old, s) }
		turn, err := m.Shift(t.Context(), os.Args[0], m.Line, tell)
		hosttest.Must(t, err)
		rounds := m.Rounds(os.Args[0], tell, func(do func()) { do() })
		parts := []func(){
			func() { hosttest.Must(t, turn.Loop.Settle(t.Context())) },
			func() { hosttest.Must(t, m.TakeLeases(t.Context(), nil)) },
			func() {
				hosttest.Must(t, (&work.Watch{F: m.Factory.Factory.Factory.Factory, Began: time.Now(), Tell: tell, Asking: map[string]bool{}}).Look(t.Context()))
			},
		}
		for _, r := range rounds {
			parts = append(parts, func() { r.Do(t.Context()) })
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
		m.Compared, m.Swept = time.Time{}, time.Time{}
		started()
		for _, does := range parts {
			events := eventsBy(does)
			cost[old] = append(cost[old], job{events, len(started())})
		}
		for _, id := range []string{"sto_rests", "sto_lacks"} {
			if it, err := m.Item(id); err != nil || it.Ended || it.Revision.ID == "" || it.Tries[""] != 0 {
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
	started := hosttest.CountsGit(t)
	w := hosttest.NewSmall(t)
	w.Put(map[string]string{"workflows/small.toml": "name = \"small\"\nstart = \"wait\"\n[steps.wait]\n[steps.last]\nend = true\n[[route]]\nfrom = [\"wait\"]\nto = \"last\"\n"})
	const items = 500
	ids := make(chan string, items)
	for i := range items {
		id := fmt.Sprintf("sto_%d", i)
		hosttest.Must(t, w.Book.Create(id, engine.Created{Title: id}, hosttest.Ann))
		hosttest.Write(t, filepath.Join(w.WorkDir(id), "paper"), id+"\n")
		ids <- id
	}
	close(ids)
	var all sync.WaitGroup
	for range 8 {
		all.Go(func() {
			for id := range ids {
				r, err := w.Revision(t.Context(), id)
				if err == nil {
					err = w.Book.Revise(id, r, factory.Satelle)
				}
				if err != nil {
					t.Errorf("%s: %v", id, err)
				}
			}
		})
	}
	all.Wait()
	turn, err := w.Shift(t.Context(), os.Args[0], "2.0.0", func(s string) { t.Log(s) })
	hosttest.Must(t, err)
	hosttest.StartsNone(t, started, func() { hosttest.Must(t, turn.Loop.Settle(t.Context())) })
	for i := range items {
		if it, err := w.Item(fmt.Sprintf("sto_%d", i)); err != nil || it.Ended || it.Revision.ID == "" {
			t.Fatalf("it is not open with its revision: %+v %v", it, err)
		}
	}
}

func TestAServeWithAStateThatFitsReadsOnlyTheLaterEventsUntilItsFirstStep(t *testing.T) {
	for what, member := range map[string]func(*hosttest.Trial) *hosttest.Member{
		"alone": func(w *hosttest.Trial) *hosttest.Member {
			return &hosttest.Member{Trial: w, Line: "satelle test", Stop: func() {}}
		},
		"as the lead that has joined": func(w *hosttest.Trial) *hosttest.Member {
			m := hosttest.NewSite(t, cloudtest.Migrated(t)).Member(w, false)
			_, err := m.Join(t.Context(), m.Server, "")
			hosttest.Must(t, err)
			m.ServeNow()
			m.Says("this machine is prime under number")
			m.SentAll()
			m.Stop()
			return m
		},
	} {
		t.Run(what, func(t *testing.T) {
			w := hosttest.NewSmall(t)
			w.ApplyNow()
			w.HasFinished(more)
			m := member(w)
			f, err := host.Read(w.Root, &factory.Opener{Form: "mine"})
			hosttest.Must(t, errors.Join(err, f.Close()))
			kept, err := w.KeptAt()
			hosttest.Must(t, err)
			m.RaiseAt("sto_1")
			hosttest.Must(t, m.Close())
			base := factory.NewFactory(m.Root)
			store, err := factory.OpenStore(base.Runtime("ledger.db"))
			hosttest.Must(t, err)
			base.Store = store
			m.Factory = host.Around(base)
			m.CountsEvents()
			if all := sequencesBy(func() { store.Newest(1) }); all[kept.Sequence+1] == 0 {
				t.Fatalf("what is read is not counted: %v", all)
			}
			read := sequencesBy(func() {
				opened, err := base.Opened(store, factory.GoesOnOrReads(&factory.Opener{Form: "mine"}))
				hosttest.Must(t, err)
				m.Factory = host.Around(opened)
				m.ServeNow()
				m.Until("it works", func() bool { return m.Ended("sto_1") })
				m.Stop()
			})
			for sequence, times := range read {
				if sequence < kept.Sequence {
					t.Errorf("event %d is read %d times, and the state is of event %d", sequence, times, kept.Sequence)
				}
			}
			if read[kept.Sequence+1] == 0 {
				t.Errorf("no later event is read: %v", read)
			}
		})
	}
}
