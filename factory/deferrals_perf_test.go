//go:build perf

package factory

import (
	"fmt"
	"testing"
)

func deferralState(stories, deferrals int) *State {
	s := &State{Items: map[string]*Item{}}
	for i := range stories {
		id := fmt.Sprintf("sto_%08x", i)
		s.Items[id] = &Item{ID: id, Kind: StoryKind, Source: "stories/raised-" + id + ".md", SourceDigest: fmt.Sprintf("sha256:%064x", i)}
	}
	for i := range deferrals {
		s.Events = append(s.Events, Event{Sequence: uint64(i + 1), Operation: OpFlowDeferred,
			Evidence: fmt.Sprintf(`{"source":"stories/deferred-%d.md","sha256":"%064x","title":"deferred %d"}`, i, 1<<20+i, i)})
	}
	s.Events = append(s.Events, Event{Sequence: uint64(deferrals + 1), Operation: OpFlowDeferred,
		Evidence: `{"source":"stories/raised-sto_00000001.md","sha256":"raised","title":"raised since"}`})
	return s
}

func TestAC3WaitingDeferralsAllocateTheSameAt200And20000Stories(t *testing.T) {
	var allocs [2]float64
	for i, stories := range []int{200, 20_000} {
		s := deferralState(stories, 3)
		if got := s.DeferredStories(); len(got) != 3 {
			t.Fatalf("AC3: %d deferrals wait at %d stories, want 3: %+v", len(got), stories, got)
		}
		allocs[i] = testing.AllocsPerRun(5, func() { s.DeferredStories() })
	}
	if allocs[0] != allocs[1] {
		t.Fatalf("AC3: the waiting deferrals took %.0f allocations at 200 stories and %.0f at 20000", allocs[0], allocs[1])
	}
}
