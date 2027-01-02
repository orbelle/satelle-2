package store_test

import (
	"encoding/json"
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

var (
	ownKinds = []string{cloud.ActMove, cloud.ActAnswer, cloud.ActReply, cloud.ActTakeBack, cloud.ActStart, cloud.ActNew, cloud.ActRequest, cloud.ActChange, cloud.ActSchedule, cloud.ActSetting, cloud.ActHold,
		cloud.ActUnhold, cloud.ActMessage, cloud.ActTell, cloud.ActContributor, cloud.ActTalk, cloud.ActWording, cloud.ActRaise, cloud.ActHandIn, cloud.ActTake, cloud.ActDecline}
	otherKinds = []string{cloud.ActMember, cloud.ActAlert, cloud.ActMail, cloud.ActLetter, cloud.ActHeard, cloud.ActCarried, cloud.ActSlack, cloud.ActGitHub, cloud.ActMachine, cloud.ActKey, cloud.ActIssue, cloud.ActDetach}
	allFlags   = []string{"acts", "clients", "members", "mail", "letters", "services", "readers", "duties", "slack", "github", "machines", "issues", "keys", "commands", "questions", "attachments", "answer_attachments"}
)

func (d *desk) says(flags, kinds []string) (b cloud.Beat) {
	d.t.Helper()
	said := map[string]any{"term": d.term}
	for _, flag := range flags {
		said[flag] = true
	}
	if len(kinds) != 0 {
		said["kinds"] = kinds
	}
	text, err := json.Marshal(said)
	must(d.t, err)
	must(d.t, json.Unmarshal(text, &b))
	return b
}

func (d *desk) sendOfEachKind() (ids []string) {
	d.t.Helper()
	for _, what := range slices.Concat(ownKinds, otherKinds) {
		must(d.t, d.server.Send(d.t.Context(), d.ann, "trial", cloud.Act{ID: what, What: what, About: "of " + what}))
		ids = append(ids, what)
	}
	return ids
}

func TestAPersonSeesAsTheirOwnOnlyWhatPeopleSend(t *testing.T) {
	t.Parallel()
	d := newDesk(t)
	acts, err := d.server.Acts(t.Context(), d.ann.ID, "trial", d.sendOfEachKind()...)
	must(t, err)
	var seen []string
	for _, a := range acts {
		seen = append(seen, a.What)
	}
	if want := slices.Sorted(slices.Values(ownKinds)); !slices.Equal(slices.Sorted(slices.Values(seen)), want) {
		t.Errorf("a person sees %q as their own, and not %q", seen, want)
	}
}

func TestAMachineIsHandedWhatItsFlagsSay(t *testing.T) {
	t.Parallel()
	d := newDesk(t)
	d.with(t, d.prime, d.says(allFlags, nil))
	all := d.sendOfEachKind()
	const client, service, reader, question, attached = "of a client", "of a service", "of a reader", "a question", "with attachments"
	must(t, d.sendFor(d.letIn(), cloud.Act{ID: client, What: cloud.ActMove, About: "sto_1"}, false))
	for _, a := range []cloud.Act{
		{ID: service, What: cloud.ActMove, Service: true},
		{ID: reader, What: cloud.ActMove, Reader: true},
		{ID: question, What: cloud.ActAlert, Alert: &cloud.Alert{Kind: cloud.KindQuestion}},
		{ID: attached, What: cloud.ActTell, Attachments: []ledger.Attachment{{Name: "a.png", Type: "image/png", Size: 3, SHA256: strings.Repeat("0a", 32)}}},
	} {
		a.About = "sto_1"
		must(t, d.server.Send(t.Context(), d.ann, "trial", a))
	}
	all = append(all, client, service, reader, question, attached)
	withheld := map[string][]string{
		"acts":               all,
		"clients":            {client},
		"members":            {cloud.ActMember},
		"services":           {cloud.ActAlert, service, question},
		"mail":               {cloud.ActMail},
		"letters":            {cloud.ActLetter},
		"slack":              {cloud.ActHeard, cloud.ActCarried, cloud.ActSlack},
		"github":             {cloud.ActGitHub},
		"machines":           {cloud.ActMachine},
		"issues":             {cloud.ActIssue},
		"keys":               {cloud.ActKey},
		"questions":          {question},
		"readers":            {reader},
		"answer_attachments": {cloud.ActDetach, attached},
		"duties":             nil,
		"attachments":        nil,
		"commands":           nil,
	}
	without := func(from []string, out ...string) []string {
		return slices.DeleteFunc(slices.Clone(from), func(s string) bool { return slices.Contains(out, s) })
	}
	for _, kinds := range [][]string{nil, slices.Concat(ownKinds, otherKinds)} {
		handed := func(when string, flags, want []string) {
			t.Helper()
			var got []string
			for _, a := range d.with(t, d.prime, d.says(flags, kinds)).Acts {
				got = append(got, a.ID)
			}
			slices.Sort(got)
			if want = slices.Sorted(slices.Values(want)); !slices.Equal(got, want) {
				t.Errorf("a machine %s that names %d kinds is handed %q, and not %q", when, len(kinds), got, want)
			}
		}
		handed("with every flag", allFlags, all)
		handed("that says only that it takes acts", []string{"acts"}, ownKinds)
		for _, flag := range allFlags {
			out, known := withheld[flag]
			if !known {
				t.Fatalf("nothing is said of the flag %s", flag)
			}
			handed("without "+flag, without(allFlags, flag), without(all, out...))
		}
	}
}

func TestANewKindWaitsForAMachineThatNamesIt(t *testing.T) {
	d := newDesk(t)
	const wave = "wave"
	before, known := cloud.Kinds, slices.Concat(ownKinds, otherKinds)
	t.Cleanup(func() { cloud.Kinds = before })
	cloud.Kinds = append(slices.Clone(before), cloud.Kind{Name: wave, Own: true, Holds: func(a cloud.Act) bool { return a.To != "" }})

	act := cloud.Act{ID: "act_" + strings.Repeat("0a", 16), What: wave, About: "sto_1"}
	if act.Whole() {
		t.Error("an act of the new kind is taken without what it must hold")
	}
	if act.To = "bo"; !act.Whole() {
		t.Error("an act of the new kind is refused with all that it must hold")
	}
	other := d.joined(t, d.ann.ID, cloud.ByPerson)
	follows := func(hub string, act cloud.Act, names func() cloud.Beat) {
		t.Helper()
		must(t, d.server.Send(t.Context(), d.ann, "trial", act))
		d.beat(t, other, true)
		d.term = d.beat(t, d.prime, false).Term
		for _, kinds := range [][]string{nil, known} {
			if given := d.with(t, d.prime, d.says(allFlags, kinds)).Acts; len(given) != 0 || d.act(act.ID).Handed {
				t.Errorf("a hub that %s hands a machine that names %d kinds, and not this one, %+v", hub, len(kinds), given)
			}
		}
		d.beat(t, d.prime, true)
		d.term = d.beat(t, other, false).Term
		b := names()
		b.Acts, b.Term = true, d.term
		if given := d.with(t, other, b).Acts; !slices.ContainsFunc(given, func(a cloud.Act) bool { return a.ID == act.ID && a.What == wave && a.To == "bo" }) {
			t.Errorf("a hub that %s hands a machine that names the kind %+v", hub, given)
		}
	}
	follows("knows the kind", act, cloud.Knowing)
	cloud.Kinds = before
	act.ID = "act_" + strings.Repeat("0b", 16)
	follows("does not know the kind", act, func() cloud.Beat { return d.says(allFlags, append(slices.Clone(known), wave)) })
}
