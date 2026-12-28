package store_test

import (
	"errors"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/cloud/store"
	"github.com/orbelle/satelle/v2/staff"
)

func (s stage) leads(t *testing.T, who store.Machine, term uint64, host int64) error {
	_, err := s.hub.Lead(t.Context(), who, "trial", cloud.Lead{Host: host, Term: term})
	return err
}

func (s stage) box(t *testing.T, account int64) store.Machine {
	t.Helper()
	return s.enters(t, s.withKey(t, s.keyOf(t, account, store.Secret(), "trial", true), ""))
}

func (s stage) stays(t *testing.T, when string, who store.Machine, term uint64) {
	t.Helper()
	if n := s.beat(t, who, false); !n.Prime || n.Yield || n.Term != term {
		t.Errorf("%s the prime under number %d is told %+v", when, term, n)
	}
}

func (s stage) handsTo(t *testing.T, from store.Machine, term uint64, to store.Machine) uint64 {
	t.Helper()
	must(t, s.leads(t, from, term, to.Host))
	s.beat(t, from, true)
	n := s.beat(t, to, false)
	if !n.Prime || n.Yield || n.Term <= term {
		t.Fatalf("the machine that was named is told %+v", n)
	}
	return n.Term
}

func TestThePrimeHandsTheRoleToTheMachineItNamesAfterItsLastEvents(t *testing.T) {
	t.Parallel()
	s := open(t)
	account, _ := s.ann(t)
	prime, box := s.joined(t, account, cloud.ByPerson), s.box(t, account)
	term := s.beat(t, prime, false).Term
	s.beat(t, box, false)
	s.stays(t, "before the request", prime, term)
	events := cloudtest.Ledger(4, "{}")
	add := func(i int) error {
		_, err := s.hub.Add(t.Context(), prime, "trial", term, events[i:i+1])
		return err
	}

	hosts, err := s.hub.Lead(t.Context(), prime, "trial", cloud.Lead{Host: box.Host, Term: term})
	must(t, err)
	if now, ok := cloud.PrimeOf(hosts); !ok || now.ID != prime.Host {
		t.Errorf("the answer shows %+v as prime", now)
	}
	must(t, add(1))
	if n := s.beat(t, box, false); n.Prime {
		t.Fatalf("two are prime: %+v", n)
	}
	if n := s.beat(t, prime, false); !n.Prime || !n.Yield || n.Term != term {
		t.Fatalf("the prime that asked is told %+v", n)
	}
	must(t, add(2))
	s.beat(t, prime, true)
	if n := s.beat(t, prime, false); n.Prime {
		t.Fatalf("the machine that gave the role up takes it again: %+v", n)
	}
	if n := s.beat(t, box, false); !n.Prime || n.Yield || n.Term <= term || n.Head.Sequence != 3 {
		t.Errorf("the machine that was named is told %+v", n)
	}
	if err := add(3); !errors.Is(err, store.ErrNotPrime) {
		t.Errorf("an event of the machine that gave the role up: %v", err)
	}
}

func TestAMachineThatWasNamedStaysPrimeBesideOneThatComesFirst(t *testing.T) {
	t.Parallel()
	s := open(t)
	account, _ := s.ann(t)
	person, box := s.joined(t, account, cloud.ByPerson), s.box(t, account)
	term := s.beat(t, person, false).Term
	s.beat(t, box, false)
	term = s.handsTo(t, person, term, box)
	for range 3 {
		if n := s.beat(t, person, false); n.Prime {
			t.Fatalf("two are prime: %+v", n)
		}
		s.stays(t, "beside a machine of a person", box, term)
	}
	must(t, s.does(t, box, ""))
	s.stays(t, "after it joined again", box, term)

	s.away(t, time.Hour)
	if n := s.after(t, person, minute); n.Prime {
		t.Fatalf("after an outage the machine of a person is named: %+v", n)
	}
	n := s.after(t, box, minute)
	if !n.Prime || n.Term <= term {
		t.Fatalf("after an outage the machine that was named is told %+v", n)
	}
	s.beat(t, person, false)
	s.stays(t, "after an outage", box, n.Term)
}

func TestAPrimeThatNamesItselfDoesNotYieldToOneThatComesFirst(t *testing.T) {
	t.Parallel()
	s := open(t)
	account, _ := s.ann(t)
	person, box := s.joined(t, account, cloud.ByPerson), s.box(t, account)
	term := s.beat(t, box, false).Term
	s.beat(t, person, false)
	if !s.beat(t, box, false).Yield {
		t.Fatal("it does not yield before it names itself")
	}
	must(t, s.leads(t, box, term, box.Host))
	s.beat(t, person, false)
	s.stays(t, "after it named itself", box, term)
}

func TestTheChoiceEndsWithTheMachineThatWasNamed(t *testing.T) {
	t.Parallel()
	handsBack := func(d *desk, box store.Machine) {
		_, err := d.hub.HandBack(d.t.Context(), box, "trial")
		must(d.t, err)
	}
	for name, c := range map[string]struct {
		ends      func(d *desk, box store.Machine)
		onlyNamed bool
	}{
		"it is lost": {ends: func(d *desk, box store.Machine) {
			d.lapse(d.t)
			d.beat(d.t, d.prime, false)
		}},
		"it leaves":                     {ends: func(d *desk, box store.Machine) { d.beat(d.t, box, true) }},
		"it hands back":                 {ends: handsBack},
		"it hands back and joins again": {ends: func(d *desk, box store.Machine) { handsBack(d, box); must(d.t, d.does(d.t, box, "")) }},
		"it is removed and joins again": {ends: func(d *desk, box store.Machine) { d.removes(box); must(d.t, d.does(d.t, box, "")) }, onlyNamed: true},
		"it is told to do work, and lead": {ends: func(d *desk, box store.Machine) {
			must(d.t, d.does(d.t, box, staff.Work))
			d.beat(d.t, d.prime, false)
			must(d.t, d.does(d.t, box, staff.Lead))
		}},
	} {
		for _, leads := range []bool{false, true} {
			if leads && c.onlyNamed {
				continue
			}
			t.Run(name+map[bool]string{false: " before it leads", true: " while it leads"}[leads], func(t *testing.T) {
				t.Parallel()
				d := manned(t)
				box := d.box(t, d.ann.ID)
				d.beat(t, box, false)
				if leads {
					d.handsTo(t, d.prime, d.term, box)
					d.beat(t, d.prime, false)
				} else {
					must(t, d.leads(t, d.prime, d.term, box.Host))
				}
				c.ends(d, box)
				if n := d.beat(t, box, false); n.Prime && !n.Yield {
					t.Errorf("it keeps the role: %+v", n)
				} else if n.Prime {
					d.beat(t, box, true)
				}
				n := d.beat(t, d.prime, false)
				if !n.Prime || n.Yield {
					t.Fatalf("the machine of a person is told %+v", n)
				}
				if n := d.beat(t, box, false); n.Prime {
					t.Errorf("two are prime: %+v", n)
				}
				d.stays(t, "when the one that was named serves again", d.prime, n.Term)
			})
		}
	}
}

func TestAMachineThatCannotTakeTheRoleIsNotNamed(t *testing.T) {
	t.Parallel()
	d := manned(t)
	joins := func(does string) store.Machine {
		who := d.joined(t, d.ann.ID, cloud.ByPerson)
		must(t, d.does(t, who, does))
		d.beat(t, who, false)
		return who
	}
	good, silent, works, handed := joins(""), joins(""), joins(staff.Work), joins("")
	tester, testerHanded := joins(""), joins("")
	for _, who := range []store.Machine{tester, testerHanded} {
		d.with(t, who, cloud.Beat{Offer: onlyTests})
	}
	d.beat(t, silent, true)
	for _, who := range []store.Machine{handed, testerHanded} {
		_, err := d.hub.HandBack(t.Context(), who, "trial")
		must(t, err)
	}
	stranger := d.host(t, d.ann.ID)
	_, err := d.hub.Join(t.Context(), stranger, "other", cloudtest.Ledger(1, `{"another":true}`)[0], "")
	must(t, err)
	_, err = d.hub.Beat(t.Context(), stranger, "other", cloud.Beat{})
	must(t, err)
	must(t, d.leads(t, d.prime, d.term, good.Host))
	for name, c := range map[string]struct {
		host int64
		want string
	}{
		"a machine that is nowhere":                             {1 << 40, "is not in this factory"},
		"a machine of another factory":                          {stranger.Host, "is not in this factory"},
		"one that does not serve":                               {silent.Host, "does not serve now"},
		"one that only works":                                   {works.Host, "cannot lead: it does work"},
		"one that handed the role back":                         {handed.Host, "satelle join --as lead"},
		"one started without orchestrator":                      {tester.Host, "it was started with the roles tester, and orchestrator is not among them"},
		"one started without orchestrator that handed back too": {testerHanded.Host, "it was started with the roles tester, and orchestrator is not among them"},
	} {
		var f cloud.Fault
		if err := d.leads(t, d.prime, d.term, c.host); !errors.As(err, &f) || f.Status != http.StatusConflict || !strings.Contains(f.Text, c.want) {
			t.Errorf("%s is refused with %v, and not %q", name, err, c.want)
		}
		if n := d.beat(t, d.prime, false); !n.Prime || !n.Yield || n.Term != d.term {
			t.Errorf("after %s was refused the prime is told %+v", name, n)
		}
	}
	d.beat(t, d.prime, true)
	if n := d.beat(t, good, false); !n.Prime {
		t.Errorf("the choice that was good is gone: %+v", n)
	}
}

func TestOnlyThePrimeUnderItsNumberNamesTheNext(t *testing.T) {
	t.Parallel()
	s := open(t)
	account, _ := s.ann(t)
	prime, person, key, box := s.joined(t, account, cloud.ByPerson), s.joined(t, account, cloud.ByPerson), s.joined(t, account, cloud.ByKey), s.box(t, account)
	term := s.beat(t, prime, false).Term
	for _, who := range []store.Machine{person, key, box} {
		s.beat(t, who, false)
	}
	refused := func(name string, who store.Machine, term uint64) {
		t.Helper()
		if err := s.leads(t, who, term, person.Host); !errors.Is(err, store.ErrNotPrime) {
			t.Errorf("the request of %s: %v", name, err)
		}
	}
	refused("another machine of a person", person, term)
	refused("a machine with a key", key, term)
	refused("a machine with a key for work", box, term)
	refused("the prime under an earlier number", prime, term-1)
	refused("the prime under a later number", prime, term+1)
	refused("the prime under no number", prime, 0)
	s.stays(t, "after the refusals", prime, term)
	s.lapse(t)
	refused("the prime after its time", prime, term)

	term = s.beat(t, prime, false).Term
	s.beat(t, box, false)
	term = s.handsTo(t, prime, term, box)
	s.beat(t, key, false)
	s.handsTo(t, box, term, key)
}

func TestTwoRequestsAtOnceAndAPrimeThatIsSilentNeverMakeTwoPrimes(t *testing.T) {
	t.Parallel()
	s := open(t)
	account, _ := s.ann(t)
	copied, err := store.OpenHub(t.Context(), s.Hub, nil)
	must(t, err)
	t.Cleanup(copied.Close)
	prime := s.joined(t, account, cloud.ByPerson)
	named := []store.Machine{s.box(t, account), s.box(t, account)}
	term := s.beat(t, prime, false).Term
	var all sync.WaitGroup
	for _, who := range named {
		s.beat(t, who, false)
	}
	for i, hub := range []*store.Hub{s.hub, copied} {
		all.Go(func() {
			if _, err := hub.Lead(t.Context(), prime, "trial", cloud.Lead{Host: named[i].Host, Term: term}); err != nil {
				t.Error(err)
			}
		})
	}
	all.Wait()
	s.beat(t, prime, true)
	var primes []cloud.Naming
	var leads, other store.Machine
	for range 2 {
		for i, who := range named {
			if n := s.beat(t, who, false); n.Prime {
				primes = append(primes, n)
				leads, other = who, named[1-i]
			}
		}
	}
	if len(primes) == 0 || slices.ContainsFunc(primes, func(n cloud.Naming) bool { return n.Yield || n.Term != primes[0].Term }) {
		t.Fatalf("after two requests at once the primes are %+v", primes)
	}

	s.beat(t, prime, false)
	must(t, s.leads(t, leads, primes[0].Term, other.Host))
	for _, who := range []store.Machine{prime, other} {
		if n := s.beat(t, who, false); n.Prime {
			t.Fatalf("while the time of the silent prime runs another is prime: %+v", n)
		}
	}
	cloudtest.Exec(t, s.Owner, "UPDATE cloud.primes SET until = clock_timestamp()")
	if n := s.beat(t, prime, false); n.Prime {
		t.Fatalf("a machine that was not named takes the role: %+v", n)
	}
	n := s.beat(t, other, false)
	if !n.Prime || n.Term <= primes[0].Term {
		t.Fatalf("the machine that was named is told %+v", n)
	}
	if n := s.beat(t, leads, false); n.Prime {
		t.Errorf("the silent prime is back, and two are prime: %+v", n)
	}
	s.stays(t, "when the silent one is back", other, n.Term)
}

func TestTheChoiceMovesTheLeadAtOnceToAMachineThatLostItBySilence(t *testing.T) {
	t.Parallel()
	s := open(t)
	account, _ := s.ann(t)
	first, prime, third := s.joined(t, account, cloud.ByPerson), s.joined(t, account, cloud.ByDevice), s.joined(t, account, cloud.ByDevice)
	term := s.fallsSilent(t, first, prime)
	s.beat(t, third, false)
	s.stays(t, "before the choice", prime, term)
	must(t, s.leads(t, prime, term, first.Host))
	if n := s.beat(t, prime, false); !n.Prime || !n.Yield {
		t.Fatalf("after the choice the prime is told %+v", n)
	}
	s.beat(t, prime, true)
	if n := s.beat(t, third, false); n.Prime {
		t.Fatalf("a machine that was not named takes the role: %+v", n)
	}
	n := s.beat(t, first, false)
	if !n.Prime || n.Yield || n.Term <= term {
		t.Fatalf("the machine that was named is told %+v", n)
	}
	for range quietEnds + 1 {
		s.stays(t, "beside the others", first, n.Term)
		s.steps(t, 1, first, prime, third)
	}
}
