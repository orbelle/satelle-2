package work_test

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/hosttest"
)

func TestTheQuestionShowsTheLinesThatDifferFromTheLastYes(t *testing.T) {
	w := hosttest.NewTrial(t)
	w.ApplyNow()
	t.Setenv("TRIAL_TOKEN", "s3cret-value-1234")
	far := strings.Repeat("far\n", 9)
	w.CommitChild(map[string]string{"deploy": far + "one\n"})
	p := w.Story("sto_1", "child")
	commits := func(text, image string) engine.Revision {
		t.Helper()
		hosttest.Write(t, filepath.Join(p.Dir, "deploy"), text)
		hosttest.Write(t, filepath.Join(p.Dir, "image"), image)
		hosttest.Git(t, p.Dir, "add", "--all")
		hosttest.Git(t, p.Dir, "commit", "--quiet", "-m", "Change")
		return w.RevisionOf("sto_1")
	}
	asks := func(was, now engine.Revision, otherwise ...string) string {
		last := engine.LastYes{Yes: engine.Yes{Outcome: engine.Outcome{Revision: was}}, Otherwise: otherwise}
		if was.ID != "" {
			last.Event = 7
		}
		return w.Shows(t.Context(), engine.Action{Item: "sto_1", Revision: now, Last: &last})
	}
	was := commits(far+"one\ntwo\nthree\n", "\x00\x01")
	if got := asks(engine.Revision{}, was); got != "" {
		t.Errorf("the first question shows %q", got)
	}
	w.CommitChild(map[string]string{"deploy": "brought\n" + far + "one\n"})
	hosttest.Git(t, p.Dir, "rebase", "--quiet", "main")
	now := commits("brought\n"+far+"one\ntwo\nuse s3cret-value-1234\n", "\x00\x02")
	hosttest.Git(t, w.Child, "reflog", "expire", "--expire=now", "--all")
	hosttest.Git(t, p.Dir, "reflog", "expire", "--expire=now", "--all")
	hosttest.Git(t, w.Child, "gc", "--quiet", "--prune=now")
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
	w := hosttest.NewTrial(t)
	w.ApplyNow()
	p := w.Story("sto_1", "")
	hosttest.Write(t, filepath.Join(p.Dir, "ode", "first"), "rain\n")
	hosttest.Write(t, filepath.Join(p.Dir, "list"), "a\n")
	w.Recorded("sto_1")
	change, err := w.Factory.JudgedChange(t.Context(), "sto_1")
	hosttest.Must(t, err)
	if len(change.Files) != 2 || change.Cannot != "" || change.Files[0].Path != "list" || change.Files[1].Path != "ode/first" || !strings.Contains(change.Files[1].Text, "\n+rain") {
		t.Errorf("the person sees %+v", change)
	}
}
