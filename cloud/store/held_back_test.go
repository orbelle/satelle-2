package store_test

import (
	"fmt"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/cloud/offers/offertest"
	"github.com/orbelle/satelle/v2/cloud/store"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/ledger"
)

const forWork = "key for work"

var shortNow = offertest.Of(`{"load":{"short":{"measure":"free memory","why":"free memory is 9% and the least is 10%","since":"2027-01-01T08:05:45Z"}}}`)

type yard struct {
	stage
	t       *testing.T
	account int64
	kept    *heldLedger
	book    *engine.Book
	sent    int
	offers  map[int64]offertest.Received
	names   map[int64]string
	prime   store.Machine
	term    uint64
}

func newYard(t *testing.T, s stage) *yard {
	t.Helper()
	y := &yard{stage: s, t: t, kept: &heldLedger{}, offers: map[int64]offertest.Received{}, names: map[int64]string{}}
	y.account, _ = s.ann(t)
	var err error
	y.book, err = engine.Open(y.kept, "nut", func() time.Time { return lifeFrom })
	must(t, err)
	set, err := engine.Load("../pages/testdata/factory")
	must(t, err)
	set.People = map[string][]string{"ann": {"patron"}}
	_, err = y.book.Apply(set, owner)
	must(t, err)
	must(t, y.book.TakeRunning(nil, "", engine.Actor{Name: "satelle", Kind: ledger.KindSatelle}))
	opener := y.joins(cloud.ByPerson)
	y.calls(opener)
	y.sends()
	y.leaves(opener)
	return y
}

func (y *yard) joins(as string) store.Machine {
	y.t.Helper()
	var token string
	switch as {
	case forWork:
		token = y.withKey(y.t, y.keyOf(y.t, y.account, store.Secret(), "trial", true), "")
	case cloud.ByKey:
		token = y.withKey(y.t, y.key(y.t, y.account, store.Secret(), "trial"), "")
	default:
		token = y.signIn(y.t, y.account, "", as)
	}
	who, err := y.hub.Who(y.t.Context(), token)
	must(y.t, err)
	y.names[who.Host] = fmt.Sprintf("machine-%d", who.Host)
	cloudtest.Exec(y.t, y.Owner, fmt.Sprintf("UPDATE cloud.credentials SET machine = '%s' WHERE id = %d", y.names[who.Host], who.Host))
	_, err = y.hub.Join(y.t.Context(), who, "trial", y.kept.events[0], "")
	must(y.t, err)
	return who
}

func (y *yard) asks(who store.Machine, b cloud.Beat) cloud.Naming {
	y.t.Helper()
	b.Offer = y.offers[who.Host]
	n := y.with(y.t, who, b)
	if n.Prime {
		y.prime, y.term = who, n.Term
	}
	return n
}

func (y *yard) calls(who store.Machine) cloud.Naming {
	y.t.Helper()
	return y.asks(who, cloud.Beat{})
}

func (y *yard) leaves(who store.Machine) {
	y.t.Helper()
	y.asks(who, cloud.Beat{Leaves: true})
}

func (y *yard) sends() {
	y.t.Helper()
	_, err := y.hub.Add(y.t.Context(), y.prime, "trial", y.term, y.kept.events[max(y.sent, 1):])
	must(y.t, err)
	y.sent = len(y.kept.events)
}

func (y *yard) leadsAs(when string, who store.Machine) {
	y.t.Helper()
	if n := y.calls(who); !n.Prime || n.Yield {
		y.t.Fatalf("%s the machine that is to lead is told prime %t, yield %t", when, n.Prime, n.Yield)
	}
}

func (y *yard) yields(when string, who store.Machine) {
	y.t.Helper()
	if n := y.calls(who); !n.Prime || !n.Yield {
		y.t.Fatalf("%s the prime is told prime %t, yield %t", when, n.Prime, n.Yield)
	}
}

func (y *yard) waits(when string, who store.Machine) {
	y.t.Helper()
	if n := y.calls(who); n.Prime {
		y.t.Fatalf("%s a machine that is to wait is prime", when)
	}
}

func (y *yard) handsOver(when string, from, to store.Machine) {
	y.t.Helper()
	y.yields(when, from)
	y.waits(when+" before the hand-over", to)
	y.leaves(from)
	y.leadsAs(when, to)
	y.waits(when+" after the hand-over", from)
}

func (y *yard) chooses(who store.Machine) {
	y.t.Helper()
	must(y.t, y.leads(y.t, y.prime, y.term, who.Host))
}

func (y *yard) endsLease() {
	y.t.Helper()
	cloudtest.Exec(y.t, y.Owner, "UPDATE cloud.primes SET until = clock_timestamp()")
}

func (y *yard) within(steps int, prime, waiting store.Machine) {
	y.t.Helper()
	for i := range steps {
		y.away(y.t, step)
		y.waits(fmt.Sprintf("at step %d", i+1), waiting)
		y.leadsAs(fmt.Sprintf("at step %d", i+1), prime)
	}
}

var holdings = map[string]func(y *yard, who store.Machine, back bool){
	"short of memory": func(y *yard, who store.Machine, back bool) {
		y.offers[who.Host] = offertest.Received{}
		if back {
			y.offers[who.Host] = shortNow
		}
	},
	"max_stories 0": func(y *yard, who store.Machine, back bool) {
		y.t.Helper()
		to := ""
		if back {
			to = "0"
		}
		orchestrator := engine.Actor{Name: "orchestrator", Kind: ledger.KindAgent, Roles: []string{engine.Orchestrator}}
		must(y.t, y.book.SetRunning([]engine.RunningChange{{Key: engine.RunningMax, Machine: y.names[who.Host], To: to}}, "because", func(engine.Running) error { return nil }, orchestrator))
		y.sends()
	},
}

func forEachHolding(t *testing.T, opens func(*testing.T) stage, do func(y *yard, holds func(who store.Machine, back bool))) {
	for name, holds := range holdings {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			y := newYard(t, opens(t))
			do(y, func(who store.Machine, back bool) { t.Helper(); holds(y, who, back) })
		})
	}
}

func TestAMachineThatIsHeldBackIsNotNamedWhileAnotherCanLead(t *testing.T) {
	t.Parallel()
	signed := []string{cloud.ByPerson, cloud.ByKey, cloud.ByDevice, forWork}
	forEachHolding(t, open, func(y *yard, holds func(store.Machine, bool)) {
		opener := y.joins(cloud.ByPerson)
		y.leadsAs("at first", opener)
		held, free := map[string]store.Machine{}, map[string]store.Machine{}
		for _, as := range signed {
			held[as], free[as] = y.joins(as), y.joins(as)
			holds(held[as], true)
		}
		y.leaves(opener)
		for _, as := range signed {
			for _, other := range signed {
				when := fmt.Sprintf("held back by %s, beside one by %s,", as, other)
				back, can := held[as], free[other]
				y.leadsAs(when, can)
				y.endsLease()
				y.waits(when, back)
				y.leadsAs(when, can)
				y.lapse(y.t)
				y.leadsAs(when+" alone", back)
				y.waits(when+" back from its silence", can)
				y.handsOver(when+" beside one that was silent", back, can)
				y.leaves(back)
				y.leaves(can)
			}
		}
		back, can := held[cloud.ByPerson], free[cloud.ByDevice]
		y.leadsAs("alone before the outage", back)
		y.away(y.t, time.Hour)
		ms := minute.Milliseconds()
		if n := y.asks(can, cloud.Beat{Grace: &ms}); !n.Prime || n.Yield {
			y.t.Fatalf("after an outage the machine that can lead is told prime %t, yield %t", n.Prime, n.Yield)
		}
		if n := y.asks(back, cloud.Beat{Grace: &ms}); n.Prime {
			y.t.Error("after an outage the prime of before is named although it is held back")
		}
	})
}

func TestAPrimeThatIsHeldBackHandsOverAndLeadsAgainAfterFiveMinutes(t *testing.T) {
	t.Parallel()
	for name, chosen := range map[string]bool{"by its sign-in": false, "by the choice": true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			forEachHolding(t, withStoppedClock, func(y *yard, holds func(store.Machine, bool)) {
				first, other := y.joins(cloud.ByPerson), y.joins(cloud.ByDevice)
				if chosen {
					first, other = other, first
					y.leadsAs("before the choice", other)
					y.waits("before the choice", first)
					y.chooses(first)
					y.handsOver("after the choice", other, first)
				}
				y.leadsAs("at first", first)
				y.waits("at first", other)
				y.leadsAs("beside the other", first)

				holds(first, true)
				y.handsOver("held back", first, other)
				y.within(quietEnds+1, other, first)
				holds(first, false)
				y.waits("free", first)
				y.within(20, other, first)
				holds(first, true)
				y.waits("held back anew", first)
				y.within(3, other, first)
				holds(first, false)
				y.waits("free again", first)
				y.within(quietEnds-1, other, first)
				y.away(y.t, step)
				y.waits("after the 5 minutes", first)
				y.handsOver("after the 5 minutes", other, first)

				holds(first, true)
				y.handsOver("held back once more", first, other)
				holds(first, false)
				y.waits("free once more", first)
				y.leaves(other)
				y.leadsAs("with no other", first)
				y.waits("when the other is back", other)
				y.leadsAs("when the other is back", first)

				holds(first, true)
				y.handsOver("before another is named", first, other)
				third := y.joins(cloud.ByDevice)
				y.waits("before it is named", third)
				y.chooses(third)
				y.handsOver("when a third is named", other, third)
				holds(first, false)
				y.waits("beside the third", first)
				y.within(quietEnds+1, third, first)
			})
		})
	}
}

func TestWhenEveryMachineIsHeldBackOneLeadsAndKeepsTheLead(t *testing.T) {
	t.Parallel()
	forEachHolding(t, open, func(y *yard, holds func(store.Machine, bool)) {
		person, device := y.joins(cloud.ByPerson), y.joins(cloud.ByDevice)
		y.leadsAs("alone", device)
		holds(device, true)
		holds(person, true)
		y.leadsAs("held back alone", device)
		for range 3 {
			y.waits("beside a prime that is held back too", person)
			y.leadsAs("beside another that is held back", device)
		}
		y.endsLease()
		y.leadsAs("with no prime", person)
		y.waits("with no prime", device)
		y.leadsAs("beside the device", person)
		holds(device, false)
		y.waits("free", device)
		y.handsOver("beside one that is free", person, device)
	})
}

func TestAMachineNamedWhileItIsHeldBackLeadsUntilItIsHeldBackAnew(t *testing.T) {
	t.Parallel()
	forEachHolding(t, withStoppedClock, func(y *yard, holds func(store.Machine, bool)) {
		first, other := y.joins(cloud.ByPerson), y.joins(cloud.ByDevice)
		y.leadsAs("at first", other)
		holds(first, true)
		y.waits("held back", first)
		y.leadsAs("beside one that is held back", other)
		y.chooses(first)
		y.handsOver("after the choice", other, first)
		y.within(quietEnds+1, first, other)
		holds(first, false)
		y.leadsAs("when it is free", first)
		holds(first, true)
		y.handsOver("held back anew", first, other)

		holds(first, false)
		y.waits("within the 5 minutes", first)
		y.leadsAs("within the 5 minutes", other)
		y.chooses(first)
		y.handsOver("named within the 5 minutes", other, first)
		y.leadsAs("named within the 5 minutes", first)
	})
}

func TestAContainerThatStoppedForAMomentLeadsAgainBesideAMachineThatIsHeldBack(t *testing.T) {
	t.Parallel()
	for name, stops := range map[string]func(y *yard, container store.Machine){
		"it leaves in order": (*yard).leaves,
		"it is silent":       func(y *yard, _ store.Machine) { y.lapse(y.t) },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			y := newYard(t, open(t))
			container, person := y.joins(forWork), y.joins(cloud.ByPerson)
			y.leadsAs("at first", container)
			for _, holds := range holdings {
				holds(y, person, true)
			}
			y.waits("held back", person)
			y.leadsAs("beside the machine of a person", container)
			stops(y, container)
			y.leadsAs("while the container is away", person)
			y.waits("back again", container)
			y.handsOver("when the container is back", person, container)
			for range 3 {
				y.waits("held back", person)
				y.leadsAs("after it stopped for a moment", container)
			}
		})
	}
}
