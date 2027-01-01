package store_test

import (
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/cloud/store"
	"github.com/orbelle/satelle/v2/staff"
)

const (
	step       = 10 * time.Second
	call       = 5 * time.Second
	stillQuiet = 28
	quietEnds  = 30
)

func withStoppedClock(t *testing.T) stage {
	t.Helper()
	s := open(t)
	cloudtest.Exec(t, s.Owner, "CREATE SCHEMA stopped", "GRANT USAGE ON SCHEMA stopped TO PUBLIC", `DO $do$ BEGIN
		EXECUTE format('CREATE FUNCTION stopped.clock_timestamp() RETURNS timestamptz LANGUAGE sql IMMUTABLE AS $$ SELECT %L::timestamptz $$', clock_timestamp());
		EXECUTE format('ALTER DATABASE %I SET search_path = stopped, pg_catalog', current_database());
	END $do$`)
	hub, err := store.OpenHub(t.Context(), s.Hub, nil)
	must(t, err)
	t.Cleanup(hub.Close)
	s.hub = hub
	return s
}

func (s stage) steps(t *testing.T, n int, serving ...store.Machine) {
	t.Helper()
	for range n {
		s.away(t, step)
		for _, who := range serving {
			s.beat(t, who, false)
		}
	}
}

func (s stage) keepsCalling(t *testing.T, n int, serving ...store.Machine) {
	t.Helper()
	for range n {
		s.away(t, call)
		for _, who := range serving {
			if n := s.beat(t, who, false); n.Prime {
				t.Fatalf("a machine beside the prime is named: %+v", n)
			}
		}
	}
}

func (s stage) fallsSilent(t *testing.T, prime, next store.Machine) uint64 {
	t.Helper()
	if n := s.beat(t, prime, false); !n.Prime || n.Yield {
		t.Fatalf("the machine that is to fall silent is told %+v", n)
	}
	s.lapse(t)
	n := s.beat(t, next, false)
	if !n.Prime || n.Yield {
		t.Fatalf("after the silence of the prime the next machine is told %+v", n)
	}
	if n := s.beat(t, prime, false); n.Prime {
		t.Fatalf("two are prime: %+v", n)
	}
	return n.Term
}

func (s stage) handsBack(t *testing.T, who store.Machine) {
	t.Helper()
	_, err := s.hub.HandBack(t.Context(), who, "trial")
	must(t, err)
}

func TestOnlyAMachineThatLostTheLeadBySilenceWaitsFiveMinutesToGetItBack(t *testing.T) {
	t.Parallel()
	for name, other := range map[string]func(t *testing.T, s stage, account int64) store.Machine{
		"a device":       func(t *testing.T, s stage, account int64) store.Machine { return s.joined(t, account, cloud.ByDevice) },
		"a key for work": func(t *testing.T, s stage, account int64) store.Machine { return s.box(t, account) },
		"one that handed the role back": func(t *testing.T, s stage, account int64) store.Machine {
			who := s.joined(t, account, cloud.ByPerson)
			s.handsBack(t, who)
			return who
		},
	} {
		t.Run("silent beside "+name, func(t *testing.T) {
			t.Parallel()
			s := withStoppedClock(t)
			account, _ := s.ann(t)
			first, other := s.joined(t, account, cloud.ByPerson), other(t, s, account)
			for range 2 {
				term := s.fallsSilent(t, first, other)
				s.stays(t, "when the silent one is back", other, term)
				for range stillQuiet {
					s.steps(t, 1, first)
					s.stays(t, "within the 5 minutes", other, term)
				}
				s.steps(t, quietEnds-stillQuiet, first, other)
				if n := s.beat(t, other, false); !n.Prime || !n.Yield {
					t.Fatalf("after the 5 minutes the prime is told %+v", n)
				}
				s.beat(t, other, true)
			}
		})
	}
	for name, ends := range map[string]func(t *testing.T, s stage, first, other store.Machine){
		"stopped in order": func(t *testing.T, s stage, first, _ store.Machine) { s.beat(t, first, true) },
		"handed back and joined again": func(t *testing.T, s stage, first, _ store.Machine) {
			s.handsBack(t, first)
			s.beat(t, first, true)
			must(t, s.does(t, first, ""))
		},
		"heard again within the minute": func(t *testing.T, s stage, first, other store.Machine) {
			s.keepsCalling(t, 5, other)
			if n := s.beat(t, first, false); !n.Prime || n.Yield {
				t.Fatalf("the prime that is heard again is told %+v", n)
			}
			s.beat(t, first, true)
		},
		"named again after an outage": func(t *testing.T, s stage, first, other store.Machine) {
			s.away(t, time.Hour)
			if s.after(t, other, minute).Prime || !s.after(t, first, minute).Prime {
				t.Fatal("the prime of before is not named after the outage")
			}
			s.beat(t, first, true)
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := withStoppedClock(t)
			account, _ := s.ann(t)
			first, other := s.joined(t, account, cloud.ByPerson), s.joined(t, account, cloud.ByDevice)
			s.beat(t, first, false)
			s.beat(t, other, false)
			ends(t, s, first, other)
			if n := s.beat(t, other, false); !n.Prime || n.Yield {
				t.Fatalf("the next machine is told %+v", n)
			}
			s.beat(t, first, false)
			if n := s.beat(t, other, false); !n.Prime || !n.Yield {
				t.Errorf("beside the machine that comes first the prime is told %+v", n)
			}
		})
	}
}

func TestWithNoPrimeAMachineThatLostTheLeadBySilenceIsNamedOnlyWhenNoOtherCanLead(t *testing.T) {
	t.Parallel()
	for name, handed := range map[string]bool{"a device": false, "one that handed the role back": true} {
		t.Run("beside "+name, func(t *testing.T) {
			t.Parallel()
			s := open(t)
			account, _ := s.ann(t)
			first, prime, third := s.joined(t, account, cloud.ByPerson), s.joined(t, account, cloud.ByDevice), s.joined(t, account, cloud.ByDevice)
			if handed {
				s.handsBack(t, third)
			}
			s.fallsSilent(t, first, prime)
			s.beat(t, third, false)
			s.beat(t, prime, true)
			if n := s.beat(t, first, false); n.Prime {
				t.Fatalf("the machine that lost the lead is named while another can lead: %+v", n)
			}
			if n := s.beat(t, third, false); !n.Prime || n.Yield {
				t.Fatalf("the other machine is told %+v", n)
			}
			s.beat(t, third, true)
			n := s.beat(t, first, false)
			if !n.Prime || n.Yield {
				t.Fatalf("with no other the machine that lost the lead is told %+v", n)
			}
			s.beat(t, third, false)
			s.stays(t, "when another serves again", first, n.Term)
		})
	}
	t.Run("beside one started without orchestrator", func(t *testing.T) {
		t.Parallel()
		s := open(t)
		account, _ := s.ann(t)
		first, box := s.joined(t, account, cloud.ByPerson), s.box(t, account)
		s.beat(t, first, false)
		s.lapse(t)
		if n := s.with(t, box, cloud.Beat{Offer: onlyTests}); !n.Prime {
			t.Fatalf("alone it is told %+v", n)
		}
		s.beat(t, first, false)
		if n := s.with(t, box, cloud.Beat{Offer: onlyTests}); !n.Prime || !n.Yield {
			t.Fatalf("beside the machine that lost the lead it is told %+v", n)
		}
		s.with(t, box, cloud.Beat{Offer: onlyTests, Leaves: true})
		s.with(t, box, cloud.Beat{Offer: onlyTests})
		if n := s.beat(t, first, false); !n.Prime || n.Yield {
			t.Errorf("the machine that lost the lead is told %+v", n)
		}
	})
	t.Run("beside one that lost it by silence too", func(t *testing.T) {
		t.Parallel()
		s := open(t)
		account, _ := s.ann(t)
		first, device := s.joined(t, account, cloud.ByPerson), s.joined(t, account, cloud.ByDevice)
		s.fallsSilent(t, first, device)
		s.fallsSilent(t, device, first)
		s.beat(t, first, true)
		term := s.beat(t, device, false).Term
		s.beat(t, first, false)
		s.stays(t, "beside the other", device, term)
		s.beat(t, device, true)
		if n := s.beat(t, device, false); n.Prime {
			t.Errorf("the device is named before the machine of a person: %+v", n)
		}
		if n := s.beat(t, first, false); !n.Prime || n.Yield {
			t.Errorf("the machine of a person is told %+v", n)
		}
	})
}

func TestTheLeadChangesAtMostTwiceInFiveMinutesWhenTheFirstMachineFallsSilentEachTime(t *testing.T) {
	t.Parallel()
	s := open(t)
	account, _ := s.ann(t)
	first, device := s.joined(t, account, cloud.ByPerson), s.joined(t, account, cloud.ByDevice)
	if !s.beat(t, device, false).Prime {
		t.Fatal("the device is not prime alone")
	}
	prime, changes, silent := device, 0, false
	leads := func(who store.Machine) {
		if who != prime {
			prime = who
			changes++
		}
	}
	for range stillQuiet {
		s.away(t, step)
		if !silent && s.beat(t, first, false).Prime {
			leads(first)
			silent = true
		}
		switch n := s.beat(t, device, false); {
		case n.Yield:
			s.beat(t, device, true)
		case n.Prime:
			leads(device)
			silent = false
		}
	}
	if changes != 2 || prime != device {
		t.Errorf("the lead changed %d times, and the device leads at the end: %t", changes, prime == device)
	}
}

func TestANamedContainerLeadsOnAfterTwentyFiveSecondsInWhichOnlyItWasNotHeard(t *testing.T) {
	t.Parallel()
	s := withStoppedClock(t)
	account, _ := s.ann(t)
	person, box := s.joined(t, account, cloud.ByPerson), s.box(t, account)
	term := s.beat(t, person, false).Term
	s.beat(t, box, false)
	s.handsTo(t, person, term, box)
	s.keepsCalling(t, 5, person)
	n := s.beat(t, box, false)
	if !n.Prime || n.Yield {
		t.Fatalf("the container that is heard again is told %+v", n)
	}
	for range 60 {
		s.keepsCalling(t, 1, person)
		s.stays(t, "in the 5 minutes after the gap", box, n.Term)
	}
}

func TestAPrimeThatCallsAgainWithinAMinuteLeadsOn(t *testing.T) {
	t.Parallel()
	signed := func(as string) func(t *testing.T, s stage, account int64) store.Machine {
		return func(t *testing.T, s stage, account int64) store.Machine { return s.joined(t, account, as) }
	}
	box := func(t *testing.T, s stage, account int64) store.Machine { return s.box(t, account) }
	always := func(t *testing.T, s stage, other store.Machine) { s.keepsCalling(t, 11, other) }
	for name, c := range map[string]struct {
		prime func(t *testing.T, s stage, account int64) store.Machine
		gap   func(t *testing.T, s stage, other store.Machine)
	}{
		"a machine of a person, and the other calls all the time":   {signed(cloud.ByPerson), always},
		"a machine with a key, and the other calls all the time":    {signed(cloud.ByKey), always},
		"a device, and the other calls all the time":                {signed(cloud.ByDevice), always},
		"one with a key for work, and the other calls all the time": {box, always},
		"one with a key for work, and the other calls first after it": {box, func(t *testing.T, s stage, other store.Machine) {
			s.away(t, 55*time.Second)
			if n := s.after(t, other, 0); n.Prime {
				t.Fatalf("the first to call is prime: %+v", n)
			}
		}},
		"one with a key for work, and it calls first after it": {box, func(t *testing.T, s stage, _ store.Machine) { s.away(t, 55*time.Second) }},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := withStoppedClock(t)
			account, _ := s.ann(t)
			other := s.joined(t, account, cloud.ByPerson)
			prime := c.prime(t, s, account)
			if n := s.beat(t, prime, false); !n.Prime || n.Yield {
				t.Fatalf("alone it is told %+v", n)
			}
			c.gap(t, s, other)
			if n := s.beat(t, prime, false); !n.Prime || n.Yield {
				t.Errorf("the prime that calls again is told %+v", n)
			}
			if n := s.beat(t, other, false); n.Prime {
				t.Errorf("two are prime: %+v", n)
			}
		})
	}
}

func TestTheNextMachineLeadsOnceThePrimeWasNotHeardForAMinute(t *testing.T) {
	t.Parallel()
	s := withStoppedClock(t)
	account, _ := s.ann(t)
	person, box := s.joined(t, account, cloud.ByPerson), s.box(t, account)
	term := s.beat(t, person, false).Term
	s.beat(t, box, false)
	s.handsTo(t, person, term, box)
	s.keepsCalling(t, 11, person)
	s.away(t, call)
	n := s.beat(t, person, false)
	if !n.Prime || n.Yield {
		t.Fatalf("after a minute the next machine is told %+v", n)
	}
	if n := s.beat(t, box, false); n.Prime {
		t.Fatalf("two are prime: %+v", n)
	}
	s.stays(t, "when the one that was named is back", person, n.Term)
}

func TestAPrimeThatGivesTheLeadUpIsNotWaitedFor(t *testing.T) {
	t.Parallel()
	const ended = store.Lease + time.Second
	for name, c := range map[string]struct {
		as     string
		gives  func(d *desk, prime, next store.Machine, term uint64)
		atOnce bool
	}{
		"it stops": {cloud.ByPerson, func(d *desk, prime, _ store.Machine, _ uint64) { d.beat(d.t, prime, true) }, true},
		"it stops after its lease has ended": {cloud.ByPerson, func(d *desk, prime, _ store.Machine, _ uint64) {
			d.away(d.t, ended)
			d.beat(d.t, prime, true)
		}, true},
		"it is removed": {cloud.ByPerson, func(d *desk, prime, _ store.Machine, _ uint64) {
			d.away(d.t, ended)
			d.removes(prime)
		}, true},
		"it hands back": {cloud.ByPerson, func(d *desk, prime, _ store.Machine, _ uint64) { d.handsBack(d.t, prime) }, false},
		"it is to hand over to one that comes first": {cloud.ByDevice, func(d *desk, prime, _ store.Machine, _ uint64) {
			d.away(d.t, call)
			if n := d.beat(d.t, prime, false); !n.Yield {
				d.t.Fatalf("it is told %+v", n)
			}
		}, false},
		"it named another":   {cloud.ByPerson, func(d *desk, prime, next store.Machine, term uint64) { must(d.t, d.leads(d.t, prime, term, next.Host)) }, false},
		"it is only to work": {cloud.ByPerson, func(d *desk, prime, _ store.Machine, _ uint64) { must(d.t, d.does(d.t, prime, staff.Work)) }, false},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			d := manned(t)
			d.beat(t, d.prime, true)
			prime, next := d.joined(t, d.ann.ID, c.as), d.joined(t, d.ann.ID, cloud.ByPerson)
			n := d.beat(t, prime, false)
			if !n.Prime {
				t.Fatalf("alone it is told %+v", n)
			}
			d.beat(t, next, false)
			c.gives(d, prime, next, n.Term)
			if !c.atOnce {
				if n := d.beat(t, next, false); n.Prime {
					t.Fatalf("two are prime: %+v", n)
				}
				d.away(t, ended)
			}
			if n := d.beat(t, next, false); !n.Prime || n.Yield {
				t.Errorf("the next machine is told %+v", n)
			}
		})
	}
}
