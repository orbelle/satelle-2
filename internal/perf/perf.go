package perf

import (
	"fmt"
	"math"
	"os"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

const Prefix = "satelle-perf"

type Sample struct {
	Test   string
	Metric string
	Value  float64
	Ratio  float64
	Floor  float64
}

func (s Sample) Key() string { return s.Test + " " + s.Metric }

func (s Sample) Line() string {
	return strings.Join([]string{Prefix, s.Test, s.Metric, num(s.Value), num(s.Ratio), num(s.Floor)}, "\t")
}

func (s Sample) Exceeds(base float64) bool {
	return s.Value > base*s.Ratio && s.Value-base > s.Floor
}

func num(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) }

func Parse(line string) (Sample, bool) {
	f := strings.Split(strings.TrimSpace(line), "\t")
	if len(f) != 6 || f[0] != Prefix || f[1] == "" || f[2] == "" {
		return Sample{}, false
	}
	var v [3]float64
	for i, s := range f[3:] {
		n, err := strconv.ParseFloat(s, 64)
		if err != nil || math.IsNaN(n) || math.IsInf(n, 0) {
			return Sample{}, false
		}
		v[i] = n
	}
	if v[1] < 1 || v[2] < 0 {
		return Sample{}, false
	}
	return Sample{Test: f[1], Metric: f[2], Value: v[0], Ratio: v[1], Floor: v[2]}, true
}

func Report(t testing.TB, metric string, value, ratio, floor float64) {
	t.Helper()
	s := Sample{Test: t.Name(), Metric: metric, Value: value, Ratio: ratio, Floor: floor}
	if _, ok := Parse(s.Line()); !ok || strings.ContainsAny(metric, " \t\n") {
		t.Fatalf("perf: metric %q of %s cannot be reported (value %v, ratio %v, floor %v)", metric, t.Name(), value, ratio, floor)
	}
	t.Logf("%s: %s", metric, num(value))
	fmt.Fprintln(os.Stdout, s.Line())
}

func ReportDuration(t testing.TB, metric string, d time.Duration, ratio float64, floor time.Duration) {
	t.Helper()
	Report(t, metric+"-ns", float64(d.Nanoseconds()), ratio, float64(floor.Nanoseconds()))
}

func ReportBytes(t testing.TB, metric string, b uint64, ratio float64, floor uint64) {
	t.Helper()
	Report(t, metric+"-bytes", float64(b), ratio, float64(floor))
}

type Cost struct {
	CPU   time.Duration
	Wall  time.Duration
	Bytes uint64
}

func CPUTime() time.Duration {
	var ru syscall.Rusage
	if err := syscall.Getrusage(syscall.RUSAGE_SELF, &ru); err != nil {
		panic(err)
	}
	return time.Duration(ru.Utime.Nano() + ru.Stime.Nano())
}

func Allocated() uint64 {
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	return ms.TotalAlloc
}

func Measure(n int, fn func(i int)) Cost {
	runtime.GC()
	return Span(func() {
		for i := range n {
			fn(i)
		}
	}).Per(n)
}

func Span(fn func()) Cost {
	alloc, cpu, wall := Allocated(), CPUTime(), time.Now()
	fn()
	c := Cost{CPU: CPUTime() - cpu, Wall: time.Since(wall)}
	c.Bytes = Allocated() - alloc
	return c
}

func (c Cost) Per(n int) Cost {
	return Cost{CPU: c.CPU / time.Duration(n), Wall: c.Wall / time.Duration(n), Bytes: c.Bytes / uint64(n)}
}

func (c Cost) Less(o Cost) Cost {
	return Cost{CPU: max(c.CPU-o.CPU, 0), Wall: max(c.Wall-o.Wall, 0), Bytes: c.Bytes - min(o.Bytes, c.Bytes)}
}

func Best(a, b Cost) Cost {
	return Cost{CPU: min(a.CPU, b.CPU), Wall: min(a.Wall, b.Wall), Bytes: min(a.Bytes, b.Bytes)}
}

func (c Cost) Plus(o Cost) Cost {
	return Cost{CPU: c.CPU + o.CPU, Wall: c.Wall + o.Wall, Bytes: c.Bytes + o.Bytes}
}
