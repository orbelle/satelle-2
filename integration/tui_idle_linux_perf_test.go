//go:build linux && perf

package integration

import (
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/internal/perf"
)

const userHZ = 100

func cpuTime(t *testing.T, pid int) time.Duration {
	t.Helper()
	b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		t.Fatal(err)
	}
	fields := strings.Fields(string(b[strings.LastIndexByte(string(b), ')')+1:]))
	var ticks int64
	for _, f := range fields[11:13] {
		n, err := strconv.ParseInt(f, 10, 64)
		if err != nil {
			t.Fatal(err)
		}
		ticks += n
	}
	return time.Duration(ticks) * time.Second / userHZ
}

func TestTUIIdleCPUAndTheRedrawAfterAChangeAC1AC2(t *testing.T) {
	t.Parallel()
	w := startTUI(t)
	before := cpuTime(t, w.pid)
	time.Sleep(tuiIdle)
	used := cpuTime(t, w.pid) - before
	w.noFrame(t)
	perf.ReportDuration(t, "idle-tui-cpu-over-5s", used, 3, tuiIdle/100)
	w.raiseSecond(t)
	at := time.Now()
	w.awaitSecond(t, time.Minute)
	perf.ReportDuration(t, "redraw-after-a-raised-story", time.Since(at), 3, 2*time.Second)
}
