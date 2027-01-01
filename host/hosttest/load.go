package hosttest

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/host/factory"
)

func Proc(t *testing.T) {
	t.Helper()
	old := factory.ProcDir
	factory.ProcDir = t.TempDir()
	t.Cleanup(func() { factory.ProcDir = old })
}

func Stat(t *testing.T, busy, idle int) {
	t.Helper()
	Write(t, filepath.Join(factory.ProcDir, "stat"), fmt.Sprintf("cpu  %d 0 0 %d 0 0 0 0 0 0\ncpu0 1 1 1 1 1 1 1 1 1 1\n", 1000+busy, 1000+idle))
}

func (w *Trial) OfferNow() (o factory.Offer) {
	w.T.Helper()
	Must(w.T, json.Unmarshal(w.Offer(w.T.Context()), &o))
	return o
}

func (m *Member) Memory(at time.Time, free, pressure float64) (short string) {
	m.T.Helper()
	Write(m.T, filepath.Join(factory.ProcDir, "meminfo"), fmt.Sprintf("MemTotal: 1000 kB\nMemAvailable: %v kB\n", 10*free))
	Write(m.T, filepath.Join(factory.ProcDir, "pressure", "memory"), fmt.Sprintf("some avg10=%v avg60=0.00 avg300=0.00 total=1\n", pressure))
	Must(m.T, m.Measure(m.T.Context(), at))
	return m.ShortWhy()
}

func (m *Member) ShortWhy() string {
	if l := m.Loaded(); l != nil && l.Short != nil {
		return l.Short.Why
	}
	return ""
}

func (w *Trial) Left(number int, at time.Time) {
	w.T.Helper()
	text, err := json.Marshal(cloud.Load{At: at, Number: number, Most: 9, Why: "it is hot", By: factory.CpuUse})
	Must(w.T, err)
	Write(w.T, w.Runtime(factory.LoadFile), string(text))
}

func (w *Trial) Kept() (l cloud.Load) {
	w.T.Helper()
	Must(w.T, json.Unmarshal([]byte(Read(w.T, w.Runtime(), factory.LoadFile)), &l))
	return l
}
