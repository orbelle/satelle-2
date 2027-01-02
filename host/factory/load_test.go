package factory_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/hosttest"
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

func TestTheNumberMovesByOneBetweenOneAndItems(t *testing.T) {
	d := hosttest.Drive(t, 3, 30*time.Second, 45*time.Second)
	d.Expect(50, 3, 3, 3, 3, 3)
	d.Expect(90, 3, 3, 2, 2, 2, 1, 1, 1, 1, 1)
	if !strings.Contains(d.Why, "cpu use is 90% and the most is 80%, for 45s, and one item can always run") {
		t.Error(d.Why)
	}
	if d.By != factory.CpuUse {
		t.Errorf("the number was lowered by %q", d.By)
	}
	d.Expect(80, 1, 1, 1, 2, 2)
	if d.By != factory.CpuUse {
		t.Errorf("while it rises the number is held by %q", d.By)
	}
	d.Expect(80, 2, 2, 3, 3, 3)
	d.Most = 2
	d.Expect(50, 2)
	d.Most = 3
	d.Expect(50, 3, 3)

	free := func(v float64) cloud.Measure { return cloud.Measure{Name: factory.FreeMemory, Value: v} }
	for name, m := range map[string]cloud.Measure{
		"io pressure is 21% and the most is 20%": {Name: "io pressure", Value: 21},
	} {
		d := hosttest.Drive(t, 2, 15*time.Second, time.Minute)
		if one, two := d.Sees(m), d.Sees(m); one != 2 || two != 1 || !strings.HasPrefix(d.Why, name+", for 15s") || d.By != m.Name {
			t.Errorf("%s: %d, %d, %s, by %q", name, one, two, d.Why, d.By)
		}
		hot := cloud.Measure{Name: factory.CpuUse, Value: 90}
		if d.Sees(hot); d.By != m.Name {
			t.Errorf("%s: a measure that is past its limit only now holds the number: %q", name, d.By)
		}
		if d.Sees(hot); d.By != factory.CpuUse {
			t.Errorf("%s: at the number 1 it is still held by %q", name, d.By)
		}
	}
	d = hosttest.Drive(t, 2, 15*time.Second, time.Minute)
	fine := []cloud.Measure{free(10), {Name: "io pressure", Value: 20}, {Name: "cpu pressure", Value: 99}, {Name: factory.CpuUse, Fault: "gone"}}
	if one, two := d.Sees(fine...), d.Sees(fine...); one != 2 || two != 2 || d.Why != "all is within the limits" {
		t.Errorf("%d, %d, %s", one, two, d.Why)
	}

	d = hosttest.Drive(t, 3, 15*time.Second, 15*time.Second)
	d.Expect(90, 3, 2)
	d.Short = &cloud.Shortage{Measure: factory.FreeMemory, Why: "free memory is 5% and the least is 10%"}
	for range 10 {
		if n := d.Sees(free(5), cloud.Measure{Name: factory.CpuUse, Value: 50}); n != 2 || d.Why != "short of memory: "+d.Short.Why {
			t.Fatalf("while memory is short the number is %d: %s", n, d.Why)
		}
	}
	d.Expect(90, 2, 1)
	d.Short = nil
	d.Expect(50, 1, 2)
}

func TestTheNumberFollowsTheLoadAndDoesNotSwing(t *testing.T) {
	d := hosttest.Drive(t, 4, time.Minute, 2*time.Minute)
	for range 20 {
		d.Expect(30, 4)
	}
	d.Expect(95, 4, 4, 4, 4)
	d.Expect(30, 4, 4)
	d.Expect(95, 4, 4, 4, 4, 3, 3, 3, 3, 3, 2)
	d.Expect(30, 2, 2, 2, 2, 2, 2, 2, 2, 3, 3, 3, 3, 3, 3, 3, 3, 3, 4)
	for range 20 {
		d.Expect(30, 4)
	}

	d = hosttest.Drive(t, 4, time.Minute, 2*time.Minute)
	d.Expect(95, 4, 4, 4, 4, 3)
	for range 100 {
		d.Expect(79, 3)
		d.Expect(81, 3)
	}

	d = hosttest.Drive(t, 4, time.Minute, 2*time.Minute)
	var rises []time.Duration
	var fell time.Time
	for n := 4; len(rises) < 6; {
		cpu := 60.0
		if n > 3 {
			cpu = 90
		}
		at := d.Now
		now := d.Reads(cpu)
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
		d.Reads(30)
	}
	d.Expect(95, 4, 4, 4, 4, 3)
	d.Expect(30, 3, 3, 3, 3, 3, 3, 3, 3, 4)
}

func TestAnIdleMachineTakesOneMoreAtItsNextMeasurement(t *testing.T) {
	d := hosttest.Drive(t, 3, time.Minute, 2*time.Minute)
	d.Begun, d.Settled = 3, true
	falls := func() {
		t.Helper()
		d.Expect(90, 3, 3, 3, 3, 2)
	}
	for range 4 {
		falls()
		if d.Expect(40, 3); d.Why != hosttest.RisesIdle {
			t.Errorf("of the rise it says %q", d.Why)
		}
		d.Expect(40, 3)
	}
	falls()
	d.Settled = false
	if d.Expect(40, 2, 2); d.Why != hosttest.WaitsIdle {
		t.Errorf("before the next measurement it says %q", d.Why)
	}
	d.Settled = true
	d.Expect(40, 3)
	falls()
	if d.Expect(41, slices.Repeat([]int{2}, 64)...); !strings.Contains(d.Why, "of the 16m0s before one item more is taken") {
		t.Errorf("a machine that is not idle says %q", d.Why)
	}
	d.Expect(41, 3)
	falls()
	d.Begun = 1
	d.Expect(40, 2, 2)
	d.Begun = 2
	d.Expect(40, 3)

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
		d := hosttest.Drive(t, 2, 0, 0)
		d.Limits, d.Begun, d.Settled = factory.LimitsOf(c.of), 1, true
		d.G = factory.Governor{Number: 1, Wait: 1, Past: map[string]time.Time{}}
		if n := d.Sees(c.measures...); (n == 2) != c.idle {
			t.Errorf("a %s machine at %+v takes %d: %s", c.of, c.measures, n, d.Why)
		}
	}
}

func TestTheNumberStaysLowForAsLongAsTheLimitThatRanOut(t *testing.T) {
	const minutes = 4
	begins := func(most, long int) *hosttest.Driven {
		d := hosttest.Drive(t, 0, time.Minute, time.Minute)
		d.Dynamic, d.Holds, d.Begun, d.Settled = true, 4, 4, true
		d.G = factory.Governor{Number: 3, Dynamic: true, Wait: 1, Past: map[string]time.Time{}, Fewer: &cloud.Fewer{Most: most, Until: d.Now.Add(time.Duration(long) * time.Minute)}}
		return d
	}
	low := func(number, long int) []int { return slices.Repeat([]int{number}, long*minutes) }

	d := begins(2, 45)
	d.Expect(10, low(2, 45)...)
	d.Expect(10, 3, 4)

	d = begins(2, 45)
	d.Expect(60, low(2, 45)...)
	d.Expect(60, 2, 2, 2, 2, 3)

	d = begins(2, 45)
	d.Expect(90, 2, 2, 2, 2, 1)
	d.Expect(10, low(2, 40)...)

	d = begins(3, 10)
	d.Expect(10, low(3, 5)...)
	d.G.Fewer = d.G.Fewer.With(&cloud.Fewer{Most: 1, Until: d.Now.Add(time.Minute)}, d.Now)
	d.Expect(10, low(1, 5)...)
	d.Expect(10, 2)

	d = begins(1, 10)
	d.Expect(10, low(1, 5)...)
	d.G.Fewer = d.G.Fewer.With(&cloud.Fewer{Most: 3, Until: d.Now.Add(20 * time.Minute)}, d.Now)
	d.Expect(10, low(1, 20)...)
	d.Expect(10, 2)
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
			d := hosttest.Drive(t, 3, 0, 0)
			d.Limits = factory.LimitsOf(of)
			numbers := func(when string, value float64, want ...int) {
				t.Helper()
				var got []int
				for range want {
					got = append(got, d.Sees(cloud.Measure{Name: l.name, Value: value}))
				}
				if !slices.Equal(got, want) {
					t.Errorf("a %s machine %s, with %s at %v, takes %v and not %v: %s", of, when, l.name, value, got, want, d.Why)
				}
			}
			numbers("at its limit", l.within, 3, 3, 3, 3, 3, 3)
			numbers("past it for a minute", l.past, 3, 3, 3, 3, 2)
			if d.By != l.name {
				t.Errorf("a %s machine that is past the limit of %s is held back by %q", of, l.name, d.By)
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
		d := hosttest.Drive(t, 3, 0, 0)
		d.Limits = factory.LimitsOf(of)
		for range 10 {
			if n := d.Sees(measures...); n != 3 {
				t.Fatalf("a %s machine at %+v takes %d: %s", of, measures, n, d.Why)
			}
		}
	}
}
