package factory_test

import (
	"errors"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/kernel"
)

func strayHub(t *testing.T) (*factory.Factory, string) {
	t.Helper()
	f, err := factory.InitOwned(filepath.Join(t.TempDir(), "authority"), "blank", factory.Owner{Name: "bob"})
	if err != nil {
		t.Fatal(err)
	}
	r, err := f.NewStory("bob", factory.StoryFile{Title: "stray"})
	if err != nil {
		t.Fatal(err)
	}
	return f, r.Item.ID
}

func TestAC1UnseededWorkCountsTheEventsAndStoriesPeopleRecorded(t *testing.T) {
	f, id := strayHub(t)
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	if factory.InitOnly(s) == nil {
		t.Fatal("AC1: a ledger holding a story is init only")
	}
	u, err := f.Unseeded(s)
	if err != nil {
		t.Fatalf("AC1: %v", err)
	}
	if u.Events != s.Sequence || len(u.Stories) != 1 || u.Stories[0].ID != id || u.Stories[0].Title != "stray" {
		t.Fatalf("AC1: %+v, want %d events and story %s", u, s.Sequence, id)
	}
	if sum := u.Summary(); !strings.Contains(sum, "1 stories") || !strings.Contains(sum, id) {
		t.Fatalf("AC1: summary %q", sum)
	}
}

func TestAC1UnseededWorkKeepsTheBlobsItsStoriesAttachAndRefusesAStrayBlob(t *testing.T) {
	f, id := strayHub(t)
	if _, err := f.ReviseStory("bob", factory.StoryFile{ID: id, Title: "stray, revised"}, "a clearer title"); err != nil {
		t.Fatal(err)
	}
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	u, err := f.Unseeded(s)
	if err != nil || len(u.Blobs) != 1 {
		t.Fatalf("AC1: a story's revision body: %+v %v", u, err)
	}
	stray, err := f.PutBlob([]byte("no story attaches this"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.Unseeded(s); !errors.Is(err, factory.ErrBlankHoldsBlobs) || !strings.Contains(err.Error(), stray) {
		t.Fatalf("AC1: a blob no story attaches: %v", err)
	}
}

func TestAC3UnseededWorkRefusesADriverEvent(t *testing.T) {
	f, _ := strayHub(t)
	if err := f.AddPrincipal("bob", "driver", kernel.Principal{Roles: []string{"driver"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.ClaimDriver("driver", factory.DriverClaim{Host: "host-a"}); err != nil {
		t.Fatal(err)
	}
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := factory.UnseededWork(s); err == nil || !strings.Contains(err.Error(), factory.OpDriverClaim) {
		t.Fatalf("AC3: a driver's event: %v", err)
	}
}

func TestAC3UnseededWorkRefusesAnEventByAPrincipalWhoIsNoPerson(t *testing.T) {
	f, _ := strayHub(t)
	if err := f.AddPrincipal("bob", "intake-bot", kernel.Principal{Roles: []string{"intake"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.NewStory("intake-bot", factory.StoryFile{Title: "raised by an agent"}); err != nil {
		t.Fatal(err)
	}
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := factory.UnseededWork(s); err == nil || !strings.Contains(err.Error(), "by intake-bot, recorded as agent, not a person") {
		t.Fatalf("AC3: an agent's story: %v", err)
	}
}

func TestAC3UnseededWorkRefusesAHubAlreadySeeded(t *testing.T) {
	f, _ := strayHub(t)
	if err := f.RecordSeeded("bob", factory.Seeded{Hub: "hub_archived", Seq: 2, Hash: "sha256:00"}); err != nil {
		t.Fatal(err)
	}
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := factory.UnseededWork(s); !errors.Is(err, factory.ErrSeeded) {
		t.Fatalf("AC3: a seeded hub: %v", err)
	}
	err = f.ReplaceUnseeded(func(*factory.State, factory.Unseeded) error {
		t.Fatal("AC3: the swap ran over a seeded hub")
		return nil
	})
	if !errors.Is(err, factory.ErrSeeded) {
		t.Fatalf("AC3: replace over a seeded hub: %v", err)
	}
}

func TestAC2ReplaceUnseededHandsTheSwapTheLedgerAndItsStories(t *testing.T) {
	f, id := strayHub(t)
	var got factory.Unseeded
	if err := f.ReplaceUnseeded(func(_ *factory.State, u factory.Unseeded) error { got = u; return nil }); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got.StoryIDs(), []string{id}) {
		t.Fatalf("AC2: the swap saw stories %v", got.StoryIDs())
	}
}

func withEvent(t *testing.T, s *factory.State, op, actor, kind string) *factory.State {
	t.Helper()
	last := s.Events[len(s.Events)-1]
	e := last
	e.Sequence, e.Prev, e.Operation, e.Actor, e.ActorKind, e.Evidence = last.Sequence+1, last.Hash, op, actor, kind, ""
	grown := *s
	grown.Events = append(slices.Clone(s.Events), e)
	grown.Sequence = e.Sequence
	return &grown
}

func TestAC3UnseededWorkRefusesEachLeaseSessionGateTrainAndDriverEvent(t *testing.T) {
	f, _ := strayHub(t)
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := factory.UnseededWork(s); err != nil {
		t.Fatalf("AC3: the stray hub itself: %v", err)
	}
	refused := map[string][]string{
		"driver":  {factory.OpDriverClaim, factory.OpDriverRenew, factory.OpDriverRelease, factory.OpDriverWait, factory.OpDriverEnabled},
		"lease":   {factory.OpClaim, factory.OpRenew, factory.OpRelease, factory.OpBind, factory.OpLapse, factory.OpWorktree, factory.OpPush, factory.OpPresent},
		"session": {factory.OpLaunch, factory.OpSuperseded, factory.OpRunState, factory.OpSessionSeen},
		"gate":    {factory.OpGateResult, factory.OpProbeResult, factory.OpAdvance, factory.OpReturn, factory.OpHold},
		"train":   {factory.OpTrainOpen, factory.OpTrainClaim, factory.OpTrainStep, factory.OpTrainStarved, factory.OpTrainCleaned},
	}
	for family, ops := range refused {
		for _, op := range ops {
			_, err := factory.UnseededWork(withEvent(t, s, op, "bob", "person"))
			if err == nil || !strings.Contains(err.Error(), "event "+strconv.FormatUint(s.Sequence+1, 10)+" is "+op+" ") {
				t.Errorf("AC3: a %s event %s by the owner: %v", family, op, err)
			}
		}
	}
}

func TestAC3UnseededWorkJudgesAnEventByTheKindItWasRecordedUnder(t *testing.T) {
	f, _ := strayHub(t)
	if err := f.AddPrincipal("bob", "intake-bot", kernel.Principal{Roles: []string{"intake"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.NewStory("intake-bot", factory.StoryFile{Title: "raised by an agent"}); err != nil {
		t.Fatal(err)
	}
	if err := f.AddPrincipal("bob", "intake-bot", kernel.Principal{Person: true, Roles: []string{"intake"}}); err != nil {
		t.Fatal(err)
	}
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	if !s.Authority["intake-bot"].Person {
		t.Fatal("intake-bot is not a person now")
	}
	if _, err := factory.UnseededWork(s); err == nil || !strings.Contains(err.Error(), "by intake-bot, recorded as agent, not a person") {
		t.Fatalf("AC3: an agent's story, its principal a person since: %v", err)
	}
}

func TestAC3UnseededRefusesAHubASeedImportedAndReplaceNeverSwapsIt(t *testing.T) {
	f, _ := strayHub(t)
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := factory.UnseededWork(s); err != nil {
		t.Fatalf("AC3: the ledger alone holds only people's events: %v", err)
	}
	if err := factory.MarkSeeded(f.Dir, factory.Head{Seq: s.Sequence, Hash: s.Events[len(s.Events)-1].Hash}); err != nil {
		t.Fatal(err)
	}
	if head, err := f.SeededAt(); err != nil || head == nil || head.Seq != s.Sequence {
		t.Fatalf("AC3: the seed marker reads %+v %v", head, err)
	}
	if _, err := f.Unseeded(s); !errors.Is(err, factory.ErrSeeded) {
		t.Fatalf("AC3: a hub a seed imported: %v", err)
	}
	err = f.ReplaceUnseeded(func(*factory.State, factory.Unseeded) error {
		t.Fatal("AC3: the swap ran over a hub a seed imported")
		return nil
	})
	if !errors.Is(err, factory.ErrSeeded) {
		t.Fatalf("AC3: replace over a hub a seed imported: %v", err)
	}
	if err := factory.MarkSeeded(f.Dir, factory.Head{Seq: 1}); err == nil {
		t.Fatal("AC3: the seed marker was overwritten")
	}
}

func TestAC3ReplaceBlankRefusesAnInitOnlyHubASeedImported(t *testing.T) {
	f, err := factory.InitOwned(filepath.Join(t.TempDir(), "authority"), "blank", factory.Owner{Name: "bob"})
	if err != nil {
		t.Fatal(err)
	}
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	if err := factory.InitOnly(s); err != nil {
		t.Fatalf("AC3: the ledger alone is init-only: %v", err)
	}
	if err := factory.MarkSeeded(f.Dir, factory.Head{Seq: s.Sequence, Hash: s.Events[len(s.Events)-1].Hash}); err != nil {
		t.Fatal(err)
	}
	if err := f.NeverSeeded(); !errors.Is(err, factory.ErrSeeded) {
		t.Fatalf("AC3: a hub a seed imported counts as never seeded: %v", err)
	}
	err = f.ReplaceBlank(func(*factory.State) error {
		t.Fatal("AC3: the blank swap ran over a hub a seed imported")
		return nil
	})
	if !errors.Is(err, factory.ErrSeeded) {
		t.Fatalf("AC3: replace-blank over a hub a seed imported: %v", err)
	}
}
