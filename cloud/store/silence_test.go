package store_test

import (
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/cloud/store"
)

const (
	step       = 10 * time.Second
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
