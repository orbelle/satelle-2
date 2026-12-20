//go:build perf

package frame

import (
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/internal/perf"
)

func TestListOfTwoThousandStoriesStaysWithinTheReadBudgetAC6(t *testing.T) {
	s, at := twoThousandStories(t)
	x := &Index{}
	first := perf.Span(func() { firstListOfTwoThousand(t, x, s) })
	again := perf.Span(func() { listAfterOneEvent(t, x, s, at) })
	if x.Builds() != 1 {
		t.Errorf("AC6: a read after one event rebuilt the index: %d builds", x.Builds())
	}
	perf.ReportDuration(t, "cpu-of-the-first-list-of-2000-stories", first.CPU, 2.5, 50*time.Millisecond)
	perf.ReportDuration(t, "cpu-of-a-list-after-one-event-at-2000-stories", again.CPU, 2.5, 20*time.Millisecond)
}
