package factory

import (
	"slices"
	"testing"
)

func TestAC3AC4SupersessionRecordedOnlyInEventEvidenceIsFollowed(t *testing.T) {
	story := func(id, depends string) *Item {
		return &Item{ID: id, Kind: StoryKind, Source: id + ".md", Fields: map[string]string{"title": id, DependsOnField: depends}}
	}
	s := &State{Items: map[string]*Item{
		"sto_main":  story("sto_main", "sto_old"),
		"sto_old":   story("sto_old", ""),
		"sto_new":   story("sto_new", ""),
		"sto_other": story("sto_other", "sto_open"),
		"sto_open":  story("sto_open", ""),
		"sto_rep":   story("sto_rep", ""),
	}}
	s.Items["sto_old"].Cancelled = true
	s.Events = []Event{
		{Sequence: 1, Hash: "h1", Operation: "story.new", Subject: "sto_rep", Evidence: `{"member":"m","superseding":"sto_open"}`},
		{Sequence: 2, Hash: "h2", Operation: OpStoryCancel, Subject: "sto_old", Evidence: `{"why":"replaced","superseded_by":"sto_new"}`},
	}
	if b := s.DependencyBlockOf("sto_main"); b.Cancelled != "" || !slices.Equal(b.WaitsFor, []string{"sto_new"}) {
		t.Fatalf("AC4: a cancel recorded with superseded_by: %+v", b)
	}
	if b := s.DependencyBlockOf("sto_other"); !slices.Equal(b.WaitsFor, []string{"sto_rep"}) {
		t.Fatalf("AC4: a story raised with superseding: %+v", b)
	}
	s.Events = s.Events[:1]
	if b := s.DependencyBlockOf("sto_main"); b.Cancelled != "sto_old" {
		t.Fatalf("AC3: a cancel with no superseding story: %+v", b)
	}
}
