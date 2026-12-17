package factory

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/kernel"
)

func storyFilesFactory(t *testing.T, keep *bool) *Factory {
	t.Helper()
	f, err := InitOwned(t.TempDir(), "app", Owner{Name: "bob", OSUser: "bob"})
	if err != nil {
		t.Fatal(err)
	}
	flow := kernel.Flow{Name: "delivery", Kind: "story", Prefix: "sto", Version: 1, Start: "backlog", Stations: map[string]kernel.Station{
		"backlog": {Next: "done"}, "done": {Terminal: true}}}
	if _, err := f.ApplyPolicy("bob", "", func(kernel.Authority, string) (kernel.Process, string, error) {
		p := kernel.Process{Workflows: map[string]kernel.Flow{"delivery": flow}}
		p.Members = map[string]kernel.Member{"self": {}}
		p.Stories = &kernel.StorySettings{KeepFiles: keep}
		return p, strings.Repeat("c3", 20), nil
	}); err != nil {
		t.Fatal(err)
	}
	return f
}

func TestAC1AC3AppliedKeepFilesSetsKeepStoryFiles(t *testing.T) {
	no, yes := false, true
	for _, c := range []struct {
		keep *bool
		want bool
	}{{nil, true}, {&yes, true}, {&no, false}} {
		s, err := storyFilesFactory(t, c.keep).Snapshot()
		if err != nil {
			t.Fatal(err)
		}
		if s.KeepStoryFiles() != c.want {
			t.Fatalf("keep_files %v: KeepStoryFiles %v", c.keep, s.KeepStoryFiles())
		}
	}
	if !(&State{}).KeepStoryFiles() {
		t.Fatal("a ledger with no applied policy drops story files")
	}
}

func TestAC4RaisedStoryHasTheDigestRecordedAtRaise(t *testing.T) {
	f := storyFilesFactory(t, nil)
	for name, front := range map[string]string{
		"no workflow named": "title = \"Placed by default\"\ntags = [\"a\"]\n",
		"workflow named":    "title = \"Named\"\nworkflow = \"delivery\"\ncategory = \"feature\"\n",
		"bootstrap done":    "title = \"Landed\"\norigin = \"bootstrap\"\nstate = \"done\"\nrevision = \"abc1234\"\n",
	} {
		st, err := ParseStory([]byte("+++\n" + front + "+++\n## Description\n" + name + ".\n"))
		if err != nil {
			t.Fatal(err)
		}
		r, err := f.NewStory("bob", st)
		if err != nil {
			t.Fatal(err)
		}
		s, err := f.Snapshot()
		if err != nil {
			t.Fatal(err)
		}
		it := s.Items[r.ID]
		raised := s.RaisedStory(it, kernel.Shape{})
		back, err := ParseStory(raised.Render())
		if err != nil {
			t.Fatal(err)
		}
		if back.ID != r.ID || back.Digest() != it.SourceDigest {
			t.Fatalf("%s: %s\ndigest %s, recorded %s", name, raised.Render(), back.Digest(), it.SourceDigest)
		}
	}
}

func TestAC2HeldStoryFilesFindsOnlyFilesStillHoldingTheirStory(t *testing.T) {
	f := storyFilesFactory(t, nil)
	repo := t.TempDir()
	write := func(rel, content string) {
		p := filepath.Join(repo, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	raise := func(rel, title string) string {
		data := "+++\ntitle = \"" + title + "\"\n+++\nBody of " + title + ".\n"
		st, err := ParseStory([]byte(data))
		if err != nil {
			t.Fatal(err)
		}
		st.Source = rel
		r, err := f.NewStory("bob", st)
		if err != nil {
			t.Fatal(err)
		}
		write(rel, data)
		return r.ID
	}
	held := raise(".satelle/stories/held.md", "Held")
	raise(".satelle/stories/edited.md", "Edited")
	write(".satelle/stories/edited.md", "+++\ntitle = \"Edited\"\n+++\nChanged.\n")
	write(".satelle/stories/byid.md", "+++\nid = \""+held+"\"\ntitle = \"Held\"\n+++\n")
	write(".satelle/stories/unraised.md", "+++\ntitle = \"Never\"\n+++\n")
	write(".satelle/stories/broken.md", "not a story")
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	files, err := s.HeldStoryFiles(repo, filepath.Join(repo, ".satelle", "stories"))
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, h := range files {
		got = append(got, h.Path+"="+h.Item.ID)
	}
	want := ".satelle/stories/byid.md=" + held + " .satelle/stories/held.md=" + held
	if strings.Join(got, " ") != want {
		t.Fatalf("held files %v, want %s", got, want)
	}
	write(".satelle/stories/held.md", "+++\ntitle = \"Held\"\n+++\nEdited after reading.\n")
	if err := files[1].Remove(repo); err == nil {
		t.Fatal("a file edited after it was read was removed")
	}
	if err := files[0].Remove(repo); err != nil {
		t.Fatal(err)
	}
}

func TestAC1RaisedStoryOfAnActiveStoryOnAReducedHistoryIsAsOnTheFullChain(t *testing.T) {
	f := storyFilesFactory(t, nil)
	st, err := ParseStory([]byte("+++\ntitle = \"Named\"\nworkflow = \"delivery\"\ncategory = \"feature\"\n+++\n## Description\nnamed.\n"))
	if err != nil {
		t.Fatal(err)
	}
	r, err := f.NewStory("bob", st)
	if err != nil {
		t.Fatal(err)
	}
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	reduced := Reduce(s)
	full, held := s.RaisedStory(s.Items[r.ID], kernel.Shape{}), reduced.RaisedStory(reduced.Items[r.ID], kernel.Shape{})
	if full.Workflow != "delivery" || !reflect.DeepEqual(held, full) {
		t.Fatalf("AC1: reduced %+v, full %+v", held, full)
	}
}
