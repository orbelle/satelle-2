package factory_test

import (
	"errors"
	"path/filepath"
	"slices"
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
	if _, err := factory.UnseededWork(s); err == nil || !strings.Contains(err.Error(), "by intake-bot, not a person") {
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
