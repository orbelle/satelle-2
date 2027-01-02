package store_test

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/cloud/offers/offertest"
	"github.com/orbelle/satelle/v2/cloud/store"
)

func (s stage) with(t *testing.T, who store.Machine, b cloud.Beat) cloud.Naming {
	t.Helper()
	n, err := s.hub.Beat(t.Context(), who, "trial", b)
	must(t, err)
	return n
}

func TestAC1AC3ALeaseIsGivenByThePrimeRenewedByItsHostAndEndsWithoutIt(t *testing.T) {
	t.Parallel()
	s := open(t)
	account, _ := s.ann(t)
	prime, one, two := s.joined(t, account, "person"), s.joined(t, account, "person"), s.joined(t, account, "device")
	term := s.beat(t, prime, false).Term
	const offer = `{"places":3,"weather":{"rain":[1,2]}}`
	for _, who := range []store.Machine{one, two} {
		s.with(t, who, cloud.Beat{Offer: offertest.Of(offer)})
	}
	if hosts := s.beat(t, prime, false).Hosts; offertest.Text(hosts[1].Offer) != offer || !hosts[1].Serves || offertest.Text(hosts[0].Offer) != "null" {
		t.Errorf("AC1: the prime does not see what a host offers: %+v", hosts)
	}
	give := []cloud.Lease{{Event: 7, Host: one.Host}, {Event: 8, Host: two.Host}, {Event: 8, Turn: 1, Host: one.Host}, {Event: 9, Host: 999}}
	for name, n := range map[string]cloud.Naming{
		"a host that is not prime": s.with(t, one, cloud.Beat{Term: term, Gives: give}),
		"an earlier number":        s.with(t, prime, cloud.Beat{Term: term - 1, Gives: give}),
	} {
		if len(n.Leases) != 0 {
			t.Errorf("AC1: %s gives work out: %+v", name, n.Leases)
		}
	}
	all := s.with(t, prime, cloud.Beat{Term: term, Gives: give}).Leases
	if len(all) != 3 || all[0].Host != one.Host || all[1].Host != two.Host || all[0].Milliseconds != store.Lease.Milliseconds() {
		t.Fatalf("AC1: the leases are %+v", all)
	}
	if again := s.with(t, prime, cloud.Beat{Term: term, Gives: []cloud.Lease{{Event: 7, Host: two.Host}}}).Leases; len(again) != 3 || again[0].Host != one.Host {
		t.Errorf("AC1: one piece of work is given twice: %+v", again)
	}
	if own := s.beat(t, two, false).Leases; len(own) != 1 || own[0].Event != 8 {
		t.Errorf("AC1: a host sees %+v", own)
	}

	cloudtest.Exec(t, s.Owner, "UPDATE cloud.leases SET until = clock_timestamp()")
	s.with(t, two, cloud.Beat{Holds: []cloud.Lease{{ID: all[0].ID, Result: "not its own"}}})
	s.with(t, one, cloud.Beat{Holds: []cloud.Lease{{ID: all[0].ID}}})
	now := s.with(t, prime, cloud.Beat{Term: term}).Leases
	if now[0].Milliseconds <= 0 || now[0].Result != "" || now[1].Milliseconds > 0 {
		t.Errorf("AC3: after one of two renewed: %+v", now)
	}
	s.with(t, one, cloud.Beat{Holds: []cloud.Lease{{ID: all[0].ID, Result: "first"}}})
	s.with(t, one, cloud.Beat{Holds: []cloud.Lease{{ID: all[0].ID, Result: "second"}}})
	if now := s.with(t, prime, cloud.Beat{Term: term}).Leases; now[0].Result != "first" {
		t.Errorf("AC3: the result is %q", now[0].Result)
	}
	if now := s.with(t, prime, cloud.Beat{Term: term, Ends: []int64{all[1].ID}}).Leases; len(now) != 2 {
		t.Errorf("AC3: a lease that the prime ended stays: %+v", now)
	}
	if late := s.with(t, two, cloud.Beat{Holds: []cloud.Lease{{ID: all[1].ID, Result: "late"}}}).Leases; len(late) != 0 {
		t.Errorf("AC3: a late result is taken: %+v", late)
	}
	s.with(t, prime, cloud.Beat{Term: term, Gives: []cloud.Lease{{Event: 11, Host: two.Host}}})
	s.beat(t, two, true)
	now = s.with(t, prime, cloud.Beat{Term: term, Gives: []cloud.Lease{{Event: 12, Host: two.Host}}}).Leases
	for _, l := range now {
		if l.Host == two.Host && l.Milliseconds > 0 {
			t.Errorf("AC3: a host that left holds %+v", l)
		}
	}
	if len(now) != 4 {
		t.Errorf("AC3: the leases are %+v", now)
	}

	cloudtest.Exec(t, s.Owner, "UPDATE cloud.leases SET until = clock_timestamp()", "UPDATE cloud.primes SET until = clock_timestamp() - interval '1 minute'")
	next := s.beat(t, one, false)
	if !next.Prime {
		t.Fatal("no other host is prime")
	}
	for _, l := range s.with(t, one, cloud.Beat{Term: next.Term}).Leases {
		if l.Milliseconds <= 0 {
			t.Errorf("AC6: under the next prime a lease has no time to be renewed: %+v", l)
		}
	}
}

func TestAC9TheHubNamesNothingOfAWorkflow(t *testing.T) {
	t.Parallel()
	word := regexp.MustCompile(`(?i)(^|[^a-z.])(steps?|gates?|workflows?|queues?)\b`)
	files, err := filepath.Glob("*.go")
	must(t, err)
	for _, dir := range []string{"../machine", "../client", "../../cmd/satelle-hub"} {
		more, err := filepath.Glob(dir + "/*.go")
		must(t, err)
		files = append(files, more...)
	}
	files = slices.DeleteFunc(append(files, "../cloud.go"), func(f string) bool { return strings.HasSuffix(f, "_test.go") })
	if len(files) < 12 {
		t.Fatalf("only %v were read", files)
	}
	for _, file := range files {
		text, err := os.ReadFile(file)
		must(t, err)
		if found := word.FindString(string(text)); found != "" {
			t.Errorf("AC9: %s holds %q", file, found)
		}
	}
	d := cloudtest.Migrated(t)
	names := column(t, connect(t, d.Owner), "SELECT table_name || ' ' || column_name FROM information_schema.columns WHERE table_schema = 'cloud' AND $1 <> ''", "x")
	if !slices.Contains(files, "acts.go") || !slices.Contains(names, "acts act") || !slices.Contains(names, "acts subject") {
		t.Errorf("AC7: what a person asks on the web was not read: %v %v", files, names)
	}
	for _, name := range names {
		if word.MatchString(name) {
			t.Errorf("AC9: the database of the hub holds %s", name)
		}
	}
}
