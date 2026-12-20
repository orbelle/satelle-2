//go:build perf

package release

import (
	"context"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/internal/perf"
)

func TestAC7ACheckOnAHostThatDoesNotAnswerWaitsAtMostCheckWait(t *testing.T) {
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	slow, _ := silentServer(t)
	start := time.Now()
	c := Source{Base: slow.URL + "/releases"}.Cached(context.Background(), true, start)
	took := time.Since(start)
	if c.Error == "" || c.Latest != "" {
		t.Fatalf("AC7: a host that does not answer did not fail the check: %+v", c)
	}
	perf.ReportDuration(t, "check-on-a-silent-host", took, 3, CheckWait)
}
