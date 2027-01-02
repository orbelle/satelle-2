package factory_test

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/hosttest"
)

func TestWhatAnAgentWroteOutsideIsUndoneAndTheRestIsCommitted(t *testing.T) {
	w := hosttest.NewTrial(t)
	w.ApplyNow()
	p := w.Story("sto_1", "child")
	w.CommitChild(map[string]string{"parts/base": "1\n1\n"})
	hosttest.Git(t, p.Dir, "merge", "--quiet", "main")
	begun := w.RevisionOf("sto_1").ID
	was := hosttest.Read(t, p.Dir, "check.sh")
	w.CommitChild(map[string]string{"check.sh": was + "true\n"})
	start := p.Start(1)
	hosttest.Must(t, p.Begin(t.Context(), start, begun))
	hosttest.Write(t, filepath.Join(p.Dir, "parts/one"), "2\n")
	hosttest.Write(t, filepath.Join(p.Dir, "locked/file"), "x\n")
	hosttest.Git(t, p.Dir, "add", "--all")
	hosttest.Git(t, p.Dir, "commit", "--quiet", "-m", "The agent's own")
	hosttest.Must(t, os.Remove(filepath.Join(p.Dir, "check.sh")))
	hosttest.Write(t, filepath.Join(p.Dir, "parts/two"), "3\n")
	hosttest.Must(t, p.Begin(t.Context(), start, hosttest.Git(t, p.Dir, "rev-parse", "HEAD")))
	outside, clashed, err := p.Keep(t.Context(), start, []string{"parts"}, "A story\n")
	hosttest.Must(t, err)
	if len(clashed) != 0 || hosttest.Read(t, p.Dir, "check.sh") != was || p.Within(t.Context(), "main", "HEAD") {
		t.Fatalf("a commit of the target branch that was not taken in counts: %v", clashed)
	}
	if slices.Sort(outside); !slices.Equal(outside, []string{"check.sh", "locked/file"}) {
		t.Fatalf("outside: %v", outside)
	}
	if got := w.RevisionOf("sto_1").Paths; !slices.Equal(got, []string{"parts/one", "parts/two"}) {
		t.Fatalf("the branch holds %v", got)
	}
	if got := hosttest.Git(t, p.Dir, "status", "--porcelain"); got != "" {
		t.Fatalf("this is left over: %s", got)
	}
	if got := hosttest.Git(t, p.Dir, "log", "-1", "--format=%an %s"); got != "Satelle A story" {
		t.Fatalf("the commit is by %s", got)
	}
}

func TestWritesCoverWhatTheyName(t *testing.T) {
	for _, c := range []struct {
		pattern, path string
		want          bool
	}{
		{"**", "a/b/c.go", true},
		{"src", "src/a/b.go", true},
		{"src", "src2/a.go", false},
		{"src/*.go", "src/a.go", true},
		{"src/*.go", "src/a/b.go", false},
		{"src/**", "src/a/b.go", true},
		{"**/x.go", "x.go", true},
		{"**/x.go", "a/b/x.go", true},
		{"a.go", "abgo", false},
		{"a?.go", "ab.go", true},
		{"**", "a\nb", true},
		{"src", "src/a\nb", true},
		{"src/*", "src/a\nb", true},
		{".satelle/**", "satelle/x", false},
	} {
		if got := factory.Covers([]string{c.pattern}, c.path); got != c.want {
			t.Errorf("%s over %s: %v", c.pattern, c.path, got)
		}
	}
	if factory.Covers(nil, "a") {
		t.Error("no writes let a write through")
	}
}

func TestATaskOverTwoRepositoriesCouldNotBeDone(t *testing.T) {
	w := hosttest.NewTrial(t)
	w.ApplyNow()
	w.Story("sto_1", "child")
	w.Story("sto_2", "factory")
	events, err := w.Store.Read(0)
	hosttest.Must(t, err)
	made := engine.Created{Queue: "release", Workflow: "release", Carries: []engine.Carried{{Item: "sto_1"}, {Item: "sto_2"}}}
	for _, id := range []string{"tsk_1", "tsk_2"} {
		c := made
		if id == "tsk_2" {
			c.Carries = c.Carries[:1]
		}
		events = hosttest.WithCreated(t, events, id, c)
	}
	hosttest.Must(t, w.Store.Append(events[len(events)-2:]))
	due, err := w.Book.Due()
	if err != nil || len(due) == 0 {
		t.Fatal(err)
	}
	var ends []string
	for _, a := range due {
		if a.Kind == engine.KindEnd {
			ends = append(ends, a.Item+": "+a.Reason)
		}
	}
	if want := []string{"tsk_1: it carries stories of 2 repositories (child, factory), and a task works in one"}; !slices.Equal(ends, want) {
		t.Fatalf("these tasks are to end: %q", ends)
	}
	_, err = w.Place(t.Context(), "tsk_1")
	hosttest.Holds(t, err, "carries items of more than one repository (child, factory)")
	p, err := w.Place(t.Context(), "tsk_2")
	if err != nil || p.Repository.Path != w.Child {
		t.Fatalf("%+v %v", p, err)
	}
}
