package engine

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestTheTitleTextAndRepositoryOfAStoryAreRecordedAndFolded(t *testing.T) {
	w := newWorld(t, loaded(t, factoryDir))
	if err := w.book.Create("sto_1", Created{Title: "a title", Text: "some text\nof two lines", Repository: "child"}, owner); err != nil {
		t.Fatal(err)
	}
	w.open("host-2")
	w.book.View(func(_ Applied, state State) {
		it := state.Items["sto_1"]
		if it.Title != "a title" || it.Text != "some text\nof two lines" || it.Repository != "child" {
			t.Fatalf("the facts of the story are lost: %+v", it)
		}
	})
}

func TestACommandIsStartedThroughWhatTheHostPutsInFrontOfIt(t *testing.T) {
	dir := t.TempDir()
	for name, text := range map[string]string{"front": "#!/bin/sh\nFRONT=seen exec \"$@\"\n", "script": "#!/bin/sh\necho \"front $FRONT\"\n"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	here := func(string) string { return dir }
	r := Commands{Scripts: here, Work: here, Through: []string{filepath.Join(dir, "front")}}.Run(context.Background(), Action{Command: "script"})
	if r.Verdict != Passed || r.Reason != "front seen" {
		t.Fatalf("got %s: %s", r.Verdict, r.Reason)
	}
}
