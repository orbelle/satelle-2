package store_test

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/cloud/offers"
	"github.com/orbelle/satelle/v2/cloud/offers/offertest"
	"github.com/orbelle/satelle/v2/cloud/store"
)

func (s stage) listens(t *testing.T, token string) (store.Machine, *store.Notices) {
	t.Helper()
	who, err := s.hub.Who(t.Context(), token)
	must(t, err)
	n, err := s.hub.Listen(t.Context(), token, who, "trial")
	must(t, err)
	t.Cleanup(n.Close)
	return who, n
}

func (d *desk) inBubble(t *testing.T, tracer pgx.QueryTracer) *desk {
	t.Helper()
	hub, err := store.OpenHub(t.Context(), d.Hub, tracer)
	must(t, err)
	t.Cleanup(hub.Close)
	in := *d
	in.t, in.hub = t, hub
	return &in
}

func told(n *store.Notices) (told, open bool) {
	select {
	case _, open = <-n.Told():
		return open, open
	default:
		return false, true
	}
}

type listener struct {
	name string
	who  store.Machine
	*store.Notices
}

func (d *desk) allListen(tokens map[string]string) (all []listener) {
	d.t.Helper()
	for name, token := range tokens {
		who, n := d.listens(d.t, token)
		all = append(all, listener{name, who, n})
	}
	return all
}

func heard(all []listener) (names []string) {
	time.Sleep(time.Second)
	for _, l := range all {
		if got, _ := told(l.Notices); got {
			names = append(names, l.name)
		}
	}
	slices.Sort(names)
	return names
}

func (d *desk) leading(more ...string) (led *desk, tokens map[string]string) {
	d.t.Helper()
	tokens = map[string]string{}
	for _, name := range append([]string{"prime"}, more...) {
		tokens[name] = d.token(d.t, d.ann.ID, "")
		who := d.enters(d.t, tokens[name])
		if name == "prime" {
			d.beat(d.t, d.prime, true)
			d.prime = who
			d.term = d.beat(d.t, who, false).Term
		}
	}
	return d, tokens
}

func of(all []listener, name string) store.Machine {
	return all[slices.IndexFunc(all, func(l listener) bool { return l.name == name })].who
}

func TestOnlyTheMachinesThatHaveToActAreToldAmongAHundredAndTwenty(t *testing.T) {
	t.Parallel()
	names := []string{"worker"}
	for i := range 118 {
		names = append(names, fmt.Sprintf("other %d", i))
	}
	outer, tokens := newDesk(t).leading(names...)
	everyone := append([]string{"prime"}, names...)
	slices.Sort(everyone)
	synctest.Test(t, func(t *testing.T) {
		d := outer.inBubble(t, nil)
		all := d.allListen(tokens)
		worker := of(all, "worker")
		d.beat(t, worker, false)
		if got := heard(all); !slices.Equal(got, everyone) {
			t.Fatalf("after connecting %v are told", got)
		}
		for _, one := range []struct {
			what string
			told []string
			do   func()
		}{
			{"an event", nil, func() { d.settle("ses_a") }},
			{"a lease", []string{"worker"}, func() { d.works(worker, 2) }},
			{"an act", []string{"prime"}, func() { d.send("act_a") }},
			{"a new prime", everyone, func() {
				d.beat(t, d.prime, true)
				if !d.beat(t, worker, false).Prime {
					t.Fatal("the worker is not prime")
				}
			}},
		} {
			one.do()
			if got := heard(all); !slices.Equal(got, one.told) {
				t.Errorf("%s tells %v, and not %v", one.what, got, one.told)
			}
		}
	})
}

func TestALeaseIsToldOnceItsEventIsHeld(t *testing.T) {
	t.Parallel()
	outer, tokens := newDesk(t).leading("worker")
	synctest.Test(t, func(t *testing.T) {
		d := outer.inBubble(t, nil)
		all := d.allListen(tokens)
		worker := of(all, "worker")
		d.beat(t, worker, false)
		heard(all)
		if !d.works(worker, 2) {
			t.Fatal("the lease is not given")
		}
		if got := heard(all); len(got) != 0 {
			t.Errorf("a lease whose event the server does not hold tells %v", got)
		}
		d.settle("ses_a")
		if got := heard(all); !slices.Equal(got, []string{"worker"}) {
			t.Errorf("the event of the lease tells %v", got)
		}
		if n := d.beat(t, worker, false); len(n.Leases) != 1 || n.Leases[0].Event != 2 || n.Head.Sequence < 2 {
			t.Errorf("the call after the notice gives %+v and the head %d", n.Leases, n.Head.Sequence)
		}
	})
}

func TestThePrimeIsToldWhenWhatAMachineCanTakeChanges(t *testing.T) {
	t.Parallel()
	outer, tokens := newDesk(t).leading("worker", "other")
	synctest.Test(t, func(t *testing.T) {
		d := outer.inBubble(t, nil)
		all := d.allListen(tokens)
		worker, other := of(all, "worker"), of(all, "other")
		heard(all)
		said := offers.Offer{}
		now := func(change func(o *offers.Offer)) func() {
			return func() {
				change(&said)
				offer, err := offers.Write(said)
				must(t, err)
				d.with(t, worker, cloud.Beat{Offer: offer})
			}
		}
		checks := func(state string, part cloud.Part) func(o *offers.Offer) {
			return func(o *offers.Offer) { o.Check = &cloud.Check{State: state, Parts: []cloud.Part{part}} }
		}
		for _, one := range []struct {
			what string
			do   func()
		}{
			{"it begins to serve", now(func(o *offers.Offer) { o.Items = 1 })},
			{"it has more places", now(func(o *offers.Offer) { o.Items = 3 })},
			{"it has fewer places", now(func(o *offers.Offer) { o.Items = 2 })},
			{"it is full", now(func(o *offers.Offer) { o.Full = "no memory is free" })},
			{"it has room again", now(func(o *offers.Offer) { o.Full = "" })},
			{"its check runs", now(checks(cloud.CheckRuns, cloud.Part{Name: "git"}))},
			{"a part of its check passes", now(checks(cloud.CheckRuns, cloud.Part{Name: "git", Passed: true}))},
			{"another part passes in its place", now(checks(cloud.CheckRuns, cloud.Part{Name: "tool go", Passed: true}))},
			{"its check passes", now(checks(cloud.CheckPassed, cloud.Part{Name: "tool go", Passed: true}))},
			{"its check fails", now(checks(cloud.CheckFailed, cloud.Part{Name: "tool go", Passed: true}))},
			{"it gets a tool", now(func(o *offers.Offer) { o.Has = []string{"tool go"} })},
			{"it lacks a commit", now(func(o *offers.Offer) { o.Lacks = map[string]string{"commit 1234": "not fetched"} })},
			{"another gives an offer of an odd form", func() { d.with(t, other, cloud.Beat{Offer: offertest.Of(`{"lacks":5,"check":[]}`)}) }},
			{"it has the commit", now(func(o *offers.Offer) { o.Lacks = nil })},
			{"it starts nothing new", now(func(o *offers.Offer) { o.Ends = true })},
			{"it leaves", func() { d.beat(t, worker, true) }},
			{"it serves again", now(func(o *offers.Offer) { o.Ends = false })},
			{"it falls silent", func() { d.unseen(t, time.Second, worker) }},
		} {
			one.do()
			if got := heard(all); !slices.Equal(got, []string{"prime"}) {
				t.Errorf("when %s, %v are told", one.what, got)
			}
		}
	})
}

func TestARenewalTellsNobody(t *testing.T) {
	t.Parallel()
	s := open(t)
	account, _ := s.ann(t)
	leads, first, second := s.token(t, account, ""), s.token(t, account, ""), s.token(t, account, "")
	who, err := s.hub.Who(t.Context(), leads)
	must(t, err)
	_, err = s.hub.Join(t.Context(), who, "trial", cloudtest.Ledger(1, "{}")[0], "")
	must(t, err)
	outer := &desk{stage: s, ann: store.Account{ID: account}, prime: who, term: s.beat(t, who, false).Term}
	synctest.Test(t, func(t *testing.T) {
		d := outer.inBubble(t, nil)
		worker, hears := d.listens(t, first)
		lasting := func(s *cloud.SessionRecord) { s.Until = s.Until.AddDate(100, 0, 0) }
		asker, _ := d.listens(t, second)
		_, prime := d.listens(t, leads)
		offer := func(n int) offertest.Received {
			at := time.Date(2026, 12, 28, 1, 2, n, 0, time.UTC).Format(time.RFC3339)
			return offertest.Of(fmt.Sprintf(`{"items":2,"full":"%d MB are free","has":["tool go"],"lacks":{"commit 1234":"tried %[1]d times"},
				"load":{"at":"%[2]s","number":2,"measures":[{"name":"cpu","value":%[1]d}]},
				"check":{"state":"passed","at":"%[2]s","parts":[{"name":"git","passed":true,"at":"%[2]s"}]}}`, n, at))
		}
		d.with(t, worker, cloud.Beat{Offer: offer(0)})
		d.beat(t, asker, false)
		lease := d.with(t, d.prime, cloud.Beat{Term: d.term, Gives: []cloud.Lease{{Event: 1, Host: worker.Host}}}).Leases[0].ID
		d.order(asker, "run_a")
		time.Sleep(1100 * time.Millisecond)
		for name, n := range map[string]*store.Notices{"worker": hears, "prime": prime} {
			if got, _ := told(n); !got {
				t.Errorf("the %s is not told when it has connected", name)
			}
		}
		for second := range 60 {
			d.with(t, d.prime, cloud.Beat{Term: d.term})
			d.with(t, worker, cloud.Beat{Holds: []cloud.Lease{{ID: lease}}, Offer: offer(second + 1), Sessions: []json.RawMessage{recorded(t, fmt.Sprint(second/2), second, lasting)}})
			d.beat(t, asker, false)
			d.order(asker, "run_a")
			time.Sleep(time.Second)
			for name, n := range map[string]*store.Notices{"worker": hears, "prime": prime} {
				if got, open := told(n); got || !open {
					t.Fatalf("in second %d a renewal tells the %s, or ends its connection (open: %v)", second, name, open)
				}
			}
		}
		d.with(t, d.prime, cloud.Beat{Term: d.term, Gives: []cloud.Lease{{Event: 1, Turn: 1, Host: worker.Host}}})
		time.Sleep(time.Second)
		if got, _ := told(hears); !got {
			t.Error("after the renewals a lease tells nobody")
		}
		if kept := d.recordsOf(t); len(kept) != 30 {
			t.Errorf("the calls left the records %q", kept)
		}
	})
}

func TestTheConnectionEndsWithTheMachineOrItsSignIn(t *testing.T) {
	t.Parallel()
	outer := newDesk(t)
	tokens := []string{outer.token(t, outer.ann.ID, ""), outer.token(t, outer.ann.ID, ""), outer.token(t, outer.ann.ID, "")}
	for _, token := range tokens {
		who, err := outer.hub.Who(t.Context(), token)
		must(t, err)
		outer.beat(t, who, false)
	}
	synctest.Test(t, func(t *testing.T) {
		d := outer.inBubble(t, nil)
		removed, gone := d.listens(t, tokens[0])
		_, revoked := d.listens(t, tokens[1])
		_, stays := d.listens(t, tokens[2])
		time.Sleep(6 * time.Second)
		all := map[string]*store.Notices{"removed machine": gone, "revoked sign-in": revoked, "other machine": stays}
		for name, n := range all {
			if got, open := told(n); !got || !open {
				t.Fatalf("the connection of the %s is not open and told before anything happened", name)
			}
		}
		must(t, outer.server.Remove(context.Background(), outer.ann.ID, "trial", removed.Host))
		must(t, outer.server.Revoke(context.Background(), tokens[1]))
		time.Sleep(20 * time.Second)
		for name, n := range all {
			told(n)
			if _, open := told(n); open != (n == stays) {
				t.Errorf("20 seconds later the connection of the %s is open: %v", name, open)
			}
		}
	})
}

type statements struct{ atomic.Int64 }

func (s *statements) TraceQueryStart(ctx context.Context, _ *pgx.Conn, _ pgx.TraceQueryStartData) context.Context {
	s.Add(1)
	return ctx
}

func (s *statements) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}

func TestMoreConnectionsCostTheDatabaseNoMoreStatements(t *testing.T) {
	t.Parallel()
	outer := newDesk(t)
	token := outer.token(t, outer.ann.ID, "")
	synctest.Test(t, func(t *testing.T) {
		var ran statements
		d := outer.inBubble(t, &ran)
		var minutes []int64
		for range 2 {
			for range 20 {
				d.listens(t, token)
			}
			time.Sleep(100 * time.Millisecond)
			before := ran.Load()
			time.Sleep(time.Minute)
			minutes = append(minutes, ran.Load()-before)
		}
		if minutes[0] == 0 || minutes[0] != minutes[1] {
			t.Errorf("a minute with 20 connections runs %d statements, and one with 40 runs %d", minutes[0], minutes[1])
		}
	})
}
