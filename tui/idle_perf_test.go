//go:build perf

package tui

import (
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/internal/perf"
)

func TestAKeyOrAResizeRedrawsAtOnceAC3(t *testing.T) {
	r := redrawing(t)
	at := time.Now()
	r.press(t)
	perf.ReportDuration(t, "redraw-after-a-key", time.Since(at), 3, 250*time.Millisecond)
	at = time.Now()
	r.resize(t)
	perf.ReportDuration(t, "redraw-after-a-resize", time.Since(at), 3, 250*time.Millisecond)
}
