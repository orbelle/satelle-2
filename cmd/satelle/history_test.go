package main

import (
	"bytes"
	"reflect"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/factory/historytest"
	"github.com/orbelle/satelle/v2/internal/testutil"
)

func TestAC4TheReportMarksFinishedItemsHeldAtTheHub(t *testing.T) {
	x := historytest.Build(t, testutil.TempDir(t))
	full, reduced := historytest.Snapshot(t, x)
	if !reflect.DeepEqual(report(full), report(reduced)) {
		t.Fatalf("AC4: a kernel ledger's report differs: %v %v", report(full), report(reduced))
	}
	v2full, v2reduced := *full, *reduced
	v2full.Blank, v2reduced.Blank = false, false
	a := report(&v2full).(map[string]any)["Stories"].(map[string]storyView)
	b := report(&v2reduced).(map[string]any)["Stories"].(map[string]storyView)
	if len(a) != len(b) {
		t.Fatalf("AC4: %d stories on the full chain, %d reduced", len(a), len(b))
	}
	for id, row := range a {
		if row.Held != "" {
			t.Fatalf("AC4: the full chain marks %s held", id)
		}
		if !reduced.Items[id].Stubbed() {
			if !reflect.DeepEqual(row, b[id]) {
				t.Fatalf("AC4: active-set row %s: %+v %+v", id, row, b[id])
			}
			continue
		}
		if b[id].Held != "hub" || b[id].Station != reduced.Items[id].Stub().Station || b[id].Cancelled != row.Cancelled {
			t.Fatalf("AC4: stub row %s: %+v, full %+v", id, b[id], row)
		}
	}
	if b[x.Done].Held != "hub" || b[x.Cancelled].Held != "hub" || b[x.Leased].Held != "" {
		t.Fatalf("AC4: report rows %+v", b)
	}
	if rawNote(full) != "" || !strings.Contains(rawNote(reduced), "--hub") {
		t.Fatalf("AC4: status --raw notes: %q %q", rawNote(full), rawNote(reduced))
	}
}

func TestAC4ShowOfAFinishedItemOnTheActiveSetNeedsTheFetch(t *testing.T) {
	x := historytest.Build(t, testutil.TempDir(t))
	full, reduced := historytest.Snapshot(t, x)
	for _, id := range []string{x.Leased, x.Active, x.Landed} {
		a, errA := buildShow(full, id, x.Now, noBlobs)
		b, errB := buildShow(reduced, id, x.Now, noBlobs)
		if errA != nil || errB != nil || !reflect.DeepEqual(a, b) || b.Held != "" {
			t.Fatalf("AC4: show %s differs on the active set:\n%+v\n%+v", id, a, b)
		}
	}
	if v, _ := buildShow(full, x.Landed, x.Now, noBlobs); v.Candidate == nil || v.Candidate.Land.Status != "landed" {
		t.Fatalf("AC4: the last landed candidate's land status: %+v", v.Candidate)
	}
	for _, id := range []string{x.Done, x.Cancelled} {
		a, _ := buildShow(full, id, x.Now, noBlobs)
		b, err := buildShow(reduced, id, x.Now, noBlobs)
		if err != nil || b.Held != "stub" || b.State != a.State || b.Station != reduced.Items[id].Stub().Station || b.Title != a.Title ||
			b.Digest != factory.ItemDigest(full.Items[id]) || len(b.Gates) != 0 || b.Member != "" {
			t.Fatalf("AC4: show %s on a stub: %+v (full %+v)", id, b, a)
		}
		var out bytes.Buffer
		writeShow(&out, b)
		if !strings.Contains(out.String(), "finished: held at the hub; run online for fields, gates and evidence") {
			t.Fatalf("AC4: show of a stub:\n%s", out.String())
		}
	}
}

func TestAC7TheDriverBuildReadsEachMembersLastLandedCandidateAndKeysByTheHead(t *testing.T) {
	x := historytest.Build(t, testutil.TempDir(t))
	full, reduced := historytest.Snapshot(t, x)
	a, b := lastLanded(full), lastLanded(reduced)
	if !reflect.DeepEqual(a, b) || a.member != "self" || a.revisions["self"] != full.Items[x.Landed].Train.Landed {
		t.Fatalf("AC7: last landed: full %+v reduced %+v", a, b)
	}
	if !factory.ActiveSet(full)[x.Landed] || reduced.Items[x.Landed].Stubbed() || !reduced.Items[x.Cleaned].Stubbed() {
		t.Fatal("AC7: the member's last landed candidate is not held in full")
	}
	project := testutil.TempDir(t)
	if driverCacheKey(full, project) != driverCacheKey(reduced, project) || !strings.HasSuffix(driverCacheKey(reduced, project), full.Policy.Revision+" "+itoa(full.Sequence)) {
		t.Fatalf("AC7: cache keys %q %q", driverCacheKey(full, project), driverCacheKey(reduced, project))
	}
}

func itoa(n uint64) string {
	var b []byte
	for {
		b = append([]byte{byte('0' + n%10)}, b...)
		n /= 10
		if n == 0 {
			return string(b)
		}
	}
}
