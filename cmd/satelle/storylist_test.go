package main

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/frame"
)

func labelledStories(t *testing.T) (*factory.Factory, globals, []string) {
	t.Helper()
	f, _, _ := flowRepo(t, 10)
	g := globals{dir: f.Dir, actor: "bob"}
	var ids []string
	for _, st := range []factory.StoryFile{
		{Title: "Fix the login page", Tags: []string{"web", "cli"}, Category: "feature"},
		{Title: "Ledger speed", Tags: []string{"cli"}, Category: "fix"},
		{Title: "Web chips", Tags: []string{"web"}, Category: "feature"},
	} {
		r, err := f.NewStory("bob", st)
		if err != nil {
			t.Fatal(err)
		}
		confirmed(t, f, r.ID)
		ids = append(ids, r.ID)
	}
	if err := f.Park("bob", ids[2], "later"); err != nil {
		t.Fatal(err)
	}
	return f, g, ids
}

func TestStoryListJSONIsFrameListAC1(t *testing.T) {
	f, g, _ := labelledStories(t)
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		args []string
		q    frame.Query
	}{
		{nil, frame.Query{}},
		{[]string{"--tag", "web"}, frame.Query{Tags: []string{"web"}}},
		{[]string{"--tag", "cli", "--category", "fix"}, frame.Query{Tags: []string{"cli"}, Category: "fix"}},
		{[]string{"--state", "parked"}, frame.Query{State: frame.Parked}},
		{[]string{"--sort", "id", "--limit", "2"}, frame.Query{Sort: frame.SortID, Limit: 2}},
		{[]string{"--q", "web", "--sort", "raised"}, frame.Query{Q: "web", Sort: frame.SortRaised}},
		{[]string{"--mine", "--member", "self", "--raised-by", "bob", "--kind", "story", "--station", "backlog"},
			frame.Query{Mine: "bob", Member: "self", RaisedBy: "bob", Kind: "story", Station: "backlog"}},
	} {
		out, err := stdout(t, func() error { return storyList(append([]string{"--json"}, tt.args...), g) })
		if err != nil {
			t.Fatalf("%v: %v", tt.args, err)
		}
		want, err := frame.List(s, tt.q, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		wantJSON, _ := json.Marshal(want.Rows)
		var got []frame.Row
		if err := json.Unmarshal([]byte(out), &got); err != nil {
			t.Fatalf("%v: %v\n%s", tt.args, err, out)
		}
		gotJSON, _ := json.Marshal(got)
		if string(gotJSON) != string(wantJSON) {
			t.Errorf("AC1 %v: story list --json is not frame.List's rows:\n%s\n%s", tt.args, gotJSON, wantJSON)
		}
	}
}

func TestStoryListAndShowUseFrameStatesAC3(t *testing.T) {
	f, g, ids := labelledStories(t)
	for _, bad := range []string{"approval", "escaped", "starved"} {
		_, err := stdout(t, func() error { return storyList([]string{"--state", bad}, g) })
		if err == nil || !strings.Contains(err.Error(), strings.Join(frame.States, ", ")) {
			t.Errorf("AC3: story list --state %s: %v", bad, err)
		}
	}
	for _, st := range frame.States {
		if _, err := stdout(t, func() error { return storyList([]string{"--state", st}, g) }); err != nil {
			t.Errorf("AC3: story list --state %s: %v", st, err)
		}
	}
	listed, err := stdout(t, func() error { return storyList([]string{"--state", "parked"}, g) })
	if err != nil || !strings.Contains(listed, ids[2]) || strings.Contains(listed, ids[0]) {
		t.Errorf("AC3: story list --state parked:\n%s %v", listed, err)
	}
	if _, err := stdout(t, func() error { return storyList([]string{"--limit", "201"}, g) }); !errors.Is(err, frame.ErrLimit) {
		t.Errorf("AC6: story list --limit 201: %v", err)
	}
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	for _, id := range ids {
		v, err := buildShow(s, id, now, f.Blob)
		if err != nil {
			t.Fatal(err)
		}
		if want := frame.StateOf(s, s.Items[id], now); v.State != want || !strings.Contains(strings.Join(frame.States, " "), v.State) {
			t.Errorf("AC3: show --json state of %s is %q, frame.StateOf %q", id, v.State, want)
		}
	}
	if v, _ := buildShow(s, ids[2], now, f.Blob); v.State != frame.Parked {
		t.Errorf("AC3: show of a parked story: %q", v.State)
	}
}
