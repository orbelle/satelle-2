package historytest

import (
	"testing"

	"github.com/orbelle/satelle/v2/internal/testutil"
)

func TestFixtureNamesItemsTheSnapshotHolds(t *testing.T) {
	x := Build(t, testutil.TempDir(t))
	full, reduced := Snapshot(t, x)
	for _, id := range []string{x.Done, x.Cancelled, x.Leased, x.Active, x.Cleaned, x.Landed} {
		if _, ok := full.Items[id]; id == "" || !ok {
			t.Fatalf("snapshot lacks fixture item %q", id)
		}
	}
	if reduced == nil || len(reduced.Events) > len(full.Events) {
		t.Fatalf("reduced snapshot holds more events than the full one")
	}
	before := full.Sequence
	Extend(t, &x)
	extended, _ := Snapshot(t, x)
	if extended.Sequence <= before {
		t.Fatalf("Extend recorded nothing: sequence %d, was %d", extended.Sequence, before)
	}
	for _, id := range []string{x.Presented, x.Returned, x.Candidate} {
		if _, ok := extended.Items[id]; id == "" || !ok {
			t.Fatalf("extended snapshot lacks fixture item %q", id)
		}
	}
	if x.Request == "" {
		t.Fatal("Extend raised no request")
	}
}
