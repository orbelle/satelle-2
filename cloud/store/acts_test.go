package store_test

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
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
	back := func(id string) { must(t, d.server.TakeBack(t.Context(), d.ann, "trial", id)) }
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

func TestAnAnswerThatAMachineHasIsTakenBackByAnActOfItsOwn(t *testing.T) {
	t.Parallel()
	d := newDesk(t)
	bo := store.Account{ID: d.ann.ID, Principal: "bo"}
	reply := func(id string) {
		t.Helper()
		must(t, d.server.Send(t.Context(), d.ann, "trial", cloud.Act{ID: id, What: cloud.ActReply, About: "sto_1", For: 7, Answer: "1", Reason: "because"}))
	}
	back := func(id string) { must(t, d.server.TakeBack(t.Context(), bo, "trial", id)) }
	stored := func(id string) int {
		t.Helper()
		acts, err := d.server.Acts(t.Context(), d.ann.ID, "trial", cloud.BackOf(id))
		must(t, err)
		return len(acts)
	}

	reply("act_early")
	back("act_early")
	back("act_early")
	acts := d.with(t, d.prime, cloud.Beat{Term: d.term, Acts: true}).Acts
	if len(acts) != 1 || acts[0].ID != "act_early" || !acts[0].Back || acts[0].BackBy != "bo" || acts[0].BackAt.IsZero() || acts[0].BackAt.Before(acts[0].Made) || stored("act_early") != 0 {
		t.Errorf("an answer that was withdrawn before it was handed out is given as %+v", acts)
	}
	d.settle("act_early")
	if got := d.given(); len(got) != 0 {
		t.Errorf("once it is in the ledger the prime is still given %v", got)
	}

	reply("act_handed")
	d.given()
	back("act_handed")
	back("act_handed")
	acts = d.with(t, d.prime, cloud.Beat{Term: d.term, Acts: true}).Acts
	if len(acts) != 2 || acts[0].ID != "act_handed" || acts[0].Back || acts[1].ID != cloud.BackOf("act_handed") || acts[1].What != cloud.ActTakeBack ||
		acts[1].To != "act_handed" || acts[1].About != "sto_1" || acts[1].By != "bo" {
		t.Errorf("an answer that was handed out and is taken back is given as %+v", acts)
	}

	reply("act_settled")
	d.given()
	d.settle("act_settled")
	back("act_settled")
	if a := d.act("act_settled"); a.Back || stored("act_settled") != 1 {
		t.Errorf("an answer that is in the ledger is %+v, with %d acts that take it back", a, stored("act_settled"))
	}

	for round := range 10 {
		id := fmt.Sprint("act_race_", round)
		reply(id)
		var all sync.WaitGroup
		all.Go(func() {
			if _, err := d.hub.Beat(t.Context(), d.prime, "trial", cloud.Beat{Term: d.term, Acts: true}); err != nil {
				t.Error(err)
			}
		})
		all.Go(func() {
			if err := d.server.TakeBack(t.Context(), bo, "trial", id); err != nil {
				t.Error(err)
			}
		})
		all.Wait()
		if a := d.act(id); a.Back == (stored(id) == 1) {
			t.Errorf("a press that meets a beat leaves %+v and %d acts that take it back", a, stored(id))
		}
	}
}

func (d *desk) letIn() (client int64) {
	d.t.Helper()
	client, _ = d.claude(d.t, d.ann.ID)
	must(d.t, d.server.LetChange(d.t.Context(), d.ann.ID, client, "trial", true))
	return client
}

func (d *desk) sendFor(client int64, a cloud.Act, proposed bool) error {
	d.t.Helper()
	return d.server.SendFor(d.t.Context(), client, d.ann, "Trial for ann", "trial", a, proposed)
}

func TestAC5AClientsActWaitsForAPrimeThatTakesIt(t *testing.T) {
	t.Parallel()
	d := newDesk(t)
	client := d.letIn()
	d.send("act_ann")
	must(t, d.sendFor(client, cloud.Act{ID: "act_claude", What: cloud.ActMove, About: "sto_1", To: "there", For: 7}, false))
	must(t, d.sendFor(client, cloud.Act{ID: "act_only", What: cloud.ActAnswer, About: "sto_1", For: 7, Answer: cloud.Yes}, true))
	if got := d.given(); !slices.Equal(got, []string{"act_ann"}) || d.act("act_claude").Handed {
		t.Errorf("AC5: a prime of the release before is given %v, and the act is %+v", got, d.act("act_claude"))
	}
	given := d.with(t, d.prime, cloud.Beat{Term: d.term, Acts: true, Clients: true}).Acts
	if len(given) != 2 || given[1].ID != "act_claude" || given[1].By != "Trial for ann" || given[1].Person != "ann" || given[0].Person != "" || !d.act("act_claude").Handed {
		t.Errorf("AC5: a prime that takes acts of clients is given %+v", given)
	}
	if only := d.act("act_only"); !only.Waiting() || only.Handed || only.By != "Trial for ann" || only.Person != "ann" || only.Answer != cloud.Yes {
		t.Errorf("AC4: what only the person may do is %+v", only)
	}
	cloudtest.Exec(t, d.Owner, `INSERT INTO cloud.acts (factory, id, account, principal, subject, act) SELECT factory, 'act_letter', account, 'satelle', 'sto_1', '{"what":"letter","about":"sto_1","to":"given","for":7}' FROM cloud.acts WHERE id = 'act_ann'`)
	if older := d.with(t, d.prime, cloud.Beat{Term: d.term, Acts: true, Clients: true, Members: true, Services: true, Mail: true}).Acts; len(older) != 2 {
		t.Errorf("a prime that carries no mail out is given %+v", older)
	}
	if newer := d.with(t, d.prime, cloud.Beat{Term: d.term, Acts: true, Letters: true}).Acts; len(newer) != 2 || newer[1].What != cloud.ActLetter || newer[1].For != 7 {
		t.Errorf("a prime that carries mail out is given %+v", newer)
	}
	acts, err := d.server.Acts(t.Context(), d.ann.ID, "trial", "sto_1")
	if err != nil || len(acts) != 2 {
		t.Errorf("AC3: the acts about the story are %+v %v", acts, err)
	}
}

func TestAnAnswerWithAttachmentsGoesOnlyToAPrimeThatKeepsThem(t *testing.T) {
	t.Parallel()
	d := newDesk(t)
	d.send("act_plain")
	with := cloud.Act{ID: "act_with", What: cloud.ActAnswer, About: "sto_1", For: 7, Answer: cloud.Yes, Attachments: []ledger.Attachment{{Name: "a.png", Type: "image/png", Size: 3, SHA256: strings.Repeat("0a", 32)}}}
	send := func() error { return d.server.Send(t.Context(), d.ann, "trial", with) }
	if err := send(); !errors.Is(err, cloud.ErrNoFiles) {
		t.Errorf("while the prime knows no attachments the answer is met with %v", err)
	}
	d.with(t, d.prime, cloud.Beat{Term: d.term, Acts: true, AnswerAttachments: true})
	if hosts, err := d.server.Hosts(t.Context(), d.ann.ID, "trial"); err != nil || len(hosts) != 1 || !hosts[0].Attachments {
		t.Errorf("the prime is listed as %+v %v", hosts, err)
	}
	must(t, send())
	if got := d.given(); !slices.Equal(got, []string{"act_plain"}) || d.act("act_with").Handed {
		t.Errorf("a prime that would lose the attachments is given %v", got)
	}
	given := d.with(t, d.prime, cloud.Beat{Term: d.term, Acts: true, AnswerAttachments: true}).Acts
	if len(given) != 2 || given[1].ID != "act_with" || !slices.Equal(given[1].Attachments, with.Attachments) {
		t.Errorf("a prime that keeps them is given %+v", given)
	}
	d.lapse(t)
	if with.ID = "act_later"; !errors.Is(send(), cloud.ErrNoFiles) {
		t.Error("without a prime an answer with attachments is taken")
	}
}

func TestAC6OneKeyIsOneRowInOneTable(t *testing.T) {
	t.Parallel()
	d := newDesk(t)
	client := d.letIn()
	kept := func(id string) int64 {
		return count(t, connect(t, d.Owner), "SELECT (SELECT count(*) FROM cloud.acts WHERE id = '"+id+"') + (SELECT count(*) FROM cloud.proposals WHERE id = '"+id+"')")
	}
	move := func(id string) cloud.Act {
		return cloud.Act{ID: id, What: cloud.ActMove, About: "sto_1", To: "there", For: 7, Reason: "because"}
	}
	for round := range 5 {
		var all sync.WaitGroup
		id := fmt.Sprint("act_", round)
		for i := range 8 {
			all.Go(func() {
				if err := d.sendFor(client, move(id), i%2 == 0); err != nil {
					t.Errorf("AC6: the same act again: %v", err)
				}
			})
		}
		all.Wait()
		if n := kept(id); n != 1 {
			t.Errorf("AC6: one key is %d rows", n)
		}
	}
	other := move("act_0")
	other.To = "elsewhere"
	if err := d.sendFor(client, other, false); !errors.Is(err, store.ErrReused) {
		t.Errorf("AC6: another act with the same key: %v", err)
	}
	if err := d.sendFor(d.letIn(), move("act_0"), false); !errors.Is(err, store.ErrReused) {
		t.Errorf("AC6: the act of another client: %v", err)
	}

	must(t, d.sendFor(client, move("act_said"), true))
	said := move("act_said")
	said.Reason = "in other words"
	must(t, d.server.Send(t.Context(), d.ann, "trial", said))
	must(t, d.server.LetChange(t.Context(), d.ann.ID, client, "trial", false))
	must(t, d.sendFor(client, move("act_said"), false))
	if a := d.act("act_said"); a.By != "ann" || a.Person != "" || a.Proposed != "Trial for ann" || a.Waiting() || a.Reason != "in other words" {
		t.Errorf("AC6: what the person confirmed is %+v", a)
	}
	must(t, d.server.LetChange(t.Context(), d.ann.ID, client, "trial", true))
	must(t, d.server.TakeBackFor(t.Context(), client, d.ann, "Trial for ann", "trial", "act_said"))
	if d.act("act_said").Back {
		t.Error("AC1: a client takes back the act of the person")
	}

	for round := range 10 {
		id := fmt.Sprint("act_race_", round)
		must(t, d.sendFor(client, move(id), true))
		var all sync.WaitGroup
		var confirmed error
		all.Go(func() { confirmed = d.server.Send(t.Context(), d.ann, "trial", move(id)) })
		all.Go(func() {
			if err := d.server.TakeBackFor(t.Context(), client, d.ann, "Trial for ann", "trial", id); err != nil {
				t.Error(err)
			}
		})
		all.Wait()
		a := d.act(id)
		if taken := errors.Is(confirmed, store.ErrTakenBack); taken != a.Back || taken != a.Waiting() || taken && a.BackBy != "Trial for ann" || !taken && confirmed != nil {
			t.Errorf("AC6: a confirm that races a take-back ends with %v and %+v", confirmed, a)
		}
	}
}
