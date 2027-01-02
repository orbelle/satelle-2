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
			says(hosttest.RisesIdle)
			takes("sto_2")
			reads(c.cpu, 1, 2)
			says(hosttest.WaitsIdle)
			reads(c.cpu, 1, 3)
			says(hosttest.RisesIdle)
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
	d := hosttest.Drive(t, 0, 30*time.Second, 30*time.Second)
	d.Dynamic, d.Holds = true, 1
	for n := 1; n < 13; n++ {
		d.Expect(50, n, n, n+1)
		d.Holds = n + 1
	}
	d.Expect(90, 13, 13, 12, 12, 12, 11)
	for range 60 {
		d.Reads(90)
	}
	d.Expect(90, 1, 1)
	d.Expect(50, 1)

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
