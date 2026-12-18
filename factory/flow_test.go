package factory_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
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

func deferrals(t *testing.T, f *factory.Factory) []factory.Event {
	t.Helper()
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	var out []factory.Event
	for _, e := range s.Events {
		if e.Operation == factory.OpFlowDeferred {
			out = append(out, e)
		}
	}
	return out
}

// AC3: at the limit, an agent's story new raises nothing, names the limit and
// the count, and records flow.deferred with the source and content digest.
func TestOpenLimitDefersAgentStory(t *testing.T) {
	f := flowFactory(t, limitOf(2))
	raise(t, f, "coder", flowStory(t, "stories/a.md", "a", ""))
	raise(t, f, "coder", flowStory(t, "stories/b.md", "b", ""))
	st := flowStory(t, "stories/c.md", "c", "")
	before, _ := f.Snapshot()
	_, err := f.NewStory("coder", st)
	var d *factory.DeferredError
	if !errors.As(err, &d) || d.Open != 2 || d.Limit != 2 || d.Source != "stories/c.md" {
		t.Fatalf("want a deferral at 2 of 2, got %v", err)
	}
	if msg := err.Error(); !strings.Contains(msg, "2 stories open") || !strings.Contains(msg, "limit 2") {
		t.Fatalf("message does not name the count and the limit: %s", msg)
	}
	after, _ := f.Snapshot()
	if len(after.Items) != len(before.Items) || after.OpenStories() != 2 {
		t.Fatalf("a story was raised: %d items before, %d after", len(before.Items), len(after.Items))
	}
	evs := deferrals(t, f)
	if len(evs) != 1 {
		t.Fatalf("flow.deferred events: %d", len(evs))
	}
	var ev map[string]any
	if err := json.Unmarshal([]byte(evs[0].Evidence), &ev); err != nil {
		t.Fatal(err)
	}
	if ev["source"] != "stories/c.md" || ev["sha256"] != st.Digest() || evs[0].Actor != "coder" || evs[0].ActorKind != "agent" {
		t.Fatalf("flow.deferred evidence: %+v %s", evs[0], evs[0].Evidence)
	}
}

// AC3: above the limit (an applied limit lowered under the open count) the
// agent is deferred too.
func TestOpenLimitDefersAboveLimit(t *testing.T) {
	f := flowFactory(t, limitOf(1))
	raise(t, f, "bob", flowStory(t, "a.md", "a", ""))
	raise(t, f, "bob", flowStory(t, "b.md", "b", ""))
	_, err := f.NewStory("coder", flowStory(t, "c.md", "c", ""))
	var d *factory.DeferredError
	if !errors.As(err, &d) || d.Open != 2 || d.Limit != 1 {
		t.Fatalf("want a deferral at 2 of 1, got %v", err)
	}
}

// AC4: a person raises at the limit as with no limit.
func TestOpenLimitPersonRaises(t *testing.T) {
	f := flowFactory(t, limitOf(1))
	raise(t, f, "coder", flowStory(t, "a.md", "a", ""))
	raise(t, f, "bob", flowStory(t, "b.md", "b", ""))
	if n := len(deferrals(t, f)); n != 0 {
		t.Fatalf("a person's story was deferred (%d)", n)
	}
}

// AC4: an agent raises at the limit with --superseding naming an open story;
// one naming no story or a finished story is an error.
func TestOpenLimitSupersedingRaises(t *testing.T) {
	f := flowFactory(t, limitOf(1))
	old := raise(t, f, "coder", flowStory(t, "a.md", "a", ""))
	st := flowStory(t, "b.md", "b", "")
	st.Superseding = old
	id := raise(t, f, "coder", st)
	s, _ := f.Snapshot()
	if s.Items[id] == nil || len(deferrals(t, f)) != 0 {
		t.Fatal("the superseding story was not raised")
	}
	missing := flowStory(t, "c.md", "c", "")
	missing.Superseding = "sto_00000000"
	if _, err := f.NewStory("coder", missing); err == nil || !strings.Contains(err.Error(), "no story sto_00000000") {
		t.Fatalf("superseding a missing story: %v", err)
	}
	if err := f.CancelStory("bob", old, "replaced", id); err != nil {
		t.Fatal(err)
	}
	finished := flowStory(t, "d.md", "d", "")
	finished.Superseding = old
	if _, err := f.NewStory("coder", finished); err == nil || !strings.Contains(err.Error(), "already cancelled") {
		t.Fatalf("superseding a cancelled story: %v", err)
	}
}

// AC4: an agent raises at the limit a story that an open story names in its
// dependencies, by a "## Depends on" section or a "Depends on:" line, using
// the file's name or path; a story named only elsewhere is still deferred.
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
			_, err := f.NewStory("coder", flowStory(t, c.source, "dep", ""))
			if c.raised && err != nil {
				t.Fatalf("named dependency deferred: %v", err)
			}
			var d *factory.DeferredError
			if !c.raised && !errors.As(err, &d) {
				t.Fatalf("an unnamed story was not deferred: %v", err)
			}
		})
	}
}

// AC4: a dependency named only by a finished story does not lift the limit.
func TestOpenLimitDependencyOfFinishedStoryDefers(t *testing.T) {
	f := flowFactory(t, limitOf(1))
	main := raise(t, f, "coder", flowStory(t, "main.md", "main", "## Depends on\ndep.md"))
	raise(t, f, "bob", flowStory(t, "other.md", "other", ""))
	if err := f.CancelStory("bob", main, "dropped", ""); err != nil {
		t.Fatal(err)
	}
	var d *factory.DeferredError
	if _, err := f.NewStory("coder", flowStory(t, "dep.md", "dep", "")); !errors.As(err, &d) {
		t.Fatalf("want a deferral, got %v", err)
	}
}

// AC6: a policy without the key never defers, however many stories are open.
func TestNoOpenLimitNeverDefers(t *testing.T) {
	f := flowFactory(t, nil)
	for i := range 60 {
		raise(t, f, "coder", flowStory(t, fmt.Sprintf("s%d.md", i), fmt.Sprintf("s%d", i), ""))
	}
	s, _ := f.Snapshot()
	if s.OpenLimit() != 0 || s.OpenStories() != 60 || len(deferrals(t, f)) != 0 || len(s.DeferredStories()) != 0 {
		t.Fatalf("no limit: limit %d, open %d, deferrals %d", s.OpenLimit(), s.OpenStories(), len(deferrals(t, f)))
	}
}

// AC2 and AC5: the open count is every story neither done nor cancelled; once
// one is cancelled below the limit, the deferred files still waiting are
// listed oldest first and one of them is raised, leaving the list.
func TestDeferredStoriesWaitOldestFirst(t *testing.T) {
	f := flowFactory(t, limitOf(2))
	a := raise(t, f, "coder", flowStory(t, "a.md", "a", ""))
	raise(t, f, "coder", flowStory(t, "b.md", "b", ""))
	for _, src := range []string{"late.md", "early.md"} {
		if _, err := f.NewStory("coder", flowStory(t, src, strings.TrimSuffix(src, ".md"), "")); err == nil {
			t.Fatalf("%s was raised at the limit", src)
		}
	}
	// Deferred again: still listed once, at its first deferral.
	if _, err := f.NewStory("coder", flowStory(t, "late.md", "late", "")); err == nil {
		t.Fatal("late.md was raised at the limit")
	}
	if err := f.CancelStory("bob", a, "obsolete", ""); err != nil {
		t.Fatal(err)
	}
	s, _ := f.Snapshot()
	waiting := s.DeferredStories()
	if s.OpenStories() != 1 || len(waiting) != 2 || waiting[0].Source != "late.md" || waiting[0].Times != 2 || waiting[1].Source != "early.md" {
		t.Fatalf("open %d, waiting %+v", s.OpenStories(), waiting)
	}
	raise(t, f, "coder", flowStory(t, "early.md", "early", ""))
	s, _ = f.Snapshot()
	if waiting = s.DeferredStories(); len(waiting) != 1 || waiting[0].Source != "late.md" {
		t.Fatalf("after raising early.md, waiting %+v", waiting)
	}
}
