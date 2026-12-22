package store_test

import (
	"slices"
	"testing"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/cloud/store"
	"github.com/orbelle/satelle/v2/ledger"
)

type desk struct {
	stage
	t      *testing.T
	ann    store.Account
	prime  store.Machine
	term   uint64
	events []ledger.Event
}

func newDesk(t *testing.T) *desk {
	t.Helper()
	d := &desk{stage: open(t), t: t, events: cloudtest.Ledger(1, "{}")}
	account, _ := d.stage.ann(t)
	d.ann = store.Account{ID: account, Principal: "ann"}
	d.prime = d.joined(t, account, cloud.ByPerson)
	d.term = d.beat(t, d.prime, false).Term
	return d
}

func (d *desk) send(ids ...string) {
	d.t.Helper()
	for _, id := range ids {
		must(d.t, d.server.Send(d.t.Context(), d.ann, "trial", cloud.Act{ID: id, By: "eve", What: cloud.ActMove, About: "of " + id, To: "there", For: 7, Reason: "because"}))
	}
}

func (d *desk) given() (ids []string) {
	d.t.Helper()
	for _, a := range d.with(d.t, d.prime, cloud.Beat{Term: d.term, Acts: true}).Acts {
		ids = append(ids, a.ID)
	}
	return ids
}

func (d *desk) settle(id string) {
	d.t.Helper()
	d.events = ledger.Append(d.events, ledger.Event{At: "2026-12-22T01:02:03.5Z", Actor: "ann", ActorKind: ledger.KindPerson, Session: id, Host: cloud.Web, Operation: "noted", Evidence: "{}"})
	_, err := d.hub.Add(d.t.Context(), d.prime, "trial", d.term, d.events[len(d.events)-1:])
	must(d.t, err)
}

func (d *desk) act(id string) cloud.Act {
	d.t.Helper()
	acts, err := d.server.Acts(d.t.Context(), d.ann.ID, "trial", id)
	if err != nil || len(acts) != 1 {
		d.t.Fatalf("%s is %+v %v", id, acts, err)
	}
	return acts[0]
}

func TestAC4AnActSentTwiceIsOneAndIsHandedOutUntilItsEventIsStored(t *testing.T) {
	t.Parallel()
	d := newDesk(t)
	order := []string{"act_c", "act_a", "act_d", "act_b"}
	d.send(order...)
	d.send("act_a")
	must(t, d.server.Send(t.Context(), d.ann, "trial", cloud.Act{ID: "act_a", What: cloud.ActStart, About: "another"}))
	if a := d.act("act_a"); a.By != "ann" || a.What != cloud.ActMove || a.About != "of act_a" || a.To != "there" || a.For != 7 || a.Reason != "because" || a.Made.IsZero() || a.Handed {
		t.Errorf("AC4: the act is %+v", a)
	}
	other := d.joined(t, d.ann.ID, cloud.ByPerson)
	for name, n := range map[string]cloud.Naming{
		"a host that is not prime": d.with(t, other, cloud.Beat{Term: d.term, Acts: true}),
		"an earlier number":        d.with(t, d.prime, cloud.Beat{Term: d.term - 1, Acts: true}),
		"a release before":         d.with(t, d.prime, cloud.Beat{Term: d.term}),
	} {
		if len(n.Acts) != 0 {
			t.Errorf("AC4: %s is given %+v", name, n.Acts)
		}
	}
	for range 2 {
		if got := d.given(); !slices.Equal(got, order) {
			t.Errorf("AC4: the prime is given %v, and not %v", got, order)
		}
	}
	d.settle("act_a")
	if got := d.given(); !slices.Equal(got, []string{"act_c", "act_d", "act_b"}) || d.act("act_a").Event != 2 {
		t.Errorf("AC4: after its event the prime is given %v, and the act is %+v", got, d.act("act_a"))
	}
	d.send("act_a")
	if got := d.given(); slices.Contains(got, "act_a") {
		t.Error("AC4: an act that is settled is handed out when it is sent again")
	}

	must(t, d.server.Send(t.Context(), d.ann, "trial", cloud.Act{ID: "act_e", What: cloud.ActMove, About: "of act_a"}))
	acts, err := d.server.Acts(t.Context(), d.ann.ID, "trial", "of act_a", "of act_c", "nothing")
	must(t, err)
	if len(acts) != 2 || acts[0].ID != "act_c" || acts[1].ID != "act_e" {
		t.Errorf("AC5: the open and the newest acts are %+v", acts)
	}
	if acts, err := d.server.Acts(t.Context(), d.ann.ID+1, "trial", "act_a"); err != nil || len(acts) != 0 {
		t.Errorf("AC3: another account sees %+v %v", acts, err)
	}
}

func TestAC5AnActIsTakenBackUntilItIsDone(t *testing.T) {
	t.Parallel()
	d := newDesk(t)
	back := func(id string) { must(t, d.server.TakeBack(t.Context(), d.ann.ID, "trial", id)) }
	d.send("act_early")
	d.with(t, d.prime, cloud.Beat{Term: d.term})
	back("act_early")
	if got := d.given(); len(got) != 0 {
		t.Errorf("AC5: an act that was taken back before it was handed out is given: %v", got)
	}
	d.send("act_late", "act_settled")
	d.given()
	back("act_late")
	acts := d.with(t, d.prime, cloud.Beat{Term: d.term, Acts: true}).Acts
	if len(acts) != 2 || acts[0].ID != "act_late" || !acts[0].Back || acts[1].Back {
		t.Errorf("AC5: the prime is not told that it was taken back: %+v", acts)
	}
	d.settle("act_late")
	d.settle("act_settled")
	back("act_settled")
	if a := d.act("act_settled"); a.Back || a.Event == 0 {
		t.Errorf("AC5: an act that is done is taken back: %+v", a)
	}
	if got := d.given(); len(got) != 0 {
		t.Errorf("AC5: the prime is still given %v", got)
	}
}
