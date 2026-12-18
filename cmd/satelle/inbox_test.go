package main

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
)

func TestStoryNewAC2ParkListsInTheInboxAndUnparkPlaces(t *testing.T) {
	f, repo, _ := flowRepo(t, 10)
	g := globals{dir: f.Dir, actor: "bob"}
	t.Setenv("SATELLE_ITEM", "")
	path, _ := writeStory(t, repo, "stories/parked.md", "parked story")
	out, err := stdout(t, func() error { return storyCommand(context.Background(), []string{"new", "--park", path}, g) })
	if err != nil {
		t.Fatal(err)
	}
	id := strings.TrimSpace(out)
	confirmed(t, f, id)
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	if it := s.Items[id]; !it.ParkedInInbox() || it.Station != "" || it.Criteria != nil {
		t.Fatalf("story new --park placed %s: %+v", id, it)
	}
	listed, err := stdout(t, func() error { return storyList([]string{"--state", "inbox"}, g) })
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(listed, id) || !strings.Contains(listed, "parked") {
		t.Fatalf("story list --state inbox:\n%s", listed)
	}
	if _, err := stdout(t, func() error { return parkCommand("unpark", []string{id, "--why", "ready"}, g) }); err != nil {
		t.Fatal(err)
	}
	s, err = f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	if it := s.Items[id]; it.Station != "backlog" || it.Hold != nil {
		t.Fatalf("unpark did not place %s: %+v", id, it)
	}
	if after, _ := stdout(t, func() error { return storyList([]string{"--state", "inbox"}, g) }); strings.Contains(after, id) {
		t.Fatalf("a placed story is still listed in the inbox:\n%s", after)
	}
}

func TestStoryReviseAC3AC5FromTheCommandLine(t *testing.T) {
	f, repo, project := flowRepo(t, 10)
	g := globals{dir: f.Dir, actor: "bob"}
	t.Setenv("SATELLE_ITEM", "")
	path, _ := writeStory(t, repo, "stories/draft.md", "draft story")
	out, err := stdout(t, func() error { return storyCommand(context.Background(), []string{"new", path, "--park"}, g) })
	if err != nil {
		t.Fatal(err)
	}
	id := strings.TrimSpace(out)
	confirmed(t, f, id)
	data, err := os.ReadFile(path)
	if err != nil || !strings.Contains(string(data), id) {
		t.Fatalf("id not written back: %s %v", data, err)
	}
	revised := strings.Replace(string(data), "## Description\ndraft story", "## Description\ndraft story, corrected", 1)
	if err := os.WriteFile(path, []byte(revised), 0o600); err != nil {
		t.Fatal(err)
	}
	head := func() uint64 {
		s, err := f.Snapshot()
		if err != nil {
			t.Fatal(err)
		}
		return s.Sequence
	}
	before := head()
	if err := storyCommand(context.Background(), []string{"revise", path}, g); !errors.Is(err, errRefused) || !strings.Contains(err.Error(), "--why") {
		t.Fatalf("story revise without --why: %v", err)
	}
	if head() != before {
		t.Fatal("a refused revise recorded an event")
	}
	got, err := stdout(t, func() error {
		return storyCommand(context.Background(), []string{"revise", path, "--why", "description corrected"}, g)
	})
	if err != nil || !strings.Contains(got, "revision 2") {
		t.Fatalf("story revise: %s %v", got, err)
	}
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	if it := s.Items[id]; it.Fields["description"] != "draft story, corrected" || it.Station != "" {
		t.Fatalf("revision not recorded in the inbox: %+v", it)
	}
	if err := storyNew(context.Background(), f.Dir, project, "bob", path, ""); !errors.Is(err, errRefused) || !strings.Contains(err.Error(), "satelle story revise FILE") {
		t.Fatalf("AC6: story new of an inbox story's file: %v", err)
	}
	if _, err := stdout(t, func() error { return parkCommand("unpark", []string{id}, g) }); err != nil {
		t.Fatal(err)
	}
	again := strings.Replace(revised, "corrected", "changed after placement", 1)
	if err := os.WriteFile(path, []byte(again), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := storyCommand(context.Background(), []string{"revise", path, "--why", "late"}, g); !errors.Is(err, errRefused) ||
		!strings.Contains(err.Error(), factory.FrozenOnPlacement) {
		t.Fatalf("AC4: revise of a placed story: %v", err)
	}
}
