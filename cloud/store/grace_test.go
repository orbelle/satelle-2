package store_test

import (
	"fmt"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/cloud/store"
)

const minute = time.Minute

func (s stage) after(t *testing.T, who store.Machine, grace time.Duration) cloud.Naming {
	t.Helper()
	ms := grace.Milliseconds()
	return s.with(t, who, cloud.Beat{Grace: &ms})
}

func (s stage) away(t *testing.T, d time.Duration) {
	t.Helper()
	by := fmt.Sprintf("interval '%d milliseconds'", d.Milliseconds())
	cloudtest.Exec(t, s.Owner, "ALTER TABLE cloud.primes DISABLE TRIGGER one_prime",
		"UPDATE cloud.primes SET until = until - "+by, "UPDATE cloud.hosts SET seen = seen - "+by+", serves = serves - "+by+", grace = grace - "+by+", lost = lost - "+by+", freed = freed - "+by,
		"UPDATE cloud.leases SET until = until - "+by, "ALTER TABLE cloud.primes ENABLE TRIGGER one_prime")
}

func TestAC2ThePrimeOfBeforeIsNamedWhenItAsksWithinTheGrace(t *testing.T) {
	t.Parallel()
	for name, away := range map[string]time.Duration{"the lease still runs": 19 * time.Second, "the lease has ended": time.Hour} {
		s := open(t)
		account, _ := s.ann(t)
		old, other := s.joined(t, account, "person"), s.joined(t, account, "person")
		first := s.beat(t, old, false)
		s.beat(t, other, false)
		s.away(t, away)
		if n := s.after(t, other, minute); n.Prime {
			t.Fatalf("AC2: %s: the first to ask is prime: %+v", name, n)
		}
		s.away(t, 2*time.Second)
		if n := s.beat(t, other, false); n.Prime {
			t.Fatalf("AC2: %s: it is prime at its next beat, in the grace: %+v", name, n)
		}
		n := s.after(t, old, minute)
		if !n.Prime || n.Term <= first.Term {
			t.Fatalf("AC2: %s: the prime of before is not named: %+v after %+v", name, n, first)
		}
		if n := s.beat(t, other, false); n.Prime {
			t.Errorf("AC2: %s: two are prime: %+v", name, n)
		}
		if left := count(t, connect(t, s.Owner), "SELECT count(*) FROM cloud.hosts WHERE grace IS NOT NULL"); left != 0 {
			t.Errorf("AC2: %s: %d graces are left when a host is prime", name, left)
		}
	}
	s := open(t)
	account, _ := s.ann(t)
	device, person := s.joined(t, account, "device"), s.joined(t, account, "person")
	s.beat(t, device, false)
	s.beat(t, person, true)
	s.away(t, time.Hour)
	if s.after(t, person, minute).Prime {
		t.Fatal("AC2: a person's host is named before the device could send its events")
	}
	if n := s.after(t, device, minute); !n.Prime || n.Yield {
		t.Fatalf("AC2: a device that was prime: %+v", n)
	}
	if n := s.beat(t, device, false); !n.Prime || !n.Yield {
		t.Errorf("AC2: a device does not yield at its next beat: %+v", n)
	}
}

func TestAC2TheGraceBeginsWhenTheServerAnswersAndEnds(t *testing.T) {
	t.Parallel()
	s := open(t)
	account, _ := s.ann(t)
	old, other := s.joined(t, account, "person"), s.joined(t, account, "person")
	s.beat(t, old, false)
	s.beat(t, other, false)
	s.away(t, time.Hour)
	if s.after(t, other, minute).Prime {
		t.Fatal("AC2: the grace does not begin when the server answers")
	}
	s.away(t, 40*time.Second)
	if s.after(t, other, minute).Prime {
		t.Fatal("AC2: a second outage in the grace does not begin it again")
	}
	s.away(t, 50*time.Second)
	cloudtest.Exec(t, s.Owner, "UPDATE cloud.hosts SET seen = clock_timestamp()")
	if s.beat(t, other, false).Prime {
		t.Fatal("AC2: the grace that began again has ended early")
	}
	for range 3 {
		s.away(t, 5*time.Second)
		s.beat(t, other, false)
	}
	if !s.beat(t, other, false).Prime || s.beat(t, old, false).Prime {
		t.Error("AC2: after the grace the other host is not prime, or two are")
	}
}

func TestAC2APrimeThatIsAwayWhileTheServerAnswersIsReplacedAsBefore(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		grace  time.Duration
		happen func(s stage, old, other, third store.Machine)
	}{
		"another host was seen all the time": {minute, func(s stage, _, _, third store.Machine) {
			for range 13 {
				s.away(t, 5*time.Second)
				s.beat(t, third, true)
			}
		}},
		"its lease had ended before the outage": {minute, func(s stage, _, _, third store.Machine) {
			s.away(t, 21*time.Second)
			s.beat(t, third, true)
			s.away(t, time.Hour)
		}},
		"the factory gives no grace": {0, func(s stage, _, _, _ store.Machine) { s.away(t, time.Hour) }},
		"the prime left": {minute, func(s stage, old, _, _ store.Machine) {
			s.beat(t, old, true)
			s.away(t, time.Hour)
		}},
	} {
		s := open(t)
		account, _ := s.ann(t)
		old, other, third := s.joined(t, account, "person"), s.joined(t, account, "person"), s.joined(t, account, "person")
		s.beat(t, old, false)
		s.beat(t, other, false)
		c.happen(s, old, other, third)
		if n := s.after(t, other, c.grace); !n.Prime {
			t.Errorf("AC2: %s, and the next host waits: %+v", name, n)
		}
	}
	s := open(t)
	account, _ := s.ann(t)
	old, other := s.joined(t, account, "person"), s.joined(t, account, "person")
	s.beat(t, old, false)
	s.away(t, time.Hour)
	if !s.beat(t, other, false).Prime {
		t.Error("AC2: a host that says nothing of an outage waits")
	}
}

func TestAC1TheLeasesOfWorkersAreKeptThroughAShortOutage(t *testing.T) {
	t.Parallel()
	s := open(t)
	account, _ := s.ann(t)
	prime, worker := s.joined(t, account, "person"), s.joined(t, account, "person")
	term := s.beat(t, prime, false).Term
	s.beat(t, worker, false)
	s.with(t, prime, cloud.Beat{Term: term, Gives: []cloud.Lease{{Event: 7, Host: worker.Host}}})
	s.away(t, 15*time.Second)
	s.with(t, prime, cloud.Beat{Term: term})
	s.away(t, 8*time.Second)
	if n := s.with(t, prime, cloud.Beat{Term: term}); n.Leases[0].Milliseconds > 0 {
		t.Fatalf("the lease of a worker that is away runs on: %+v", n.Leases)
	}
	ms := minute.Milliseconds()
	n := s.with(t, prime, cloud.Beat{Term: term, Grace: &ms})
	if n.Term != term || len(n.Leases) != 1 || n.Leases[0].Milliseconds < store.Lease.Milliseconds()/2 {
		t.Errorf("AC1: the prime asks first after an outage: %+v", n)
	}
}

func TestAfterAnOutageAMachineThatCanLeadDoesNotWaitForOneStartedWithoutOrchestrator(t *testing.T) {
	t.Parallel()
	for name, away := range map[string]time.Duration{"a short outage": 21 * time.Second, "a long outage": time.Hour} {
		s := open(t)
		account, _ := s.ann(t)
		other, box := s.joined(t, account, cloud.ByPerson), s.box(t, account)
		first := s.with(t, box, cloud.Beat{Offer: onlyTests})
		if !first.Prime {
			t.Fatalf("%s: alone it is told %+v", name, first)
		}
		s.beat(t, other, false)
		s.away(t, away)
		if n := s.after(t, other, minute); !n.Prime || n.Yield || n.Term <= first.Term {
			t.Fatalf("%s: the machine that can lead is told %+v", name, n)
		}
		ms := minute.Milliseconds()
		if n := s.with(t, box, cloud.Beat{Offer: onlyTests, Grace: &ms}); n.Prime {
			t.Errorf("%s: two are prime: %+v", name, n)
		}
	}
	s := open(t)
	account, _ := s.ann(t)
	other, box := s.joined(t, account, cloud.ByPerson), s.box(t, account)
	s.with(t, box, cloud.Beat{Offer: onlyTests})
	for range 4 {
		s.beat(t, other, false)
		s.away(t, 5*time.Second)
	}
	if n := s.beat(t, other, false); !n.Prime || n.Yield {
		t.Errorf("when only the last resort is not heard, the machine that can lead is told %+v", n)
	}
}
