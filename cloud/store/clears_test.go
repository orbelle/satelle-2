package store_test

import (
	"slices"
	"testing"

	"github.com/orbelle/satelle/v2/cloud"
)

func (d *desk) cleared(account int64) (all []cloud.Clear) {
	d.t.Helper()
	clearers, err := d.server.Clearers(d.t.Context())
	must(d.t, err)
	for _, a := range clearers {
		if a.ID == account {
			all = a.In("trial").Cleared
		}
	}
	return all
}

func levelsOf(all []cloud.Clear) (levels []int) {
	for _, c := range all {
		levels = append(levels, c.Level)
	}
	return levels
}

func TestANewerClearIsNotEndedByAnOlderLook(t *testing.T) {
	t.Parallel()
	d := manned(t)
	clear := func(level int) {
		t.Helper()
		must(t, d.server.Clear(t.Context(), d.ann.ID, "trial", cloud.Clear{Key: "room", Level: level}))
	}
	settle := func(ended, lowered []cloud.Clear) {
		t.Helper()
		must(t, d.server.Settle(t.Context(), d.ann.ID, "trial", ended, lowered))
	}
	clear(0)
	older := d.cleared(d.ann.ID)
	clear(1)
	lower := slices.Clone(older)
	lower[0].Level = 0
	settle(older, lower)
	newer := d.cleared(d.ann.ID)
	if got := levelsOf(newer); !slices.Equal(got, []int{1}) {
		t.Fatalf("after an older look the levels of the clears are %v", got)
	}
	lower = slices.Clone(newer)
	lower[0].Level = 0
	settle(nil, lower)
	if got := levelsOf(d.cleared(d.ann.ID)); !slices.Equal(got, []int{0}) {
		t.Errorf("once its trouble costs less the levels are %v", got)
	}
	settle(newer, nil)
	if got := d.cleared(d.ann.ID); len(got) != 0 {
		t.Errorf("once its trouble is over there is %+v", got)
	}
}

func TestWhoIsTakenOutLeavesNoClearedIssue(t *testing.T) {
	t.Parallel()
	d := manned(t)
	bo, _ := d.joins("bo", "developer")
	for _, account := range []int64{d.ann.ID, bo.ID} {
		must(t, d.server.Clear(t.Context(), account, "trial", cloud.Clear{Key: "room", Level: 1}))
	}
	must(t, d.server.TakeOut(t.Context(), d.ann.ID, "trial", "bo"))
	d.joins("bo", "developer")
	if got := d.cleared(bo.ID); len(got) != 0 {
		t.Errorf("who joins again has the clears of before: %+v", got)
	}
	if got := d.cleared(d.ann.ID); len(got) != 1 {
		t.Errorf("the clears of another member are %+v", got)
	}
	all, err := d.server.Clearers(t.Context())
	must(t, err)
	if len(all) != 1 || all[0].ID != d.ann.ID || len(all[0].Access) != 1 || all[0].Access[0].Factory != "trial" {
		t.Errorf("those with cleared issues are %+v", all)
	}
}
