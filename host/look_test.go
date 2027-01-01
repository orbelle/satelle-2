package host_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/hosttest"
	"github.com/orbelle/satelle/v2/internal/testutil"
)

func TestALookReadsTheCodeOfThatMoment(t *testing.T) {
	m := hosttest.Alone(t, map[string]string{"workflows/small.toml": hosttest.Looks + "review = \"do\"\nagents = [\"reader\"]\n", "skills/do.md": "Is it wanted?\n", factory.AgentsFile: hosttest.Reader})
	goOn := m.Paused("sto_look")
	m.ServeNext(hosttest.Takes)
	tip := m.Aged("looks stale sto_done")
	m.AtWork("sto_look")
	open := m.Book.Begun(func(a engine.Action) bool { return a.Item == "sto_look" })
	if len(open) != 1 || open[0].Code != tip || open[0].Look == nil {
		t.Fatalf("%+v", open)
	}
	dir := m.SessionDir(open[0].Session)
	if got := hosttest.Read(t, filepath.Join(dir, "checkout"), "since"); got != "made since\n" {
		t.Errorf("the checkout holds %q", got)
	}
	if got := hosttest.Read(t, filepath.Join(dir, "repositories", "child"), "since"); got != "made since\n" {
		t.Errorf("the folder of the repository holds %q", got)
	}
	if factory.Exists(filepath.Join(dir, "change")) || factory.Exists(filepath.Join(m.WorkDir("sto_look"), "since")) {
		t.Error("the look is given the change of the story, or its worktree has moved")
	}
	prompt := hosttest.Read(t, dir, "prompt.md")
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
	m.HandsOver()
	m.ServeNext(hosttest.Takes)
	goOn()
	m.Until("the look has ended", func() bool { it, _ := m.Item("sto_look"); return it.Look != nil })
	it, err := m.Item("sto_look")
	hosttest.Must(t, err)
	if it.Step != "first" || it.Look.Verdict != engine.Cannot || !strings.Contains(it.Look.Reason, `answered "stale"`) || !strings.Contains(it.Look.Reason, "name sto_next") || it.Look.Commit != tip {
		t.Errorf("%s %+v", it.Step, it.Look)
	}
}

func TestAScriptReadsTheCodeOfThatMoment(t *testing.T) {
	script := "#!/bin/sh\nset -eu\ntest ! -e since\ngit show \"$SATELLE_CODE:since\" > /dev/null\nprintf 'stale\\n%s\\n' \"$SATELLE_FINISHED\" > \"$SATELLE_ANSWER\"\necho \"done by $SATELLE_FINISHED, and $SATELLE_DEPENDENTS goes on beside $SATELLE_BESIDE\"\n"
	m := hosttest.Alone(t, map[string]string{"workflows/small.toml": hosttest.Looks + "command = \"wanted\"\n", "scripts/wanted": script})
	m.ServeNext(hosttest.Takes)
	tip := m.Aged("")
	m.Until("the look ends the story", func() bool { return m.Ended("sto_look") })
	it, err := m.Item("sto_look")
	hosttest.Must(t, err)
	if it.Step != "dropped" || it.Last.Reason != "done by sto_done, and sto_next goes on beside sto_next" || it.Look.Because[0] != "sto_done" || it.Look.Commit != tip {
		t.Errorf("%+v\n%+v", it.Last, it.Look)
	}
}

func TestAStoryThatComesBackHasItsWorktreeAndIsPublishedAgain(t *testing.T) {
	testutil.Beside(t)
	w := hosttest.NewSmall(t)
	w.Put(map[string]string{"workflows/small.toml": hosttest.Looks + "command = \"small\"\n"})
	bare := filepath.Join(t.TempDir(), "child.git")
	hosttest.Git(t, w.Child, "clone", "--quiet", "--bare", w.Child, bare)
	hosttest.Git(t, w.Child, "remote", "add", "origin", bare)
	p := w.Story("sto_1", "child")
	commit := w.Commit(p, "work")
	hosttest.Must(t, w.Book.Revise("sto_1", w.RevisionOf("sto_1"), factory.Satelle))
	published := func(want bool) {
		t.Helper()
		w.Swept = time.Time{}
		w.ShareWork(t.Context(), func(s string) { t.Error(s) }, func(do func()) { do() })
		w.Exchange(t.Context(), func(s string) { t.Error(s) })
		if got := strings.Contains(hosttest.Git(t, bare, "for-each-ref", "--format=%(objectname) %(refname)"), commit+" "+factory.Shared("sto_1", commit)); got != want {
			t.Fatalf("the commit is at the remote: %t", got)
		}
	}
	published(true)
	hosttest.Must(t, w.Book.Move("sto_1", "dropped", "", "not wanted", hosttest.Ann))
	published(false)
	w.Tidy(t.Context(), func(s string) { t.Error(s) })
	if factory.Exists(p.Dir) {
		t.Fatal("the worktree stays")
	}
	hosttest.Must(t, w.Book.Move("sto_1", "first", "", "wanted", hosttest.Ann))
	if got := w.RevisionOf("sto_1").ID; got != commit {
		t.Errorf("it is at %s and not at %s", got, commit)
	}
	if _, err := os.Stat(filepath.Join(p.Dir, "work")); err != nil {
		t.Error(err)
	}
	published(true)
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
