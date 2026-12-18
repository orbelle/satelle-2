package driver

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/kernel"
)

type storyFilesFixture struct {
	t    *testing.T
	d    *Driver
	f    *factory.Factory
	repo string
}

func newStoryFilesFixture(t *testing.T, stories *kernel.StorySettings) *storyFilesFixture {
	t.Helper()
	repo := testutil.TempDir(t)
	runtime := filepath.Join(repo, ".satelle", "runtime")
	if err := os.MkdirAll(runtime, 0o700); err != nil {
		t.Fatal(err)
	}
	f, err := factory.InitOwned(runtime, "app", factory.Owner{Name: "bob", OSUser: "bob"})
	if err != nil {
		t.Fatal(err)
	}
	flow := kernel.Flow{Name: "delivery", Kind: "story", Prefix: "sto", Version: 1, Start: "backlog", Stations: map[string]kernel.Station{
		"backlog": {Next: "done"}, "done": {Terminal: true}}}
	if _, err := f.ApplyPolicy("bob", "", func(kernel.Authority, string) (kernel.Process, string, error) {
		p := kernel.Process{Workflows: map[string]kernel.Flow{"delivery": flow}}
		p.Members = map[string]kernel.Member{"self": {}}
		p.Stories = stories
		return p, strings.Repeat("b2", 20), nil
	}); err != nil {
		t.Fatal(err)
	}
	return &storyFilesFixture{t: t, d: &Driver{Factory: f, Control: repo}, f: f, repo: repo}
}

func (x *storyFilesFixture) raise(rel, title string, cancel bool) string {
	x.t.Helper()
	data := []byte("+++\ntitle = \"" + title + "\"\n+++\n## Description\n" + title + ".\n")
	st, err := factory.ParseStory(data)
	if err != nil {
		x.t.Fatal(err)
	}
	st.Source = rel
	r, err := x.f.NewStory("bob", st)
	if err != nil {
		x.t.Fatal(err)
	}
	if _, err := x.f.ConfirmStory("bob", r.ID); err != nil {
		x.t.Fatal(err)
	}
	p := filepath.Join(x.repo, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		x.t.Fatal(err)
	}
	if err := os.WriteFile(p, data, 0o600); err != nil {
		x.t.Fatal(err)
	}
	if cancel {
		if err := x.f.CancelStory("bob", r.ID, "obsolete", ""); err != nil {
			x.t.Fatal(err)
		}
	}
	return r.ID
}

func (x *storyFilesFixture) finish(id string) {
	x.t.Helper()
	if err := x.f.Park("bob", id, "landed outside the factory"); err != nil {
		x.t.Fatal(err)
	}
	if err := x.f.CloseStory("bob", id, strings.Repeat("c3", 20), "merged"); err != nil {
		x.t.Fatal(err)
	}
}

func (x *storyFilesFixture) sweep() *factory.State {
	x.t.Helper()
	s, err := x.f.Snapshot()
	if err != nil {
		x.t.Fatal(err)
	}
	x.d.dropFinishedStoryFiles(s)
	if s, err = x.f.Snapshot(); err != nil {
		x.t.Fatal(err)
	}
	return s
}

func (x *storyFilesFixture) exists(rel string) bool {
	_, err := os.Lstat(filepath.Join(x.repo, filepath.FromSlash(rel)))
	return err == nil
}

func removals(s *factory.State, id string) []factory.Event {
	var out []factory.Event
	for _, e := range s.Events {
		if e.Operation == factory.OpStoryFileRemoved && e.Subject == id {
			out = append(out, e)
		}
	}
	return out
}

func TestAC2SweepRemovesAFinishedStorysFileAndRecordsThePath(t *testing.T) {
	keep := false
	x := newStoryFilesFixture(t, &kernel.StorySettings{KeepFiles: &keep})
	done := x.raise(".satelle/stories/done.md", "Done", false)
	x.finish(done)
	cancelled := x.raise(".satelle/stories/cancelled.md", "Cancelled", true)
	elsewhere := x.raise("docs/elsewhere.md", "Elsewhere", true)
	open := x.raise(".satelle/stories/open.md", "Open", false)
	edited := x.raise(".satelle/stories/edited.md", "Edited", true)
	if err := os.WriteFile(filepath.Join(x.repo, ".satelle", "stories", "edited.md"), []byte("+++\ntitle = \"Edited\"\n+++\nChanged.\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	before, err := x.f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	if before.Items[done].Finished() != factory.StateDone || before.Items[cancelled].Finished() != "cancelled" {
		t.Fatalf("fixture: done %q, cancelled %q", before.Items[done].Finished(), before.Items[cancelled].Finished())
	}
	s := x.sweep()
	for rel, id := range map[string]string{".satelle/stories/done.md": done, ".satelle/stories/cancelled.md": cancelled, "docs/elsewhere.md": elsewhere} {
		events := removals(s, id)
		if x.exists(rel) || len(events) != 1 || !strings.Contains(events[0].Evidence, `"path":"`+rel+`"`) || events[0].Actor != "satelle" {
			t.Fatalf("%s: exists %v, events %+v", rel, x.exists(rel), events)
		}
	}
	if !x.exists(".satelle/stories/open.md") || len(removals(s, open)) != 0 {
		t.Fatal("an open story's file was removed")
	}
	if !x.exists(".satelle/stories/edited.md") || len(removals(s, edited)) != 0 {
		t.Fatal("a file edited after raising was removed")
	}
	if s = x.sweep(); len(removals(s, done)) != 1 {
		t.Fatalf("the next sweep recorded again: %+v", removals(s, done))
	}
}

func TestAC3SweepKeepsFinishedStoryFilesWhenKeepFilesIsAbsentOrTrue(t *testing.T) {
	keep := true
	for name, stories := range map[string]*kernel.StorySettings{"absent": nil, "true": {KeepFiles: &keep}} {
		t.Run(name, func(t *testing.T) {
			x := newStoryFilesFixture(t, stories)
			cancelled := x.raise(".satelle/stories/cancelled.md", "Cancelled", true)
			done := x.raise(".satelle/stories/done.md", "Done", false)
			x.finish(done)
			s := x.sweep()
			for rel, id := range map[string]string{".satelle/stories/cancelled.md": cancelled, ".satelle/stories/done.md": done} {
				if !x.exists(rel) || len(removals(s, id)) != 0 {
					t.Fatalf("a kept file was removed: %s", rel)
				}
			}
		})
	}
}
