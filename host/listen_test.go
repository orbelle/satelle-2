package host

import (
	"context"
	"io"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/client"
	"github.com/orbelle/satelle/v2/cloud/store"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/internal/testutil"
)

type wired int

const (
	passes wired = iota
	broken
	unknown404
	standsIn
)

type wire struct {
	mu    sync.Mutex
	way   wired
	asked int
	open  map[*http.Request]context.CancelFunc
	texts chan string
}

type cutting struct {
	atomic.Bool
	wire *wire
}

func (c *cutting) Store(cut bool) {
	c.Bool.Store(cut)
	if cut {
		c.wire.mu.Lock()
		defer c.wire.mu.Unlock()
		c.wire.ends()
	}
}

func (l *wire) ends() {
	for _, end := range l.open {
		end()
	}
}

func (l *wire) goes(way wired) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.way, l.asked = way, 0; l.texts == nil {
		l.texts = make(chan string)
	}
	l.ends()
}

func (l *wire) now() (asked, open int) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.asked, len(l.open)
}

func (l *wire) takes(r *http.Request, cut *cutting) (*http.Request, wired, func()) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.asked++
	if cut.Load() || l.way == broken {
		return r, broken, func() {}
	}
	if l.way == unknown404 {
		return r, unknown404, func() {}
	}
	ctx, end := context.WithCancel(r.Context())
	r = r.WithContext(ctx)
	if l.open == nil {
		l.open = map[*http.Request]context.CancelFunc{}
	}
	l.open[r] = end
	return r, l.way, func() {
		end()
		l.mu.Lock()
		defer l.mu.Unlock()
		delete(l.open, r)
	}
}

func (l *wire) carry(w http.ResponseWriter, r *http.Request, cut *cutting, on http.Handler) {
	r, way, over := l.takes(r, cut)
	defer over()
	switch way {
	case broken:
		w.WriteHeader(http.StatusBadGateway)
	case unknown404:
		http.NotFound(w, r)
	case passes:
		on.ServeHTTP(w, r)
	case standsIn:
		w.Header().Set("Content-Type", "text/event-stream")
		silent := time.NewTicker(20 * time.Second)
		defer silent.Stop()
		for text := ":\n\n"; ; {
			io.WriteString(w, text)
			http.NewResponseController(w).Flush()
			select {
			case <-r.Context().Done():
				return
			case text = <-l.texts:
				if text == "" {
					return
				}
			case <-silent.C:
				text = ":\n\n"
			}
		}
	}
}

func (m *member) notifies(n int) {
	m.t.Helper()
	select {
	case m.wire.texts <- strings.Repeat("data: {}\n\n", n):
	case <-time.After(10 * time.Second):
		m.t.Fatal("no connection for notices takes a notice")
	}
}

func (m *member) readsToTheEnd() {
	m.t.Helper()
	m.wire.mu.Lock()
	m.wire.way = broken
	m.wire.mu.Unlock()
	m.notifies(0)
	m.hearsNothing()
}

func (m *member) listens() {
	m.t.Helper()
	m.until("its one connection for notices is open", func() bool {
		_, open := m.wire.now()
		return open == 1 && m.hearing.listens()
	})
}

func (m *member) listensWhereItCalls() bool {
	now, err := client.SignedIn(m.server)
	atServer := 0
	if now.Hub == m.server {
		atServer = 1
	}
	_, open := m.wire.now()
	return err == nil && m.hearing.listens() && open == atServer
}

func (m *member) hearsNothing() {
	m.t.Helper()
	m.until("its connection for notices is lost", func() bool {
		_, open := m.wire.now()
		return open == 0 && !m.hearing.listens()
	})
}

func (m *member) calls() <-chan struct{} {
	calls := make(chan struct{}, 10_000)
	m.whenAsking(func(r *http.Request) {
		if r.URL.Path == cloud.PrimePath {
			calls <- struct{}{}
		}
	})
	return calls
}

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

func (s *site) alone() *member {
	s.t.Helper()
	w := newSmall(s.t)
	w.apply()
	m := s.member(w, false)
	_, err := m.Join(s.t.Context(), m.server, "")
	must(s.t, err)
	m.wire.goes(standsIn)
	m.serve()
	m.listens()
	return m
}

func TestANoticeMakesAMachineCallAtOnce(t *testing.T) {
	t.Parallel()
	virtually(t, func(t *testing.T) {
		m := memorySite(t).alone()
		calls := m.calls()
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
			m.until("no call is under way", func() bool { return m.under.Load() == 0 })
			for len(calls) != 0 {
				<-calls
			}
			m.notifies(1)
			select {
			case <-calls:
				atOnce++
			case <-time.After(again / 2):
				follows("a notice")
			}
		}
		if atOnce < tries*9/10 {
			t.Errorf("only %d of %d notices led to a call well before the slow call", atOnce, tries)
		}
		m.listens()
	})
}

func TestAMachineThatListensCallsAtMostEveryFiveSeconds(t *testing.T) {
	t.Parallel()
	virtually(t, func(t *testing.T) {
		fl := outageOf(memorySite(t), "")
		idle := fl.joins()
		fl.hosts = append(fl.hosts, idle)
		fl.ready()
		a, b := fl.hosts[0], fl.hosts[1]
		fl.works(a, "sto_1")
		id := "sto_2"
		a.raise(id)
		a.until("another machine has a step", func() bool { who := a.runs(id); return who != "" && who != "host 1" })
		if a.runs(id) != "host 2" {
			b, idle = idle, b
		}
		b.until("it holds the step", b.share.holds)
		all := map[string]*member{"with work": b, "without work": idle}
		calls := map[string]<-chan struct{}{}
		for name, m := range all {
			m.wire.goes(standsIn)
			m.listens()
			calls[name] = m.calls()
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
			m.listens()
		}
		if !b.share.holds() || idle.share.holds() {
			t.Error("the step did not stay where it was")
		}
		for _, m := range fl.hosts {
			m.opens("sto_1")
			m.opens(id)
		}
		a.until("both end", func() bool { return a.ended("sto_1") && a.ended(id) })
	})
}

func TestNoticesDuringACallLeadToOneCallAfterIt(t *testing.T) {
	t.Parallel()
	virtually(t, func(t *testing.T) {
		m := memorySite(t).alone()
		calls, release := make(chan struct{}, 100), make(chan struct{})
		var held atomic.Bool
		m.whenAsking(func(r *http.Request) {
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
		m.notifies(1)
		m.until("a call is under way", func() bool { return !held.Load() })
		<-calls
		m.notifies(5)
		m.readsToTheEnd()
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
	})
}

func TestAStepIsDoneOnceWhenTheConnectionForNoticesIsLost(t *testing.T) {
	t.Parallel()
	const id = "sto_2"
	loses := func(fl *fleet, way wired) {
		for _, m := range fl.hosts {
			m.wire.goes(way)
		}
	}
	for name, do := range map[string]func(fl *fleet, a, b *member){
		"while the step is handed out": func(fl *fleet, a, b *member) {
			a.raise(id)
			a.until("it is given to the other machine", func() bool { return a.runs(id) == "host 2" })
			loses(fl, broken)
			a.hearsNothing()
			b.hearsNothing()
			b.opens(id)
		},
		"while the step runs": func(fl *fleet, a, b *member) {
			fl.works(b, id)
			loses(fl, broken)
			a.hearsNothing()
			b.hearsNothing()
			b.opens(id)
		},
		"when the result is sent": func(fl *fleet, a, b *member) {
			fl.works(b, id)
			var lost atomic.Bool
			b.whenAsking(func(r *http.Request) {
				b.share.mu.Lock()
				sends := false
				for _, t := range b.share.tasks {
					sends = sends || t.result != ""
				}
				b.share.mu.Unlock()
				if r.URL.Path == cloud.PrimePath && sends && lost.CompareAndSwap(false, true) {
					loses(fl, broken)
				}
			})
			b.opens(id)
			b.until("it sends its result", lost.Load)
			a.hearsNothing()
			b.hearsNothing()
		},
		"when it is open and no notice comes": func(fl *fleet, a, b *member) {
			loses(fl, standsIn)
			a.listens()
			b.listens()
			fl.works(b, id)
			b.opens(id)
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			virtually(t, func(t *testing.T) {
				fl := outageOf(memorySite(t), "")
				a, b := fl.hosts[0], fl.hosts[1]
				fl.ready()
				fl.works(a, "sto_1")
				a.listens()
				b.listens()
				do(fl, a, b)
				a.until("its result counts", func() bool { return a.ended(id) })
				fl.begins(id, 1)
				if started := a.did(id, engine.OpStarted); len(started) == 0 || started[0].Step != "first" || started[0].Worker != "host 2" {
					t.Errorf("the step was started as %+v", started)
				}
				if done, lapsed := a.finished(id, "first"), a.did(id, engine.OpLapsed); len(done) != 1 || done[0].Verdict != engine.Passed || len(lapsed) != 0 {
					t.Errorf("the step was finished as %+v, and lapsed as %+v", done, lapsed)
				}
				a.opens("sto_1")
				a.until("the other step ends", func() bool { return a.ended("sto_1") })
			})
		})
	}
	t.Run("an answer that a person gives meanwhile", func(t *testing.T) {
		testutil.OnTheRealClock(t, "it needs Postgres: the answer comes in through the server of the pages, which keeps it there")
		d := newDesk(t)
		d.a.serve()
		d.a.listens()
		d.a.wire.goes(broken)
		d.a.hearsNothing()
		d.a.raise("sto_1")
		_, asked := d.a.asks("sto_1")
		must(t, d.held.Send(t.Context(), store.Account{ID: d.account, Principal: "ann"}, "trial", cloud.Act{ID: "act_yes", What: cloud.ActAnswer, About: "sto_1", For: asked, Answer: cloud.Yes, Reason: "I like it"}))
		if e := d.settled("act_yes"); e.Operation != engine.OpFinished {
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
		all, tries := make([]noticeLine, machines), make([][]time.Time, machines)
		for i := range all {
			all[i].goes(client.SignIn{Hub: "https://example.com", Token: "token"}, "trial")
			loops.Go(func() {
				all[i].keeps(ctx, func(ctx context.Context, _ speaker, opened func()) {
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
				if all[i].listens() {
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
	t.Parallel()
	virtually(t, func(t *testing.T) {
		const id = "sto_2"
		fl := outageOf(memorySite(t), "")
		a, b := fl.hosts[0], fl.hosts[1]
		fl.ready()
		for _, m := range fl.hosts {
			m.wire.goes(unknown404)
			m.hearsNothing()
		}
		fl.works(a, "sto_1")
		fl.works(b, id)
		b.until("it has asked for the connection twice", func() bool { asked, _ := b.wire.now(); return asked >= 2 })
		calls := b.calls()
		<-time.After(30 * time.Second)
		if n := len(calls); n < 10 {
			t.Errorf("with work it made %d calls in 30 seconds", n)
		}
		b.hearsNothing()
		b.opens(id)
		a.opens("sto_1")
		a.until("both end", func() bool { return a.ended("sto_1") && a.ended(id) })
		fl.begins(id, 1)
		if done := a.finished(id, "first"); len(done) != 1 {
			t.Errorf("the step was finished as %+v", done)
		}
	})
}
