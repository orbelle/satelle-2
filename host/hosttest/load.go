package hosttest

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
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

func (w *Trial) OfferNow() factory.Offer { return w.Offer(w.T.Context()).Said() }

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

func Disks(t *testing.T) {
	t.Helper()
	Proc(t)
	was := factory.FullOf
	factory.FullOf = func(at string) (float64, bool, error) {
		text, err := os.ReadFile(filepath.Join(factory.ProcDir, "full", at))
		if err != nil {
			return 0, false, nil
		}
		percent, err := strconv.ParseFloat(string(text), 64)
		return percent, true, err
	}
	t.Cleanup(func() { factory.FullOf = was })
}

type Driven struct {
	T      *testing.T
	G      factory.Governor
	Limits factory.Limits
	factory.Bounds
	Now   time.Time
	Start time.Time
	Why   string
	By    string
}

func Drive(t *testing.T, most int, down, up time.Duration) *Driven {
	start := time.Now()
	return &Driven{T: t, Bounds: factory.Bounds{Most: most}, Now: start, Start: start,
		Limits: factory.Limits{CPU: 80, Memory: 10, Pressure: factory.Pressure{IO: 20}, Down: engine.Duration(down), Up: engine.Duration(up)}}
}

func (d *Driven) Reads(cpu float64) int {
	return d.Sees(cloud.Measure{Name: factory.CpuUse, Value: cpu})
}

func (d *Driven) Sees(m ...cloud.Measure) int {
	d.T.Helper()
	d.Idle = d.Limits.Idle(m)
	l := d.G.Next(d.Now, d.Limits, d.Bounds, m)
	d.Now = d.Now.Add(factory.Measuring)
	if l.Number < 1 || l.Number > l.Most || l.Most != d.Highest(l.Number) || l.Dynamic != d.Dynamic || l.Why == "" {
		d.T.Fatalf("%+v", l)
	}
	if d.Why, d.By = l.Why, l.By; l.Number == l.Most && l.By != "" {
		d.T.Fatalf("a machine that takes all it can is limited by %s", l.By)
	}
	return l.Number
}

func (d *Driven) Expect(cpu float64, want ...int) {
	d.T.Helper()
	var got []int
	for range want {
		got = append(got, d.Reads(cpu))
	}
	if !slices.Equal(got, want) {
		d.T.Fatalf("at %v%% the numbers are %v and not %v: %s", cpu, got, want, d.Why)
	}
}

const (
	RisesIdle = "this machine is idle and all its places are taken, so one item more is taken"
	WaitsIdle = "this machine is idle, and one item more is taken at the next measurement before which no item began for 15s"
)
