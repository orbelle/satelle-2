package factory_test

import (
	"encoding/json"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/factory/historytest"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/ledger"
)

func TestAC1AFullStateIsTheHistoryAndAReducedOneHoldsStubs(t *testing.T) {
	x := historytest.Build(t, testutil.TempDir(t))
	full, reduced := historytest.Snapshot(t, x)
	var h factory.History = full
	if seq, hash := h.Head(); seq != full.Sequence || seq != uint64(len(full.Events)) || hash != full.Events[len(full.Events)-1].Hash {
		t.Fatalf("AC1: head %d %s of %d events", seq, hash, len(full.Events))
	}
	if a, b := fmtHead(full), fmtHead(reduced); a != b {
		t.Fatalf("AC1: reduced head %s, full %s", b, a)
	}
	if reduced.Events != nil || !reduced.Reduced() || full.Reduced() {
		t.Fatalf("AC1: the reduced state keeps %d events", len(reduced.Events))
	}
	for seq := uint64(1); seq <= full.Sequence; seq++ {
		a, okA := full.IndexAt(seq)
		b, okB := reduced.IndexAt(seq)
		e := full.Events[seq-1]
		if !okA || !okB || a != b || a.Hash != e.Hash || a.Operation != e.Operation || a.Item != e.Subject || a.Actor != e.Actor || a.At != e.At {
			t.Fatalf("AC1: index row %d: full %+v reduced %+v event %+v", seq, a, b, e)
		}
	}
	if _, ok := reduced.IndexAt(full.Sequence + 1); ok {
		t.Fatal("AC1: an index row past the head")
	}
	for _, id := range []string{x.Done, x.Cancelled, x.Leased, x.Active, x.Cleaned, x.Landed} {
		if !reflect.DeepEqual(full.ItemIndex(id), reduced.ItemIndex(id)) || len(full.ItemIndex(id)) == 0 {
			t.Fatalf("AC1: index rows of %s differ", id)
		}
	}
	ops := []string{"story.new", factory.OpClaim, factory.OpWouldRefuse, factory.OpTrainStep}
	if !reflect.DeepEqual(full.IndexByOperation(ops...), reduced.IndexByOperation(ops...)) {
		t.Fatal("AC1: the index by operation differs")
	}
	for _, id := range []string{x.Leased, x.Active, x.Landed} {
		if !reflect.DeepEqual(full.ItemEvents(id), reduced.ItemEvents(id)) || len(reduced.ItemEvents(id)) == 0 {
			t.Fatalf("AC1: the events of active-set item %s differ", id)
		}
		if it := reduced.Items[id]; it.Stubbed() || factory.ItemDigest(it) != factory.ItemDigest(full.Items[id]) {
			t.Fatalf("AC1: active-set item %s is not held in full", id)
		}
	}
	for _, id := range []string{x.Done, x.Cancelled, x.Cleaned, x.CleanedStories[0]} {
		it := reduced.Items[id]
		if !it.Stubbed() || reduced.ItemEvents(id) != nil {
			t.Fatalf("AC1: finished %s is held in full: %+v", id, it)
		}
		want := full.Items[id].Stub()
		if it.Stub() != want || it.ID != id || it.Kind != want.Kind || it.Station != want.Station || it.Fields["title"] != want.Title ||
			it.Member != "" || it.Tags != nil || it.Category != "" || it.Route != nil || it.Criteria != nil || it.Source != "" {
			t.Fatalf("AC1: stub of %s: %+v, want %+v", id, it, want)
		}
		if it.HeldDigest() != factory.ItemDigest(full.Items[id]) || !strings.HasPrefix(want.Digest(), "sha256:") {
			t.Fatalf("AC1: digests of %s", id)
		}
	}
	if st := full.Items[x.CleanedStories[0]].Stub(); st.Station != "done" || st.Finished != factory.StateDone || st.Kind != factory.StoryKind {
		t.Fatalf("AC1: a landed story's stub is at its route's final station: %+v", st)
	}
	if st := full.Items[x.Done].Stub(); st.Station != "done" || st.Finished != factory.StateDone {
		t.Fatalf("AC1: a bootstrap done story's stub: %+v", st)
	}
	if st := full.Items[x.Cancelled].Stub(); st.Station != full.Items[x.Cancelled].Station || st.Station == "" || st.Finished != "cancelled" {
		t.Fatalf("AC1: a cancelled story's stub keeps its station: %+v", st)
	}
	routeless := *full.Items[x.Done]
	routeless.Route = nil
	if st := routeless.Stub(); st.Station != "" {
		t.Fatalf("AC1: a done item without a route finished at no station: %+v", st)
	}
}

func fmtHead(h factory.History) string {
	seq, hash := h.Head()
	return fmt.Sprint(seq, " ", hash)
}

func TestAC2PinnedHoldsWhatTheRulesAcrossItemsRead(t *testing.T) {
	x := historytest.Build(t, testutil.TempDir(t))
	full, reduced := historytest.Snapshot(t, x)
	pinned := factory.Pinned(full)
	if !slices.IsSorted(pinned) {
		t.Fatalf("AC2: pinned sequences unsorted: %v", pinned)
	}
	at := func(seq uint64) factory.Event { return full.Events[seq-1] }
	has := func(pred func(factory.Event) bool) []factory.Event {
		var out []factory.Event
		for _, seq := range pinned {
			if e := at(seq); pred(e) {
				out = append(out, e)
			}
		}
		return out
	}
	for _, op := range []string{"init", "principal.add", "policy.apply"} {
		if len(has(func(e factory.Event) bool { return e.Operation == op })) == 0 {
			t.Fatalf("AC2: no pinned %s", op)
		}
	}
	var anchors []factory.Event
	for _, e := range full.Events {
		if e.Operation == factory.OpObserveAnchor {
			anchors = append(anchors, e)
		}
	}
	if pinnedAnchors := has(func(e factory.Event) bool { return e.Operation == factory.OpObserveAnchor }); len(anchors) < 2 ||
		len(pinnedAnchors) != 1 || pinnedAnchors[0].Sequence != anchors[len(anchors)-1].Sequence {
		t.Fatalf("AC2: anchors %d, pinned %+v", len(anchors), pinnedAnchors)
	}
	if latest, ok := reduced.LatestAnchor(); !ok || latest.Sequence != anchors[len(anchors)-1].Sequence {
		t.Fatalf("AC2: the reduced latest anchor %+v", latest)
	}
	if latest, ok := full.LatestAnchor(); !ok || latest.Sequence != anchors[len(anchors)-1].Sequence {
		t.Fatalf("AC2: the full latest anchor %+v", latest)
	}
	if escapes := has(func(e factory.Event) bool { return e.Operation == factory.OpEscape }); len(escapes) != 1 ||
		!strings.Contains(escapes[0].Evidence, `"open"`) || escapes[0].Subject != "item:"+x.Active {
		t.Fatalf("AC2: only the open escape is pinned: %+v", escapes)
	}
	selected := has(func(e factory.Event) bool { return e.Operation == factory.OpSelected })
	if len(selected) != 2 || selected[0].Subject != x.Cancelled || selected[1].Subject != x.Leased {
		t.Fatalf("AC2: the latest agent.selected per agent: %+v", selected)
	}
	cooling := has(func(e factory.Event) bool {
		u, ok := factory.UnavailableOf(e)
		return ok && u.Agent == "codex"
	})
	if len(cooling) != 1 || cooling[0].Subject != x.Done {
		t.Fatalf("AC2: the cooling record of codex: %+v", cooling)
	}
	if obs := has(func(e factory.Event) bool {
		return e.Operation == factory.OpWouldRefuse || e.Operation == factory.OpSessionSeen
	}); len(obs) != 0 {
		t.Fatalf("AC2: hook observations pinned: %+v", obs)
	}
	if !reflect.DeepEqual(full.Stories(), storiesOf(full, reduced.Stories())) {
		t.Fatal("AC2: stories ordered differently on the reduced history")
	}
	for _, host := range []string{"nuc", "other", ""} {
		for _, after := range []time.Duration{0, time.Minute, 90 * time.Minute, 3 * time.Hour} {
			now := x.Now.Add(after)
			if a, b := full.Cooling(host, now), reduced.Cooling(host, now); !reflect.DeepEqual(a, b) {
				t.Fatalf("AC2: cooling on %q at +%s: full %+v reduced %+v", host, after, a, b)
			}
			if a, b := full.Recovering(host, now), reduced.Recovering(host, now); !reflect.DeepEqual(a, b) {
				t.Fatalf("AC2: recovering on %q at +%s: full %+v reduced %+v", host, after, a, b)
			}
			for _, subject := range []string{x.Active, x.Leased, x.Done, ""} {
				if full.Escaped(subject, now) != reduced.Escaped(subject, now) {
					t.Fatalf("AC2: escaped %q at +%s differs", subject, after)
				}
			}
		}
	}
	if len(full.Cooling("nuc", x.Now)) == 0 || len(full.Recovering("nuc", x.Now)) == 0 || !full.Escaped(x.Active, x.Now) {
		t.Fatal("AC2: the fixture exercises no cooling, recovery or escape")
	}
	if a, b := full.DeferredStories(), reduced.DeferredStories(); !reflect.DeepEqual(a, b) {
		t.Fatalf("AC2: deferred stories: %+v %+v", a, b)
	}
}

func storiesOf(full *factory.State, items []*factory.Item) []*factory.Item {
	out := make([]*factory.Item, len(items))
	for i, it := range items {
		out[i] = full.Items[it.ID]
	}
	return out
}

func TestAC3TrainCleanedKeepsALandedCandidateActiveUntilRecorded(t *testing.T) {
	x := historytest.Build(t, testutil.TempDir(t))
	f := x.Factory
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	set := factory.ActiveSet(s)
	if !set[x.Landed] || !s.Items[x.Landed].Done || s.Items[x.Landed].Train.Cleaned {
		t.Fatalf("AC3: the last landed candidate %s is not active: %v", x.Landed, set)
	}
	for _, id := range x.LandedStories {
		if !set[id] {
			t.Fatalf("AC3: story %s of the last landed candidate is not active", id)
		}
	}
	if set[x.Cleaned] || set[x.Done] || set[x.Cancelled] || set[x.CleanedStories[0]] || !set[x.Leased] || !set[x.Active] {
		t.Fatalf("AC3: active set %v", set)
	}
	if !s.Items[x.Cleaned].Train.Cleaned {
		t.Fatal("AC3: train.cleaned did not mark the candidate")
	}
	cleaned := s.IndexByOperation(factory.OpTrainCleaned)
	if len(cleaned) != 1 || cleaned[0].Item != x.Cleaned || cleaned[0].Actor != "m1" {
		t.Fatalf("AC3: train.cleaned rows %+v", cleaned)
	}
	if err := f.TrainCleaned("m1", x.Cleaned); err != nil {
		t.Fatal(err)
	}
	if err := f.TrainCleaned("dev", x.Landed); err == nil {
		t.Fatal("AC3: a principal without role driver recorded train.cleaned")
	}
	if err := f.TrainCleaned("m1", x.Leased); err == nil {
		t.Fatal("AC3: train.cleaned on a story")
	}
	if s, _ = f.Snapshot(); len(s.IndexByOperation(factory.OpTrainCleaned)) != 1 {
		t.Fatal("AC3: a candidate already cleaned was recorded cleaned again")
	}
	if s.Items[x.Landed].Train.Cleaned || !factory.ActiveSet(s)[x.Landed] {
		t.Fatal("AC3: the last landed candidate left the active set before it was cleaned")
	}
	if err := f.TrainCleaned("m1", x.Landed); err != nil {
		t.Fatal(err)
	}
	s, _ = f.Snapshot()
	if !factory.ActiveSet(s)[x.Landed] {
		t.Fatal("AC3: a member's last landed candidate stays in the active set")
	}
	if e := s.Events[len(s.Events)-1]; e.Operation != factory.OpTrainCleaned || e.ActorKind == ledger.KindPerson {
		t.Fatalf("AC3: last event %+v", e)
	}
}

func TestAC4TheHookContextCountsTheSameOnTheActiveSet(t *testing.T) {
	x := historytest.Build(t, testutil.TempDir(t))
	hub, reduced := historytest.Snapshot(t, x)
	data, err := json.Marshal(hub)
	if err != nil {
		t.Fatal(err)
	}
	var replica factory.State
	if err := json.Unmarshal(data, &replica); err != nil {
		t.Fatal(err)
	}
	if len(replica.Stories()) != len(reduced.Stories()) || len(hub.Stories()) != len(reduced.Stories()) {
		t.Fatalf("AC4: stories %d %d %d", len(hub.Stories()), len(replica.Stories()), len(reduced.Stories()))
	}
	a, errA := replica.CountObserved(factory.OpSessionSeen)
	b, errB := reduced.CountObserved(factory.OpSessionSeen)
	atHub, errH := hub.CountObserved(factory.OpSessionSeen)
	if errA != nil || errB != nil || errH != nil || a != b || atHub != a+2 {
		t.Fatalf("AC4: sessions recorded: replica %d reduced %d hub %d", a, b, atHub)
	}
	for _, subject := range []string{x.Active, x.Leased, ""} {
		if replica.Escaped(subject, x.Now) != reduced.Escaped(subject, x.Now) {
			t.Fatalf("AC4: escape of %q differs", subject)
		}
	}
}

func TestAC4StoryDoneReturnsTheClosedItemForTheWriteBack(t *testing.T) {
	f, err := factory.InitOwned(testutil.TempDir(t), "done", factory.Owner{Name: "bob", OSUser: "bob"})
	if err != nil {
		t.Fatal(err)
	}
	r, err := f.NewStory("bob", factory.StoryFile{Title: "boot", Origin: factory.OriginBootstrap, Source: "stories/boot.md"})
	if err != nil {
		t.Fatal(err)
	}
	it, err := f.RecordDone("bob", r.ID, "abc1234")
	if err != nil || it == nil || !it.Done || it.Source != "stories/boot.md" || it.SourceDigest == "" || it.Revision != "abc1234" {
		t.Fatalf("AC4: story done returned %+v, %v", it, err)
	}
}

func TestAC4ItemReadersOfTheDriverAndLandAnswerAsOnTheFullChain(t *testing.T) {
	x := historytest.Build(t, testutil.TempDir(t))
	historytest.Extend(t, &x)
	full, reduced := historytest.Snapshot(t, x)
	if p, ok := full.ReviewPresentation(x.Presented); !ok || p.Seq == 0 {
		t.Fatalf("AC4: no presentation to review on the full chain: %+v", p)
	}
	if !full.Interrupted(x.Returned) || full.Items[x.Returned].Station != "code" {
		t.Fatalf("AC4: the returned story is not interrupted at code: %+v", full.Items[x.Returned])
	}
	if seq, _ := full.Arrived(x.Carried[0]); seq == 0 {
		t.Fatal("AC4: the carried story has no arrival")
	}
	for _, id := range slices.Sorted(maps.Keys(full.Items)) {
		if full.Items[id].Done || full.Items[id].Cancelled {
			continue
		}
		a, aok := full.ReviewPresentation(id)
		b, bok := reduced.ReviewPresentation(id)
		if aok != bok || a != b {
			t.Fatalf("AC4: ReviewPresentation(%s): full %+v %v, reduced %+v %v", id, a, aok, b, bok)
		}
		if full.Interrupted(id) != reduced.Interrupted(id) {
			t.Fatalf("AC4: Interrupted(%s) differs", id)
		}
		as, at := full.Arrived(id)
		bs, bt := reduced.Arrived(id)
		if as != bs || !at.Equal(bt) {
			t.Fatalf("AC4: Arrived(%s): full %d %s, reduced %d %s", id, as, at, bs, bt)
		}
	}
}
