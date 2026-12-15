package factory

import (
	"bytes"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/ledger"
)

const storyText = `+++
title = "Report lease holder in status"
member = "satelle-2"
origin = "bootstrap"
+++
## Intent
Operators can see which agent holds each story.

## Acceptance
- Given a leased story, when I run satelle status, then holder, station and epoch are shown.

## Notes
Every section is a field.
`

func TestParseStory(t *testing.T) {
	st, err := ParseStory([]byte(strings.ReplaceAll(storyText, "\n", "\r\n")))
	if err != nil {
		t.Fatal(err)
	}
	if st.Title != "Report lease holder in status" || st.Member != "satelle-2" || st.Origin != "bootstrap" ||
		st.Sections["intent"] != "Operators can see which agent holds each story." ||
		st.Sections["acceptance"] != "- Given a leased story, when I run satelle status, then holder, station and epoch are shown." ||
		st.Sections["notes"] != "Every section is a field." || !strings.Contains(st.Body, "## Notes") {
		t.Fatalf("parsed %+v", st)
	}
	again, err := ParseStory(st.Render())
	if err != nil || again.Title != st.Title || !maps.Equal(again.Sections, st.Sections) {
		t.Fatalf("render round trip: %+v %v", again, err)
	}
	if st, err := ParseStory([]byte("+++\ntitle = \"Only a title\"\n+++")); err != nil || st.Member != "self" || st.Body != "" {
		t.Fatalf("minimal story: %+v %v", st, err)
	}
	for name, bad := range map[string]string{
		"no front matter": "## Intent\nx\n",
		"unclosed":        "+++\ntitle = \"x\"\n## Intent\n",
		"no title":        "+++\nmember = \"self\"\n+++\n",
		"unknown key":     "+++\ntitle = \"x\"\nstatus = \"done\"\n+++\n",
		"bad toml":        "+++\ntitle = x\n+++\n",
		"bad member":      "+++\ntitle = \"x\"\nmember = \"../other\"\n+++\n",
		"two intents":     "+++\ntitle = \"x\"\n+++\n## Intent\na\n## Intent\nb\n",
		"same field":      "+++\ntitle = \"x\"\n+++\n## Out of scope\na\n## Out-of-scope\nb\n",
		"reserved field":  "+++\ntitle = \"x\"\n+++\n## Tags\na\n",
		"bad tag":         "+++\ntitle = \"x\"\ntags = [\"a b\"]\n+++\n",
		"twice tagged":    "+++\ntitle = \"x\"\ntags = [\"cli\", \"cli\"]\n+++\n",
		"bad category":    "+++\ntitle = \"x\"\ncategory = \"-fix\"\n+++\n",
		"tags not a list": "+++\ntitle = \"x\"\ntags = \"cli\"\n+++\n",
	} {
		if _, err := ParseStory([]byte(bad)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestStoryNewMintsPrefixedAttributedItems(t *testing.T) {
	f := ownedLedger(t)
	f.Origin = Origin{Host: "laptop", Session: "7f3a"}
	st, err := ParseStory([]byte(storyText))
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for i := range 3 {
		st := st
		st.Title = fmt.Sprintf("%s %d", st.Title, i) // the same story is raised once
		r, err := f.NewStory("bob", st)
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, r.ID)
		if err := ledger.CheckID("story", r.ID); err != nil {
			t.Fatal(err)
		}
	}
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	stories := s.Stories()
	if len(stories) != 3 || stories[0].ID != ids[0] || stories[2].ID != ids[2] {
		t.Fatalf("stories not in raised order: %v", ids)
	}
	it := stories[0]
	if it.Kind != "story" || it.Member != "satelle-2" || it.Station != "" || it.Fields["title"] != st.Title+" 0" ||
		it.Fields["intent"] != st.Sections["intent"] || it.Fields["acceptance"] != st.Sections["acceptance"] || it.Fields["origin"] != "bootstrap" {
		t.Fatalf("story item: %+v", it)
	}
	last := s.Events[len(s.Events)-1]
	if last.Operation != "story.new" || last.Subject != ids[2] || last.Actor != "bob" || last.ActorKind != ledger.KindPerson ||
		last.Host != "laptop" || last.Session != "7f3a" {
		t.Fatalf("story event: %+v", last)
	}
	if _, err := f.NewStory("mallory", st); err == nil {
		t.Fatal("undeclared principal raised a story")
	}
	if err := f.update(func(s *State) error {
		s.Authority["reader"] = s.Authority["bob"]
		p := s.Authority["reader"]
		p.Roles, p.OSUser = []string{"operator"}, ""
		s.Authority["reader"] = p
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.NewStory("reader", st); err == nil || !strings.Contains(err.Error(), "intake") {
		t.Fatalf("principal without intake raised a story: %v", err)
	}
	if _, err := f.NewStory("bob", StoryFile{}); err == nil {
		t.Fatal("raised an untitled story")
	}
	if err := f.Commission(DefaultConfig("late", testutil.TempDir(t)), DefaultAuthority()); err == nil {
		t.Fatal("v2 commission adopted kernel stories")
	}
}

func TestStoryNewRefusedOnV2Substrate(t *testing.T) {
	f := testLedger(t)
	if _, err := f.NewStory("operator", StoryFile{Title: "x"}); err == nil {
		t.Fatal("raised a kernel story in a v2 compiled factory")
	}
}

func TestTamperedChainIsRefused(t *testing.T) {
	f := ownedLedger(t)
	if _, err := f.NewStory("bob", StoryFile{Title: "x"}); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(f.Dir, "state.json")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, change := range [][2]string{{`"ActorKind":"person"`, `"ActorKind":"agent"`}, {`"Actor":"bob"`, `"Actor":"eve"`}} {
		tampered := bytes.Replace(data, []byte(change[0]), []byte(change[1]), 1)
		if bytes.Equal(tampered, data) {
			t.Fatalf("fixture lacks %s", change[0])
		}
		if err := os.WriteFile(path, tampered, 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := Open(f.Dir); err == nil || !strings.Contains(err.Error(), "event") {
			t.Fatalf("accepted %s: %v", change[1], err)
		}
	}
}
