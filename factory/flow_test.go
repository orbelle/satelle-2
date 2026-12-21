package factory_test

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/internal/flowfixture"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/kernel"
)

// flowFactory is a kernel ledger owned by person bob, with agent coder
// holding role intake and a delivery workflow applied under open_limit
// (nil: no [flow] table).
func flowFactory(t *testing.T, limit *int) *factory.Factory {
	t.Helper()
	f, err := factory.InitOwned(testutil.TempDir(t), "app", factory.Owner{Name: "bob", OSUser: "bob"})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.AddPrincipal("bob", "coder", kernel.Principal{Roles: []string{factory.IntakeRole}}); err != nil {
		t.Fatal(err)
	}
	flow := kernel.Flow{Name: "delivery", Kind: "story", Prefix: "sto", Version: 1, Start: "backlog", Stations: map[string]kernel.Station{
		"backlog": {Next: "code"}, "code": {Next: "done"}, "done": {Terminal: true}}}
	if _, err := f.ApplyPolicy("bob", "", func(kernel.Authority, string) (kernel.Process, string, error) {
		p := kernel.Process{Workflows: map[string]kernel.Flow{"delivery": flow}}
		p.Members = map[string]kernel.Member{"self": {}}
		if limit != nil {
			p.Flow = &kernel.FlowSettings{OpenLimit: limit}
		}
		return p, strings.Repeat("b2", 20), nil
	}); err != nil {
		t.Fatal(err)
	}
	return f
}

func flowStory(t *testing.T, source, title, body string) factory.StoryFile {
	t.Helper()
	st, err := factory.ParseStory([]byte("+++\ntitle = \"" + title + "\"\n+++\n" + body + "\n"))
	if err != nil {
		t.Fatal(err)
	}
	st.Source = source
	return st
}

func raise(t *testing.T, f *factory.Factory, actor string, st factory.StoryFile) string {
	t.Helper()
	r, err := f.NewStory(actor, st)
	if err != nil {
		t.Fatalf("raise %s as %s: %v", st.Source, actor, err)
	}
	if r.Item != nil && r.Item.AwaitsConfirmation() && st.Origin != factory.OriginImprovement {
		if _, err := f.ConfirmStory("bob", r.ID); err != nil {
			t.Fatalf("confirm %s: %v", r.ID, err)
		}
	}
	return r.ID
}

func limitOf(n int) *int { return &n }

func storyNewEvidence(t *testing.T, f *factory.Factory, id string) map[string]any {
	t.Helper()
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range s.Events {
		if e.Operation == "story.new" && e.Subject == id {
			var ev map[string]any
			if err := json.Unmarshal([]byte(e.Evidence), &ev); err != nil {
				t.Fatal(err)
			}
			return ev
		}
	}
	t.Fatalf("no story.new for %s", id)
	return nil
}

func overLimit(t *testing.T, f *factory.Factory, id string) string {
	t.Helper()
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	it := s.Items[id]
	if it == nil || !it.AwaitsConfirmation() {
		return ""
	}
	return it.Unconfirmed.OverLimit
}

func TestAC1TheLimitCountsOnlyStoriesNotYetStarted(t *testing.T) {
	s := flowfixture.Ledger(time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC), "", "", 2)
	if n := s.UnstartedStories(); n != 1 {
		t.Fatalf("AC1: sto_d queued at backlog is the only unstarted story; sto_f and sto_e at code are not: got %d", n)
	}
	s.Items["sto_g"] = &factory.Item{ID: "sto_g", Kind: factory.StoryKind, Member: "self", Workflow: "delivery",
		Unconfirmed: &factory.Unconfirmed{RaisedBy: "coder", At: "2026-12-19T00:00:00Z"}}
	s.Items["sto_h"] = &factory.Item{ID: "sto_h", Kind: factory.StoryKind, Member: "self", Workflow: "delivery", Station: "unit"}
	s.Items["sto_i"] = &factory.Item{ID: "sto_i", Kind: factory.StoryKind, Member: "self", Workflow: "delivery", Station: "backlog", Cancelled: true}
	if n := s.UnstartedStories(); n != 2 {
		t.Fatalf("AC1: an unconfirmed story counts, a story at a later station and a cancelled one do not: got %d", n)
	}
}

func TestAC2AnAgentsStoryAtTheLimitWaitsUnconfirmedForAPerson(t *testing.T) {
	f := flowFactory(t, limitOf(2))
	if err := f.AddPrincipal("bob", "orch", kernel.Principal{Roles: []string{factory.OrchestratorRole}}); err != nil {
		t.Fatal(err)
	}
	raise(t, f, "coder", flowStory(t, "stories/a.md", "a", ""))
	raise(t, f, "coder", flowStory(t, "stories/b.md", "b", ""))
	r, err := f.NewStory("coder", flowStory(t, "stories/c.md", "c", ""))
	if err != nil {
		t.Fatalf("AC2: story new at the limit refused: %v", err)
	}
	why := overLimit(t, f, r.ID)
	if !strings.Contains(why, "2 stories not started") || !strings.Contains(why, "limit 2") || !strings.Contains(why, "role owner or operator") {
		t.Fatalf("AC2: the story does not wait unconfirmed with the reason: %q", why)
	}
	if ev := storyNewEvidence(t, f, r.ID); ev["over_limit"] != why || ev["unconfirmed"] != true {
		t.Fatalf("AC2: story.new evidence: %v", ev)
	}
	s, _ := f.Snapshot()
	if it := s.Items[r.ID]; it.Station != "" || it.ParkedInInbox() {
		t.Fatalf("AC2: the story left the inbox or was parked: %+v", it)
	}
	if _, err := f.ConfirmStory("orch", r.ID); err == nil || !strings.Contains(err.Error(), "lacks role owner or operator") {
		t.Fatalf("AC2: an agent orchestrator without an over-limit role confirmed a story over the limit: %v", err)
	}
	if overLimit(t, f, r.ID) == "" {
		t.Fatal("AC2: a refused confirm released the story")
	}
	if _, err := f.ConfirmStory("bob", r.ID); err != nil {
		t.Fatalf("AC2: a person could not confirm: %v", err)
	}
	s, _ = f.Snapshot()
	if it := s.Items[r.ID]; it.Unconfirmed != nil || it.Station != "backlog" {
		t.Fatalf("AC2: confirmed by a person, the story is not queued: %+v", it)
	}
}

func TestAC2AnImprovementStoryAtTheLimitWaitsForAPersonUnparked(t *testing.T) {
	f := flowFactory(t, limitOf(1))
	raise(t, f, "coder", flowStory(t, "a.md", "a", ""))
	st := flowStory(t, "b.md", "b", "")
	st.Origin = factory.OriginImprovement
	r, err := f.NewStory("coder", st)
	if err != nil {
		t.Fatal(err)
	}
	s, _ := f.Snapshot()
	if it := s.Items[r.ID]; overLimit(t, f, r.ID) == "" || it.ParkedInInbox() {
		t.Fatalf("AC2: %+v", it)
	}
}

func TestAC2AboveTheLimitTheAgentsStoryWaitsForAPerson(t *testing.T) {
	f := flowFactory(t, limitOf(1))
	raise(t, f, "bob", flowStory(t, "a.md", "a", ""))
	raise(t, f, "bob", flowStory(t, "b.md", "b", ""))
	r, err := f.NewStory("coder", flowStory(t, "c.md", "c", ""))
	if err != nil || !strings.Contains(overLimit(t, f, r.ID), "2 stories not started, limit 1") {
		t.Fatalf("AC2: %v %q", err, overLimit(t, f, r.ID))
	}
}

func TestAC3AnAgentsStoryBelowTheLimitIsRaisedAsToday(t *testing.T) {
	f := flowFactory(t, limitOf(2))
	raise(t, f, "coder", flowStory(t, "a.md", "a", ""))
	r, err := f.NewStory("coder", flowStory(t, "b.md", "b", ""))
	if err != nil {
		t.Fatal(err)
	}
	if overLimit(t, f, r.ID) != "" || !r.Item.AwaitsConfirmation() {
		t.Fatalf("AC3: below the limit: %+v", r.Item.Unconfirmed)
	}
	if _, has := storyNewEvidence(t, f, r.ID)["over_limit"]; has {
		t.Fatal("AC3: story.new below the limit records over_limit")
	}
	if _, err := f.ConfirmStory("bob", r.ID); err != nil {
		t.Fatal(err)
	}
}

func TestOpenLimitPersonRaises(t *testing.T) {
	f := flowFactory(t, limitOf(1))
	raise(t, f, "coder", flowStory(t, "a.md", "a", ""))
	r, err := f.NewStory("bob", flowStory(t, "b.md", "b", ""))
	if err != nil || overLimit(t, f, r.ID) != "" {
		t.Fatalf("a person's story was held at the limit: %v", err)
	}
}

func TestOpenLimitSupersedingRaises(t *testing.T) {
	f := flowFactory(t, limitOf(1))
	if err := f.AddPrincipal("bob", "orch", kernel.Principal{Roles: []string{factory.OrchestratorRole}}); err != nil {
		t.Fatal(err)
	}
	old := raise(t, f, "coder", flowStory(t, "a.md", "a", ""))
	st := flowStory(t, "b.md", "b", "")
	st.Superseding = old
	r, err := f.NewStory("orch", st)
	if err != nil || overLimit(t, f, r.ID) != "" {
		t.Fatalf("the superseding story was held: %v", err)
	}
	missing := flowStory(t, "c.md", "c", "")
	missing.Superseding = "sto_00000000"
	if _, err := f.NewStory("orch", missing); err == nil || !strings.Contains(err.Error(), "no story sto_00000000") {
		t.Fatalf("superseding a missing story: %v", err)
	}
	if s, err := f.Snapshot(); err != nil || !s.Items[old].Cancelled || s.SupersededBy(old) != r.ID {
		t.Fatalf("the superseded story %s was not cancelled by %s: %v", old, r.ID, err)
	}
	finished := flowStory(t, "d.md", "d", "")
	finished.Superseding = old
	if _, err := f.NewStory("orch", finished); err == nil || !strings.Contains(err.Error(), "already cancelled") {
		t.Fatalf("superseding a cancelled story: %v", err)
	}
}

func TestSupersedingAC1NeedsTheAuthorityToCancelTheSupersededStory(t *testing.T) {
	f := flowFactory(t, limitOf(10))
	if err := f.AddPrincipal("bob", "orch", kernel.Principal{Roles: []string{factory.OrchestratorRole}}); err != nil {
		t.Fatal(err)
	}
	old := raise(t, f, "coder", flowStory(t, "a.md", "a", ""))
	before, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	st := flowStory(t, "b.md", "b", "")
	st.Superseding = old
	if _, err := f.NewStory("coder", st); err == nil || !strings.Contains(err.Error(), "cancelling a superseded story") {
		t.Fatalf("AC1: an intake-only agent cancelled %s by superseding it: %v", old, err)
	}
	after, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	if len(after.Events) != len(before.Events) || after.Items[old].Cancelled {
		t.Fatalf("AC1: the refused superseding raise changed the ledger: %d events before, %d after", len(before.Events), len(after.Events))
	}
	if _, err := f.NewStory("orch", st); err != nil {
		t.Fatalf("AC1: an orchestrator could not supersede %s: %v", old, err)
	}
}

func TestOpenLimitDependencyRaises(t *testing.T) {
	for i, c := range []struct {
		body, source string
		raised       bool
	}{
		{"## Depends on\nkaizen-01-review (the review after done).", "docs/stories/kaizen-01-review.md", true},
		{"## Description\nAs an owner...\n\nDepends on: docs/stories/kaizen-01-review.md and 03.", "docs/stories/kaizen-01-review.md", true},
		{"## Depends on\ndocs/stories/kaizen-01-review", "docs/stories/kaizen-01-review.md", true},
		{"## Depends on\nkaizen-01-review-after-done.", "docs/stories/kaizen-01-review.md", false},
		{"## Description\nSee kaizen-01-review.md for later.\n\nDepends on: none.", "docs/stories/kaizen-01-review.md", false},
	} {
		t.Run(fmt.Sprint(i), func(t *testing.T) {
			f := flowFactory(t, limitOf(1))
			raise(t, f, "coder", flowStory(t, "docs/stories/main.md", "main", c.body))
			r, err := f.NewStory("coder", flowStory(t, c.source, "dep", ""))
			if err != nil {
				t.Fatal(err)
			}
			if held := overLimit(t, f, r.ID) != ""; held == c.raised {
				t.Fatalf("dependency raised freely %v, held %v", c.raised, held)
			}
		})
	}
}

func TestAC2ADependencyNamedOnlyByAFinishedStoryWaitsForAPerson(t *testing.T) {
	f := flowFactory(t, limitOf(1))
	main := raise(t, f, "coder", flowStory(t, "main.md", "main", "## Depends on\ndep.md"))
	raise(t, f, "bob", flowStory(t, "other.md", "other", ""))
	if err := f.CancelStory("bob", main, "dropped", ""); err != nil {
		t.Fatal(err)
	}
	r, err := f.NewStory("coder", flowStory(t, "dep.md", "dep", ""))
	if err != nil {
		t.Fatal(err)
	}
	if overLimit(t, f, r.ID) == "" {
		t.Fatal("AC2: a dependency named only by a cancelled story was raised freely at the limit")
	}
}

func TestNoOpenLimitNeverHolds(t *testing.T) {
	f := flowFactory(t, nil)
	for i := range 60 {
		raise(t, f, "coder", flowStory(t, fmt.Sprintf("s%d.md", i), fmt.Sprintf("s%d", i), ""))
	}
	s, _ := f.Snapshot()
	if s.OpenLimit() != 0 || s.UnstartedStories() != 60 || len(s.AwaitingPersonStories()) != 0 {
		t.Fatalf("no limit: limit %d, unstarted %d, awaiting %d", s.OpenLimit(), s.UnstartedStories(), len(s.AwaitingPersonStories()))
	}
}

func TestAC4TheStoriesWaitingForAPersonAreListedOldestFirst(t *testing.T) {
	f := flowFactory(t, limitOf(1))
	raise(t, f, "bob", flowStory(t, "a.md", "a", ""))
	first, err := f.NewStory("coder", flowStory(t, "b.md", "b", ""))
	if err != nil {
		t.Fatal(err)
	}
	second, err := f.NewStory("coder", flowStory(t, "c.md", "c", ""))
	if err != nil {
		t.Fatal(err)
	}
	s, _ := f.Snapshot()
	w := s.AwaitingPersonStories()
	if len(w) != 2 || w[0].ID != first.ID || w[1].ID != second.ID || w[0].Title != "b" || w[0].RaisedBy != "coder" || w[0].Reason == "" {
		t.Fatalf("AC4: %+v", w)
	}
	if _, err := f.ConfirmStory("bob", first.ID); err != nil {
		t.Fatal(err)
	}
	s, _ = f.Snapshot()
	if w = s.AwaitingPersonStories(); len(w) != 1 || w[0].ID != second.ID {
		t.Fatalf("AC4: after a person confirms, %+v", w)
	}
}

func TestAC4StoriesRaisedInTheSameSecondAreListedOldestFirst(t *testing.T) {
	s := flowfixture.Ledger(time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC), "", "", 2)
	for id, at := range map[string]string{"sto_a": "2026-12-20T10:00:00.5Z", "sto_b": "2026-12-20T10:00:00Z", "sto_c": "2026-12-20T09:59:59.999Z"} {
		s.Items[id] = &factory.Item{ID: id, Kind: factory.StoryKind, Member: "self", Workflow: "delivery",
			Unconfirmed: &factory.Unconfirmed{RaisedBy: "coder", At: at, OverLimit: "over"}}
	}
	var ids []string
	for _, w := range s.AwaitingPersonStories() {
		ids = append(ids, w.ID)
	}
	if strings.Join(ids, ",") != "sto_c,sto_b,sto_a" {
		t.Fatalf("AC4: want oldest first sto_c,sto_b,sto_a, got %v", ids)
	}
}
