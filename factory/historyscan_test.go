package factory_test

import (
	"fmt"
	"maps"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/factory/historytest"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/ledger"
)

// historyChain is the fixture's history with events that exercise every
// rule of Pinned beside it: a deferral raised later, an orphan subject that
// later names an item, a host-scoped cooling span settled by a recovery,
// and escapes open and closed.
func historyChain(t *testing.T) (events []factory.Event, items map[string]*factory.Item, born map[string]uint64, base *factory.State) {
	t.Helper()
	x := historytest.Build(t, testutil.TempDir(t))
	s, err := x.Factory.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	events = slices.Clone(s.Events)
	items = maps.Clone(s.Items)
	at, _ := time.Parse(time.RFC3339Nano, events[len(events)-1].At)
	add := func(op, subject, evidence string) uint64 {
		last := events[len(events)-1]
		e := factory.Event{Sequence: last.Sequence + 1, Prev: last.Hash, At: at.Format(time.RFC3339Nano), Actor: "bob",
			ActorKind: last.ActorKind, Operation: op, Subject: subject, Evidence: evidence}
		e.Hash = ledger.HashOf(e)
		events = append(events, e)
		return e.Sequence
	}
	add(factory.OpFlowDeferred, "-", `{"source":"stories/late.md","sha256":"sha256:aa","title":"late"}`)
	add(factory.OpFlowDeferred, "-", `{"source":"stories/waits.md","sha256":"sha256:bb","title":"waits"}`)
	add(factory.OpFlowDeferred, "-", `{"source":"stories/waits.md","sha256":"sha256:cc","title":"waits again"}`)
	add("story.note", "sto_late", "{}")
	add(factory.OpUnavailable, x.Done, fmt.Sprintf(`{"agent":"claude","cause":%q,"scope":%q,"until":%q}`,
		kernel.CauseQuota, factory.ScopeHost, at.Add(time.Hour).Format(time.RFC3339)))
	add(factory.OpRecovered, x.Done, `{"agent":"claude","host":"nuc"}`)
	add(factory.OpRecovered, x.Done, `{"agent":"claude"}`)
	add(factory.OpUnavailable, x.Done, fmt.Sprintf(`{"agent":"claude","cause":%q,"until":%q}`,
		kernel.CauseRateLimit, at.Add(-time.Hour).Format(time.RFC3339)))
	add(factory.OpEscape, "-", fmt.Sprintf(`{"scope":"factory","reason":"r","until":%q}`, at.Add(2*time.Hour).Format(time.RFC3339)))
	add(factory.OpSelected, x.Active, `{"chosen":"codex"}`)
	lateBorn := add("story.new", "sto_late", "{}")
	late := *items[x.Done]
	late.ID, late.Source, late.SourceDigest = "sto_late", "stories/late.md", "sha256:aa"
	items["sto_late"] = &late
	add("story.note", "sto_late", "{}")
	add(factory.OpEscape, "-", fmt.Sprintf(`{"scope":"factory","reason":"r","until":%q}`, at.Add(-2*time.Hour).Format(time.RFC3339)))

	born = map[string]uint64{}
	for _, e := range events {
		if _, ok := items[e.Subject]; ok && born[e.Subject] == 0 {
			born[e.Subject] = e.Sequence
		}
	}
	born["sto_late"] = lateBorn
	return events, items, born, s
}

func stateAt(base *factory.State, events []factory.Event, items map[string]*factory.Item, born map[string]uint64, k int) *factory.State {
	c := *base
	c.Events = events[:k:k]
	c.Sequence = uint64(k)
	c.Items = map[string]*factory.Item{}
	for id, it := range items {
		if b, ok := born[id]; !ok || b <= uint64(k) {
			c.Items[id] = it
		}
	}
	return &c
}

func TestAC2TheIncrementalHistoryMatchesTheWholeScansAtEveryHead(t *testing.T) {
	events, items, born, base := historyChain(t)
	sc := factory.NewHistoryScan()
	check := func(s *factory.State, k int) {
		t.Helper()
		if !factory.HasHistory(s) {
			t.Fatalf("AC2: the state at %d carries no history", k)
		}
		if got, want := factory.Pinned(s), factory.ScannedPinned(s); !slices.Equal(got, want) {
			t.Fatalf("AC2: at %d the incremental Pinned is %v, the whole scan %v", k, got, want)
		}
		if got, want := factory.IncrementalTraceable(s), factory.ScannedTraceable(s); !maps.Equal(got, want) {
			t.Fatalf("AC2: at %d the incremental traceable candidates are %v, the whole scan %v", k, got, want)
		}
		if got, want := s.DeferredStories(), factory.ScannedDeferred(s); !reflect.DeepEqual(got, want) {
			t.Fatalf("AC2: at %d the incremental deferrals are %v, the whole scan %v", k, got, want)
		}
	}
	for k := 1; k <= len(events); k++ {
		before := sc.Scanned()
		s := stateAt(base, events, items, born, k)
		sc.Attach(s)
		check(s, k)
		if k > 1 && sc.Scanned()-before != 1 {
			t.Fatalf("AC2: the head at %d scanned %d events, not the one it appended", k, sc.Scanned()-before)
		}
	}
	full := stateAt(base, events, items, born, len(events))
	if len(factory.Pinned(full)) == 0 || len(full.DeferredStories()) != 1 {
		t.Fatalf("AC2: the fixture pins %d events and defers %d stories", len(factory.Pinned(full)), len(full.DeferredStories()))
	}

	// An older head asked for late, and a chain the scan does not prefix,
	// are summarised whole and still match.
	old := stateAt(base, events, items, born, len(events)/2)
	sc.Attach(old)
	check(old, len(events)/2)
	other := slices.Clone(events)
	other[len(other)-1].Evidence, other[len(other)-1].Hash = `{"other":true}`, "sha256:other"
	other = append(other, factory.Event{Sequence: uint64(len(other) + 1), Prev: "sha256:other", At: other[len(other)-1].At,
		Actor: "bob", Operation: "story.note", Subject: "-", Evidence: "{}", Hash: "sha256:next"})
	diverged := stateAt(base, other, items, born, len(other))
	sc.Attach(diverged)
	check(diverged, len(other))

	// A transaction recording on a copy no longer matches the head the
	// history was installed at: it is scanned whole.
	moved := stateAt(base, events, items, born, len(events))
	sc.Attach(moved)
	moved.Events = events[: len(events)-1 : len(events)-1]
	if factory.HasHistory(moved) {
		t.Fatal("AC2: a state whose events moved still serves the history of its head")
	}
}
