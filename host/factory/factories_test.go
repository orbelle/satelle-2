package factory_test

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
	"github.com/orbelle/satelle/v2/host"
	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/hosttest"
	"github.com/orbelle/satelle/v2/host/lead"
	"github.com/orbelle/satelle/v2/internal/testutil"
)

func listed(t *testing.T, want ...string) {
	t.Helper()
	got, err := factory.Factories()
	hosttest.Must(t, err)
	if !slices.Equal(got, want) {
		t.Fatalf("the list holds %v and not %v", got, want)
	}
}

func TestAJoinedOrGivenFactoryIsListedOnceAndASecondCheckoutIsRefused(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("SATELLE_FACTORY", "")
	a := hosttest.NewSmall(t)
	a.ApplyNow()
	b := a.Clone()
	b.CopyOf(a)
	other := hosttest.NewSmall(t)
	other.ApplyNow()
	said, err := factory.Give(a.Root)
	hosttest.Must(t, err)
	if said != a.Root+" is given to the service" {
		t.Errorf("it says %q", said)
	}
	if said, err := factory.Give(a.Root); said != "" || err != nil {
		t.Errorf("given again it says %q, %v", said, err)
	}
	_, err = factory.Give(b.Root)
	hosttest.Holds(t, err, "satelle service drop "+a.Root)
	linked := filepath.Join(t.TempDir(), "linked")
	hosttest.Git(t, a.Root, "worktree", "add", "--quiet", linked)
	root, err := factory.Find(linked)
	hosttest.Must(t, err)
	if root != a.Root {
		t.Errorf("a linked worktree is taken for %s", root)
	}
	_, err = factory.Give(other.Root)
	hosttest.Must(t, err)
	listed(t, a.Root, other.Root)

	broken := hosttest.NewSmall(t)
	hosttest.Must(t, broken.Close())
	hosttest.Write(t, broken.Runtime("ledger.db"), "this is no ledger, and it is long enough to look at")
	_, err = factory.Give(broken.Root)
	hosttest.Holds(t, err, "ledger.db")
	listed(t, a.Root, other.Root)

	hosttest.Must(t, os.Rename(a.Root, a.Root+"-gone"))
	hosttest.Must(t, factory.Drop(a.Root))
	_, err = factory.Give(b.Root)
	hosttest.Must(t, err)
	listed(t, other.Root, b.Root)
	hosttest.Holds(t, factory.Drop(a.Root), "was not given")
}

func TestAFactoryWithNoEventIsListedByItsPath(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	a := hosttest.NewSmall(t)
	bare := filepath.Join(t.TempDir(), "bare")
	hosttest.Write(t, filepath.Join(bare, factory.Folder, factory.ConfigFile), "name = \"bare\"\n")
	for _, root := range []string{a.Root, bare} {
		said, err := factory.Give(root)
		hosttest.Must(t, err)
		if !strings.Contains(said, "nothing is applied yet, and the service works for it when something is") {
			t.Errorf("it says %q", said)
		}
	}
	listed(t, a.Root, bare)
	if factory.Exists(filepath.Join(bare, factory.Folder, "runtime")) {
		t.Error("a folder was made in a factory with nothing applied")
	}
}

func TestOfTwoCheckoutsThatBecomeOneFactoryOnlyTheFirstIsWorkedFor(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	a := hosttest.NewSmall(t)
	b := a.Clone()
	for _, w := range []*hosttest.Trial{a, b} {
		_, err := factory.Give(w.Root)
		hosttest.Must(t, err)
	}
	log := &cloudtest.Log{}
	s, err := host.NewService("2.9.1", "satelle 2.9.1", &factory.Opener{Form: "satelle 2.9.1", Runs: "satelle 2.9.1"}, func(what string) { log.Write([]byte(what + "\n")) })
	hosttest.Must(t, err)
	t.Cleanup(s.End)
	s.Serve(t.Context(), []string{a.Root, b.Root})
	if len(s.Works) != 0 {
		t.Fatalf("it works with nothing applied: %v", s.Works)
	}
	a.ApplyNow()
	b.CopyOf(a)
	s.Serve(t.Context(), []string{b.Root})
	second := s.Works[b.Root]
	if second == nil || len(s.Works) != 1 {
		t.Fatalf("it does not work for the only one: %v", s.Works)
	}
	for end := time.Now().Add(testutil.Patience); !strings.Contains(log.String(), b.Root+": the service works for this factory\n"); time.Sleep(20 * time.Millisecond) {
		if !time.Now().Before(end) {
			t.Fatalf("it does not say that it works:\n%s", log)
		}
	}
	s.Serve(t.Context(), []string{a.Root, b.Root})
	if s.Works[a.Root] != nil {
		t.Error("it works in the first checkout before its work in the second has ended")
	}
	<-second.Done
	s.Collect()
	s.Serve(t.Context(), []string{a.Root, b.Root})
	if s.Works[a.Root] == nil || s.Works[b.Root] != nil {
		t.Errorf("it works for %v", s.Works)
	}
	if want := b.Root + ": the service works for this factory in " + a.Root; strings.Count(log.String(), want) != 1 {
		t.Errorf("it says:\n%s", log)
	}
	lacks, fix := factory.Given(b.Root)
	hosttest.Holds(t, lacks, a.Root)
	if fix != "satelle service drop "+a.Root {
		t.Errorf("the fix is %s", fix)
	}
	first := s.Works[a.Root]
	s.Serve(t.Context(), []string{b.Root})
	if s.Works[b.Root] != nil {
		t.Error("it works in the second checkout before its work in the dropped first has ended")
	}
	<-first.Done
	s.Collect()
	s.Serve(t.Context(), []string{b.Root})
	if s.Works[b.Root] == nil || len(s.Works) != 1 {
		t.Errorf("after the first was dropped it works for %v", s.Works)
	}
}

func TestWhileTheProgramChangesNoFactoryIsStarted(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	a, b := hosttest.NewSmall(t), hosttest.NewSmall(t)
	for _, w := range []*hosttest.Trial{a, b} {
		w.ApplyNow()
		_, err := factory.Give(w.Root)
		hosttest.Must(t, err)
	}
	s, err := host.NewService("2.9.1", "satelle 2.9.1", &factory.Opener{Form: "satelle 2.9.1", Runs: "satelle 2.9.1"}, func(string) {})
	hosttest.Must(t, err)
	t.Cleanup(s.End)
	hosttest.Must(t, s.Path.Learn(t.Context()))
	program := filepath.Join(t.TempDir(), "satelle")
	hosttest.Write(t, program, "#!/bin/sh\necho satelle 2.9.1\n")
	hosttest.Must(t, os.Chmod(program, 0o755))
	s.Watch, err = host.Watching(program)
	hosttest.Must(t, err)
	hosttest.Write(t, program, "#!/bin/sh\necho satelle 2.9.2 is here\n")
	ended := &host.Working{Stop: func() {}, Done: make(chan struct{}), Err: lead.Replaced{Program: program}}
	close(ended.Done)
	busy := &host.Working{Done: make(chan struct{})}
	busy.Stop = sync.OnceFunc(func() { close(busy.Done) })
	busy.Ready.Store(true)
	s.Works = map[string]*host.Working{a.Root: ended, "another": busy}
	for range 2 {
		if s.Round(t.Context()) {
			t.Fatal("the service goes on as the new program while a factory works")
		}
		if len(s.Works) != 1 || s.Works["another"] != busy {
			t.Fatalf("a factory was started while the program changes: %v", s.Works)
		}
	}
	busy.Stop()
	if !s.Round(t.Context()) || len(s.Works) != 0 {
		t.Errorf("the service does not go on as the new program when all have ended: %v", s.Works)
	}
}

func TestAChangeThatIsTakenBackIsTakenBackInEveryFactory(t *testing.T) {
	testutil.Beside(t)
	for name, spoil := range map[string]func(t *testing.T, program string){
		"gone":         func(t *testing.T, program string) { hosttest.Must(t, os.Remove(program)) },
		"as it was":    func(t *testing.T, program string) { hosttest.Must(t, os.Rename(program+".kept", program)) },
		"does not run": func(t *testing.T, program string) { hosttest.Write(t, program, "#!/bin/sh\nexit 1\n") },
	} {
		t.Run(name, func(t *testing.T) {
			testutil.Beside(t)
			busy, idle := hosttest.NewSmall(t), hosttest.NewSmall(t)
			open := filepath.Join(t.TempDir(), "open")
			busy.Holds(open)
			hosttest.Git(t, busy.Root, "commit", "--quiet", "--all", "-m", "Hold")
			program := filepath.Join(t.TempDir(), "satelle")
			hosttest.Write(t, program, "the program that runs")
			hosttest.Must(t, os.Link(program, program+".kept"))
			hosttest.Write(t, program+".next", "#!/bin/sh\necho satelle 2.9.2\n")
			hosttest.Must(t, os.Chmod(program+".next", 0o755))
			watch, err := host.Watching(program)
			hosttest.Must(t, err)
			s := &host.Service{Works: map[string]*host.Working{}, Watch: watch}
			r := map[*hosttest.Trial]*hosttest.Replaceable{}
			for _, w := range []*hosttest.Trial{busy, idle} {
				w.ApplyNow()
				w.CheckPasses()
				work := &host.Working{Done: make(chan struct{})}
				s.Works[w.Root] = work
				w.Lent = s.Lend(work)
				one := &hosttest.Replaceable{T: t}
				ctx, cancel := context.WithCancel(context.Background())
				one.Shift, err = w.Shift(ctx, program, "satelle 2.9.1", factory.Once(func(what string) { one.Said.Write([]byte(what + "\n")) }))
				hosttest.Must(t, err)
				r[w] = one
				go func() { defer close(work.Done); work.Err = one.Run(ctx) }()
				t.Cleanup(func() { cancel(); <-work.Done })
			}
			raise := func(w *hosttest.Trial, id string) {
				hosttest.Must(t, w.Book.Create(id, engine.Created{Title: id, Repository: "child"}, hosttest.Ann))
			}
			ended := func(w *hosttest.Trial, id string) func() bool {
				return func() bool { it, err := w.Item(id); return err == nil && it.Ended }
			}
			raise(busy, "sto_1")
			r[busy].UntilDone("one factory works", func() bool { return busy.Counts("sto_1")[engine.OpStarted] == 1 })
			hosttest.Must(t, os.Rename(program+".next", program))
			for w, one := range r {
				one.UntilDone("it waits", func() bool { return w.Ends.Load() })
			}
			r[idle].UntilDone("the idle one is ready", func() bool { return s.Works[idle.Root].Ready.Load() })
			spoil(t, program)
			for w, one := range r {
				one.UntilDone("it takes the change back", func() bool { return !w.Ends.Load() })
			}
			hosttest.Write(t, open, "")
			raise(idle, "sto_2")
			raise(busy, "sto_3")
			r[idle].UntilDone("the idle one works again", ended(idle, "sto_2"))
			r[busy].UntilDone("the busy one goes on", func() bool { return ended(busy, "sto_1")() && ended(busy, "sto_3")() })
			if n := busy.Counts("sto_1"); n[engine.OpStarted] != 1 || n[engine.OpLapsed] != 0 {
				t.Errorf("the record of the work under way is %v", n)
			}
		})
	}
}

func TestWhatAFactoryOfTheServiceHandedOverIsNeverLeftAlone(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	for name, c := range map[string]struct {
		then   func(s *host.Service, program string)
		lapsed int
	}{
		"the program breaks": {func(s *host.Service, program string) {
			hosttest.Write(t, program, "#!/bin/sh\nexit 1\n")
			s.Round(t.Context())
		}, 0},
		"it is taken from the service": {func(s *host.Service, _ string) {
			roots, err := factory.Factories()
			hosttest.Must(t, err)
			hosttest.Must(t, factory.Drop(roots[0]))
			s.Works["another"].Stop()
			if !s.Round(t.Context()) {
				t.Error("the service does not go on as the new program")
			}
		}, 1},
		"a signal": {func(s *host.Service, _ string) { s.End() }, 1},
		"another factory has more to do": {func(s *host.Service, _ string) {
			another := s.Works["another"]
			another.Ready.Store(false)
			stop := another.Stop
			another.Stop = func() {}
			if s.Round(t.Context()) {
				t.Error("the service does not wait for the other factory")
			}
			another.Stop = stop
		}, 0},
		"the program takes nothing over": {func(s *host.Service, program string) {
			hosttest.Write(t, program, "#!/bin/sh\ntest \"$*\" = version && echo satelle 2.9.2\n")
			s.Works["another"].Stop()
			if s.Round(t.Context()) {
				t.Error("the service hands its work to a program that does not take it")
			}
		}, 0},
		"it cannot be begun again": {func(s *host.Service, program string) {
			roots, err := factory.Factories()
			hosttest.Must(t, err)
			left := s.Handed[roots[0]]
			hosttest.Must(t, os.Mkdir(left.Runtime("serve.json.part"), 0o755))
			hosttest.Write(t, program, "#!/bin/sh\nexit 1\n")
			s.Round(t.Context())
			<-s.Works[roots[0]].Done
			s.Round(t.Context())
			if len(s.Handed) != 0 || len(left.Share.Lent) != 0 {
				t.Errorf("%d pipes are left", len(left.Share.Lent))
			}
		}, 1},
	} {
		t.Run(name, func(t *testing.T) {
			stage := t.TempDir()
			w := hosttest.NewSmall(t)
			hosttest.Write(t, filepath.Join(w.Root, factory.Folder, "scripts", "small"), fmt.Sprintf("#!/bin/sh\necho $$ >> %[1]s/pids\nwhile [ ! -e %[1]s/open ]; do sleep 0.05; done\necho it is so\n", stage))
			hosttest.Git(t, w.Root, "commit", "--quiet", "--all", "-m", "Hold")
			w.ApplyNow()
			_, err := factory.Give(w.Root)
			hosttest.Must(t, err)
			t.Cleanup(func() { factory.SetFactories(func([]string) ([]string, error) { return nil, nil }) })
			m := &hosttest.Member{Trial: w, Stop: func() {}}
			s, err := host.NewService("2.9.1", "satelle 2.9.1", &factory.Opener{Form: "satelle 2.9.1", Runs: "satelle 2.9.1"}, func(what string) { m.Said.Write([]byte(what + "\n")) })
			hosttest.Must(t, err)
			t.Cleanup(s.End)
			program := filepath.Join(t.TempDir(), "satelle")
			hosttest.Write(t, program, "the program that runs")
			s.Watch, err = host.Watching(program)
			hosttest.Must(t, err)
			s.Round(t.Context())
			raised := engine.Created{Title: "a", Repository: "child"}
			hosttest.Must(t, w.Book.Create("sto_1", raised, hosttest.Ann))
			m.Until("the step is at work", func() bool { return factory.Exists(filepath.Join(stage, "pids")) })
			another := &host.Working{Done: make(chan struct{})}
			another.Stop = sync.OnceFunc(func() { close(another.Done) })
			another.Ready.Store(true)
			s.Mu.Lock()
			s.Works["another"] = another
			s.Mu.Unlock()
			hosttest.Write(t, program+".next", hosttest.Takes)
			hosttest.Must(t, os.Chmod(program+".next", 0o755))
			hosttest.Must(t, os.Rename(program+".next", program))
			m.Until("the factory has handed over", s.Works[w.Root].Over)
			if s.Round(t.Context()) || s.Handed[w.Root] == nil || !factory.Exists(w.Runtime(factory.HandedFile)) {
				t.Fatalf("nothing is handed over, or the service does not wait for the other factory\n%s", m.Said.String())
			}
			c.then(s, program)
			pid := 0
			fmt.Sscan(hosttest.Read(t, stage, "pids"), &pid)
			counts := func() map[string]int { hosttest.Must(t, w.Book.Follow()); return w.Counts("sto_1") }
			if c.lapsed == 0 {
				m.Until("the factory goes on", func() bool { return !factory.Exists(w.Runtime(factory.HandedFile)) })
				if hosttest.Dead(pid) {
					t.Error("the script was ended")
				}
				hosttest.Write(t, filepath.Join(stage, "open"), "")
				m.Until("the story ends", func() bool { return counts()[engine.OpFinished] == 1 })
			} else {
				m.NothingIsLeft(pid)
			}
			if n := counts(); n[engine.OpStarted] != 1 || n[engine.OpLapsed] != c.lapsed || n[engine.OpFinished] != 1-c.lapsed {
				t.Errorf("the record is %v\n%s", n, m.Said.String())
			}
		})
	}
}
