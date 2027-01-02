package share_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/hosttest"
	"github.com/orbelle/satelle/v2/host/share"
	"github.com/orbelle/satelle/v2/internal/testutil"
)

func TestAResultWhoseFilesCannotBeSentDoesNotCount(t *testing.T) {
	testutil.Beside(t)
	w := hosttest.NewSmall(t)
	w.ApplyNow()
	w.Published()
	bare := hosttest.Git(t, w.Root, "remote", "get-url", "origin")
	p := w.Story("sto_1", "")
	paper, more := filepath.Join(p.Dir, "paper"), filepath.Join(p.Dir, "more")
	hosttest.Write(t, paper, "old\n")
	old := w.Recorded("sto_1")
	w.RevisionOf("sto_1")
	a := engine.Action{Item: "sto_1", Step: "first", Kind: engine.KindCommand, Worker: factory.Worker, Revision: old}
	hosttest.Write(t, paper, "new\n")
	hosttest.Write(t, more, "more\n")
	made := w.RevisionOf("sto_1")
	hosttest.Git(t, w.Root, "remote", "set-url", "origin", bare+".away")
	r := w.Safe(t.Context(), a, engine.Report{Verdict: engine.Passed}, time.Now().Add(-factory.Stubborn))
	if r.Verdict != engine.Cannot || !strings.Contains(r.Lost, bare+".away") || r.Now != nil {
		t.Errorf("files that are only here count: %+v", r)
	}
	if got := hosttest.Read(t, p.Dir, "paper"); got != "old\n" || factory.Exists(more) {
		t.Errorf("the folder is not as it was before the step: %q", got)
	}
	if got := p.Ref(t.Context(), p.Left(made.ID)); got != made.ID {
		t.Errorf("what the step made is kept as %q", got)
	}
	hosttest.Git(t, w.Root, "remote", "set-url", "origin", bare)
	r = share.Spread{F: w.Factory.Factory.Factory, Local: w.Runner(func(context.Context, engine.Action) (engine.Report, error) {
		hosttest.Write(t, paper, "new\n")
		return engine.Report{Verdict: engine.Passed}, os.WriteFile(more, []byte("more\n"), 0o644)
	})}.Run(t.Context(), a)
	if r.Verdict != engine.Passed || r.Now == nil || r.Now.ID != made.ID {
		t.Fatalf("with the remote there the result is %+v", r)
	}
	if got := hosttest.Git(t, bare, "rev-parse", factory.Shared("sto_1", made.ID)+"^{tree}"); got != made.ID {
		t.Errorf("the git remote holds %s and not %s", got, made.ID)
	}
	hosttest.Git(t, w.Root, "fetch", "--quiet", "origin")
	hosttest.Git(t, w.Root, "fsck", "--connectivity-only")
}

func TestAnOrchestratorThatComesBackGoesOnFromTheFilesOfTheLedger(t *testing.T) {
	testutil.Beside(t)
	s := hosttest.NewSite(t, cloudtest.Migrated(t))
	const waits = "echo at >> $stage/two\nwhile [ ! -e $stage/open-two ]; do sleep 0.1; done\n"
	fl := s.Fleet(2, "", map[string]string{
		"small.toml": "name = \"small\"\nstart = \"first\"\n[steps.first]\ncommand = \"one\"\npass = \"second\"\n[steps.second]\ncommand = \"two\"\npass = \"third\"\n[steps.third]\ncommand = \"three\"\npass = \"last\"\n[steps.last]\nend = true\n",
	}, map[string]string{
		"one":   "echo one > paper\n",
		"two":   waits + "echo two >> paper\n",
		"three": "echo at >> $stage/three\nwhile [ ! -e $stage/open-three ]; do sleep 0.1; done\ntest \"$(cat paper)\" = \"$(printf 'one\\ntwo')\"\ntest ! -e unfinished\n",
	})
	bare := fl.Remote()
	main := hosttest.Git(t, bare, "rev-parse", "refs/heads/main")
	a, b := fl.Hosts[0], fl.Hosts[1]
	fl.Ready()
	hosttest.Must(t, a.Book.Create("sto_1", engine.Created{Title: "one"}, hosttest.Ann))
	a.Until("the second step waits", func() bool { return factory.Exists(filepath.Join(fl.Folder, "two")) })
	a.SentAll()
	a.Stop()
	hosttest.Write(t, filepath.Join(a.WorkDir("sto_1"), "unfinished"), "x\n")
	hosttest.Write(t, filepath.Join(fl.Folder, "open-two"), "")
	b.Until("the other machine is at the third step", func() bool { return factory.Exists(filepath.Join(fl.Folder, "three")) })
	b.SentAll()
	b.Stop()
	branches := func(of string) string { return hosttest.Git(t, of, "for-each-ref", "refs/heads/satelle/") }
	if of, child := branches(bare), branches(fl.Bare); !strings.Contains(of, "satelle/sto_1.") || child != "" {
		t.Errorf("the remote of the factory has %q, and the one of the repository %q", of, child)
	}
	a.ServeNow()
	hosttest.Write(t, filepath.Join(fl.Folder, "open-three"), "")
	a.Until("the item ends", func() bool { return a.Ended("sto_1") })
	for step, who := range map[string]string{"second": "host 2", "third": "host 1"} {
		if done := a.Finished("sto_1", step); len(done) != 1 || done[0].Verdict != engine.Passed || a.LastOn("sto_1", step) != who {
			t.Errorf("%s was done on %s with %+v", step, a.LastOn("sto_1", step), done)
		}
	}
	if got := hosttest.Git(t, bare, "rev-parse", "refs/heads/main"); got != main {
		t.Errorf("main of the factory moved to %s", got)
	}
}

func TestServeTakesTheFilesOfAnEndedItemFromTheRemoteAndLeavesThoseOfAnOpenOne(t *testing.T) {
	testutil.Beside(t)
	w := hosttest.NewSmall(t)
	stage := t.TempDir()
	w.Put(map[string]string{
		"workflows/small.toml": "name = \"small\"\nstart = \"first\"\n[steps.first]\ncommand = \"small\"\npass = \"second\"\n[steps.second]\ncommand = \"more\"\npass = \"last\"\n[steps.last]\nend = true\n",
		"scripts/small":        "#!/bin/sh\necho $SATELLE_ITEM > paper\n",
		"scripts/more":         "#!/bin/sh\nwhile [ ! -e " + stage + "/open-$SATELLE_ITEM ]; do sleep 0.1; done\necho more >> paper\n",
	})
	w.ApplyNow()
	w.Published()
	bare := hosttest.Git(t, w.Root, "remote", "get-url", "origin")
	m := &hosttest.Member{Trial: w, Line: "2.0.0"}
	there := func(id string) bool {
		return hosttest.Git(t, bare, "for-each-ref", "refs/heads/satelle/"+id+".*") != ""
	}
	m.ServeNow()
	for _, id := range []string{"sto_1", "sto_2"} {
		hosttest.Must(t, w.Book.Create(id, engine.Created{Title: id}, hosttest.Ann))
		m.Until("the files of "+id+" are at the remote", func() bool { return there(id) })
	}
	hosttest.Write(t, filepath.Join(stage, "open-sto_1"), "")
	m.Until("the first item ends", func() bool { return m.Ended("sto_1") })
	m.Stop()
	m.ServeNow()
	m.Until("the files of the ended item leave the remote", func() bool { return !there("sto_1") })
	if !there("sto_2") {
		t.Error("the files of the open item left the remote too")
	}
	m.Until("the folder of the ended item is removed", func() bool { return !factory.Exists(w.WorkDir("sto_1")) })
	if !factory.Exists(w.WorkDir("sto_2")) {
		t.Error("the folder of the open item is gone too")
	}
}

func TestFilesThatAreSentAndFetchedSeveralTimesAtOnceArrive(t *testing.T) {
	testutil.Beside(t)
	hosttest.Virtually(t, func(t *testing.T) {
		w := hosttest.NewSmall(t)
		w.Published()
		c := w.Clone()
		w.ApplyNow()
		c.ApplyNow()
		hosttest.Git(t, c.Root, "remote", "set-url", "origin", hosttest.Git(t, w.Root, "remote", "get-url", "origin"))
		p, to := w.Story("sto_1", ""), c.Story("sto_1", "")
		hosttest.Write(t, filepath.Join(p.Dir, "paper"), "made\n")
		files := w.RevisionOf("sto_1").ID
		hosttest.Must(t, w.SendFiles(t.Context(), p, files))
		var all sync.WaitGroup
		for range 8 {
			for what, does := range map[string]func() error{
				"sent":    func() error { return w.SendFiles(t.Context(), p, files) },
				"fetched": func() error { return c.FetchFiles(t.Context(), to, files) },
			} {
				all.Go(func() {
					if err := does(); err != nil {
						t.Errorf("the files are not %s: %v", what, err)
					}
				})
			}
		}
		all.Wait()
		hosttest.Must(t, c.HasWork(t.Context(), to, files))
		for _, at := range []string{w.Root, p.GitDir, c.Root, to.GitDir} {
			if left := hosttest.Git(t, at, "for-each-ref", "refs/satelle/files/"); left != "" {
				t.Errorf("%s still has %s", at, left)
			}
		}
	})
}

func TestAnItemWithoutCommitsThatComesBackHasItsFiles(t *testing.T) {
	testutil.Beside(t)
	w := hosttest.NewSmall(t)
	w.Put(map[string]string{"workflows/small.toml": hosttest.Looks + "command = \"small\"\n"})
	w.Published()
	bare := hosttest.Git(t, w.Root, "remote", "get-url", "origin")
	p := w.Story("sto_1", "")
	paper, tool := filepath.Join(p.Dir, "parts/paper"), filepath.Join(p.Dir, "tool")
	hosttest.Write(t, paper, "written\n")
	hosttest.Write(t, tool, "#!/bin/sh\n")
	hosttest.Must(t, os.Chmod(tool, 0o755))
	made := w.Recorded("sto_1")
	has := func(when string) {
		t.Helper()
		if missing := w.FilesMissing(t.Context(), []string{"sto_1"}); len(missing) != 0 {
			t.Errorf("%s this machine says that it lacks the files", when)
		}
		if got := w.RevisionOf("sto_1"); got.ID != made.ID {
			t.Errorf("%s it is at %s and not at %s", when, got.ID, made.ID)
		}
		about, err := os.Stat(tool)
		hosttest.Must(t, err)
		if hosttest.Read(t, p.Dir, "parts/paper") != "written\n" || about.Mode().Perm()&0o100 == 0 {
			t.Errorf("%s the files are not the same", when)
		}
	}
	hosttest.Must(t, w.SendFiles(t.Context(), p, made.ID))
	hosttest.Must(t, w.Book.Move("sto_1", "dropped", "", "not wanted", hosttest.Ann))
	hosttest.Must(t, w.SweepFiles(t.Context()))
	if left := hosttest.Git(t, bare, "for-each-ref", "refs/heads/satelle/"); left != "" {
		t.Fatalf("the remote still holds %s", left)
	}
	w.Tidy(t.Context(), func(s string) { t.Error(s) })
	if factory.Exists(p.Dir) {
		t.Fatal("the folder stays")
	}
	hosttest.Must(t, w.Book.Move("sto_1", "first", "", "wanted", hosttest.Ann))
	has("once it goes on")
	hosttest.Must(t, os.Remove(p.Dir+".ready"))
	hosttest.Must(t, os.Remove(tool))
	hosttest.Write(t, filepath.Join(p.GitDir, "index.lock"), "")
	has("after a making that was cut off")
}
