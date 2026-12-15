package main

import (
	"slices"
	"testing"

	"github.com/orbelle/satelle/v2/frame"
)

func TestFilterStories(t *testing.T) {
	rows := []frame.Story{
		{ID: "sto_1", State: "queued", Category: "feature", Tags: []string{"cli", "tui"}},
		{ID: "sto_2", State: "done", Category: "fix", Tags: []string{"cli"}},
		{ID: "sto_3", State: "queued", Tags: []string{}},
	}
	ids := func(rs []frame.Story) (out []string) {
		for _, r := range rs {
			out = append(out, r.ID)
		}
		return out
	}
	for _, tt := range []struct {
		tags            []string
		category, state string
		want            []string
	}{
		{nil, "", "", []string{"sto_1", "sto_2", "sto_3"}},
		{[]string{"cli"}, "", "", []string{"sto_1", "sto_2"}},
		{[]string{"cli", "tui"}, "", "", []string{"sto_1"}},
		{nil, "fix", "", []string{"sto_2"}},
		{nil, "", "queued", []string{"sto_1", "sto_3"}},
		{[]string{"cli"}, "", "queued", []string{"sto_1"}},
		{[]string{"ledger"}, "", "", nil},
	} {
		if got := ids(filterStories(rows, tt.tags, tt.category, tt.state)); !slices.Equal(got, tt.want) {
			t.Errorf("%+v: %v", tt, got)
		}
	}
	if got := filterStories(nil, nil, "", ""); got == nil {
		t.Fatal("an empty list must print as [] in JSON")
	}
}
