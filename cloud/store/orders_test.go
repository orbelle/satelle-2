package store_test

import (
	"slices"
	"testing"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/cloud/store"
)

func (d *desk) order(who store.Machine, id string) cloud.Answer {
	d.t.Helper()
	a, err := d.hub.Order(d.t.Context(), who, "trial", cloud.Order{ID: id, What: cloud.ActChange, About: "of " + id, Story: &cloud.Story{Title: "one"}})
	must(d.t, err)
	if a.ID != id {
		d.t.Errorf("the answer to %s is %+v", id, a)
	}
	return a
}

func (d *desk) ordered(answers ...cloud.Answer) (ids []string) {
	d.t.Helper()
	for _, o := range d.with(d.t, d.prime, cloud.Beat{Term: d.term, Answers: answers}).Orders {
		if o.What != cloud.ActChange || o.About != "of "+o.ID || o.Story == nil || o.Story.Title != "one" {
			d.t.Errorf("the order is %+v", o)
		}
		ids = append(ids, o.ID)
	}
	return ids
}

func TestAC2AnOrderIsHandedOnlyToThePrimeUnderItsNumber(t *testing.T) {
	t.Parallel()
	d := newDesk(t)
	other := d.joined(t, d.ann.ID, cloud.ByPerson)
	d.order(other, "run_b")
	d.order(other, "run_a")
	forged := []cloud.Answer{{ID: "run_b", Story: "sto_forged"}}
	for name, n := range map[string]cloud.Naming{
		"a host that is not prime": d.with(t, other, cloud.Beat{Term: d.term, Answers: forged}),
		"an earlier number":        d.with(t, d.prime, cloud.Beat{Term: d.term - 1, Answers: forged}),
	} {
		if len(n.Orders) != 0 {
			t.Errorf("AC2: %s is given %+v", name, n.Orders)
		}
	}
	if a := d.order(other, "run_b"); a.Story != "" {
		t.Errorf("AC2: an answer that is not of the prime is taken: %+v", a)
	}
	for range 2 {
		if got := d.ordered(); !slices.Equal(got, []string{"run_b", "run_a"}) {
			t.Errorf("AC2: the prime is given %v", got)
		}
	}
}

func TestAC4AnAnswerIsGivenOnceAndAnOrderNobodyWaitsForIsNotHandedOut(t *testing.T) {
	t.Parallel()
	d := newDesk(t)
	other := d.joined(t, d.ann.ID, cloud.ByPerson)
	d.order(other, "run_a")
	if got := d.ordered(cloud.Answer{ID: "run_a", Story: "sto_1"}, cloud.Answer{ID: "run_none", Story: "sto_2"}); len(got) != 0 {
		t.Errorf("AC4: an order that is answered is handed out: %v", got)
	}
	d.ordered(cloud.Answer{ID: "run_a", Story: "sto_later"})
	if a := d.order(other, "run_a"); a.Story != "sto_1" {
		t.Errorf("AC4: the answer is %+v", a)
	}
	if a := d.order(other, "run_a"); a.Story != "" {
		t.Errorf("AC4: the answer is given twice: %+v", a)
	}
	if got := d.ordered(); !slices.Equal(got, []string{"run_a"}) {
		t.Errorf("AC4: after a lost answer the prime is given %v", got)
	}
	late := func() { cloudtest.Exec(t, d.Owner, "UPDATE cloud.orders SET until = clock_timestamp()") }
	late()
	if got := d.ordered(); len(got) != 0 {
		t.Errorf("AC4: an order that nobody waits for is handed out: %v", got)
	}
	d.order(other, "run_a")
	d.ordered(cloud.Answer{ID: "run_a", Refused: "an old reason"})
	late()
	if a := d.order(other, "run_a"); a.Refused != "" {
		t.Errorf("AC4: a later run is given an old refusal: %+v", a)
	}
	if got := d.ordered(); !slices.Equal(got, []string{"run_a"}) {
		t.Errorf("AC4: the later run is not handed out: %v", got)
	}
}
