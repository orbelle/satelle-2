package host_test

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host"
	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/hosttest"
	"github.com/orbelle/satelle/v2/host/work"
)

func TestAnIdleTurnDoesTheSameWorkWithALongLedger(t *testing.T) {
	started := hosttest.CountsGit(t)
	type job struct {
		events int64
		git    int
	}
	cost := map[int][]job{}
	for _, old := range []int{hosttest.FewStories, hosttest.MoreStories} {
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
			events := hosttest.EventsBy(does)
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
	if !slices.Equal(cost[hosttest.FewStories], cost[hosttest.MoreStories]) {
		t.Errorf("the parts of an idle turn read these events and start git so often: %v after %d old stories, and %v after %d", cost[hosttest.FewStories], hosttest.FewStories, cost[hosttest.MoreStories], hosttest.MoreStories)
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
			w.HasFinished(hosttest.MoreStories)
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
			if all := hosttest.SequencesBy(func() { store.Newest(1) }); all[kept.Sequence+1] == 0 {
				t.Fatalf("what is read is not counted: %v", all)
			}
			read := hosttest.SequencesBy(func() {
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
