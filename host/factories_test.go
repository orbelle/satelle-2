package host

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/internal/testutil"
)

func listed(t *testing.T, want ...string) {
	t.Helper()
	got, err := Factories()
	must(t, err)
	if !slices.Equal(got, want) {
		t.Fatalf("the list holds %v and not %v", got, want)
	}
}

func (w *trial) copyOf(of *trial) {
	w.t.Helper()
	events, err := of.store.Read(0)
	must(w.t, err)
	must(w.t, w.store.Append(events))
	must(w.t, w.Book.Follow())
}

func TestAJoinedOrGivenFactoryIsListedOnceAndASecondCheckoutIsRefused(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("SATELLE_FACTORY", "")
	a := newSmall(t)
	a.apply()
	b := a.clone()
	b.copyOf(a)
	other := newSmall(t)
	other.apply()
	said, err := Give(a.Root)
	must(t, err)
	if said != a.Root+" is given to the service" {
		t.Errorf("it says %q", said)
	}
	if said, err := Give(a.Root); said != "" || err != nil {
		t.Errorf("given again it says %q, %v", said, err)
	}
	_, err = Give(b.Root)
	holds(t, err, "satelle service drop "+a.Root)
	linked := filepath.Join(t.TempDir(), "linked")
	git(t, a.Root, "worktree", "add", "--quiet", linked)
	root, err := Find(linked)
	must(t, err)
	if root != a.Root {
		t.Errorf("a linked worktree is taken for %s", root)
	}
	_, err = Give(other.Root)
	must(t, err)
	listed(t, a.Root, other.Root)

	broken := newSmall(t)
	must(t, broken.Close())
	write(t, broken.runtime("ledger.db"), "this is no ledger, and it is long enough to look at")
	_, err = Give(broken.Root)
	holds(t, err, "ledger.db")
	listed(t, a.Root, other.Root)

	must(t, os.Rename(a.Root, a.Root+"-gone"))
	must(t, Drop(a.Root))
	_, err = Give(b.Root)
	must(t, err)
	listed(t, other.Root, b.Root)
	holds(t, Drop(a.Root), "was not given")
}

func TestAFactoryWithNoEventIsListedByItsPath(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	a := newSmall(t)
	bare := filepath.Join(t.TempDir(), "bare")
	write(t, filepath.Join(bare, folder, configFile), "name = \"bare\"\n")
	for _, root := range []string{a.Root, bare} {
		said, err := Give(root)
		must(t, err)
		if !strings.Contains(said, "nothing is applied yet, and the service works for it when something is") {
			t.Errorf("it says %q", said)
		}
	}
	listed(t, a.Root, bare)
	if exists(filepath.Join(bare, folder, "runtime")) {
		t.Error("a folder was made in a factory with nothing applied")
	}
}

func TestOfTwoCheckoutsThatBecomeOneFactoryOnlyTheFirstIsWorkedFor(t *testing.T) {
	virtually(t, func(t *testing.T) {
		t.Setenv("XDG_CONFIG_HOME", t.TempDir())
		a := newSmall(t)
		b := a.clone()
		for _, w := range []*trial{a, b} {
			_, err := Give(w.Root)
			must(t, err)
		}
		log := &cloudtest.Log{}
		s, err := newService("2.9.1", "satelle 2.9.1", &Opener{Form: "satelle 2.9.1", Runs: "satelle 2.9.1"}, func(what string) { log.Write([]byte(what + "\n")) })
		must(t, err)
		t.Cleanup(s.end)
		s.serve(t.Context(), []string{a.Root, b.Root})
		if len(s.works) != 0 {
			t.Fatalf("it works with nothing applied: %v", s.works)
		}
		a.apply()
		b.copyOf(a)
		s.serve(t.Context(), []string{b.Root})
		second := s.works[b.Root]
		if second == nil || len(s.works) != 1 {
			t.Fatalf("it does not work for the only one: %v", s.works)
		}
		for end := time.Now().Add(testutil.Patience); !strings.Contains(log.String(), b.Root+": the service works for this factory\n"); time.Sleep(20 * time.Millisecond) {
			if !time.Now().Before(end) {
				t.Fatalf("it does not say that it works:\n%s", log)
			}
		}
		s.serve(t.Context(), []string{a.Root, b.Root})
		if s.works[a.Root] != nil {
			t.Error("it works in the first checkout before its work in the second has ended")
		}
		<-second.done
		s.collect()
		s.serve(t.Context(), []string{a.Root, b.Root})
		if s.works[a.Root] == nil || s.works[b.Root] != nil {
			t.Errorf("it works for %v", s.works)
		}
		if want := b.Root + ": the service works for this factory in " + a.Root; strings.Count(log.String(), want) != 1 {
			t.Errorf("it says:\n%s", log)
		}
		lacks, fix := given(b.Root)
		holds(t, lacks, a.Root)
		if fix != "satelle service drop "+a.Root {
			t.Errorf("the fix is %s", fix)
		}
		first := s.works[a.Root]
		s.serve(t.Context(), []string{b.Root})
		if s.works[b.Root] != nil {
			t.Error("it works in the second checkout before its work in the dropped first has ended")
		}
		<-first.done
		s.collect()
		s.serve(t.Context(), []string{b.Root})
		if s.works[b.Root] == nil || len(s.works) != 1 {
			t.Errorf("after the first was dropped it works for %v", s.works)
		}
	})
}

func TestWhileTheProgramChangesNoFactoryIsStarted(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	a, b := newSmall(t), newSmall(t)
	for _, w := range []*trial{a, b} {
		w.apply()
		_, err := Give(w.Root)
		must(t, err)
	}
	s, err := newService("2.9.1", "satelle 2.9.1", &Opener{Form: "satelle 2.9.1", Runs: "satelle 2.9.1"}, func(string) {})
	must(t, err)
	t.Cleanup(s.end)
	must(t, s.path.learn(t.Context()))
	program := filepath.Join(t.TempDir(), "satelle")
	write(t, program, "#!/bin/sh\necho satelle 2.9.1\n")
	must(t, os.Chmod(program, 0o755))
	s.watch, err = watching(program)
	must(t, err)
	write(t, program, "#!/bin/sh\necho satelle 2.9.2 is here\n")
	ended := &work{stop: func() {}, done: make(chan struct{}), err: Replaced{program}}
	close(ended.done)
	busy := &work{done: make(chan struct{})}
	busy.stop = sync.OnceFunc(func() { close(busy.done) })
	busy.ready.Store(true)
	s.works = map[string]*work{a.Root: ended, "another": busy}
	for range 2 {
		if s.round(t.Context()) {
			t.Fatal("the service goes on as the new program while a factory works")
		}
		if len(s.works) != 1 || s.works["another"] != busy {
			t.Fatalf("a factory was started while the program changes: %v", s.works)
		}
	}
	busy.stop()
	if !s.round(t.Context()) || len(s.works) != 0 {
		t.Errorf("the service does not go on as the new program when all have ended: %v", s.works)
	}
}

func TestAChangeThatIsTakenBackIsTakenBackInEveryFactory(t *testing.T) {
	t.Parallel()
	for name, spoil := range map[string]func(t *testing.T, program string){
		"gone":         func(t *testing.T, program string) { must(t, os.Remove(program)) },
		"as it was":    func(t *testing.T, program string) { must(t, os.Rename(program+".kept", program)) },
		"does not run": func(t *testing.T, program string) { write(t, program, "#!/bin/sh\nexit 1\n") },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			virtually(t, func(t *testing.T) {
				busy, idle := newSmall(t), newSmall(t)
				open := filepath.Join(t.TempDir(), "open")
				busy.holds(open)
				git(t, busy.Root, "commit", "--quiet", "--all", "-m", "Hold")
				program := filepath.Join(t.TempDir(), "satelle")
				write(t, program, "the program that runs")
				must(t, os.Link(program, program+".kept"))
				write(t, program+".next", "#!/bin/sh\necho satelle 2.9.2\n")
				must(t, os.Chmod(program+".next", 0o755))
				watch, err := watching(program)
				must(t, err)
				s := &service{works: map[string]*work{}, watch: watch}
				r := map[*trial]*replaceable{}
				for _, w := range []*trial{busy, idle} {
					w.apply()
					w.checkPasses()
					work := &work{done: make(chan struct{})}
					s.works[w.Root] = work
					w.lent = s.lend(work)
					one := &replaceable{t: t}
					ctx, cancel := context.WithCancel(context.Background())
					one.shift, err = w.shift(ctx, program, "satelle 2.9.1", once(func(what string) { one.said.Write([]byte(what + "\n")) }))
					must(t, err)
					r[w] = one
					go func() { defer close(work.done); work.err = one.run(ctx) }()
					t.Cleanup(func() { cancel(); <-work.done })
				}
				raise := func(w *trial, id string) {
					must(t, w.Book.Create(id, engine.Created{Title: id, Repository: "child"}, ann))
				}
				ended := func(w *trial, id string) func() bool {
					return func() bool { it, err := w.item(id); return err == nil && it.Ended }
				}
				raise(busy, "sto_1")
				r[busy].until("one factory works", func() bool { return busy.counts("sto_1")[engine.OpStarted] == 1 })
				must(t, os.Rename(program+".next", program))
				for w, one := range r {
					one.until("it waits", func() bool { return w.ends.Load() })
				}
				r[idle].until("the idle one is ready", func() bool { return s.works[idle.Root].ready.Load() })
				spoil(t, program)
				for w, one := range r {
					one.until("it takes the change back", func() bool { return !w.ends.Load() })
				}
				write(t, open, "")
				raise(idle, "sto_2")
				raise(busy, "sto_3")
				r[idle].until("the idle one works again", ended(idle, "sto_2"))
				r[busy].until("the busy one goes on", func() bool { return ended(busy, "sto_1")() && ended(busy, "sto_3")() })
				if n := busy.counts("sto_1"); n[engine.OpStarted] != 1 || n[engine.OpLapsed] != 0 {
					t.Errorf("the record of the work under way is %v", n)
				}
			})
		})
	}
}

func TestWhatAFactoryOfTheServiceHandedOverIsNeverLeftAlone(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	for name, c := range map[string]struct {
		then   func(t *testing.T, s *service, program string)
		lapsed int
	}{
		"the program breaks": {func(t *testing.T, s *service, program string) {
			write(t, program, "#!/bin/sh\nexit 1\n")
			s.round(t.Context())
		}, 0},
		"it is taken from the service": {func(t *testing.T, s *service, _ string) {
			roots, err := Factories()
			must(t, err)
			must(t, Drop(roots[0]))
			s.works["another"].stop()
			if !s.round(t.Context()) {
				t.Error("the service does not go on as the new program")
			}
		}, 1},
		"a signal": {func(_ *testing.T, s *service, _ string) { s.end() }, 1},
		"another factory has more to do": {func(t *testing.T, s *service, _ string) {
			another := s.works["another"]
			another.ready.Store(false)
			stop := another.stop
			another.stop = func() {}
			if s.round(t.Context()) {
				t.Error("the service does not wait for the other factory")
			}
			another.stop = stop
		}, 0},
		"the program takes nothing over": {func(t *testing.T, s *service, program string) {
			write(t, program, "#!/bin/sh\ntest \"$*\" = version && echo satelle 2.9.2\n")
			s.works["another"].stop()
			if s.round(t.Context()) {
				t.Error("the service hands its work to a program that does not take it")
			}
		}, 0},
		"it cannot be begun again": {func(t *testing.T, s *service, program string) {
			roots, err := Factories()
			must(t, err)
			left := s.handed[roots[0]]
			must(t, os.Mkdir(left.runtime("serve.json.part"), 0o755))
			write(t, program, "#!/bin/sh\nexit 1\n")
			s.round(t.Context())
			<-s.works[roots[0]].done
			s.round(t.Context())
			if len(s.handed) != 0 || len(left.share.lent) != 0 {
				t.Errorf("%d pipes are left", len(left.share.lent))
			}
		}, 1},
	} {
		t.Run(name, func(t *testing.T) {
			virtually(t, func(t *testing.T) {
				stage := t.TempDir()
				w := newSmall(t)
				write(t, filepath.Join(w.Root, folder, "scripts", "small"), "#!/bin/sh\necho $$ >> "+stage+"/pids\n"+awaits(stage+"/open")+"echo it is so\n")
				git(t, w.Root, "commit", "--quiet", "--all", "-m", "Hold")
				w.apply()
				_, err := Give(w.Root)
				must(t, err)
				t.Cleanup(func() { setFactories(func([]string) ([]string, error) { return nil, nil }) })
				m := &member{trial: w, stop: func() {}}
				s, err := newService("2.9.1", "satelle 2.9.1", &Opener{Form: "satelle 2.9.1", Runs: "satelle 2.9.1"}, func(what string) { m.said.Write([]byte(what + "\n")) })
				must(t, err)
				t.Cleanup(s.end)
				program := filepath.Join(t.TempDir(), "satelle")
				write(t, program, "the program that runs")
				s.watch, err = watching(program)
				must(t, err)
				s.round(t.Context())
				raised := engine.Created{Title: "a", Repository: "child"}
				must(t, w.Book.Create("sto_1", raised, ann))
				m.until("the step is at work", func() bool { return exists(filepath.Join(stage, "pids")) })
				another := &work{done: make(chan struct{})}
				another.stop = sync.OnceFunc(func() { close(another.done) })
				another.ready.Store(true)
				s.mu.Lock()
				s.works["another"] = another
				s.mu.Unlock()
				write(t, program+".next", takes)
				must(t, os.Chmod(program+".next", 0o755))
				must(t, os.Rename(program+".next", program))
				m.until("the factory has handed over", s.works[w.Root].over)
				if s.round(t.Context()) || s.handed[w.Root] == nil || !exists(w.runtime(handedFile)) {
					t.Fatalf("nothing is handed over, or the service does not wait for the other factory\n%s", m.said.String())
				}
				c.then(t, s, program)
				pid := 0
				fmt.Sscan(read(t, stage, "pids"), &pid)
				counts := func() map[string]int { must(t, w.Book.Follow()); return w.counts("sto_1") }
				if c.lapsed == 0 {
					m.until("the factory goes on", func() bool { return !exists(w.runtime(handedFile)) })
					if dead(pid) {
						t.Error("the script was ended")
					}
					write(t, filepath.Join(stage, "open"), "")
					m.until("the story ends", func() bool { return counts()[engine.OpFinished] == 1 })
				} else {
					m.nothingIsLeft(pid)
				}
				if n := counts(); n[engine.OpStarted] != 1 || n[engine.OpLapsed] != c.lapsed || n[engine.OpFinished] != 1-c.lapsed {
					t.Errorf("the record is %v\n%s", n, m.said.String())
				}
			})
		})
	}
}
