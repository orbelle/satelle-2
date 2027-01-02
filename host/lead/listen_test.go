package lead_test

import (
	"context"
	"net/http"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/client"
	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/cloud/store"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/hosttest"
	"github.com/orbelle/satelle/v2/internal/testutil"
)

func settles(t *testing.T, calls <-chan struct{}) {
	t.Helper()
	over := time.After(time.Minute)
	for {
		select {
		case <-calls:
		case <-time.After(3 * time.Second):
			return
		case <-over:
			t.Fatal("the machine does not come to rest")
		}
	}
}

func TestANoticeMakesAMachineCallAtOnce(t *testing.T) {
	testutil.Beside(t)
	m := hosttest.NewSite(t, cloudtest.Migrated(t)).Alone()
	calls := m.Calls()
	settles(t, calls)
	follows := func(what string) {
		t.Helper()
		select {
		case <-calls:
		case <-time.After(time.Minute):
			t.Fatal("no call follows " + what)
		}
	}
	follows("the last one by itself")
	const tries = 20
	atOnce := 0
	for range tries {
		m.Until("no call is under way", func() bool { return m.Under.Load() == 0 })
		for len(calls) != 0 {
			<-calls
		}
		m.Notifies(1)
		select {
		case <-calls:
			atOnce++
		case <-time.After(factory.Again / 2):
			follows("a notice")
		}
	}
	if atOnce < tries*9/10 {
		t.Errorf("only %d of %d notices led to a call well before the slow call", atOnce, tries)
	}
	m.Listens()
}

func TestAMachineThatListensCallsAtMostEveryFiveSeconds(t *testing.T) {
	testutil.Beside(t)
	fl := hosttest.OutageOf(hosttest.NewSite(t, cloudtest.Migrated(t)), "")
	idle := fl.Joins()
	fl.Hosts = append(fl.Hosts, idle)
	fl.Ready()
	a, b := fl.Hosts[0], fl.Hosts[1]
	fl.Works(a, "sto_1")
	id := "sto_2"
	a.RaiseAt(id)
	a.Until("another machine has a step", func() bool { who := a.Runs(id); return who != "" && who != "host 1" })
	if a.Runs(id) != "host 2" {
		b, idle = idle, b
	}
	b.Until("it holds the step", b.Share.Holds)
	all := map[string]*hosttest.Member{"with work": b, "without work": idle}
	calls := map[string]<-chan struct{}{}
	for name, m := range all {
		m.Wire.Goes(hosttest.StandsIn)
		m.Listens()
		calls[name] = m.Calls()
	}
	for _, of := range calls {
		settles(t, of)
	}
	before := map[string]int{}
	for name, of := range calls {
		before[name] = len(of)
	}
	<-time.After(30 * time.Second)
	for name, m := range all {
		if n := len(calls[name]) - before[name]; n < 2 || n > 7 {
			t.Errorf("a machine %s made %d calls in 30 seconds", name, n)
		}
		m.Listens()
	}
	if !b.Share.Holds() || idle.Share.Holds() {
		t.Error("the step did not stay where it was")
	}
	for _, m := range fl.Hosts {
		m.Opens("sto_1")
		m.Opens(id)
	}
	a.Until("both end", func() bool { return a.Ended("sto_1") && a.Ended(id) })
}

func TestNoticesDuringACallLeadToOneCallAfterIt(t *testing.T) {
	testutil.Beside(t)
	m := hosttest.NewSite(t, cloudtest.Migrated(t)).Alone()
	calls, release := make(chan struct{}, 100), make(chan struct{})
	var held atomic.Bool
	m.WhenAsking(func(r *http.Request) {
		if r.URL.Path != cloud.PrimePath {
			return
		}
		calls <- struct{}{}
		if held.CompareAndSwap(true, false) {
			<-release
		}
	})
	settles(t, calls)
	held.Store(true)
	m.Notifies(1)
	m.Until("a call is under way", func() bool { return !held.Load() })
	<-calls
	m.Notifies(5)
	m.ReadsToTheEnd()
	close(release)
	select {
	case <-calls:
	case <-time.After(3 * time.Second):
		t.Fatal("no call followed the one that was under way")
	}
	select {
	case <-calls:
		t.Error("the notices led to more than one call")
	case <-time.After(2 * time.Second):
	}
}

func TestAStepIsDoneOnceWhenTheConnectionForNoticesIsLost(t *testing.T) {
	testutil.Beside(t)
	const id = "sto_2"
	loses := func(fl *hosttest.Fleet, way hosttest.Wired) {
		for _, m := range fl.Hosts {
			m.Wire.Goes(way)
		}
	}
	for name, do := range map[string]func(fl *hosttest.Fleet, a, b *hosttest.Member){
		"while the step is handed out": func(fl *hosttest.Fleet, a, b *hosttest.Member) {
			a.RaiseAt(id)
			a.Until("it is given to the other machine", func() bool { return a.Runs(id) == "host 2" })
			loses(fl, hosttest.Broken)
			a.HearsNothing()
			b.HearsNothing()
			b.Opens(id)
		},
		"while the step runs": func(fl *hosttest.Fleet, a, b *hosttest.Member) {
			fl.Works(b, id)
			loses(fl, hosttest.Broken)
			a.HearsNothing()
			b.HearsNothing()
			b.Opens(id)
		},
		"when the result is sent": func(fl *hosttest.Fleet, a, b *hosttest.Member) {
			fl.Works(b, id)
			var lost atomic.Bool
			b.WhenAsking(func(r *http.Request) {
				b.Share.Mu.Lock()
				sends := false
				for _, t := range b.Share.Tasks {
					sends = sends || t.Result != ""
				}
				b.Share.Mu.Unlock()
				if r.URL.Path == cloud.PrimePath && sends && lost.CompareAndSwap(false, true) {
					loses(fl, hosttest.Broken)
				}
			})
			b.Opens(id)
			b.Until("it sends its result", lost.Load)
			a.HearsNothing()
			b.HearsNothing()
		},
		"when it is open and no notice comes": func(fl *hosttest.Fleet, a, b *hosttest.Member) {
			loses(fl, hosttest.StandsIn)
			a.Listens()
			b.Listens()
			fl.Works(b, id)
			b.Opens(id)
		},
	} {
		t.Run(name, func(t *testing.T) {
			testutil.Beside(t)
			hosttest.Virtually(t, func(t *testing.T) {
				fl := hosttest.OutageOf(hosttest.MemorySite(t), "")
				a, b := fl.Hosts[0], fl.Hosts[1]
				fl.Ready()
				fl.Works(a, "sto_1")
				a.Listens()
				b.Listens()
				do(fl, a, b)
				a.Until("its result counts", func() bool { return a.Ended(id) })
				fl.Begins(id, 1)
				if started := a.Did(id, engine.OpStarted); len(started) == 0 || started[0].Step != "first" || started[0].Worker != "host 2" {
					t.Errorf("the step was started as %+v", started)
				}
				if done, lapsed := a.Finished(id, "first"), a.Did(id, engine.OpLapsed); len(done) != 1 || done[0].Verdict != engine.Passed || len(lapsed) != 0 {
					t.Errorf("the step was finished as %+v, and lapsed as %+v", done, lapsed)
				}
				a.Opens("sto_1")
				a.Until("the other step ends", func() bool { return a.Ended("sto_1") })
			})
		})
	}
	t.Run("an answer that a person gives meanwhile", func(t *testing.T) {
		testutil.OnTheRealClock(t, "it needs Postgres: the answer comes in through the server of the pages, which keeps it there")
		d := hosttest.NewDesk(t)
		d.A.ServeNow()
		d.A.Listens()
		d.A.Wire.Goes(hosttest.Broken)
		d.A.HearsNothing()
		d.A.RaiseAt("sto_1")
		_, asked := d.A.Asks("sto_1")
		hosttest.Must(t, d.Held.Send(t.Context(), store.Account{ID: d.Account, Principal: "ann"}, "trial", cloud.Act{ID: "act_yes", What: cloud.ActAnswer, About: "sto_1", For: asked, Answer: cloud.Yes, Reason: "I like it"}))
		if e := d.Settled("act_yes"); e.Operation != engine.OpFinished {
			t.Errorf("the answer became %+v", e)
		}
	})
}

func TestTheTriesForALostConnectionGrowToAMinuteAndComeApart(t *testing.T) {
	const machines, refused = 20, 12
	synctest.Test(t, func(t *testing.T) {
		ctx, stop := context.WithCancel(t.Context())
		lost := make(chan struct{})
		var loops sync.WaitGroup
		defer loops.Wait()
		defer stop()
		all, tries := make([]factory.NoticeLine, machines), make([][]time.Time, machines)
		for i := range all {
			all[i].Goes(client.SignIn{Hub: "https://example.com", Token: "token"}, "trial")
			loops.Go(func() {
				all[i].Keeps(ctx, func(ctx context.Context, _ factory.Speaker, opened func()) {
					tries[i] = append(tries[i], time.Now())
					switch len(tries[i]) {
					case 1:
						opened()
						<-lost
					case refused + 2:
						opened()
						<-ctx.Done()
					}
				})
			})
		}
		listening := func() (n int) {
			synctest.Wait()
			for i := range all {
				if all[i].Listens() {
					n++
				}
			}
			return n
		}
		if n := listening(); n != machines {
			t.Fatalf("%d machines listen at first", n)
		}
		time.Sleep(time.Hour)
		cut := time.Now()
		close(lost)
		if n := listening(); n != 0 {
			t.Fatalf("%d machines listen after the loss", n)
		}
		time.Sleep(time.Hour)
		if n := listening(); n != machines {
			t.Fatalf("%d machines listen once the server answers again", n)
		}
		firsts := map[time.Time]bool{}
		var first, last time.Duration
		for i, at := range tries {
			if len(at) != refused+2 {
				t.Fatalf("machine %d tried %d times", i, len(at))
			}
			firsts[at[1]] = true
			var latest time.Duration
			for n, before := 1, cut; n < len(at); n++ {
				pause := at[n].Sub(before)
				if pause > time.Minute {
					t.Errorf("the pause before try %d is %s", n, pause)
				}
				if n == 1 {
					first += pause
				}
				before, latest = at[n], pause
			}
			last += latest
		}
		if last < 3*first {
			t.Errorf("the pauses do not grow: the first of all machines come to %s, and the last to %s", first, last)
		}
		if len(firsts) < machines/2 {
			t.Errorf("%d machines try again at only %d moments", machines, len(firsts))
		}
	})
}

func TestAMachineWorksWithAServerThatDoesNotKnowTheConnection(t *testing.T) {
	testutil.Beside(t)
	const id = "sto_2"
	fl := hosttest.OutageOf(hosttest.NewSite(t, cloudtest.Migrated(t)), "")
	a, b := fl.Hosts[0], fl.Hosts[1]
	fl.Ready()
	for _, m := range fl.Hosts {
		m.Wire.Goes(hosttest.Unknown404)
		m.HearsNothing()
	}
	fl.Works(a, "sto_1")
	fl.Works(b, id)
	b.Until("it has asked for the connection twice", func() bool { asked, _ := b.Wire.Now(); return asked >= 2 })
	calls := b.Calls()
	<-time.After(30 * time.Second)
	if n := len(calls); n < 10 {
		t.Errorf("with work it made %d calls in 30 seconds", n)
	}
	b.HearsNothing()
	b.Opens(id)
	a.Opens("sto_1")
	a.Until("both end", func() bool { return a.Ended("sto_1") && a.Ended(id) })
	fl.Begins(id, 1)
	if done := a.Finished(id, "first"); len(done) != 1 {
		t.Errorf("the step was finished as %+v", done)
	}
}
