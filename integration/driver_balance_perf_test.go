//go:build perf

package integration

import (
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/internal/perf"
)

func TestTwoJoinedHostsTakeFourSessionsEachOnceEightStoriesAreQueuedAC5(t *testing.T) {
	t.Parallel()
	var queued time.Time
	shareEightStories(t, func() { queued = time.Now() })
	perf.ReportDuration(t, "four-sessions-each-after-queued", time.Since(queued), 3, balanceInterval)
}
