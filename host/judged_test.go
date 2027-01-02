package host

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/engine"
)

func TestTheQuestionShowsTheLinesThatDifferFromTheLastYes(t *testing.T) {
	w := newTrial(t)
	w.apply()
	t.Setenv("TRIAL_TOKEN", "s3cret-value-1234")
	far := strings.Repeat("far\n", 9)
	w.commitChild(map[string]string{"deploy": far + "one\n"})
	p := w.story("sto_1", "child")
	commits := func(text, image string) engine.Revision {
		t.Helper()
		write(t, filepath.Join(p.dir, "deploy"), text)
		write(t, filepath.Join(p.dir, "image"), image)
		git(t, p.dir, "add", "--all")
		git(t, p.dir, "commit", "--quiet", "-m", "Change")
		return w.revision("sto_1")
	}
	asks := func(was, now engine.Revision, otherwise ...string) string {
		last := engine.LastYes{Yes: engine.Yes{Outcome: engine.Outcome{Revision: was}}, Otherwise: otherwise}
		if was.ID != "" {
			last.Event = 7
		}
		return w.shows(t.Context(), engine.Action{Item: "sto_1", Revision: now, Last: &last})
	}
	was := commits(far+"one\ntwo\nthree\n", "\x00\x01")
	if got := asks(engine.Revision{}, was); got != "" {
		t.Errorf("the first question shows %q", got)
	}
	w.commitChild(map[string]string{"deploy": "brought\n" + far + "one\n"})
	git(t, p.dir, "rebase", "--quiet", "main")
	now := commits("brought\n"+far+"one\ntwo\nuse s3cret-value-1234\n", "\x00\x02")
	git(t, w.child, "reflog", "expire", "--expire=now", "--all")
	git(t, p.dir, "reflog", "expire", "--expire=now", "--all")
	git(t, w.child, "gc", "--quiet", "--prune=now")
	got := asks(was, now, "deploy", "image")
	for _, want := range []string{"deploy:\n", "\n +two\n", "\n-+three\n", "\n++use [hidden]\n", "\nimage:\nit is binary, and its bytes are not shown"} {
		if !strings.Contains(got, want) {
			t.Errorf("it does not show %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "brought") || strings.Contains(got, "s3cret") {
		t.Errorf("it shows what is no part of the difference:\n%s", got)
	}
	gone := engine.Revision{ID: strings.Repeat("ab", 20), Base: was.Base}
	if got := asks(gone, now, "deploy"); !strings.HasPrefix(got, "the lines cannot be shown: ") {
		t.Errorf("of a revision that nobody has it shows %q", got)
	}
}

func TestThePersonOfAGateSeesTheFilesOfAnItemWithoutCommits(t *testing.T) {
	w := newTrial(t)
	w.apply()
	w.published()
	p := w.story("sto_1", "")
	write(t, filepath.Join(p.dir, "list"), "a\n")
	was := w.recorded("sto_1")
	must(t, w.sendFiles(t.Context(), p, was.ID))
	write(t, filepath.Join(p.dir, "ode", "first"), "rain\n")
	now := w.recorded("sto_1")
	last := engine.LastYes{Yes: engine.Yes{Outcome: engine.Outcome{Revision: was}}, More: []string{"ode/first"}}
	last.Event = 7
	a := engine.Action{Item: "sto_1", Revision: now, Last: &last}
	sees := func(when string) {
		t.Helper()
		change, err := w.Factory.judged(t.Context(), "sto_1")
		must(t, err)
		if len(change.Files) != 2 || change.Cannot != "" || change.Files[0].Path != "list" || change.Files[1].Path != "ode/first" || !strings.Contains(change.Files[1].Text, "\n+rain") {
			t.Errorf("%s the person sees %+v", when, change)
		}
		if said := w.shows(t.Context(), a); !strings.Contains(said, "+rain") {
			t.Errorf("%s the lines that differ are %q", when, said)
		}
	}
	sees("with its folder there")
	remote := git(t, w.Root, "remote", "get-url", "origin")
	git(t, w.Root, "remote", "remove", "origin")
	w.putAway("sto_1")
	sees("without its folder")
	if !exists(p.gitDir) || exists(p.dir) {
		t.Fatal("its git folder is gone, or its folder is back")
	}
	git(t, w.Root, "remote", "add", "origin", remote)
	w.putAway("sto_1")
	if exists(p.gitDir) {
		t.Fatal("its git folder stays with all of it at the remote")
	}
	sees("with its files at the remote alone")
	if exists(p.gitDir) || exists(p.dir) || git(t, w.Root, "for-each-ref", "refs/satelle/files/") != "" {
		t.Error("to show it left something on the machine")
	}
}
