package host

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/engine"
)

const (
	looks = `name = "small"
start = "first"
[look]
gate = "wanted"
finished = 1
to = { keep = "first", stale = "dropped" }
[steps.first]
command = "small"
pass = "last"
[steps.last]
end = true
[steps.dropped]
end = true
[[route]]
from = ["*"]
to = "dropped"
[[route]]
from = ["dropped"]
to = "first"
[depends]
tag = "after"
met_by = ["last"]
[gates.wanted]
`
	reader = "[agents.reader]\nprogram = \"claude\"\nmodel = \"reader\"\nfamily = \"one\"\nlimit = \"5m\"\n"
)

func (m *member) aged(text string) (tip string) {
	m.t.Helper()
	must(m.t, m.Book.Create("sto_look", engine.Created{Title: "the old one", Text: text, Repository: "child", Tags: []string{"after:sto_never"}}, ann))
	must(m.t, m.Book.Create("sto_next", engine.Created{Title: "the next one", Repository: "child", Tags: []string{"after:sto_look"}}, ann))
	m.until("the worktree is made", func() bool {
		it, err := m.item("sto_look")
		return err == nil && it.Revision.ID != ""
	})
	write(m.t, filepath.Join(m.child, "since"), "made since\n")
	git(m.t, m.child, "add", "--all")
	git(m.t, m.child, "commit", "--quiet", "-m", "Since")
	must(m.t, m.Book.Create("sto_done", engine.Created{Title: "the done one", Repository: "child"}, ann))
	return git(m.t, m.child, "rev-parse", "HEAD")
}

func TestALookReadsTheCodeOfThatMoment(t *testing.T) {
	m := alone(t, map[string]string{"workflows/small.toml": looks + "review = \"do\"\nagents = [\"reader\"]\n", "skills/do.md": "Is it wanted?\n", agentsFile: reader})
	goOn := m.paused("sto_look")
	m.serveNext(takes)
	tip := m.aged("looks stale sto_done")
	m.atWork("sto_look")
	open := m.Book.Begun(func(a engine.Action) bool { return a.Item == "sto_look" })
	if len(open) != 1 || open[0].Code != tip || open[0].Look == nil {
		t.Fatalf("%+v", open)
	}
	dir := m.sessionDir(open[0].Session)
	if got := read(t, filepath.Join(dir, "checkout"), "since"); got != "made since\n" {
		t.Errorf("the checkout holds %q", got)
	}
	if got := read(t, filepath.Join(dir, "repositories", "child"), "since"); got != "made since\n" {
		t.Errorf("the folder of the repository holds %q", got)
	}
	if exists(filepath.Join(dir, "change")) || exists(filepath.Join(m.workDir("sto_look"), "since")) {
		t.Error("the look is given the change of the story, or its worktree has moved")
	}
	prompt := read(t, dir, "prompt.md")
	for _, want := range []string{
		"- judged against: " + tip + "\n",
		"- finished since it was raised or last looked at: sto_done, the done one; at step last\n",
		"- waits beside it: sto_next, the next one; at step first\n",
		"- waits for this story, and is named in the reason of an answer that ends it: sto_next, the next one; at step first\n",
		"- answer keep: the story stays at first\n", "- answer stale: the story ends at dropped\n",
	} {
		if !strings.Contains(prompt, want) {
			t.Errorf("the prompt has not %q:\n%s", want, prompt)
		}
	}
	if strings.Contains(prompt, "changed files") || strings.Contains(prompt, "the change:") {
		t.Errorf("the prompt describes the old revision:\n%s", prompt)
	}
	m.handsOver()
	m.serveNext(takes)
	goOn()
	m.until("the look has ended", func() bool { it, _ := m.item("sto_look"); return it.Look != nil })
	it, err := m.item("sto_look")
	must(t, err)
	if it.Step != "first" || it.Look.Verdict != engine.Cannot || !strings.Contains(it.Look.Reason, `answered "stale"`) || !strings.Contains(it.Look.Reason, "name sto_next") || it.Look.Commit != tip {
		t.Errorf("%s %+v", it.Step, it.Look)
	}
}

func TestAScriptReadsTheCodeOfThatMoment(t *testing.T) {
	script := "#!/bin/sh\nset -eu\ntest ! -e since\ngit show \"$SATELLE_CODE:since\" > /dev/null\nprintf 'stale\\n%s\\n' \"$SATELLE_FINISHED\" > \"$SATELLE_ANSWER\"\necho \"done by $SATELLE_FINISHED, and $SATELLE_DEPENDENTS goes on beside $SATELLE_BESIDE\"\n"
	m := alone(t, map[string]string{"workflows/small.toml": looks + "command = \"wanted\"\n", "scripts/wanted": script})
	m.serveNext(takes)
	tip := m.aged("")
	m.until("the look ends the story", func() bool { return m.ended("sto_look") })
	it, err := m.item("sto_look")
	must(t, err)
	if it.Step != "dropped" || it.Last.Reason != "done by sto_done, and sto_next goes on beside sto_next" || it.Look.Because[0] != "sto_done" || it.Look.Commit != tip {
		t.Errorf("%+v\n%+v", it.Last, it.Look)
	}
}

func TestAStoryThatComesBackHasItsWorktreeAndIsPublishedAgain(t *testing.T) {
	t.Parallel()
	w := newSmall(t)
	w.put(map[string]string{"workflows/small.toml": looks + "command = \"small\"\n"})
	bare := filepath.Join(t.TempDir(), "child.git")
	git(t, w.child, "clone", "--quiet", "--bare", w.child, bare)
	git(t, w.child, "remote", "add", "origin", bare)
	p := w.story("sto_1", "child")
	commit := w.commit(p, "work")
	must(t, w.Book.Revise("sto_1", w.revision("sto_1"), satelle))
	published := func(want bool) {
		t.Helper()
		w.swept = time.Time{}
		w.shareWork(t.Context(), func(s string) { t.Error(s) }, func(do func()) { do() })
		w.exchange(t.Context(), func(s string) { t.Error(s) })
		if got := strings.Contains(git(t, bare, "for-each-ref", "--format=%(objectname) %(refname)"), commit+" "+shared("sto_1", commit)); got != want {
			t.Fatalf("the commit is at the remote: %t", got)
		}
	}
	published(true)
	must(t, w.Book.Move("sto_1", "dropped", "", "not wanted", ann))
	published(false)
	w.tidy(t.Context(), func(s string) { t.Error(s) })
	if exists(p.dir) {
		t.Fatal("the worktree stays")
	}
	must(t, w.Book.Move("sto_1", "first", "", "wanted", ann))
	if got := w.revision("sto_1").ID; got != commit {
		t.Errorf("it is at %s and not at %s", got, commit)
	}
	if _, err := os.Stat(filepath.Join(p.dir, "work")); err != nil {
		t.Error(err)
	}
	published(true)
}

func TestALookByAnAgentIsDoneOnlyByAMachineWithARoleForItsGate(t *testing.T) {
	t.Parallel()
	runsAs(t, "reads-apart", "cat > /dev/null\nanswer=\ntest ! -e since || answer=',\"answer\":\"keep\",\"because\":[\"sto_done\"]'\n"+
		`echo '{"type":"result","subtype":"success","is_error":false,"structured_output":{"verdict":"passed","reason":"It is wanted."'"$answer"'}}'`+"\n")
	s := newSite(t, cloudtest.Migrated(t))
	all := s.apart(map[string]string{"workflows/small.toml": looks + "review = \"do\"\nagents = [\"reader\"]\n", "skills/do.md": "Is it wanted?\n", agentsFile: modelled("reader", "reads-apart", "one"),
		"workflows/rules.toml": "[can_run.roles]\norchestrator = [\"small\"]\njudge = [{ gate = \"wanted\" }]\n" + onlyRule}, []string{"judge"})
	a, judge := all[0], all[1]
	a.serve()
	a.says("this machine is prime under number")
	must(t, a.Book.Create("sto_look", engine.Created{Title: "the old one", Repository: "child", Tags: []string{"after:sto_never"}}, ann))
	a.until("the worktree is made", func() bool { it, err := a.item("sto_look"); return err == nil && it.Revision.ID != "" })
	write(t, filepath.Join(a.child, "since"), "made since\n")
	git(t, a.child, "add", "--all")
	git(t, a.child, "commit", "--quiet", "-m", "Since")
	git(t, a.child, "push", "--quiet", "origin", "main")
	must(t, a.Book.Create("sto_done", engine.Created{Title: "the done one", Repository: "child"}, ann))
	a.until("the other story ends", func() bool { return a.ended("sto_done") })
	a.waits("sto_look", "waits for a machine that can run judge: gate wanted")
	a.agreesWithTheServer("while a look waits for a role", "waits")
	judge.serve()
	a.until("the look has ended", func() bool { it, _ := a.item("sto_look"); return it.Look != nil })
	it, err := a.item("sto_look")
	must(t, err)
	if it.Look.Verdict != engine.Passed || it.Step != "first" || len(it.Look.Because) != 1 || it.Look.Because[0] != "sto_done" {
		t.Errorf("it is at %s after %+v", it.Step, it.Look)
	}
	for _, begun := range a.did("sto_look", engine.OpStarted) {
		if begun.Worker != "host 2" {
			t.Errorf("the look was done on %s", begun.Worker)
		}
	}
}

func TestAnItemWithoutCommitsThatComesBackHasItsFiles(t *testing.T) {
	t.Parallel()
	w := newSmall(t)
	w.put(map[string]string{"workflows/small.toml": looks + "command = \"small\"\n"})
	w.published()
	bare := git(t, w.Root, "remote", "get-url", "origin")
	p := w.story("sto_1", "")
	paper, tool := filepath.Join(p.dir, "parts/paper"), filepath.Join(p.dir, "tool")
	write(t, paper, "written\n")
	write(t, tool, "#!/bin/sh\n")
	must(t, os.Chmod(tool, 0o755))
	made := w.recorded("sto_1")
	has := func(when string) {
		t.Helper()
		if missing := w.filesMissing(t.Context(), []string{"sto_1"}); len(missing) != 0 {
			t.Errorf("%s this machine says that it lacks the files", when)
		}
		if got := w.revision("sto_1"); got.ID != made.ID {
			t.Errorf("%s it is at %s and not at %s", when, got.ID, made.ID)
		}
		about, err := os.Stat(tool)
		must(t, err)
		if read(t, p.dir, "parts/paper") != "written\n" || about.Mode().Perm()&0o100 == 0 {
			t.Errorf("%s the files are not the same", when)
		}
	}
	must(t, w.sendFiles(t.Context(), p, made.ID))
	must(t, w.Book.Move("sto_1", "dropped", "", "not wanted", ann))
	must(t, w.sweepFiles(t.Context()))
	if left := git(t, bare, "for-each-ref", "refs/heads/satelle/"); left != "" {
		t.Fatalf("the remote still holds %s", left)
	}
	w.tidy(t.Context(), func(s string) { t.Error(s) })
	if exists(p.dir) {
		t.Fatal("the folder stays")
	}
	must(t, w.Book.Move("sto_1", "first", "", "wanted", ann))
	has("once it goes on")
	must(t, os.Remove(p.dir+".ready"))
	must(t, os.Remove(tool))
	write(t, filepath.Join(p.gitDir, "index.lock"), "")
	has("after a making that was cut off")
}
