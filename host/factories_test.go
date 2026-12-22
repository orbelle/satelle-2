package host

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud/cloudtest"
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

func TestAC2AJoinedOrGivenFactoryIsListedOnceAndASecondCheckoutIsRefused(t *testing.T) {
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

func TestAC2AFactoryWithNoEventIsListedByItsPath(t *testing.T) {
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

func TestAC2OfTwoCheckoutsThatBecomeOneFactoryOnlyTheFirstIsWorkedFor(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	a := newSmall(t)
	b := a.clone()
	for _, w := range []*trial{a, b} {
		_, err := Give(w.Root)
		must(t, err)
	}
	log := &cloudtest.Log{}
	s, err := newService("satelle 2.9.1", func(what string) { log.Write([]byte(what + "\n")) })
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
	for end := time.Now().Add(patience); !strings.Contains(log.String(), b.Root+": the service works for this factory\n"); time.Sleep(20 * time.Millisecond) {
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
}

func TestAC6WhileTheProgramChangesNoFactoryIsStarted(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("SHELL", "/bin/sh")
	a, b := newSmall(t), newSmall(t)
	for _, w := range []*trial{a, b} {
		w.apply()
		_, err := Give(w.Root)
		must(t, err)
	}
	s, err := newService("satelle 2.9.1", func(string) {})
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
