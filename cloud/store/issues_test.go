package store_test

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/cloudtest"
)

func (d *desk) clears(account int64, event uint64) {
	d.t.Helper()
	must(d.t, d.server.Clear(d.t.Context(), account, "trial", event))
}

func (d *desk) clearedBy(name string) []uint64 {
	d.t.Helper()
	who, _ := d.signedIn(name)
	all := who.In("trial").Cleared
	slices.Sort(all)
	return all
}

func TestAClearHoldsForTheMemberAloneAndOnce(t *testing.T) {
	t.Parallel()
	d := manned(t)
	bo, _ := d.joins("bo", "developer")
	for _, event := range []uint64{7, 7, 12} {
		d.clears(bo.ID, event)
	}
	d.clears(d.ann.ID, 9)
	if got := d.clearedBy("bo"); !slices.Equal(got, []uint64{7, 12}) {
		t.Errorf("bo has cleared %v", got)
	}
	if got := d.clearedBy("ann"); !slices.Equal(got, []uint64{9}) {
		t.Errorf("ann has cleared %v", got)
	}
	d.joins("cy", "user")
	cy, _ := d.signedIn("cy")
	if err := d.server.Clear(t.Context(), cy.ID, "trial", 7); !errors.Is(err, cloud.ErrNotFound) {
		t.Errorf("one who may not see the factory clears an action: %v", err)
	}
}

func TestWhoIsTakenOutLeavesNoClear(t *testing.T) {
	t.Parallel()
	d := manned(t)
	bo, _ := d.joins("bo", "developer")
	for _, account := range []int64{d.ann.ID, bo.ID} {
		d.clears(account, 7)
	}
	must(t, d.server.TakeOut(t.Context(), d.ann.ID, "trial", "bo"))
	d.joins("bo", "developer")
	if bos, anns := d.clearedBy("bo"), d.clearedBy("ann"); len(bos) != 0 || len(anns) != 1 {
		t.Errorf("who joins again has the clears %v of before, or another member lost theirs: %v", bos, anns)
	}
}

func TestAnEndedIssueIsKeptForNinetyDays(t *testing.T) {
	t.Parallel()
	d := manned(t)
	const old, young, open = "iss_00000001", "iss_00000002", "iss_00000003"
	for id, days := range map[string]int{old: 91, young: 89} {
		cloudtest.Exec(t, d.Owner, fmt.Sprintf(`INSERT INTO cloud.issues (factory, id, key, kind, place, words, level, began, ended) SELECT id, '%s', 'issue-room', 'room', 'desk', 'short of room', 1, clock_timestamp() - interval '%d days 1 hour', clock_timestamp() - interval '%[2]d days' FROM cloud.factories`, id, days))
		cloudtest.Exec(t, d.Owner, fmt.Sprintf(`INSERT INTO cloud.issue_entries (factory, issue, what, level, who) SELECT id, '%s', 'cleared', 1, 'bo' FROM cloud.factories`, id))
	}
	cloudtest.Exec(t, d.Owner, `INSERT INTO cloud.issues (factory, id, key, kind, place, words, level, began) SELECT id, '`+open+`', 'issue-full', 'full', 'idea', 'full', 1, clock_timestamp() - interval '100 days' FROM cloud.factories`)
	if _, err := d.server.Issue(t.Context(), d.ann.ID, "trial", old); !errors.Is(err, cloud.ErrNotFound) {
		t.Errorf("after 91 days it is found: %v", err)
	}
	i, err := d.server.Issue(t.Context(), d.ann.ID, "trial", young)
	if must(t, err); i.Ended.After(time.Now().AddDate(0, 0, -88)) || i.Key != "issue-room" || i.Words != "short of room" || len(i.Entries) != 1 || i.Entries[0].Who != "bo" {
		t.Errorf("after 89 days it is %+v", i)
	}
	d.signedIn("ann")
	if left := column(t, connect(t, d.Owner), "SELECT id FROM cloud.issues ORDER BY id"); strings.Join(left, " ") != young+" "+open {
		t.Errorf("after the next sign-in the database holds %q", left)
	}
}
