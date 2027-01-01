package hosttest

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
)

type Strain struct{ Swap, Disk, Load float64 }

func (s Strain) Write(t *testing.T) {
	t.Helper()
	Write(t, filepath.Join(factory.ProcDir, "meminfo"), fmt.Sprintf("MemTotal: 1000 kB\nMemAvailable: 900 kB\nSwapTotal: 1000 kB\nSwapFree: %v kB\n", 1000-10*s.Swap))
	Write(t, filepath.Join(factory.ProcDir, "mounts"), "/dev/sda1 / ext4 rw 0 0\ntmpfs /tmp tmpfs rw 0 0\n")
	Write(t, filepath.Join(factory.ProcDir, "full", "tmp"), fmt.Sprint(s.Disk))
	Write(t, filepath.Join(factory.ProcDir, "stat"), "cpu  1 1 1 1 1 1 1 1 1 1\ncpu0 1\ncpu1 1\ncpu2 1\ncpu3 1\n")
	Write(t, filepath.Join(factory.ProcDir, "loadavg"), fmt.Sprintf("%v 1.00 1.00 1/100 5\n", s.Load))
}

func (w *Trial) StrainedBy(at time.Time, s Strain) (held string) {
	w.T.Helper()
	s.Write(w.T)
	Must(w.T, w.Measure(w.T.Context(), at))
	if l := w.Loaded(); l != nil {
		held = l.HeldBy()
	}
	return held
}

func (w *Trial) LeftWith(number int, dynamic bool, at time.Time) {
	w.T.Helper()
	text, err := json.Marshal(cloud.Load{At: at, Number: number, Most: 9, Dynamic: dynamic, Why: "it is so"})
	Must(w.T, err)
	Write(w.T, w.Runtime(factory.LoadFile), string(text))
	w.Recall(at)
}

func (w *Trial) TurnsHeld(held ...cloud.Shortage) {
	w.T.Helper()
	g := &w.Gauge
	g.Mu.Lock()
	defer g.Mu.Unlock()
	now := cloud.Load{Number: 9, Most: 9}
	if g.Last != nil {
		now = *g.Last
	}
	g.Back, g.Relaxed, now.Held = held, time.Time{}, held
	Must(w.T, w.KeepLoad(now))
}

func HeldBy(measure string) cloud.Shortage {
	return cloud.Shortage{Measure: measure, Why: measure + " is so", Since: time.Now()}
}

func (w *Trial) Created(ids ...string) {
	w.T.Helper()
	w.CheckPasses()
	for _, id := range ids {
		Must(w.T, w.Book.Create(id, engine.Created{Title: id, Repository: "child"}, Ann))
	}
}
