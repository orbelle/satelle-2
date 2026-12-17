package driver

import (
	"slices"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
)

func TestAC3TheDriverTakesQueuedStoriesByPriorityThenAge(t *testing.T) {
	f, _ := appliedControl(t, "")
	raise := func(title string, tags ...string) string {
		t.Helper()
		r, err := f.NewStory("bob", factory.StoryFile{Title: title, Tags: tags, Body: "## Description\n" + title + "\n"})
		if err != nil {
			t.Fatal(err)
		}
		return r.ID
	}
	lowOld := raise("low and oldest", factory.PriorityLow)
	plainOld := raise("no priority, older", "epic:ledger")
	highOld := raise("high, older", factory.PriorityHigh)
	urgentOld := raise("urgent, older", factory.PriorityUrgent)
	plainNew := raise("no priority, newer")
	highNew := raise("high, newer", factory.PriorityHigh, "sprint:1")
	urgentNew := raise("urgent, newer", "sprint:1", factory.PriorityUrgent)
	lowNew := raise("low, newer", factory.PriorityLow)
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, it := range items(s) {
		got = append(got, it.ID)
	}
	want := []string{urgentOld, urgentNew, highOld, highNew, plainOld, plainNew, lowOld, lowNew}
	if !slices.Equal(got, want) {
		t.Fatalf("AC3: the driver works stories in order\n %v\nwant priority:urgent, priority:high, none, priority:low and the oldest first within each\n %v", got, want)
	}
}
