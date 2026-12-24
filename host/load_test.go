package host

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
)

func proc(t *testing.T) {
	t.Helper()
	old := procDir
	procDir = t.TempDir()
	t.Cleanup(func() { procDir = old })
}

func stat(t *testing.T, busy, idle int) {
	t.Helper()
	write(t, filepath.Join(procDir, "stat"), fmt.Sprintf("cpu  %d 0 0 %d 0 0 0 0 0 0\ncpu0 1 1 1 1 1 1 1 1 1 1\n", 1000+busy, 1000+idle))
}

func TestTheMeasuresOfAMachineAreRead(t *testing.T) {
	proc(t)
	write(t, filepath.Join(procDir, "stat"), "cpu  100 100 100 1000 100 10 10 10 50 0\ncpu0 1 1 1 1 1 1 1 1 1 1\n")
	write(t, filepath.Join(procDir, "meminfo"), "MemTotal:       2000 kB\nMemFree:         100 kB\nMemAvailable:    250 kB\n")
	write(t, filepath.Join(procDir, "pressure", "cpu"), "some avg10=41.52 avg60=1.00 avg300=0.00 total=1\nfull avg10=9.00\n")
	write(t, filepath.Join(procDir, "pressure", "io"), "some avg10=0.00 avg60=1.00 avg300=0.00 total=1\n")
	var g gauge
	if first := g.read(); first[0].Fault == "" {
		t.Errorf("the use of the cpu is known from one reading: %+v", first)
	}
	write(t, filepath.Join(procDir, "stat"), "cpu  110 105 105 1050 120 14 13 13 60 0\n")
	got := g.read()
	if !strings.Contains(got[3].Fault, "no such file") {
		t.Errorf("a file that is missing: %+v", got[3])
	}
	got[3].Fault = "missing"
	want := []cloud.Measure{{Name: "cpu use", Value: 30}, {Name: "free memory", Value: 12.5}, {Name: "cpu pressure", Value: 41.5}, {Name: "memory pressure", Fault: "missing"}, {Name: "io pressure"}}
	if !slices.Equal(got, want) {
		t.Errorf("%+v", got)
	}
	must(t, os.Remove(filepath.Join(procDir, "stat")))
	must(t, os.Remove(filepath.Join(procDir, "meminfo")))
	if got := g.read(); got[0].Fault == "" || got[1].Fault == "" {
		t.Errorf("what cannot be read has a value: %+v", got)
	}
}

type driven struct {
	t      *testing.T
	g      governor
	limits *Limits
	most   int
	now    time.Time
	start  time.Time
	why    string
	by     string
}

func drive(t *testing.T, most int, down, up time.Duration) *driven {
	start := time.Now()
	return &driven{t: t, most: most, now: start, start: start,
		limits: &Limits{CPU: 80, Memory: 10, Pressure: Pressure{IO: 20}, Down: engine.Duration(down), Up: engine.Duration(up)}}
}

func (d *driven) reads(cpu float64) int { return d.sees(cloud.Measure{Name: cpuUse, Value: cpu}) }

func (d *driven) sees(m ...cloud.Measure) int {
	d.t.Helper()
	l := d.g.next(d.now, d.limits, d.most, m)
	d.now = d.now.Add(measuring)
	if l.Number < 1 || l.Number > d.most || l.Most != d.most || l.Why == "" {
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
	if d.by != cpuUse {
		t.Errorf("the number was lowered by %q", d.by)
	}
	d.expect(80, 1, 1, 1, 2, 2)
	if d.by != cpuUse {
		t.Errorf("while it rises the number is held by %q", d.by)
	}
	d.expect(80, 2, 2, 3, 3, 3)
	d.most = 2
	d.expect(50, 2)
	d.most = 3
	d.expect(50, 3, 3)

	free := func(v float64) cloud.Measure { return cloud.Measure{Name: freeMemory, Value: v} }
	for name, m := range map[string]cloud.Measure{
		"free memory is 5% and the least is 10%":            free(5),
		"io pressure is 21% and the most is 20%":            {Name: "io pressure", Value: 21},
		"io pressure has a limit and cannot be read (gone)": {Name: "io pressure", Fault: "gone"},
	} {
		d := drive(t, 2, 15*time.Second, time.Minute)
		if one, two := d.sees(m), d.sees(m); one != 2 || two != 1 || !strings.HasPrefix(d.why, name+", for 15s") || d.by != m.Name {
			t.Errorf("%s: %d, %d, %s, by %q", name, one, two, d.why, d.by)
		}
		hot := cloud.Measure{Name: cpuUse, Value: 90}
		if d.sees(hot); d.by != m.Name {
			t.Errorf("%s: a measure that is past its limit only now holds the number: %q", name, d.by)
		}
		if d.sees(hot); d.by != cpuUse {
			t.Errorf("%s: at the number 1 it is still held by %q", name, d.by)
		}
	}
	d = drive(t, 2, 15*time.Second, time.Minute)
	fine := []cloud.Measure{free(10), {Name: "io pressure", Value: 20}, {Name: "cpu pressure", Value: 99}, {Name: "memory pressure", Fault: "gone"}}
	if one, two := d.sees(fine...), d.sees(fine...); one != 2 || two != 2 || d.why != "all is within the limits" {
		t.Errorf("%d, %d, %s", one, two, d.why)
	}
	d.limits = nil
	if n := d.reads(100); n != 2 || d.why != "machine.load is not set" {
		t.Errorf("without limits %d, %s", n, d.why)
	}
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
			rises = append(rises, at.Sub(fell)-measuring)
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

func TestTheLoadIsRenewedAtMostEvery15Seconds(t *testing.T) {
	w := newTrial(t)
	proc(t)
	w.apply()
	start := time.Now()
	reported := func() *cloud.Load {
		var o offer
		if text := w.offer(t.Context()); text != nil {
			must(t, json.Unmarshal(text, &o))
		}
		return o.Load
	}
	var last *cloud.Load
	for i, c := range []struct {
		after int
		cpu   float64
	}{{0, -1}, {15, 100}, {20, 100}, {29, 100}, {30, 0}} {
		stat(t, []int{0, 100, 100, 100, 100}[i], []int{0, 0, 100, 200, 300}[i])
		must(t, w.measure(t.Context(), start.Add(time.Duration(c.after)*time.Second)))
		now := reported()
		if c.cpu < 0 {
			if now != nil {
				t.Errorf("after %d seconds: %+v", c.after, now)
			}
			continue
		}
		if now == nil || now.Measures[0] != (cloud.Measure{Name: cpuUse, Value: c.cpu}) || now.Number != 2 || now.Why != "machine.load is not set" {
			t.Fatalf("after %d seconds: %+v", c.after, now)
		}
		if (c.after == 20 || c.after == 29) && !reflect.DeepEqual(now, last) {
			t.Errorf("after %d seconds other values go out: %+v and %+v", c.after, last, now)
		}
		last = now
	}
}

func TestAMachineWhoseLoadIsNotJudgedTakesAllItsItems(t *testing.T) {
	const (
		judged   = "machine.load"
		assumed  = "parallel"
		pressure = "machine.pressure"
	)
	limits := map[string]string{
		judged:   "[machine]\nitems = 3\n[machine.load]\ncpu = 80\ndown = \"15s\"\nup = \"1m\"\n",
		assumed:  "[parallel]\nlimit = 3\n",
		pressure: "[machine]\nitems = 3\n[machine.pressure]\ncpu = 30\n",
	}
	for name, c := range map[string]struct {
		machines string
		with     []string
		all      bool
	}{
		"dynamic is false":          {"[machines.\"this.lan\"]\ndynamic = false\n", []string{judged, assumed, pressure}, true},
		"dynamic is true":           {"[machines.\"this.lan\"]\ndynamic = true\n", []string{judged}, false},
		"the key is left out":       {"[machines.\"this.lan\"]\nalias = \"desk\"\n", []string{judged, assumed, pressure}, false},
		"only another one is named": {"[machines.other]\ndynamic = false\n", []string{judged}, false},
	} {
		for _, of := range c.with {
			t.Run(name+" with "+of, func(t *testing.T) {
				w := newTrial(t)
				proc(t)
				w.edit(configFile, "[machine]\nitems = 2\n", limits[of])
				write(t, filepath.Join(w.Root, folder, machinesFile), c.machines)
				git(t, w.Root, "add", "--all")
				git(t, w.Root, "commit", "--quiet", "-m", "Set the machines")
				w.apply()
				w.role.know([]cloud.Host{{ID: 1, Machine: "this.lan", This: true}})
				write(t, filepath.Join(procDir, "pressure", "cpu"), "some avg10=90.00 avg60=1.00 avg300=0.00 total=1\n")
				start := time.Now()
				for i := range 12 {
					stat(t, 100*i, 0)
					must(t, w.measure(t.Context(), start.Add(time.Duration(i)*measuring)))
				}
				must(t, w.learn(t.Context()))
				config, err := w.Config(t.Context())
				must(t, err)
				var o offer
				must(t, json.Unmarshal(w.offer(t.Context()), &o))
				why, full := w.room(t.Context(), engine.Action{Item: "sto_1"})
				items, refused := 3, of == pressure && !c.all
				if of != pressure && !c.all {
					items = 1
				}
				if got := w.number(config); got != items || o.Items != items {
					t.Errorf("it takes %d items and offers %d, and not %d", got, o.Items, items)
				}
				if full != refused || (o.Full != "") != refused {
					t.Errorf("it has no room: %t (%s), and offers %q", full, why, o.Full)
				}
				if said := o.Load.Why == "machines.toml has dynamic = false for this machine"; said != c.all {
					t.Errorf("the reason of the number is %q", o.Load.Why)
				}
				if o.Load.Measures[0] != (cloud.Measure{Name: cpuUse, Value: 100}) {
					t.Errorf("the load is not shown: %+v", o.Load.Measures)
				}
			})
		}
	}
}
