package host

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/engine"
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
	a.until("nothing of the item is left at the remote", func() bool {
		a.sweepFiles(t.Context())
		return branches(bare) == ""
	})
	if got := git(t, bare, "rev-parse", "refs/heads/main"); got != main {
		t.Errorf("main of the factory moved to %s", got)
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
