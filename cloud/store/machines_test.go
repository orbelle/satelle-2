package store_test

import (
	"errors"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/cloud/store"
	"github.com/orbelle/satelle/v2/ledger"
)

func (d *desk) removes(who store.Machine) {
	d.t.Helper()
	must(d.t, d.server.Remove(d.t.Context(), d.ann.ID, "trial", who.Host))
}

func lists(hosts []cloud.Host, who store.Machine) bool {
	return slices.ContainsFunc(hosts, func(h cloud.Host) bool { return h.ID == who.Host })
}

func (d *desk) works(who store.Machine, event uint64) bool {
	d.t.Helper()
	leases := d.with(d.t, d.prime, cloud.Beat{Term: d.term, Gives: []cloud.Lease{{Event: event, Host: who.Host}}}).Leases
	return slices.ContainsFunc(leases, func(l cloud.Lease) bool { return l.Event == event && l.Host == who.Host })
}

func TestARemovedMachineIsInNoListGetsNoWorkAndIsRefusedUntilItJoins(t *testing.T) {
	t.Parallel()
	d := manned(t)
	other := d.joined(t, d.ann.ID, cloud.ByPerson)
	d.beat(t, other, false)
	seen := func() (in []bool) {
		t.Helper()
		pages, err := d.server.Hosts(t.Context(), d.ann.ID, "trial")
		must(t, err)
		hub, err := d.hub.Hosts(t.Context(), d.prime, "trial")
		must(t, err)
		return []bool{lists(pages, other), lists(hub, other), lists(d.beat(t, d.prime, false).Hosts, other), d.works(other, 7)}
	}
	if got := seen(); slices.Contains(got, false) {
		t.Fatalf("before it is removed the machine is listed and works as %v", got)
	}
	d.removes(other)
	if got := seen(); slices.Contains(got, true) {
		t.Errorf("the removed machine is listed and works as %v", got)
	}
	for name, asks := range map[string]func() error{
		"Beat": func() error { _, err := d.hub.Beat(t.Context(), other, "trial", cloud.Beat{}); return err },
		"Add":  func() error { _, err := d.hub.Add(t.Context(), other, "trial", 0, d.events[:1]); return err },
		"Order": func() error {
			_, err := d.hub.Order(t.Context(), other, "trial", cloud.Order{ID: "ord_1", What: "status"})
			return err
		},
		"Command": func() error {
			_, err := d.hub.Command(t.Context(), other, "trial", cloud.Command{ID: "cmd_1", Act: "apply"})
			return err
		},
		"Commanded": func() error { _, err := d.hub.Commanded(t.Context(), other, "trial", "cmd_1"); return err },
		"Withdraw":  func() error { _, err := d.hub.Withdraw(t.Context(), other, "trial", "cmd_1"); return err },
		"HandBack":  func() error { _, err := d.hub.HandBack(t.Context(), other, "trial"); return err },
		"Lead":      func() error { return d.leads(t, other, d.term, d.prime.Host) },
		"Hosts":     func() error { _, err := d.hub.Hosts(t.Context(), other, "trial"); return err },
		"Sessions":  func() error { _, err := d.hub.Sessions(t.Context(), other, "trial", ""); return err },
	} {
		var f cloud.Fault
		if err := asks(); !errors.As(err, &f) || f.Status != http.StatusNotFound || !strings.Contains(f.Text, "was removed from this factory") || !strings.Contains(f.Text, "satelle join brings it back") {
			t.Errorf("%s of a removed machine is answered %v", name, err)
		}
	}
	says(t, d.server.Remove(t.Context(), d.ann.ID, "trial", other.Host), "no machine of this factory any more")

	_, err := d.hub.Join(t.Context(), other, "trial", d.events[0], "")
	must(t, err)
	d.beat(t, other, false)
	if got := seen(); slices.Contains(got, false) {
		t.Errorf("once it has joined again it is listed and works as %v", got)
	}
}

func TestThePrimeThatAnswersIsNotRemovedAndOneThatIsSilentIs(t *testing.T) {
	t.Parallel()
	d := manned(t)
	other := d.joined(t, d.ann.ID, cloud.ByPerson)
	d.beat(t, other, false)
	err := d.server.Remove(t.Context(), d.ann.ID, "trial", d.prime.Host)
	says(t, err, d.beat(t, d.prime, false).Hosts[0].Machine+" is the lead and answers, so it cannot be removed")
	if n := d.beat(t, d.prime, false); !n.Prime || n.Term != d.term {
		t.Fatalf("the refusal changed the prime: %+v", n)
	}
	d.away(t, time.Hour)
	if n := d.after(t, other, minute); n.Prime {
		t.Fatalf("the prime of before has no grace: %+v", n)
	}
	d.removes(d.prime)
	if n := d.beat(t, other, false); !n.Prime || n.Term <= d.term || lists(n.Hosts, d.prime) {
		t.Errorf("after the silent prime was removed the other one is named as %+v", n)
	}
}

func TestARemovalLeavesTheSignInAndTheOtherFactoriesOfAMachine(t *testing.T) {
	t.Parallel()
	d := manned(t)
	d.installs("trial", 7)
	first := cloudtest.Ledger(1, `{"another":true}`)[0]
	token := d.signIn(t, d.ann.ID, "", cloud.ByPerson)
	both, err := d.hub.Who(t.Context(), token)
	must(t, err)
	for factory, event := range map[string]ledger.Event{"trial": d.events[0], "other": first} {
		_, err := d.hub.Join(t.Context(), both, factory, event, "")
		must(t, err)
	}
	d.installs("other", 8)
	n, err := d.hub.Beat(t.Context(), both, "other", cloud.Beat{})
	must(t, err)
	give := []cloud.Lease{{Event: 7, Host: both.Host}}
	n, err = d.hub.Beat(t.Context(), both, "other", cloud.Beat{Term: n.Term, Gives: give})
	must(t, err)
	if len(n.Leases) != 1 {
		t.Fatalf("it holds no work in the other factory: %+v", n)
	}
	d.beat(t, both, false)
	if !d.works(both, 7) {
		t.Fatal("it holds no work in the factory it is removed from")
	}

	d.removes(both)
	if who, err := d.hub.Who(t.Context(), token); err != nil || who != both {
		t.Errorf("its sign-in is %+v %v", who, err)
	}
	if n, err := d.hub.Beat(t.Context(), both, "other", cloud.Beat{Term: n.Term}); err != nil || !n.Prime || len(n.Leases) != 1 || !lists(n.Hosts, both) {
		t.Errorf("in its other factory it stands as %+v %v", n, err)
	}
	holder, err := d.server.Holder(t.Context(), token)
	must(t, err)
	if l, err := d.server.GitHub().Connected(t.Context(), holder, "other"); err != nil || l.Installation != 8 {
		t.Errorf("in its other factory it reads the connection to GitHub as %+v %v", l, err)
	}
	_, err = d.server.GitHub().Connected(t.Context(), holder, "trial")
	says(t, err, "was removed from this factory")
}

func TestARemovalWaitsForAPrimeThatKnowsItAndCannotBeTakenBack(t *testing.T) {
	t.Parallel()
	d := manned(t)
	other := d.joined(t, d.ann.ID, cloud.ByPerson)
	hosts := d.beat(t, other, false).Hosts
	name := hosts[slices.IndexFunc(hosts, func(h cloud.Host) bool { return h.This })].Name()
	d.removes(other)
	b := cloud.Beat{Term: d.term, Acts: true, Clients: true, Members: true, Services: true, Mail: true, Letters: true, Slack: true, GitHub: true}
	if given := d.with(t, d.prime, b).Acts; len(given) != 0 {
		t.Errorf("a prime that does not know the removal is given %+v", given)
	}
	b.Machines = true
	given := d.with(t, d.prime, b).Acts
	if len(given) != 1 || given[0].What != cloud.ActMachine || given[0].At != name || given[0].By != "ann" || given[0].Made.IsZero() {
		t.Fatalf("a prime that knows it is given %+v", given)
	}
	must(t, d.server.TakeBack(t.Context(), d.ann, "trial", given[0].ID))
	if given := d.with(t, d.prime, b).Acts; len(given) != 1 || given[0].Back {
		t.Errorf("after it was to be taken back the prime is given %+v", given)
	}
	if acts, err := d.server.Acts(t.Context(), d.ann.ID, "trial", given[0].ID); err != nil || len(acts) != 0 {
		t.Errorf("it is listed among the acts on items: %+v %v", acts, err)
	}
}
