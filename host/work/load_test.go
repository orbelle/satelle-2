package work_test

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host"
	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/hosttest"
	"github.com/orbelle/satelle/v2/internal/testutil"
)

func TestTheMeasuresOfAMachineAreRead(t *testing.T) {
	hosttest.Proc(t)
	const processors = "cpu0 1 1\ncpu1 1 1\ncpu2 1 1\ncpu3 1 1\nintr 5\n"
	hosttest.Write(t, filepath.Join(factory.ProcDir, "stat"), "cpu  100 100 100 1000 100 10 10 10 50 0\n"+processors)
	hosttest.Write(t, filepath.Join(factory.ProcDir, "meminfo"), "MemTotal:       2000 kB\nMemFree:         100 kB\nMemAvailable:    250 kB\nSwapTotal:      4000 kB\nSwapFree:       1600 kB\n")
	hosttest.Write(t, filepath.Join(factory.ProcDir, "loadavg"), "52.00 9.00 8.00 26/1752 3043074\n")
	hosttest.Write(t, filepath.Join(factory.ProcDir, "mounts"), "/dev/sda1 / ext4 rw 0 0\n")
	hosttest.Write(t, filepath.Join(factory.ProcDir, "pressure", "cpu"), "some avg10=41.52 avg60=1.00 avg300=0.00 total=1\nfull avg10=9.00\n")
	hosttest.Write(t, filepath.Join(factory.ProcDir, "pressure", "io"), "some avg10=0.00 avg60=1.00 avg300=0.00 total=1\n")
	var g factory.Gauge
	if first := g.Read(); first[0].Fault == "" {
		t.Errorf("the use of the cpu is known from one reading: %+v", first)
	}
	hosttest.Write(t, filepath.Join(factory.ProcDir, "stat"), "cpu  110 105 105 1050 120 14 13 13 60 0\n"+processors)
	got := g.Read()
	if !strings.Contains(got[3].Fault, "no such file") {
		t.Errorf("a file that is missing: %+v", got[3])
	}
	got[3].Fault = "missing"
	want := []cloud.Measure{{Name: "cpu use", Value: 30}, {Name: "free memory", Value: 12.5}, {Name: "cpu pressure", Value: 41.5}, {Name: "memory pressure", Fault: "missing"}, {Name: "io pressure"},
		{Name: "swap", Value: 60}, {Name: "load", Value: 13, Of: "4"}}
	if !slices.Equal(got, want) {
		t.Errorf("%+v", got)
	}
	hosttest.Write(t, filepath.Join(factory.ProcDir, "meminfo"), "MemTotal: 2000 kB\nMemAvailable: 250 kB\nSwapTotal: 0 kB\nSwapFree: 0 kB\n")
	hosttest.Must(t, os.Remove(filepath.Join(factory.ProcDir, "loadavg")))
	hosttest.Must(t, os.Remove(filepath.Join(factory.ProcDir, "mounts")))
	without := g.Read()
	if !slices.Equal(without[1:3], want[1:3]) || slices.ContainsFunc(without, func(m cloud.Measure) bool { return m.Name == "swap" }) {
		t.Errorf("without swap, or with files that are missing, the others are %+v", without)
	}
	for _, name := range []string{"load", "memory disk"} {
		i := slices.IndexFunc(without, func(m cloud.Measure) bool { return m.Name == name })
		if i < 0 || !strings.Contains(without[i].Fault, "no such file") || factory.LimitsOf(engine.Balanced).Past(without[i]) != "" {
			t.Errorf("the %s of a file that is missing: %+v", name, without)
		}
	}
	hosttest.Must(t, os.Remove(filepath.Join(factory.ProcDir, "stat")))
	hosttest.Must(t, os.Remove(filepath.Join(factory.ProcDir, "meminfo")))
	if got := g.Read(); got[0].Fault == "" || got[1].Fault == "" {
		t.Errorf("what cannot be read has a value: %+v", got)
	}
}

type driven struct {
	t      *testing.T
	g      factory.Governor
	limits factory.Limits
	factory.Bounds
	now   time.Time
	start time.Time
	why   string
	by    string
}

func drive(t *testing.T, most int, down, up time.Duration) *driven {
	start := time.Now()
	return &driven{t: t, Bounds: factory.Bounds{Most: most}, now: start, start: start,
		limits: factory.Limits{CPU: 80, Memory: 10, Pressure: factory.Pressure{IO: 20}, Down: engine.Duration(down), Up: engine.Duration(up)}}
}

func (d *driven) reads(cpu float64) int {
	return d.sees(cloud.Measure{Name: factory.CpuUse, Value: cpu})
}

func (d *driven) sees(m ...cloud.Measure) int {
	d.t.Helper()
	d.Idle = d.limits.Idle(m)
	l := d.g.Next(d.now, d.limits, d.Bounds, m)
	d.now = d.now.Add(factory.Measuring)
	if l.Number < 1 || l.Number > l.Most || l.Most != d.Highest(l.Number) || l.Dynamic != d.Dynamic || l.Why == "" {
		d.t.Fatalf("%+v", l)
	}
	if d.why, d.by = l.Why, l.By; l.Number == l.Most && l.By != "" {
		d.t.Fatalf("a machine that takes all it can is limited by %s", l.By)
	}
	return l.Number
}

func (d *driven) expect(cpu float64, want ...int) {
	d.t.Helper()
	var got []int
	for range want {
		got = append(got, d.reads(cpu))
	}
	if !slices.Equal(got, want) {
		d.t.Fatalf("at %v%% the numbers are %v and not %v: %s", cpu, got, want, d.why)
	}
}

func TestTheNumberMovesByOneBetweenOneAndItems(t *testing.T) {
	d := drive(t, 3, 30*time.Second, 45*time.Second)
	d.expect(50, 3, 3, 3, 3, 3)
	d.expect(90, 3, 3, 2, 2, 2, 1, 1, 1, 1, 1)
	if !strings.Contains(d.why, "cpu use is 90% and the most is 80%, for 45s, and one item can always run") {
		t.Error(d.why)
	}
	if d.by != factory.CpuUse {
		t.Errorf("the number was lowered by %q", d.by)
	}
	d.expect(80, 1, 1, 1, 2, 2)
	if d.by != factory.CpuUse {
		t.Errorf("while it rises the number is held by %q", d.by)
	}
	d.expect(80, 2, 2, 3, 3, 3)
	d.Most = 2
	d.expect(50, 2)
	d.Most = 3
	d.expect(50, 3, 3)

	free := func(v float64) cloud.Measure { return cloud.Measure{Name: factory.FreeMemory, Value: v} }
	for name, m := range map[string]cloud.Measure{
		"io pressure is 21% and the most is 20%": {Name: "io pressure", Value: 21},
	} {
		d := drive(t, 2, 15*time.Second, time.Minute)
		if one, two := d.sees(m), d.sees(m); one != 2 || two != 1 || !strings.HasPrefix(d.why, name+", for 15s") || d.by != m.Name {
			t.Errorf("%s: %d, %d, %s, by %q", name, one, two, d.why, d.by)
		}
		hot := cloud.Measure{Name: factory.CpuUse, Value: 90}
		if d.sees(hot); d.by != m.Name {
			t.Errorf("%s: a measure that is past its limit only now holds the number: %q", name, d.by)
		}
		if d.sees(hot); d.by != factory.CpuUse {
			t.Errorf("%s: at the number 1 it is still held by %q", name, d.by)
		}
	}
	d = drive(t, 2, 15*time.Second, time.Minute)
	fine := []cloud.Measure{free(10), {Name: "io pressure", Value: 20}, {Name: "cpu pressure", Value: 99}, {Name: factory.CpuUse, Fault: "gone"}}
	if one, two := d.sees(fine...), d.sees(fine...); one != 2 || two != 2 || d.why != "all is within the limits" {
		t.Errorf("%d, %d, %s", one, two, d.why)
	}

	d = drive(t, 3, 15*time.Second, 15*time.Second)
	d.expect(90, 3, 2)
	d.Short = &cloud.Shortage{Measure: factory.FreeMemory, Why: "free memory is 5% and the least is 10%"}
	for range 10 {
		if n := d.sees(free(5), cloud.Measure{Name: factory.CpuUse, Value: 50}); n != 2 || d.why != "short of memory: "+d.Short.Why {
			t.Fatalf("while memory is short the number is %d: %s", n, d.why)
		}
	}
	d.expect(90, 2, 1)
	d.Short = nil
	d.expect(50, 1, 2)
}

func TestTheNumberFollowsTheLoadAndDoesNotSwing(t *testing.T) {
	d := drive(t, 4, time.Minute, 2*time.Minute)
	for range 20 {
		d.expect(30, 4)
	}
	d.expect(95, 4, 4, 4, 4)
	d.expect(30, 4, 4)
	d.expect(95, 4, 4, 4, 4, 3, 3, 3, 3, 3, 2)
	d.expect(30, 2, 2, 2, 2, 2, 2, 2, 2, 3, 3, 3, 3, 3, 3, 3, 3, 3, 4)
	for range 20 {
		d.expect(30, 4)
	}

	d = drive(t, 4, time.Minute, 2*time.Minute)
	d.expect(95, 4, 4, 4, 4, 3)
	for range 100 {
		d.expect(79, 3)
		d.expect(81, 3)
	}

	d = drive(t, 4, time.Minute, 2*time.Minute)
	var rises []time.Duration
	var fell time.Time
	for n := 4; len(rises) < 6; {
		cpu := 60.0
		if n > 3 {
			cpu = 90
		}
		at := d.now
		now := d.reads(cpu)
		if now < 3 {
			t.Fatalf("the number is %d, and 3 fit", now)
		}
		if now < n {
			fell = at
		}
		if now > n {
			rises = append(rises, at.Sub(fell)-factory.Measuring)
		}
		n = now
	}
	up := 2 * time.Minute
	if want := []time.Duration{up, 2 * up, 4 * up, 8 * up, 8 * up, 8 * up}; !slices.Equal(rises, want) {
		t.Errorf("the waits for a rise are %v and not %v", rises, want)
	}
	for n := 0; n < 100; n++ {
		d.reads(30)
	}
	d.expect(95, 4, 4, 4, 4, 3)
	d.expect(30, 3, 3, 3, 3, 3, 3, 3, 3, 4)
}

const (
	risesIdle = "this machine is idle and all its places are taken, so one item more is taken"
	waitsIdle = "this machine is idle, and one item more is taken at the next measurement before which no item began for 15s"
)

func TestAnIdleMachineTakesOneMoreAtItsNextMeasurement(t *testing.T) {
	d := drive(t, 3, time.Minute, 2*time.Minute)
	d.Begun, d.Settled = 3, true
	falls := func() {
		t.Helper()
		d.expect(90, 3, 3, 3, 3, 2)
	}
	for range 4 {
		falls()
		if d.expect(40, 3); d.why != risesIdle {
			t.Errorf("of the rise it says %q", d.why)
		}
		d.expect(40, 3)
	}
	falls()
	d.Settled = false
	if d.expect(40, 2, 2); d.why != waitsIdle {
		t.Errorf("before the next measurement it says %q", d.why)
	}
	d.Settled = true
	d.expect(40, 3)
	falls()
	if d.expect(41, slices.Repeat([]int{2}, 64)...); !strings.Contains(d.why, "of the 16m0s before one item more is taken") {
		t.Errorf("a machine that is not idle says %q", d.why)
	}
	d.expect(41, 3)
	falls()
	d.Begun = 1
	d.expect(40, 2, 2)
	d.Begun = 2
	d.expect(40, 3)

	type measures []cloud.Measure
	calm := cloud.Measure{Name: factory.CpuUse}
	for _, c := range []struct {
		of   string
		idle bool
		measures
	}{
		{engine.Balanced, true, measures{{Name: factory.CpuUse, Value: 42.5}, {Name: "cpu pressure", Value: 15}, {Name: "io pressure", Value: 5}, {Name: factory.FreeMemory, Value: 30}}},
		{engine.Balanced, false, measures{{Name: factory.CpuUse, Value: 42.6}}},
		{engine.Balanced, false, measures{calm, {Name: "cpu pressure", Value: 15.1}}},
		{engine.Balanced, false, measures{calm, {Name: "io pressure", Value: 5.1}}},
		{engine.Balanced, false, measures{calm, {Name: factory.FreeMemory, Value: 29.9}}},
		{engine.Balanced, true, measures{calm, {Name: "swap", Value: 50}, {Name: "memory disk", Value: 80}, {Name: "load", Value: 2}}},
		{engine.Balanced, false, measures{calm, {Name: "swap", Value: 50.1}}},
		{engine.Balanced, false, measures{{Name: "swap", Value: 1}, {Name: "load", Value: 0.1}}},
		{engine.Balanced, true, measures{calm, {Name: "memory pressure", Value: 5}}},
		{engine.Balanced, false, measures{calm, {Name: "memory pressure", Value: 5.1}}},
		{engine.Balanced, true, measures{calm, {Name: "io pressure", Fault: "gone"}}},
		{engine.Balanced, false, measures{{Name: factory.CpuUse, Fault: "gone"}, {Name: factory.FreeMemory, Value: 90}}},
		{engine.Server, true, measures{{Name: factory.CpuUse, Value: 100}, {Name: "cpu pressure", Value: 30}}},
		{engine.Server, false, measures{{Name: "cpu pressure", Value: 30.1}}},
	} {
		d := drive(t, 2, 0, 0)
		d.limits, d.Begun, d.Settled = factory.LimitsOf(c.of), 1, true
		d.g = factory.Governor{Number: 1, Wait: 1, Past: map[string]time.Time{}}
		if n := d.sees(c.measures...); (n == 2) != c.idle {
			t.Errorf("a %s machine at %+v takes %d: %s", c.of, c.measures, n, d.why)
		}
	}
}

func TestTheNumberStaysLowForAsLongAsTheLimitThatRanOut(t *testing.T) {
	const minutes = 4
	begins := func(most, long int) *driven {
		d := drive(t, 0, time.Minute, time.Minute)
		d.Dynamic, d.Holds, d.Begun, d.Settled = true, 4, 4, true
		d.g = factory.Governor{Number: 3, Dynamic: true, Wait: 1, Past: map[string]time.Time{}, Fewer: &cloud.Fewer{Most: most, Until: d.now.Add(time.Duration(long) * time.Minute)}}
		return d
	}
	low := func(number, long int) []int { return slices.Repeat([]int{number}, long*minutes) }

	d := begins(2, 45)
	d.expect(10, low(2, 45)...)
	d.expect(10, 3, 4)

	d = begins(2, 45)
	d.expect(60, low(2, 45)...)
	d.expect(60, 2, 2, 2, 2, 3)

	d = begins(2, 45)
	d.expect(90, 2, 2, 2, 2, 1)
	d.expect(10, low(2, 40)...)

	d = begins(3, 10)
	d.expect(10, low(3, 5)...)
	d.g.Fewer = d.g.Fewer.With(&cloud.Fewer{Most: 1, Until: d.now.Add(time.Minute)}, d.now)
	d.expect(10, low(1, 5)...)
	d.expect(10, 2)

	d = begins(1, 10)
	d.expect(10, low(1, 5)...)
	d.g.Fewer = d.g.Fewer.With(&cloud.Fewer{Most: 3, Until: d.now.Add(20 * time.Minute)}, d.now)
	d.expect(10, low(1, 20)...)
	d.expect(10, 2)
}

func TestAMachineThatFellHasTwoPlacesSoonAndTheSecondTestRunWaitsForTheLoadOfTheFirst(t *testing.T) {
	for name, c := range map[string]struct {
		service bool
		file    string
		cpu     int
		rounds  int
	}{
		"by hand":                            {false, "", 10, 1},
		"in the service":                     {true, "", 10, 1},
		"between idle and the limits":        {true, "", 50, 5},
		"idle by the limits of its file":     {true, "cpu = 100\ndown = \"1m\"\nup = \"1h\"\n", 50, 1},
		"not idle by the limits of its file": {true, "cpu = 60\ndown = \"1m\"\nup = \"3m\"\n", 40, 13},
	} {
		t.Run(name, func(t *testing.T) {
			folder := hosttest.OwnFolder(t)
			if c.file != "" {
				hosttest.Write(t, filepath.Join(folder, factory.OwnFile), "items = 3\n[load]\n"+c.file)
			}
			hosttest.Proc(t)
			w := hosttest.NewSmall(t)
			w.Stories(3)
			w.Parallel("", "")
			w.CheckPasses()
			w.Role.Know([]cloud.Host{{ID: 1, Machine: "this.lan", This: true}, {ID: 2, Machine: "other.lan"}})
			p, now, busy, all := &factory.Places{}, time.Now(), 0, 0
			if c.service {
				hosttest.Must(t, p.Joins([]string{w.Root}, now))
				w.LentBy(p)
			}
			reads := func(cpu, rounds, want int) {
				t.Helper()
				for range rounds {
					now, busy, all = now.Add(factory.Measuring), busy+cpu, all+100
					hosttest.Stat(t, busy, all-busy)
					hosttest.Must(t, w.Measure(t.Context(), now))
					hosttest.Must(t, w.KeepPlaces(t.Context(), now))
				}
				if o := w.OfferNow(); o.Items != want {
					t.Fatalf("at %d%% it offers %d places, and not %d: %s; %s", cpu, o.Items, want, o.Load.Why, p.Last.Why)
				}
			}
			says := func(want string) {
				t.Helper()
				if why := w.Kept().Why; why != want {
					t.Errorf("the factory says %q, and not %q", why, want)
				}
				if c.file != "" && p.Last.Why != want {
					t.Errorf("the machine says %q, and not %q", p.Last.Why, want)
				}
			}
			takes := func(id string) {
				t.Helper()
				if why := w.TakesIn(p, id, now); why != "" {
					t.Fatalf("%s gets no place: %s", id, why)
				}
			}
			hosttest.Stat(t, 0, 0)
			hosttest.Must(t, w.Measure(t.Context(), now))
			hosttest.Must(t, w.KeepPlaces(t.Context(), now))
			takes("sto_1")
			reads(100, 10, 1)
			if c.rounds > 1 {
				reads(c.cpu, c.rounds-1, 1)
				reads(c.cpu, 1, 2)
				return
			}
			reads(c.cpu, 1, 2)
			says(risesIdle)
			takes("sto_2")
			reads(c.cpu, 1, 2)
			says(waitsIdle)
			reads(c.cpu, 1, 3)
			says(risesIdle)
		})
	}
}

func TestTheLoadIsRenewedAtMostEvery15Seconds(t *testing.T) {
	w := hosttest.NewTrial(t)
	hosttest.Proc(t)
	w.ApplyNow()
	start := time.Now()
	reported := func() *cloud.Load { return w.Offer(t.Context()).Said().Load }
	var last *cloud.Load
	for i, c := range []struct {
		after int
		cpu   float64
	}{{0, -1}, {15, 100}, {20, 100}, {29, 100}, {30, 0}} {
		hosttest.Stat(t, []int{0, 100, 100, 100, 100}[i], []int{0, 0, 100, 200, 300}[i])
		hosttest.Must(t, w.Measure(t.Context(), start.Add(time.Duration(c.after)*time.Second)))
		now := reported()
		if c.cpu < 0 {
			if now != nil {
				t.Errorf("after %d seconds: %+v", c.after, now)
			}
			continue
		}
		if now == nil || now.Measures[0] != (cloud.Measure{Name: factory.CpuUse, Value: c.cpu}) || now.Number != 2 || now.Why == "" {
			t.Fatalf("after %d seconds: %+v", c.after, now)
		}
		if (c.after == 20 || c.after == 29) && !reflect.DeepEqual(now, last) {
			t.Errorf("after %d seconds other values go out: %+v and %+v", c.after, last, now)
		}
		last = now
	}
}

func TestWithoutAHighestNumberOnlyTheLoadEndsTheRise(t *testing.T) {
	d := drive(t, 0, 30*time.Second, 30*time.Second)
	d.Dynamic, d.Holds = true, 1
	for n := 1; n < 13; n++ {
		d.expect(50, n, n, n+1)
		d.Holds = n + 1
	}
	d.expect(90, 13, 13, 12, 12, 12, 11)
	for range 60 {
		d.reads(90)
	}
	d.expect(90, 1, 1)
	d.expect(50, 1)

	w := hosttest.NewSmall(t)
	hosttest.Proc(t)
	w.Stories(-1)
	w.Parallel("", "")
	w.CheckPasses()
	w.Role.Know([]cloud.Host{{ID: 1, Machine: "this.lan", This: true}, {ID: 2, Machine: "other.lan"}})
	for _, id := range []string{"sto_1", "sto_2", "sto_3"} {
		w.Count(id, 1)
	}
	now := time.Now()
	w.Recall(now)
	var numbers []int
	for i := range 11 {
		hosttest.Stat(t, 100*i, 0)
		hosttest.Must(t, w.Measure(t.Context(), now.Add(time.Duration(i)*factory.Measuring)))
		numbers = append(numbers, w.OfferNow().Items)
	}
	if !slices.Equal(numbers, []int{3, 3, 3, 3, 3, 2, 2, 2, 2, 2, 1}) {
		t.Errorf("a hot machine without any limit of its own offers %v", numbers)
	}
}

func TestAnIdleMachineOffersAtMostOneMoreThanItLastWorkedOn(t *testing.T) {
	begins := func(t *testing.T, most int) (w *hosttest.Trial, offers func(rounds, want int)) {
		w = hosttest.NewSmall(t)
		hosttest.Proc(t)
		w.Stories(most)
		w.Parallel("", "")
		w.CheckPasses()
		w.Role.Know([]cloud.Host{{ID: 1, Machine: "this.lan", This: true}, {ID: 2, Machine: "other.lan"}})
		now, all := time.Now(), 0
		w.Recall(now)
		return w, func(rounds, want int) {
			t.Helper()
			for range rounds {
				now, all = now.Add(factory.Measuring), all+100
				hosttest.Stat(t, 0, all)
				hosttest.Must(t, w.Measure(t.Context(), now))
			}
			if o := w.OfferNow(); o.Items != want || o.Load.Number != want {
				t.Fatalf("it offers %d of %+v, and not %d", o.Items, o.Load, want)
			}
		}
	}
	t.Run("idle from its start", func(t *testing.T) {
		_, offers := begins(t, -1)
		offers(40, 1)
	})
	t.Run("full and then with one place free", func(t *testing.T) {
		w, offers := begins(t, -1)
		w.Count("sto_1", 1)
		w.Count("sto_2", 1)
		w.Recall(time.Now())
		offers(1, 2)
		offers(1, 3)
		offers(40, 3)
		w.Count("sto_2", -1)
		w.Count("sto_1", -1)
		offers(40, 3)
	})
	t.Run("its number is taken away", func(t *testing.T) {
		w, offers := begins(t, -1)
		w.Sets("", "max_stories=8")
		w.Left(8, time.Now())
		w.Recall(time.Now())
		offers(1, 8)
		w.Sets("", "max_stories=-1")
		hosttest.Must(t, w.Measure(t.Context(), time.Now()))
		if o := w.OfferNow(); o.Items != 1 {
			t.Errorf("before the next measurement it offers %d", o.Items)
		}
		offers(40, 1)
	})
	t.Run("it starts again after a number was taken away", func(t *testing.T) {
		w, offers := begins(t, -1)
		w.Left(8, time.Now())
		w.Recall(time.Now())
		offers(40, 1)
	})
}

func TestAMachineTakesNoMoreStoriesThanItSaidAtItsStart(t *testing.T) {
	for _, c := range []struct{ said, want int }{{1, 1}, {0, 2}} {
		w := hosttest.NewSmall(t)
		hosttest.Proc(t)
		alias := func(name string) {
			w.Put(map[string]string{factory.MachinesFile: "[machines.\"other.lan\"]\nalias = \"" + name + "\"\n"})
		}
		alias("nut")
		w.Begun.MaxStories = c.said
		w.CheckPasses()
		w.Role.Know([]cloud.Host{{ID: 1, Machine: "this.lan", This: true}, {ID: 2, Machine: "other.lan"}})
		w.Count("sto_1", 1)
		now, all := time.Now(), 0
		w.Recall(now)
		calm := func(when string) {
			t.Helper()
			for range 40 {
				now, all = now.Add(factory.Measuring), all+100
				hosttest.Stat(t, 0, all)
				hosttest.Must(t, w.Measure(t.Context(), now))
			}
			if o := w.OfferNow(); o.Items != c.want {
				t.Errorf("%s a machine that said %d offers %d, and not %d", when, c.said, o.Items, c.want)
			}
		}
		calm("with one story")
		alias("box")
		calm("after an apply of another alias")
	}
}

func TestAMachineWithoutAHighestNumberTakesOneMoreWhenMarkedGatesFillItsPlaces(t *testing.T) {
	w := hosttest.NewSmall(t)
	hosttest.Proc(t)
	files := hosttest.ApartFlow(`"left", "right"`)
	files[factory.MachinesFile] = "max_stories = -1\n"
	w.Put(files)
	w.CheckPasses()
	w.Role.Know([]cloud.Host{{ID: 1, Machine: "this.lan", This: true}, {ID: 2, Machine: "other.lan"}})
	w.WithRevision("sto_1")
	w.BeginGate("sto_1", "left", factory.Worker)
	w.BeginGate("sto_1", "right", factory.Worker)
	now := time.Now()
	w.Recall(now)
	for i := range 40 {
		hosttest.Stat(t, 0, 100*(i+1))
		hosttest.Must(t, w.Measure(t.Context(), now.Add(time.Duration(i+1)*factory.Measuring)))
	}
	if o := w.OfferNow(); o.Items != 3 {
		t.Errorf("with two gates that each use a place it offers %d places, and not 3", o.Items)
	}
}

func TestTheLimitsHoldWithAndWithoutAHardLimitAndAnUnreadMeasureDoesNotCount(t *testing.T) {
	for name, limit := range map[string]string{"without parallel": "", "parallel": "[parallel]\nlimit = 3\n", "parallel without a limit": "[parallel]\n"} {
		for _, c := range []struct {
			when  string
			read  bool
			items int
		}{{"a hot machine", true, 1}, {"a machine that cannot be read", false, 3}} {
			t.Run(name+", "+c.when, func(t *testing.T) {
				w := hosttest.NewTrial(t)
				hosttest.Proc(t)
				w.Stories(3)
				w.Parallel("[machine]\n", "[machine]\n"+limit)
				w.Role.Know([]cloud.Host{{ID: 1, Machine: "this.lan", This: true}})
				start := time.Now()
				w.Left(2, start.Add(-5*time.Minute))
				w.Recall(start)
				for i := range 12 {
					if c.read {
						hosttest.Stat(t, 100*i, 0)
					}
					hosttest.Must(t, w.Measure(t.Context(), start.Add(time.Duration(i)*factory.Measuring)))
				}
				hosttest.Must(t, w.Learn(t.Context()))
				o := w.OfferNow()
				if got := w.Number(w.ReadConfig()); got != c.items || o.Items != c.items {
					t.Errorf("it takes %d items and offers %d, and not %d: %s", got, o.Items, c.items, o.Load.Why)
				}
				if m := o.Load.Measures[0]; m.Name != factory.CpuUse || (m.Fault == "") != c.read {
					t.Errorf("the load is shown as %+v", o.Load.Measures)
				}
			})
		}
	}
}

func TestABalancedAndAServerAreHeldBackByTheirOwnLimits(t *testing.T) {
	type limit struct {
		name         string
		within, past float64
	}
	for of, limits := range map[string][]limit{
		engine.Balanced: {{factory.CpuUse, 85, 85.1}, {"cpu pressure", 30, 30.1}, {"io pressure", 10, 10.1}, {"load", 2, 13}},
		engine.Server:   {{"cpu pressure", 60, 60.1}, {"io pressure", 10, 10.1}, {"load", 4, 13}},
	} {
		for _, l := range limits {
			d := drive(t, 3, 0, 0)
			d.limits = factory.LimitsOf(of)
			numbers := func(when string, value float64, want ...int) {
				t.Helper()
				var got []int
				for range want {
					got = append(got, d.sees(cloud.Measure{Name: l.name, Value: value}))
				}
				if !slices.Equal(got, want) {
					t.Errorf("a %s machine %s, with %s at %v, takes %v and not %v: %s", of, when, l.name, value, got, want, d.why)
				}
			}
			numbers("at its limit", l.within, 3, 3, 3, 3, 3, 3)
			numbers("past it for a minute", l.past, 3, 3, 3, 3, 2)
			if d.by != l.name {
				t.Errorf("a %s machine that is past the limit of %s is held back by %q", of, l.name, d.by)
			}
			numbers("within it for a minute", l.within, 2, 2, 2, 2, 3)
		}
	}
	for of, limits := range map[string][]limit{
		engine.Balanced: {{"swap", 50, 50.1}, {"memory disk", 80, 80.1}, {"load", 2, 2.1}},
		engine.Server:   {{"swap", 80, 80.1}, {"memory disk", 80, 80.1}, {"load", 4, 4.1}},
	} {
		for _, l := range limits {
			var g factory.Gauge
			back := func(value float64) int {
				return len(g.KeepsBack(time.Now(), []cloud.Measure{{Name: l.name, Value: value}}, factory.LimitsOf(of)))
			}
			if back(l.within) != 0 || back(l.past) != 1 {
				t.Errorf("a %s machine is not held back from above %v of %s on", of, l.within, l.name)
			}
		}
	}
	free := map[string][]cloud.Measure{
		engine.Balanced: {{Name: factory.FreeMemory}, {Name: "memory pressure", Value: 100}, {Name: "swap", Value: 100}, {Name: "memory disk", Value: 100}},
		engine.Server:   {{Name: factory.CpuUse, Value: 100}, {Name: factory.FreeMemory}, {Name: "memory pressure", Value: 100}},
	}
	for of, measures := range free {
		d := drive(t, 3, 0, 0)
		d.limits = factory.LimitsOf(of)
		for range 10 {
			if n := d.sees(measures...); n != 3 {
				t.Fatalf("a %s machine at %+v takes %d: %s", of, measures, n, d.why)
			}
		}
	}
}

func TestAMachineIsShortOfMemoryFromTheMeasurementThatFindsItUntilAMinuteWithinItsLimits(t *testing.T) {
	for of, limit := range map[string]struct{ least, most float64 }{engine.Balanced: {30, 10}, engine.Server: {10, 20}} {
		t.Run(of, func(t *testing.T) {
			least, most := limit.least, limit.most
			low := fmt.Sprintf("free memory is %v%% and the least is %v%%", least-0.1, least)
			hosttest.OwnFolder(t)
			hosttest.Proc(t)
			w := hosttest.NewSmall(t)
			w.Put(map[string]string{factory.MachinesFile: "max_stories = 3\nmachine_type = \"" + of + "\"\n"})
			m, now := &hosttest.Member{Trial: w}, time.Now()
			w.Recall(now)
			had := 0
			sees := func(when string, rounds int, free, pressure float64, want string) {
				t.Helper()
				for i := range rounds {
					now = now.Add(factory.Measuring)
					got := m.Memory(now, free, pressure)
					if got != want {
						t.Fatalf("%s, at measurement %d, it is short by %q, and not %q", when, i+1, got, want)
					}
					number := w.Loaded().Number
					if want != "" && had != 0 && number != had {
						t.Errorf("%s the number went from %d to %d", when, had, number)
					}
					if had = number; want == "" {
						had = 0
					}
				}
			}
			pressed := fmt.Sprintf("memory pressure is %v%% and the most is %v%%", most+0.1, most)
			sees("past its limit at the first measurement", 1, least-0.1, 0, low)
			w.Recall(now)
			sees("at both limits after a start", 4, least, most, low)
			sees("a minute later", 1, least, most, "")
			sees("at both limits", 3, least, most, "")
			sees("past the limit of the pressure", 8, 50, most+0.1, pressed)
			sees("within the limits for 45 seconds", 4, 50, 0, pressed)
			sees("past the other limit", 1, least-0.1, 0, pressed)
			sees("within them anew", 4, 50, 0, pressed)
			w.Recall(now)
			w.Number(w.ReadConfig())
			if got := m.ShortWhy(); got != pressed {
				t.Errorf("before the first measurement after a start it is short by %q", got)
			}
			sees("within the limits after a start", 4, 50, 0, pressed)
			sees("within them for a minute", 1, 50, 0, "")
			hosttest.Must(t, os.RemoveAll(filepath.Join(factory.ProcDir, "pressure")))
			hosttest.Must(t, os.Remove(filepath.Join(factory.ProcDir, "meminfo")))
			for range 3 {
				now = now.Add(factory.Measuring)
				hosttest.Must(t, w.Measure(t.Context(), now))
				if got := m.ShortWhy(); got != "" {
					t.Errorf("with nothing to read it is short by %q", got)
				}
			}
		})
	}

	hosttest.Write(t, filepath.Join(hosttest.OwnFolder(t), factory.OwnFile), "items = 3\n[load]\nmemory = 40\ndown = \"1m\"\nup = \"1m\"\n")
	hosttest.Proc(t)
	w := hosttest.NewSmall(t)
	w.Stories(3)
	w.Parallel("", "")
	m, p, now := &hosttest.Member{Trial: w}, &factory.Places{}, time.Now()
	hosttest.Must(t, p.Joins([]string{w.Root}, now))
	w.LentBy(p)
	w.Recall(now)
	for i := range 10 {
		now = now.Add(factory.Measuring)
		got := m.Memory(now, 39, 0)
		hosttest.Must(t, w.KeepPlaces(t.Context(), now))
		if want := "free memory is 39% and the least is 40%"; got != want || i != 0 && !strings.HasPrefix(p.Last.Why, "short of memory: "+want) || p.Last.Number != 1 {
			t.Fatalf("by the limit of the machine it is short by %q, with %d places: %s", got, p.Last.Number, p.Last.Why)
		}
	}
}

func TestAMachineBeginsWithThePlacesItHadOrTheItemsItStillHas(t *testing.T) {
	const (
		alone = "[machine]\n"
		held  = "[machine]\n[parallel]\nlimit = 4\n"
	)
	for name, c := range map[string]struct {
		config string
		places int
		ago    time.Duration
		broken bool
		items  int
		want   int
		why    string
		by     string
	}{
		"it stopped 59 minutes ago":          {alone, 3, 59 * time.Minute, false, 1, 3, "it began with the 3 places that it had when it stopped", factory.CpuUse},
		"it may have fewer now":              {alone, 9, 5 * time.Minute, false, 0, 4, "it began with the 4 places that it had when it stopped", ""},
		"it stopped 61 minutes ago":          {alone, 3, 61 * time.Minute, false, 2, 2, "it began with the 2 items that it still had", ""},
		"it never ran and has nothing":       {alone, 0, 0, false, 0, 1, "it began with one place, and had no item", ""},
		"what it left cannot be read":        {alone, 0, 0, true, 2, 2, "it began with the 2 items that it still had", ""},
		"it has more items than it may take": {alone, 3, 2 * time.Hour, false, 5, 4, "it began with the 5 items that it still had", ""},
		"with a hard limit":                  {held, 2, time.Minute, false, 0, 2, "it began with the 2 places that it had when it stopped", factory.CpuUse},
		"with a hard limit, and it was away": {held, 2, 2 * time.Hour, false, 1, 1, "it began with the 1 item that it still had", ""},
	} {
		t.Run(name, func(t *testing.T) {
			w := hosttest.NewSmall(t)
			hosttest.Proc(t)
			w.Stories(4)
			w.Parallel("[machine]\n", c.config)
			for i := range c.items {
				id := fmt.Sprintf("sto_%d", i+1)
				hosttest.Must(t, w.Book.Create(id, engine.Created{Title: id, Repository: "child"}, hosttest.Ann))
				w.Begin(id, factory.Worker)
			}
			now := time.Now()
			if c.places != 0 {
				w.Left(c.places, now.Add(-c.ago))
			}
			if c.broken {
				hosttest.Write(t, w.Runtime(factory.LoadFile), "{\"number\": 4")
			}
			w.Recall(now)
			hosttest.Must(t, w.Learn(t.Context()))
			config, err := w.Config(t.Context())
			hosttest.Must(t, err)
			o := w.Offer(t.Context()).Said()
			if got := w.Number(config); got != c.want || o.Items != c.want {
				t.Errorf("it begins with %d places and offers %d, and not %d", got, o.Items, c.want)
			}
			if l := w.Kept(); l.Number != c.want || l.Most != 4 || l.Why != c.why || l.By != c.by || !l.At.Equal(now) {
				t.Errorf("status is left %+v", l)
			}
		})
	}
	for name, c := range map[string]struct {
		ago, left time.Duration
		items     int
		want      int
	}{
		"a limit ran out before it stopped":             {5 * time.Minute, time.Minute, 0, 2},
		"a limit of hours ran out before it stopped":    {2 * time.Hour, time.Hour, 5, 2},
		"the time after a limit went by while it stood": {5 * time.Minute, -time.Minute, 0, 4},
	} {
		t.Run(name, func(t *testing.T) {
			w := hosttest.NewSmall(t)
			w.Stories(-1)
			w.Parallel("", "")
			for i := range c.items {
				w.Count(fmt.Sprintf("sto_%d", i+1), 1)
			}
			now := time.Now()
			less := &cloud.Fewer{Most: 2, Until: now.Add(c.left).Round(0), For: []cloud.Overran{{Item: "sto_1", Of: "step first", Limit: "3h0m0s"}}}
			w.LeftDynamic(4, less, now.Add(-c.ago))
			w.Recall(now)
			if got := w.Number(w.ReadConfig()); got != c.want {
				t.Errorf("it begins with %d places, and not %d", got, c.want)
			}
			if l := w.Kept(); l.Fewer.Same(less) != (c.left > 0) || strings.Contains(l.Why, less.String()) != (c.left > 0) {
				t.Errorf("status is left %+v", l)
			}
		})
	}
}

func TestTheNumberMovesByOneFromWhereItBegan(t *testing.T) {
	const began = "it began with the 2 places that it had when it stopped"
	begins := func(t *testing.T) (w *hosttest.Trial, reads func(busy, want int, says bool)) {
		w = hosttest.NewSmall(t)
		hosttest.Proc(t)
		w.Stories(4)
		w.Parallel("", "")
		now, all, used := time.Now(), 0, 0
		w.Left(2, now.Add(-time.Minute))
		w.Recall(now)
		hosttest.Stat(t, 0, 0)
		hosttest.Must(t, w.Measure(t.Context(), now))
		return w, func(busy, want int, says bool) {
			t.Helper()
			now, all, used = now.Add(factory.Measuring), all+100, used+busy
			hosttest.Stat(t, used, all-used)
			hosttest.Must(t, w.Measure(t.Context(), now))
			if l := w.Kept(); l.Number != want || strings.Contains(l.Why, began) != says {
				t.Fatalf("at %d%% the number is %d and not %d: %s", busy, l.Number, want, l.Why)
			}
		}
	}
	t.Run("it rises", func(t *testing.T) {
		w, reads := begins(t)
		if l := w.Kept(); l.Number != 2 || l.Why != began {
			t.Fatalf("before two readings: %+v", l)
		}
		for range 4 {
			reads(50, 2, true)
		}
		for range 5 {
			reads(50, 3, false)
		}
		reads(50, 4, false)
	})
	t.Run("it falls", func(t *testing.T) {
		_, reads := begins(t)
		for range 4 {
			reads(90, 2, true)
		}
		reads(90, 1, false)
		reads(50, 1, false)
	})
	t.Run("the machine may take fewer", func(t *testing.T) {
		w, reads := begins(t)
		reads(50, 2, true)
		w.Stories(1)
		w.Parallel("", "")
		reads(50, 1, false)
	})
}

func TestAMachineThatWasAwayCountsOnlyTheItemsThatTheOthersLeftIt(t *testing.T) {
	testutil.Beside(t)
	s := hosttest.NewSite(t, cloudtest.Migrated(t))
	s.Items = 3
	fl := s.Fleet(2, "",
		map[string]string{"small.toml": hosttest.TwoSteps, "rules.toml": hosttest.Seen}, map[string]string{"hold": hosttest.PerHost, "look": "true\n"})
	fl.Ready()
	b := fl.Hosts[1]
	b.Stop()
	for _, id := range []string{"sto_1", "sto_2"} {
		b.RaiseAt(id)
		b.Begin(id, "host 2")
	}
	b.Left(3, time.Now().Add(-2*time.Hour))
	b.ServeNow()
	b.Until("it holds the common ledger and counts again", func() bool {
		return slices.Equal(b.Events0(), fl.Hosts[0].Events0()) && b.Kept().Why == "it began with one place, and had no item"
	})
	if n := b.Kept().Number; n != 1 {
		t.Errorf("it begins with %d places", n)
	}
}

func TestAChangedSettingIsOfferedWithoutAnotherLookAtTheMachine(t *testing.T) {
	w := hosttest.NewSmall(t)
	hosttest.Proc(t)
	w.Stories(-1)
	w.Parallel("", "")
	w.Sets("", "max_stories=2")
	w.CheckPasses()
	w.Role.Know([]cloud.Host{{ID: 1, Machine: "this.lan", This: true}, {ID: 2, Machine: "other.lan"}})
	now := time.Now()
	offers := func(items int) {
		t.Helper()
		hosttest.Must(t, w.Measure(t.Context(), now))
		o := w.Offer(t.Context()).Said()
		if o.Items != items {
			t.Errorf("it offers %d items, and not %d", o.Items, items)
		}
	}
	offers(2)
	w.Sets("", "max_stories=1")
	offers(1)
	w.Sets("", "max_stories=5")
	offers(5)
}

func TestALoadCountsForAQuestionOnlyWhileItWasAsked(t *testing.T) {
	hosttest.Proc(t)
	w := hosttest.NewSmall(t)
	w.ApplyNow()
	start := time.Now()
	for name, c := range map[string]struct {
		free  []int
		began time.Duration
		want  bool
	}{
		"no reading":                                              {nil, 0, false},
		"the first reading after a start":                         {[]int{6}, 5 * time.Second, true},
		"past its limit before":                                   {[]int{6, 50, 50}, 20 * time.Second, false},
		"past its limit while it was asked":                       {[]int{50, 6, 50}, 10 * time.Second, true},
		"past its limit at the latest reading before a short one": {[]int{50, 6}, 20 * time.Second, true},
		"within its limits at the latest reading":                 {[]int{6, 50}, 20 * time.Second, false},
	} {
		w.Recall(start)
		for i, free := range c.free {
			hosttest.Write(t, filepath.Join(factory.ProcDir, "meminfo"), fmt.Sprintf("MemTotal: 100 kB\nMemAvailable: %d kB\n", free))
			hosttest.Must(t, w.Measure(t.Context(), start.Add(time.Duration(i)*factory.Measuring)))
		}
		if got := w.Gauge.StrainedSince(start.Add(c.began)); got != c.want {
			t.Errorf("%s: that it was under load is %t", name, got)
		}
	}
}

func groups(t *testing.T) {
	t.Helper()
	was := factory.CgroupDir
	factory.CgroupDir = t.TempDir()
	t.Cleanup(func() { factory.CgroupDir = was })
}

func quota(t *testing.T, most string) (throttled func(count int)) {
	t.Helper()
	groups(t)
	hosttest.Write(t, filepath.Join(factory.ProcDir, "pressure", "cpu"), "some avg10=90.00 avg60=1.00 avg300=0.00 total=1\n")
	hosttest.Write(t, filepath.Join(factory.ProcDir, "self", "cgroup"), "0::/user.slice/satelle.service\n")
	own := filepath.Join(factory.CgroupDir, "user.slice", "satelle.service")
	hosttest.Write(t, filepath.Join(own, "cpu.max"), most+"\n")
	return func(count int) {
		t.Helper()
		hosttest.Write(t, filepath.Join(own, "cpu.stat"), throttles(count))
	}
}

func throttles(count int) string {
	return fmt.Sprintf("usage_usec 5\nnr_periods 100\nnr_throttled %d\nthrottled_usec 7\n", count)
}

func holdsBack(processors float64) string {
	return fmt.Sprintf("; the processor quota of its service holds it back (processors: %v)", processors)
}

func TestStatusNamesTheProcessorQuotaThatHoldsItsServiceBack(t *testing.T) {
	const rounds = 7
	const own, above = "user.slice/satelle.service/", "user.slice/"
	type files map[string]string
	hosttest.Proc(t)
	start := time.Now()
	measures := func(t *testing.T, busy, hot int, group string, at func(round int) files) (seen []cloud.Load) {
		t.Helper()
		w := hosttest.NewTrial(t)
		groups(t)
		w.ApplyNow()
		held, err := w.Lock()
		hosttest.Must(t, err)
		defer held.Close()
		hosttest.Write(t, filepath.Join(factory.ProcDir, "self", "cgroup"), group)
		for i := range rounds {
			hosttest.Stat(t, busy*i, (100-busy)*i)
			pressure := 5
			if i >= hot {
				pressure = 90
			}
			hosttest.Write(t, filepath.Join(factory.ProcDir, "pressure", "cpu"), fmt.Sprintf("some avg10=%d.00 avg60=1.00 avg300=0.00 total=1\n", pressure))
			for name, text := range at(i) {
				hosttest.Write(t, filepath.Join(factory.CgroupDir, name), text)
			}
			hosttest.Must(t, w.Measure(t.Context(), start.Add(time.Duration(i)*factory.Measuring)))
			if i == 0 {
				continue
			}
			f, err := host.Look(t.Context(), w.Root, t.TempDir())
			hosttest.Must(t, err)
			s, err := f.Status(t.Context())
			f.Close()
			hosttest.Must(t, err)
			if s.Machine == nil {
				t.Fatalf("status shows no load after %d measurements", i+1)
			}
			seen = append(seen, *s.Machine)
		}
		return seen
	}
	type shape struct{ busy, hot int }
	without := map[shape][]cloud.Load{}
	const group = "4:cpu:/old\n0::/user.slice/satelle.service\n"
	for name, c := range map[string]struct {
		busy, hot int
		group     string
		at        func(round int) files
		until     int
		gives     float64
	}{
		"its own quota": {10, 0, group, func(i int) files {
			return files{own + "cpu.max": "300000 100000\n", own + "cpu.stat": throttles(4 + i)}
		}, rounds, 3},
		"a quota above it": {10, 0, group, func(i int) files {
			return files{own + "cpu.max": "max 100000\n", own + "cpu.stat": throttles(0), above + "cpu.max": "150000 100000\n", above + "cpu.stat": throttles(i)}
		}, rounds, 1.5},
		"the smaller of two": {10, 0, group, func(i int) files {
			return files{own + "cpu.max": "300000 100000\n", own + "cpu.stat": throttles(i), above + "cpu.max": "200000 100000\n", above + "cpu.stat": throttles(i)}
		}, rounds, 2},
		"beside a use of the cpu that is above its limit for longer": {100, 3, group, func(i int) files {
			return files{own + "cpu.max": "300000 100000\n", own + "cpu.stat": throttles(i)}
		}, rounds, 3},
		"a quota that throttles no more": {10, 0, group, func(i int) files {
			return files{own + "cpu.max": "300000 100000\n", own + "cpu.stat": throttles(4 + min(i, 3))}
		}, 3, 3},
		"a quota that throttled long ago": {10, 0, group, func(int) files {
			return files{own + "cpu.max": "300000 100000\n", own + "cpu.stat": throttles(9)}
		}, 0, 0},
		"no quota": {10, 0, group, func(i int) files {
			return files{own + "cpu.max": "max 100000\n", own + "cpu.stat": throttles(i)}
		}, 0, 0},
		"files that are missing": {10, 0, group, func(int) files { return nil }, 0, 0},
		"a quota that is not understood": {10, 0, group, func(i int) files {
			return files{own + "cpu.max": "many\n", own + "cpu.stat": throttles(i)}
		}, 0, 0},
		"a count that is not understood": {10, 0, group, func(int) files {
			return files{own + "cpu.max": "300000 100000\n", own + "cpu.stat": "nr_throttled often\n"}
		}, 0, 0},
		"only groups of the first version": {10, 0, "4:cpu:/user.slice/satelle.service\n", func(i int) files {
			return files{own + "cpu.max": "300000 100000\n", own + "cpu.stat": throttles(i)}
		}, 0, 0},
	} {
		t.Run(name, func(t *testing.T) {
			s := shape{c.busy, c.hot}
			if without[s] == nil {
				without[s] = measures(t, c.busy, c.hot, "", func(int) files { return nil })
			}
			want := slices.Clone(without[s])
			got := measures(t, c.busy, c.hot, c.group, c.at)
			if first, last := want[0].Number, want[len(want)-1].Number; first != 2 || last != 1 {
				t.Fatalf("the number goes from %d to %d, and not from 2 to 1", first, last)
			}
			for i := range want {
				if round := i + 1; round >= c.hot && round <= c.until {
					want[i].Why += holdsBack(c.gives)
				}
				if !reflect.DeepEqual(got[i], want[i]) {
					t.Errorf("at measurement %d status has\n%+v and not\n%+v", i+2, got[i], want[i])
				}
			}
		})
	}
}
