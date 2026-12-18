package frame

import (
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/kernel"
)

func TestAC7AQueuedStoryShowsWhyItIsNotDispatched(t *testing.T) {
	now := time.Date(2026, 12, 17, 1, 0, 0, 0, time.UTC)
	flow := kernel.Flow{Name: "delivery", Kind: "story", Prefix: "sto", Version: 1, Start: "code", Stations: map[string]kernel.Station{
		"code": {Role: "developer", Task: "code", Worktree: true, Next: "done"},
		"done": {Terminal: true}}}
	state := func(events ...factory.Event) *factory.State {
		return &factory.State{
			Policy: &factory.AppliedPolicy{Revision: "rev", Workflows: map[string]kernel.Flow{"delivery": flow}},
			Items: map[string]*factory.Item{
				"sto_a": {ID: "sto_a", Kind: factory.StoryKind, Workflow: "delivery", Station: "code",
					Lease: &factory.Lease{Owner: "agent:claude", Epoch: 1, Until: now.Add(time.Minute).UnixMilli()}},
				"sto_b": {ID: "sto_b", Kind: factory.StoryKind, Workflow: "delivery", Station: "code"},
			},
			Events: events,
		}
	}
	pool := func(limit int) Pool {
		return Pool{Limit: limit, Performers: func(kernel.Station) []string { return []string{"claude"} }, Host: "here"}
	}
	queue := func(s *factory.State, p Pool) string {
		fr := Build(s, Settings{Now: now})
		Dispatch(&fr, s, p, now)
		for _, st := range fr.Stories {
			if st.ID == "sto_a" && st.Queue != "" {
				t.Fatalf("AC7: the running story shows a queue reason: %q", st.Queue)
			}
			if st.ID == "sto_b" {
				return st.Queue
			}
		}
		t.Fatal("AC7: sto_b is not in the frame")
		return ""
	}

	if got := queue(state(), pool(1)); !strings.HasPrefix(got, QueueNoSlot) || !strings.Contains(got, "max_parallel 1") || !strings.Contains(got, "sto_a (claude)") {
		t.Fatalf("AC7: every slot held: %q", got)
	}
	if got := queue(state(), pool(2)); got != QueueSweep {
		t.Fatalf("AC7: a free slot: %q", got)
	}
	until := now.Add(time.Hour).Format(time.RFC3339)
	cooling := factory.Event{Operation: factory.OpUnavailable, Subject: "sto_x",
		Evidence: `{"agent":"claude","cause":"quota","until":"` + until + `","scope":"factory"}`}
	if got := queue(state(cooling), pool(2)); got != QueueCooling+": claude until "+until {
		t.Fatalf("AC7: the agent cooling: %q", got)
	}
}

func TestAC1AC3AFinishedStorysSessionRecordedRunningHoldsNoSlot(t *testing.T) {
	now := time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC)
	running := func(id string) *factory.Item {
		return &factory.Item{ID: id, Kind: factory.StoryKind, Workflow: "delivery", Station: "done",
			Run: &factory.Run{Epoch: 2, Session: id + "-2", State: factory.RunLive}}
	}
	done, cancelled, lapsed := running("sto_done"), running("sto_cancelled"), running("sto_lapsed")
	done.Done, cancelled.Cancelled, lapsed.Station = true, true, "code"
	leased := running("sto_leased")
	leased.Done, leased.Lease = true, &factory.Lease{Owner: "agent:claude", Epoch: 2, Until: now.Add(time.Minute).UnixMilli()}
	s := &factory.State{Items: map[string]*factory.Item{done.ID: done, cancelled.ID: cancelled, lapsed.ID: lapsed, leased.ID: leased}}
	if got := slotHolders(s, now); len(got) != 1 || got[0] != "sto_lapsed (session sto_lapsed-2 still running)" {
		t.Fatalf("AC1: the slot holders are %q, want only the unfinished story's session", got)
	}
	for _, it := range []*factory.Item{done, cancelled, leased} {
		if it.HoldsPerformerSlot(now.UnixMilli()) {
			t.Fatalf("AC1: %s holds a performer slot", it.ID)
		}
	}
	lapsed.Run.State = factory.RunStopped
	if got := slotHolders(s, now); len(got) != 0 {
		t.Fatalf("AC3: a session recorded ended still holds a slot: %q", got)
	}
}
