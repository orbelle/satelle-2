package host

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/ledger"
)

func TestAResultWhoseFilesCannotBeSentDoesNotCount(t *testing.T) {
	t.Parallel()
	w := newSmall(t)
	w.apply()
	w.published()
	bare := git(t, w.Root, "remote", "get-url", "origin")
	p := w.story("sto_1", "")
	paper, more := filepath.Join(p.dir, "paper"), filepath.Join(p.dir, "more")
	write(t, paper, "old\n")
	old := w.recorded("sto_1")
	w.revision("sto_1")
	a := engine.Action{Item: "sto_1", Step: "first", Kind: engine.KindCommand, Worker: worker, Revision: old}
	write(t, paper, "new\n")
	write(t, more, "more\n")
	made := w.revision("sto_1")
	git(t, w.Root, "remote", "set-url", "origin", bare+".away")
	r := w.safe(t.Context(), a, engine.Report{Verdict: engine.Passed}, time.Now().Add(-stubborn))
	if r.Verdict != engine.Cannot || !strings.Contains(r.Lost, bare+".away") || r.Now != nil {
		t.Errorf("files that are only here count: %+v", r)
	}
	if got := read(t, p.dir, "paper"); got != "old\n" || exists(more) {
		t.Errorf("the folder is not as it was before the step: %q", got)
	}
	if got := p.ref(t.Context(), p.left(made.ID)); got != made.ID {
		t.Errorf("what the step made is kept as %q", got)
	}
	git(t, w.Root, "remote", "set-url", "origin", bare)
	r = spread{w.Factory, w.runner(func(context.Context, engine.Action) (engine.Report, error) {
		write(t, paper, "new\n")
		return engine.Report{Verdict: engine.Passed}, os.WriteFile(more, []byte("more\n"), 0o644)
	})}.Run(t.Context(), a)
	if r.Verdict != engine.Passed || r.Now == nil || r.Now.ID != made.ID {
		t.Fatalf("with the remote there the result is %+v", r)
	}
	if got := git(t, bare, "rev-parse", shared("sto_1", made.ID)+"^{tree}"); got != made.ID {
		t.Errorf("the git remote holds %s and not %s", got, made.ID)
	}
	git(t, w.Root, "fetch", "--quiet", "origin")
	git(t, w.Root, "fsck", "--connectivity-only")
}

func TestAnOrchestratorThatComesBackGoesOnFromTheFilesOfTheLedger(t *testing.T) {
	t.Parallel()
	s := newSite(t, cloudtest.Migrated(t))
	const waits = "echo at >> $stage/two\nwhile [ ! -e $stage/open-two ]; do sleep 0.1; done\n"
	fl := s.fleet(2, "", map[string]string{
		"small.toml": "name = \"small\"\nstart = \"first\"\n[steps.first]\ncommand = \"one\"\npass = \"second\"\n[steps.second]\ncommand = \"two\"\npass = \"third\"\n[steps.third]\ncommand = \"three\"\npass = \"last\"\n[steps.last]\nend = true\n",
	}, map[string]string{
		"one":   "echo one > paper\n",
		"two":   waits + "echo two >> paper\n",
		"three": "echo at >> $stage/three\nwhile [ ! -e $stage/open-three ]; do sleep 0.1; done\ntest \"$(cat paper)\" = \"$(printf 'one\\ntwo')\"\ntest ! -e unfinished\n",
	})
	bare := fl.remote()
	main := git(t, bare, "rev-parse", "refs/heads/main")
	a, b := fl.hosts[0], fl.hosts[1]
	fl.ready()
	must(t, a.Book.Create("sto_1", engine.Created{Title: "one"}, ann))
	a.until("the second step waits", func() bool { return exists(filepath.Join(fl.stage, "two")) })
	a.sentAll()
	a.stop()
	write(t, filepath.Join(a.workDir("sto_1"), "unfinished"), "x\n")
	write(t, filepath.Join(fl.stage, "open-two"), "")
	b.until("the other machine is at the third step", func() bool { return exists(filepath.Join(fl.stage, "three")) })
	b.sentAll()
	b.stop()
	branches := func(of string) string { return git(t, of, "for-each-ref", "refs/heads/satelle/") }
	if of, child := branches(bare), branches(fl.bare); !strings.Contains(of, "satelle/sto_1.") || child != "" {
		t.Errorf("the remote of the factory has %q, and the one of the repository %q", of, child)
	}
	a.serve()
	write(t, filepath.Join(fl.stage, "open-three"), "")
	a.until("the item ends", func() bool { return a.ended("sto_1") })
	for step, who := range map[string]string{"second": "host 2", "third": "host 1"} {
		if done := a.finished("sto_1", step); len(done) != 1 || done[0].Verdict != engine.Passed || a.lastOn("sto_1", step) != who {
			t.Errorf("%s was done on %s with %+v", step, a.lastOn("sto_1", step), done)
		}
	}
	if got := git(t, bare, "rev-parse", "refs/heads/main"); got != main {
		t.Errorf("main of the factory moved to %s", got)
	}
}

func TestServeTakesTheFilesOfAnEndedItemFromTheRemoteAndLeavesThoseOfAnOpenOne(t *testing.T) {
	t.Parallel()
	w := newSmall(t)
	stage := t.TempDir()
	w.put(map[string]string{
		"workflows/small.toml": "name = \"small\"\nstart = \"first\"\n[steps.first]\ncommand = \"small\"\npass = \"second\"\n[steps.second]\ncommand = \"more\"\npass = \"last\"\n[steps.last]\nend = true\n",
		"scripts/small":        "#!/bin/sh\necho $SATELLE_ITEM > paper\n",
		"scripts/more":         "#!/bin/sh\nwhile [ ! -e " + stage + "/open-$SATELLE_ITEM ]; do sleep 0.1; done\necho more >> paper\n",
	})
	w.apply()
	w.published()
	bare := git(t, w.Root, "remote", "get-url", "origin")
	m := &member{trial: w, line: "2.0.0"}
	there := func(id string) bool { return git(t, bare, "for-each-ref", "refs/heads/satelle/"+id+".*") != "" }
	m.serve()
	for _, id := range []string{"sto_1", "sto_2"} {
		must(t, w.Book.Create(id, engine.Created{Title: id}, ann))
		m.until("the files of "+id+" are at the remote", func() bool { return there(id) })
	}
	write(t, filepath.Join(stage, "open-sto_1"), "")
	m.until("the first item ends", func() bool { return m.ended("sto_1") })
	m.stop()
	m.serve()
	m.until("the files of the ended item leave the remote", func() bool { return !there("sto_1") })
	if !there("sto_2") {
		t.Error("the files of the open item left the remote too")
	}
	m.until("the folder of the ended item is removed", func() bool { return !exists(w.workDir("sto_1")) })
	if !exists(w.workDir("sto_2")) {
		t.Error("the folder of the open item is gone too")
	}
}

func TestFilesThatAreSentAndFetchedSeveralTimesAtOnceArrive(t *testing.T) {
	t.Parallel()
	w := newSmall(t)
	w.published()
	c := w.clone()
	w.apply()
	c.apply()
	git(t, c.Root, "remote", "set-url", "origin", git(t, w.Root, "remote", "get-url", "origin"))
	p, to := w.story("sto_1", ""), c.story("sto_1", "")
	write(t, filepath.Join(p.dir, "paper"), "made\n")
	files := w.revision("sto_1").ID
	must(t, w.sendFiles(t.Context(), p, files))
	var all sync.WaitGroup
	for range 8 {
		for what, does := range map[string]func() error{
			"sent":    func() error { return w.sendFiles(t.Context(), p, files) },
			"fetched": func() error { return c.fetchFiles(t.Context(), to, files) },
		} {
			all.Go(func() {
				if err := does(); err != nil {
					t.Errorf("the files are not %s: %v", what, err)
				}
			})
		}
	}
	all.Wait()
	must(t, c.hasWork(t.Context(), to, files))
	for _, at := range []string{w.Root, p.gitDir, c.Root, to.gitDir} {
		if left := git(t, at, "for-each-ref", "refs/satelle/files/"); left != "" {
			t.Errorf("%s still has %s", at, left)
		}
	}
}

func (m *member) lastOn(id, step string) (who string) {
	m.t.Helper()
	for _, begun := range m.did(id, engine.OpStarted) {
		if begun.Step == step {
			who = begun.Worker
		}
	}
	return who
}

const resting = "name = \"small\"\nstart = \"wait\"\n[steps.wait]\n[steps.last]\nend = true\n[[route]]\nfrom = [\"wait\"]\nto = \"last\"\n"

func liesIn(t *testing.T, dir string) (names []string) {
	t.Helper()
	found, err := os.ReadDir(dir)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	for _, e := range found {
		names = append(names, e.Name())
	}
	return names
}

func TestAMachineThatBeginsToLeadMakesNoFolderForItemsAtRest(t *testing.T) {
	t.Parallel()
	s := newSite(t, cloudtest.Migrated(t))
	w := newSmall(t)
	w.put(map[string]string{"workflows/small.toml": resting})
	w.published()
	bare := w.upstream("origin", "main")
	a, b := s.pairOf(w)
	git(t, b.Root, "remote", "set-url", "origin", git(t, a.Root, "remote", "get-url", "origin"))
	git(t, b.child, "remote", "set-url", "origin", bare)
	files := git(t, a.Root, "rev-parse", "HEAD:"+folder)
	kept, base := git(t, a.Root, "commit-tree", files, "-m", "files"), git(t, a.child, "rev-parse", "main")
	made := git(t, a.child, "commit-tree", base+"^{tree}", "-p", base, "-m", "made")
	const items = 60
	var ids, ofFiles, ofWork []string
	for i := range items {
		id, repository, r := fmt.Sprintf("sto_%d", i), "", engine.Revision{ID: files}
		if i%2 == 0 {
			repository, r = "child", engine.Revision{ID: made, Base: base}
		}
		must(t, a.Book.Create(id, engine.Created{Title: id, Repository: repository}, ann))
		if i >= items/6 {
			must(t, a.Book.Revise(id, r, ann))
			if i%2 == 0 {
				ofWork = append(ofWork, made+":"+shared(id, made))
			} else {
				ofFiles = append(ofFiles, kept+":"+shared(id, files))
			}
		}
		ids = append(ids, id)
	}
	git(t, a.Root, append([]string{"push", "--quiet", "origin"}, ofFiles...)...)
	git(t, a.child, append([]string{"push", "--quiet", "origin"}, ofWork...)...)
	a.serve()
	a.says("this machine is prime under number")
	a.sentAll()
	b.serve()
	b.until("it has the ledger", func() bool { it, err := b.item(ids[items-1]); return err == nil && it.Revision.ID != "" })
	a.stop()
	b.says("this machine is prime under number")
	b.until("the work of each item is known to be at the remote", func() bool {
		return !slices.ContainsFunc(ids, func(id string) bool {
			it, err := b.item(id)
			must(t, err)
			at, _ := b.got.Load(id)
			return it.Revision.ID == "" || at != it.Revision.ID
		})
	})
	if missing := b.filesMissing(t.Context(), ids); len(missing) != 0 {
		t.Errorf("it says that these lack their files: %v", missing)
	}
	for _, m := range []*member{a, b} {
		if work, stored := liesIn(t, m.runtime("work")), liesIn(t, m.runtime("files")); len(work)+len(stored) != 0 {
			t.Errorf("for items at which nothing runs there are %v and %v", work, stored)
		}
	}
}

func TestWhatOnlyThisMachineHoldsStaysWhenItsItemRests(t *testing.T) {
	t.Parallel()
	const id = "sto_1"
	type changed struct {
		*trial
		place
		now engine.Revision
	}
	aside := func(ref func(id string) string) func(c changed) []string {
		return func(c changed) []string {
			write(c.t, filepath.Join(c.dir, "aside"), "x\n")
			made := ""
			if c.hasCommits() {
				made = c.trial.commit(c.place, "aside")
				git(c.t, c.dir, "reset", "--quiet", "--hard", c.now.ID)
			} else {
				made = c.revision(id).ID
				must(c.t, os.Remove(filepath.Join(c.dir, "aside")))
			}
			_, err := c.place.git(c.t.Context(), "update-ref", ref(made), made)
			must(c.t, err)
			return []string{made}
		}
	}
	left := aside(func(made string) string { return place{id: id}.left(made) })
	stopped := aside(func(made string) string { return stoppedRef(id, "first", "seen", made) })
	unjudged := aside(func(made string) string { return unjudgedRef(id, "first", made) })
	uncommitted := func(c changed) []string {
		write(c.t, filepath.Join(c.dir, "more"), "x\n")
		return nil
	}
	nothing := func(changed) []string { return nil }
	for what, c := range map[string]struct {
		repository           string
		remote               bool
		change               func(changed) []string
		folder, stored, sent bool
	}{
		"a worktree with a file that is not committed": {"child", true, uncommitted, true, false, false},
		"a commit that the remote does not have":       {"child", true, nothing, false, false, false},
		"a commit without a remote":                    {"child", false, nothing, false, false, false},
		"a commit that a reset left":                   {"child", true, left, false, false, false},
		"a commit that a gate stopped":                 {"child", true, stopped, false, false, false},
		"a commit that nobody judged":                  {"child", true, unjudged, false, false, false},
		"files of which all is at the remote":          {"", true, nothing, false, false, true},
		"files that the remote does not have yet":      {"", true, nothing, false, false, false},
		"files with one that is not recorded":          {"", true, uncommitted, true, true, true},
		"files of which some were put aside":           {"", true, left, false, true, true},
		"files that a gate stopped":                    {"", true, stopped, false, true, true},
		"files that nobody judged":                     {"", true, unjudged, false, true, true},
		"files without a remote":                       {"", false, nothing, false, true, false},
		"files whose remote does not answer as they would": {"", true, func(c changed) []string {
			at := git(c.t, c.Root, "remote", "get-url", "origin")
			must(c.t, os.Rename(at, at+".away"))
			return nil
		}, false, true, true},
	} {
		t.Run(what, func(t *testing.T) {
			t.Parallel()
			w := newSmall(t)
			w.put(map[string]string{"workflows/small.toml": resting})
			w.apply()
			if c.remote {
				w.published()
				w.upstream("origin", "main")
			}
			p := w.story(id, c.repository)
			write(t, filepath.Join(p.dir, "paper"), "x\n")
			if c.repository != "" {
				w.commit(p, "paper")
			}
			now := w.recorded(id)
			w.revision(id)
			if c.sent {
				must(t, w.sendFiles(t.Context(), p, now.ID))
			}
			holds := append(c.change(changed{w, p, now}), now.ID)
			tell := once(func(string) {})
			w.tidy(t.Context(), tell)
			w.tidy(t.Context(), tell)
			if exists(p.dir) != c.folder {
				t.Errorf("its folder is there: %t", exists(p.dir))
			}
			if c.repository == "" && exists(p.gitDir) != c.stored {
				t.Errorf("its git folder is there: %t", exists(p.gitDir))
			}
			at := p.gitDir
			if c.repository != "" {
				at = w.child
			} else if !c.stored {
				at = git(t, w.Root, "remote", "get-url", "origin")
			}
			reached := git(t, at, "for-each-ref", "--format=%(objectname) %(tree)")
			for _, made := range holds {
				if !strings.Contains(reached, made) {
					t.Errorf("no ref in %s holds %s", at, made)
				}
			}
			if what == "files whose remote does not answer as they would" {
				return
			}
			_, err := w.made(t.Context(), id)
			must(t, err)
			if read(t, p.dir, "paper") != "x\n" || c.folder && !exists(filepath.Join(p.dir, "more")) {
				t.Error("its folder lacks a file when it is made again")
			}
		})
	}
}

func TestAnItemWhoseFilesCannotBeFetchedWaitsAndGoesOnByItself(t *testing.T) {
	t.Parallel()
	for what, does := range map[string]string{"a step": "command = \"small\"\n", "a gate": "gates = [\"seen\"]\n"} {
		t.Run(what, func(t *testing.T) {
			t.Parallel()
			const id = "sto_1"
			ran := filepath.Join(t.TempDir(), "ran")
			m := alone(t, map[string]string{
				"workflows/small.toml": "name = \"small\"\nstart = \"first\"\n[steps.first]\n" + does + "pass = \"last\"\n[steps.last]\nend = true\n",
				"workflows/rules.toml": "[[workflows.rule]]\nworkflow = \"small\"\n[gates.seen]\ncommand = \"small\"\n",
				"scripts/small":        "#!/bin/sh\ncat paper >> " + ran + "\n",
			})
			m.apply()
			m.published()
			bare := git(t, m.Root, "remote", "get-url", "origin")
			p := m.story(id, "")
			write(t, filepath.Join(p.dir, "paper"), "x\n")
			files := m.recorded(id).ID
			session := engine.Actor{Name: "session", Kind: ledger.KindAgent, Roles: []string{engine.Orchestrator}}
			must(t, m.Hold(id, "", time.Time{}, "it rests", session))
			m.serve()
			m.until("its check passes", func() bool { return m.checkNow().State == cloud.CheckPassed })
			m.until("nothing of it is on the machine", func() bool { return !exists(p.dir) && !exists(p.gitDir) && m.hasPushed(id, files) })
			must(t, os.Rename(bare, bare+".away"))
			must(t, m.Unhold(id, "go on", session))
			lapsed := func() (why string) {
				for _, e := range m.events0() {
					if e.Subject == id && e.Operation == engine.OpLapsed {
						why = e.Evidence
					}
				}
				return why
			}
			m.until("its run is given back", func() bool { return lapsed() != "" })
			if why := lapsed(); !strings.Contains(why, "the files of "+id+" at "+files+" cannot be fetched from the git remote origin") {
				t.Errorf("the reason is %s", why)
			}
			m.until("status says what it waits for", func() bool {
				now, err := m.Status(t.Context())
				must(t, err)
				if len(now.Actions) != 0 {
					t.Fatalf("a person is asked: %+v", now.Actions)
				}
				return len(now.Waits) == 1 && strings.Contains(now.Waits[0].What, files[:12]) && strings.Contains(now.Waits[0].What, "remote")
			})
			if it, err := m.item(id); err != nil || exists(ran) || it.Step != "first" || len(it.Failures) != 0 {
				t.Errorf("it did not wait: %+v %v", it, err)
			}
			must(t, os.Rename(bare+".away", bare))
			m.gaveBack.Clear()
			m.until("the item ends", func() bool { return m.ended(id) })
			if got := read(t, filepath.Dir(ran), "ran"); got != "x\n" {
				t.Errorf("it ran with %q", got)
			}
		})
	}
}
