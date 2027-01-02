package host

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/internal/testutil"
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
	virtually(t, func(t *testing.T) {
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
	})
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

func TestNothingThatCarriedFilesStaysWhenAnotherGitHoldsTheRefsForLong(t *testing.T) {
	t.Parallel()
	w := newSmall(t)
	w.published()
	w.apply()
	p := w.story("sto_1", "")
	write(t, filepath.Join(p.dir, "paper"), "made\n")
	files := w.revision("sto_1").ID
	git(t, w.Root, "config", "core.packedRefsTimeout", "0")
	held := filepath.Join(w.Root, ".git", "packed-refs.lock")
	write(t, held, "")
	ended := make(chan error, 1)
	go func() { ended <- w.sendFiles(t.Context(), p, files) }()
	removes := func() bool {
		locks, err := filepath.Glob(filepath.Join(w.Root, ".git", "refs", "satelle", "files", "sto_1", "*.lock"))
		must(t, err)
		return slices.ContainsFunc(locks, func(lock string) bool { return exists(strings.TrimSuffix(lock, ".lock")) })
	}
	testutil.Until(t, time.Millisecond, "what carried the files is being removed", func() bool { return removes() || len(ended) == 1 }, nil)
	if out, err := exec.Command("git", "-C", w.Root, "-c", "core.packedRefsTimeout=1000", "pack-refs").CombinedOutput(); err == nil || !strings.Contains(string(out), "packed-refs.lock") {
		t.Fatalf("a git that waits a second for the refs did not give up: %v %s", err, out)
	}
	if len(ended) == 1 || !removes() {
		t.Error("what carried the files is not waited for while another git holds the refs")
	}
	must(t, os.Remove(held))
	must(t, <-ended)
	if left := git(t, w.Root, "for-each-ref", "refs/satelle/files/"); left != "" {
		t.Errorf("the factory still has %s", left)
	}
}

const forgerRoles = "[can_run.roles]\norchestrator = []\nforger = [\"small\", \"wish\"]\n"

func (s *site) apart(files map[string]string, roles ...[]string) (all []*member) {
	s.t.Helper()
	w := newSmall(s.t)
	child := w.remote("")
	w.put(files)
	w.published()
	bare := git(s.t, w.Root, "remote", "get-url", "origin")
	for i, can := range append([][]string{{engine.Orchestrator}}, roles...) {
		of := w
		if i != 0 {
			of = w.clone()
			git(s.t, of.child, "remote", "set-url", "origin", child)
			git(s.t, of.Root, "remote", "set-url", "origin", bare)
		}
		m := s.member(of, false)
		_, err := m.Join(s.t.Context(), m.server, "")
		must(s.t, err)
		m.trial.starts(begun{CanRun: can})
		all = append(all, m)
	}
	return all
}

func (m *member) knowsOf(n int) {
	m.t.Helper()
	m.until(fmt.Sprintf("%d machines say what they can do", n), func() bool {
		return len(slices.DeleteFunc(slices.Clone(m.role.known()), func(h cloud.Host) bool {
			o, _ := offered(h)
			return !h.Serves || o.Check == nil || o.Check.State == cloud.CheckRuns
		})) == n
	})
}

func asAgent(does string) string {
	return "told=$(cat)\ncase \"$told\" in *\"\n- item: \"*|*\"\n- talk: \"*)\n" + does + ";;\nesac\n" +
		`echo '{"type":"result","subtype":"success","is_error":false,"structured_output":{"verdict":"passed","reason":"It is done."}}'` + "\n"
}

func modelled(name, model, family string) string {
	return fmt.Sprintf("[agents.%s]\nprogram = \"claude\"\nmodel = %q\nfamily = %q\nlimit = \"5m\"\n", name, model, family)
}

const aroundAnAgent = "name = \"small\"\nstart = \"first\"\n[steps.first]\ncommand = \"one\"\npass = \"second\"\n[steps.second]\nagent = \"coder\"\nskill = \"do\"\nwrites = [\"**\"]\ngates = [\"seen\"]\npass = \"third\"\n[steps.third]\ncommand = \"three\"\npass = \"last\"\n[steps.last]\nend = true\n"

func TestAnAgentElsewhereWorksOnTheFilesOfTheCommandBeforeAndTheNextOneHasItsFiles(t *testing.T) {
	t.Parallel()
	runsAs(t, "forges-between", asAgent("test \"$(cat paper)\" = one || exit 1\necho two >> paper\necho more > more\n"))
	runsAs(t, "judges-between", asAgent("test \"$(cat more)\" = more || exit 1\n"))
	s := newSite(t, cloudtest.Migrated(t))
	all := s.apart(map[string]string{
		"workflows/small.toml": aroundAnAgent, "skills/do.md": "Do it.\n", agentsFile: modelled("coder", "forges-between", "one") + modelled("judge", "judges-between", "two"),
		"workflows/rules.toml": strings.Replace(forgerRoles, ", \"wish\"", "", 1) + "[gates.seen]\nreview = \"do\"\nagents = [\"judge\"]\n" + onlyRule,
		"scripts/one":          "#!/bin/sh\necho one > paper\n",
		"scripts/three":        "#!/bin/sh\ntest \"$(cat paper more)\" = \"$(printf 'one\\ntwo\\nmore')\"\n",
	}, []string{"forger"})
	a, b := all[0], all[1]
	a.serve()
	a.says("this machine is prime under number")
	must(t, a.Book.Create("sto_1", engine.Created{Title: "one"}, ann))
	a.waits("sto_1", "waits for a machine that can run forger: the work of the step")
	a.agreesWithTheServer("while a session waits for a role", "waits")
	b.serve()
	a.until("the item ends", func() bool { return a.ended("sto_1") })
	for step, want := range map[string]string{"first": "host 1", "second": "host 2", "third": "host 1"} {
		if done := a.finished("sto_1", step); len(done) == 0 || slices.ContainsFunc(done, func(r engine.Result) bool { return r.Verdict != engine.Passed }) {
			t.Errorf("%s ended with %+v", step, done)
		}
		for _, begun := range a.did("sto_1", engine.OpStarted) {
			if begun.Step == step && begun.Worker != want {
				t.Errorf("%s with gate %q was done on %s, and not on %s", step, begun.Gate, begun.Worker, want)
			}
		}
	}
}
