package store_test

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/cloud/store"
	"github.com/orbelle/satelle/v2/ledger"
)

func mailed(t *testing.T) *desk {
	t.Helper()
	d := manned(t)
	must(t, d.server.SwitchMail(t.Context(), d.ann.ID, "trial", true))
	return d
}

func (d *desk) post() store.Mailbox {
	d.t.Helper()
	p, err := d.server.Mailbox(d.t.Context(), d.ann.ID, "trial")
	must(d.t, err)
	return p
}

func (d *desk) arrives(m store.Mail) store.Mail {
	d.t.Helper()
	if m.ID == "" {
		m.ID = store.Secret()
	}
	if m.MessageID == "" {
		m.MessageID = m.ID + "@sender.example"
	}
	if m.DMARC == "" {
		m.DMARC = store.Proven
	}
	if m.At.IsZero() {
		m.At = time.Now()
	}
	if m.Text == "" {
		m.Text = "It flickers."
	}
	to, err := d.server.Wanted(d.t.Context(), []string{d.post().Name}, m.ID, m.At)
	must(d.t, err)
	for _, factory := range to {
		must(d.t, d.server.TakeIn(d.t.Context(), factory, m))
	}
	return m
}

func (d *desk) mails() (given []cloud.Act) {
	d.t.Helper()
	for _, a := range d.with(d.t, d.prime, cloud.Beat{Term: d.term, Acts: true, Mail: true}).Acts {
		if a.Story != nil {
			given = append(given, a)
		}
	}
	return given
}

func (d *desk) records(act, op, item, evidence string) {
	d.t.Helper()
	d.events = ledger.Append(d.events, ledger.Event{At: "2026-12-22T01:02:03.5Z", Actor: "ann", ActorKind: ledger.KindPerson, Session: act, Host: cloud.Web, Operation: op, Subject: item, Evidence: evidence})
	_, err := d.hub.Add(d.t.Context(), d.prime, "trial", d.term, d.events[len(d.events)-1:])
	must(d.t, err)
}

func (d *desk) raises(item string) cloud.Act {
	d.t.Helper()
	given := d.mails()
	if len(given) != 1 {
		d.t.Fatalf("the prime is given %+v, and not one mail", given)
	}
	d.records(given[0].ID, "engine.created", item, "{}")
	return given[0]
}

func (d *desk) holds(what string, m store.Mail, why string) store.Letter {
	d.t.Helper()
	held := d.post().Held
	i := slices.IndexFunc(held, func(l store.Letter) bool { return l.Sender == m.Sender && l.Subject == m.Subject })
	if i < 0 || !strings.Contains(held[i].Why, why) {
		d.t.Fatalf("%s is not held with %q: %+v", what, why, held)
	}
	return held[i]
}

func TestAFactoryHasOneAddressOfItsOwnOnlyWhileAManagerHasItOn(t *testing.T) {
	t.Parallel()
	d := manned(t)
	d.joins("bo", "developer")
	bo, _ := d.signedIn("bo")
	if err := d.server.SwitchMail(t.Context(), bo.ID, "trial", true); !errors.Is(err, cloud.ErrNotFound) {
		t.Errorf("somebody without the right manage switches it on: %v", err)
	}
	if p := d.post(); p.On || p.Name != "" {
		t.Errorf("before anybody switched it on the address is %q", p.Name)
	}
	taken := func(name string, at time.Time) bool {
		t.Helper()
		found, err := d.server.Wanted(t.Context(), []string{name}, store.Secret(), at)
		must(t, err)
		return len(found) == 1
	}
	early := time.Now()
	must(t, d.server.SwitchMail(t.Context(), d.ann.ID, "trial", true))
	if p := d.post(); !p.On || p.Name != "trial" || !taken("trial", time.Now()) || taken("trial", early) {
		t.Errorf("after it was switched on the address is %+v", p)
	}
	must(t, d.server.SwitchMail(t.Context(), d.ann.ID, "trial", false))
	off := time.Now()
	if p := d.post(); p.On || p.Name != "trial" || taken("trial", off) {
		t.Errorf("mail comes in although it was switched off: %+v", p)
	}
	must(t, d.server.SwitchMail(t.Context(), d.ann.ID, "trial", true))
	if !taken("trial", time.Now()) || taken("trial", off) {
		t.Error("switched on again it does not take the mail from then on, and only that")
	}
	for _, c := range []struct{ factory, name string }{{"Trial", "trial-2"}, {"tri al", "tri-al"}, {"Admin", "admin-factory"}, {"no reply", "no-reply-factory"}, {"postmaster", "postmaster-factory"}, {"abuse", "abuse-factory"},
		{"security", "security-factory"}, {"noreply", "noreply-factory"}, {"ночь", "factory"}, {strings.Repeat("x", 90), strings.Repeat("x", 64)}, {strings.Repeat("x", 91), strings.Repeat("x", 62) + "-2"}} {
		cloudtest.Exec(t, d.Owner, fmt.Sprintf("INSERT INTO cloud.factories (account, name) VALUES (%d, '%s')", d.ann.ID, c.factory))
		must(t, d.server.SwitchMail(t.Context(), d.ann.ID, c.factory, true))
		p, err := d.server.Mailbox(t.Context(), d.ann.ID, c.factory)
		if err != nil || p.Name != c.name {
			t.Errorf("the address of the factory %q is %q, and not %q: %v", c.factory, p.Name, c.name, err)
		}
	}
}

func TestAPersonOrAServiceWithTheRightAskWritesFromItsRegisteredAddress(t *testing.T) {
	t.Parallel()
	d := manned(t)
	roles := table{"admin": roles["admin"], "user": roles["user"], "seer": {"see"}}
	d.describes(roles, table{"ann": {"admin"}})
	must(t, d.server.SwitchMail(t.Context(), d.ann.ID, "trial", true))
	d.joins("bo", "user")
	d.joins("cy", "seer")
	must(t, d.server.Register(t.Context(), d.ann.ID, "trial", addressOf("monitor"), "monitor", "user"))
	says(t, d.server.Register(t.Context(), d.ann.ID, "trial", addressOf("monitor"), "monitor2", "user"), "a member already")
	says(t, d.server.Register(t.Context(), d.ann.ID, "trial", addressOf("sensor"), "sensor", "seer"), "does not give the right ask")
	if _, err := d.server.Rekey(t.Context(), d.ann.ID, "trial", "monitor"); err == nil {
		t.Error("a service that writes by mail got a key")
	}
	crew, err := d.server.Members(t.Context(), d.ann.ID, "trial")
	must(t, err)
	if i := slices.IndexFunc(crew.People, func(p cloud.Person) bool { return p.Name == "monitor" }); i < 0 || !crew.People[i].Service || crew.People[i].Address != addressOf("monitor") || !crew.People[i].Last.IsZero() {
		t.Errorf("a service with an address is listed as %+v", crew.People)
	}
	for sender, name := range map[string]string{addressOf("bo"): "bo", "Monitor@Example.com": "monitor", cloudtest.Ann.Email: "ann"} {
		m := d.arrives(store.Mail{Sender: sender, Subject: "From " + name})
		a := d.raises("sto_" + name)
		if a.What != cloud.ActMail || a.To != cloud.MailAsks || a.By != name || a.Story.Title != m.Subject || a.Story.Text != m.Text || a.Story.Source != cloud.Mail || a.Story.SourceName != name || a.At != m.ID {
			t.Errorf("the mail of %s is given as %+v %+v", name, a, a.Story)
		}
	}
	crew, err = d.server.Members(t.Context(), d.ann.ID, "trial")
	must(t, err)
	if i := slices.IndexFunc(crew.People, func(p cloud.Person) bool { return p.Name == "monitor" }); i < 0 || crew.People[i].Last.IsZero() {
		t.Errorf("after its mail the service is listed as %+v", crew.People)
	}
	const nobody = "no member of the factory with the right ask"
	d.holds("the mail of somebody who may not ask", d.arrives(store.Mail{Sender: addressOf("cy"), Subject: "c"}), nobody)
	must(t, d.server.TakeOut(t.Context(), d.ann.ID, "trial", "monitor"))
	d.holds("the mail of a service that was taken out", d.arrives(store.Mail{Sender: addressOf("monitor"), Subject: "m"}), nobody)
	must(t, d.server.Register(t.Context(), d.ann.ID, "trial", addressOf("monitor"), "monitor", "user"))
	d.arrives(store.Mail{Sender: addressOf("monitor"), Subject: "again"})
	if a := d.raises("sto_again"); a.By != "monitor" {
		t.Errorf("a service that was registered again asks as %q", a.By)
	}
}

func TestAMailThatIsNotProvenOrFromAStrangerIsHeldWithTheReason(t *testing.T) {
	t.Parallel()
	d := mailed(t)
	for i, result := range []string{"fail", "gray", "processing_failed", "unknown", " "} {
		m := d.arrives(store.Mail{Sender: cloudtest.Ann.Email, Subject: fmt.Sprint("forged ", i), DMARC: result})
		if l := d.holds("a mail with the result "+result, m, "its DMARC result is "+strings.TrimSpace(result)); l.At.IsZero() {
			t.Error("it is held without its time")
		}
	}
	d.holds("the mail of a stranger", d.arrives(store.Mail{Sender: "eve@example.org", Subject: "hello"}), "no member of the factory")
	d.holds("a mail with a fault", d.arrives(store.Mail{Sender: cloudtest.Ann.Email, Subject: "away", Fault: "it is an automatic answer"}), "it is an automatic answer")
	if given := d.mails(); len(given) != 0 {
		t.Errorf("a machine is given %+v", given)
	}
}

func TestAHeldMailIsLetInOnceOrDroppedAndGoneAfterFourteenDays(t *testing.T) {
	t.Parallel()
	d := mailed(t)
	m := d.arrives(store.Mail{Sender: "eve@example.org", Subject: "one"})
	held := d.holds("the first", m, "")
	d.joins("bo", "developer")
	bo, _ := d.signedIn("bo")
	for what, do := range map[string]func() error{
		"lets in": func() error { return d.server.LetIn(t.Context(), bo.ID, "trial", held.ID) },
		"drops":   func() error { return d.server.Drop(t.Context(), bo.ID, "trial", held.ID) },
		"reads":   func() error { _, err := d.server.HeldSender(t.Context(), bo.ID, "trial", held.ID); return err },
		"lists":   func() error { _, err := d.server.Mailbox(t.Context(), bo.ID, "trial"); return err },
	} {
		if err := do(); !errors.Is(err, cloud.ErrNotFound) {
			t.Errorf("somebody without the right manage %s: %v", what, err)
		}
	}
	if sender, err := d.server.HeldSender(t.Context(), d.ann.ID, "trial", held.ID); err != nil || sender != m.Sender {
		t.Errorf("its sender is %q %v", sender, err)
	}
	var all sync.WaitGroup
	var failed [2]error
	for i := range failed {
		all.Go(func() { failed[i] = d.server.LetIn(t.Context(), d.ann.ID, "trial", held.ID) })
	}
	all.Wait()
	if (failed[0] == nil) == (failed[1] == nil) {
		t.Errorf("it was let in twice at once with %v", failed)
	}
	if a := d.raises("sto_one"); a.To != cloud.MailLetIn || a.By != "ann" || a.Story.SourceName != cloud.Outside || a.Story.Text != m.Text {
		t.Errorf("a mail that was let in is given as %+v %+v", a, a.Story)
	}
	d.holds("the next mail of the same sender", d.arrives(store.Mail{Sender: m.Sender, Subject: "two"}), "no member")
	two := d.holds("the second", store.Mail{Sender: m.Sender, Subject: "two"}, "")
	must(t, d.server.Drop(t.Context(), d.ann.ID, "trial", two.ID))
	says(t, d.server.LetIn(t.Context(), d.ann.ID, "trial", two.ID), "not held any more")

	three := d.arrives(store.Mail{Sender: m.Sender, Subject: "three"})
	old := d.holds("the third", three, "")
	cloudtest.Exec(t, d.Owner, "UPDATE cloud.mails SET held = held - interval '13 days 23 hours' WHERE state = 'held'")
	must(t, d.server.DropOld(t.Context()))
	d.holds("before 14 days the third", three, "")
	cloudtest.Exec(t, d.Owner, "UPDATE cloud.mails SET held = held - interval '2 hours' WHERE state = 'held'")
	if p := d.post(); len(p.Held) != 0 || p.Waits != 0 {
		t.Errorf("after 14 days %+v is still held", p.Held)
	}
	says(t, d.server.LetIn(t.Context(), d.ann.ID, "trial", old.ID), "not held any more")
	d.signedIn("bo")
	owner := connect(t, d.Owner)
	if n := count(t, owner, "SELECT count(*) FROM cloud.mails WHERE state = 'dropped' AND sender || subject || text || message_id = ''"); n != 2 {
		t.Errorf("%d of 2 dropped mails keep nothing of their words", n)
	}
	d.arrives(three)
	if p := d.post(); len(p.Held) != 0 {
		t.Errorf("a dropped mail comes back: %+v", p.Held)
	}
}

func TestAMailThatThePrimeRefusesIsHeldWithItsReason(t *testing.T) {
	t.Parallel()
	d := mailed(t)
	m := d.arrives(store.Mail{Sender: cloudtest.Ann.Email, Subject: "a lamp"})
	next := d.arrives(store.Mail{Sender: cloudtest.Ann.Email, Subject: "Re: a lamp", Answers: []string{m.MessageID}})
	given := d.mails()
	if len(given) != 2 || given[1].To != cloud.MailAnswers || given[1].Answer != given[0].ID {
		t.Fatalf("the prime is given %+v", given)
	}
	d.records(given[0].ID, cloud.OpRefused, "", `{"Reason":"no new story is taken"}`)
	d.records(given[1].ID, cloud.OpRefused, "", `{"Reason":"the first mail was refused"}`)
	first := d.holds("the mail", m, "no new story is taken")
	second := d.holds("its answer", next, "the first mail was refused")
	for _, l := range []store.Letter{first, second} {
		must(t, d.server.LetIn(t.Context(), d.ann.ID, "trial", l.ID))
		if a := d.raises("sto_" + fmt.Sprint(l.ID)); a.To != cloud.MailLetIn || a.Story.Text != m.Text || a.Story.SourceName != "ann" {
			t.Errorf("let in again it is given as %+v %+v", a, a.Story)
		}
	}
	if n := count(t, connect(t, d.Owner), "SELECT count(*) FROM cloud.mails WHERE state = 'taken' AND text = '' AND item <> ''"); n != 2 {
		t.Errorf("%d of 2 mails are taken with their request and without their text", n)
	}
}

func TestAnAnswerGoesToItsRequestOnlyWhenItsSenderBelongsToTheExchange(t *testing.T) {
	t.Parallel()
	d := mailed(t)
	d.joins("bo", "user")
	d.joins("cy", "user")
	first := d.arrives(store.Mail{Sender: addressOf("bo"), Subject: "a lamp"})
	d.raises("sto_lamp")
	d.records("", "message.written", "sto_lamp", `{"From":"ann","To":"bo","Way":"mail","Text":"Which one?"}`)
	d.records("", "message.sent", "sto_lamp", fmt.Sprintf(`{"Message":%d,"WayID":"<letter@factory.example>"}`, len(d.events)))
	d.records("", "message.written", "sto_bell", `{"From":"ann","To":"cy","Way":"mail","Text":"Which one?"}`)
	d.records("", "message.sent", "sto_bell", fmt.Sprintf(`{"Message":%d,"WayID":"<bell@factory.example>"}`, len(d.events)))

	answers := func(what, sender, item string, to ...string) {
		t.Helper()
		m := d.arrives(store.Mail{Sender: sender, Subject: what, Answers: to})
		if a := d.raises("sto_x"); a.To != cloud.MailAnswers || a.About != item || a.At != m.ID || a.Story.Text != m.Text {
			t.Errorf("%s is given as %+v %+v", what, a, a.Story)
		}
	}
	answers("an answer to an earlier mail", addressOf("bo"), "sto_lamp", first.MessageID)
	answers("an answer to a letter of the factory", addressOf("bo"), "sto_lamp", "unknown@x", "letter@factory.example")
	answers("an answer to a letter to somebody who wrote nothing", addressOf("cy"), "sto_bell", "bell@factory.example")

	d.arrives(store.Mail{Sender: addressOf("cy"), Subject: "of another", Answers: []string{first.MessageID}})
	if a := d.raises("sto_other"); a.To != cloud.MailAsks || a.About != "" || a.Answer != "" || a.By != "cy" {
		t.Errorf("another member writes into the exchange of bo: %+v", a)
	}
	stranger := d.arrives(store.Mail{Sender: "eve@example.org", Subject: "of a stranger", Answers: []string{first.MessageID}})
	held := d.holds("the answer of a stranger", stranger, "no member")
	must(t, d.server.LetIn(t.Context(), d.ann.ID, "trial", held.ID))
	if a := d.raises("sto_eve"); a.To != cloud.MailLetIn {
		t.Errorf("a stranger who is let in writes into the exchange of bo: %+v", a)
	}
	answers("an answer of a stranger in their own exchange", stranger.Sender, "sto_eve", stranger.MessageID)

	forged := d.arrives(store.Mail{Sender: addressOf("bo"), Subject: "forged", DMARC: "fail", Answers: []string{first.MessageID}})
	held = d.holds("a forged answer", forged, "DMARC")
	must(t, d.server.LetIn(t.Context(), d.ann.ID, "trial", held.ID))
	if a := d.raises("sto_lamp"); a.To != cloud.MailAnswers || a.By != cloud.Outside || a.About != "sto_lamp" || !strings.HasSuffix(a.Story.Text, "[Satelle: ann let this mail in.]") {
		t.Errorf("a forged answer that is let in is given as %+v %+v", a, a.Story)
	}
	must(t, d.server.TakeOut(t.Context(), d.ann.ID, "trial", "bo"))
	d.holds("the answer of somebody who was taken out", d.arrives(store.Mail{Sender: addressOf("bo"), Subject: "late", Answers: []string{first.MessageID}}), "no member")
}

func TestMailAboveTheLimitsOfADayIsHeld(t *testing.T) {
	t.Parallel()
	d := mailed(t)
	d.joins("bo", "user")
	d.joins("cy", "user")
	at := time.Now().Add(time.Hour)
	send := func(sender, subject string, m store.Mail) store.Mail {
		t.Helper()
		m.Sender, m.Subject = sender, subject
		if m.At.IsZero() {
			m.At = at
		}
		return d.arrives(m)
	}
	held := func(what string, want int) {
		t.Helper()
		if p := d.post(); p.Waits != want {
			t.Fatalf("%s: %d mails are held, and not %d: %+v", what, p.Waits, want, p.Held)
		}
	}
	var first store.Mail
	for i := range 20 {
		first = send(addressOf("bo"), fmt.Sprint("request ", i), store.Mail{})
	}
	held("after 20 requests of one sender", 0)
	d.holds("the 21st", send(addressOf("bo"), "one more", store.Mail{}), "its sender started 20 requests")
	send(addressOf("cy"), "of another", store.Mail{})
	send(addressOf("bo"), "tomorrow", store.Mail{At: at.Add(25 * time.Hour)})
	held("of another sender and the next day", 1)
	for i := range 79 {
		send(addressOf("bo"), fmt.Sprint("answer ", i), store.Mail{Answers: []string{first.MessageID}})
	}
	held("after 100 mails", 1)
	d.holds("the 101st", send(addressOf("cy"), "too much", store.Mail{}), "the factory took 100 mails")
	d.holds("the 101st, an answer", send(addressOf("bo"), "too much of it", store.Mail{Answers: []string{first.MessageID}}), "the factory took 100 mails")
}
