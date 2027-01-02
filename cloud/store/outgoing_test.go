package store_test

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/cloud/store"
	"github.com/orbelle/satelle/v2/staff"
)

type fate struct{ state, reason string }

type letterbox struct {
	*desk
	fates  map[int]fate
	drafts []store.Draft
}

func newLetterbox(t *testing.T) *letterbox {
	t.Helper()
	return &letterbox{desk: mailed(t), fates: map[int]fate{}}
}

func (l *letterbox) asks(sender, item string) store.Mail {
	l.t.Helper()
	m := l.arrives(store.Mail{Sender: sender, Subject: item})
	if held := l.post().Held; len(held) != 0 {
		must(l.t, l.server.LetIn(l.t.Context(), l.ann.ID, "trial", held[0].ID))
	}
	l.raises(item)
	return m
}

func (l *letterbox) writes(item string) (message int) {
	l.t.Helper()
	l.records("", staff.MessageWritten, item, `{"From":"ann","To":"bo","Way":"mail","Text":"a word"}`)
	return len(l.events)
}

func (l *letterbox) hears() {
	l.t.Helper()
	for _, a := range l.with(l.t, l.prime, cloud.Beat{Term: l.term, Acts: true, Mail: true, Letters: true}).Acts {
		op := "noted"
		if a.What == cloud.ActLetter && a.To == cloud.LetterGiven {
			op = staff.MessageGiven
		} else if a.What == cloud.ActLetter {
			l.fates[int(a.For)] = fate{a.To, a.Reason}
		}
		l.records(a.ID, op, a.About, `{"Text":"a word"}`)
	}
}

func (l *letterbox) next() *store.Posting {
	l.t.Helper()
	p, err := l.server.NextPosting(l.t.Context(), func(d store.Draft) ([]byte, error) {
		l.drafts = append(l.drafts, d)
		return json.Marshal(map[string]string{"text": d.Text})
	})
	must(l.t, err)
	return p
}

func (l *letterbox) carries() {
	l.t.Helper()
	for range 2 {
		for p := l.next(); p != nil; p = l.next() {
			must(l.t, l.server.Posted(l.t.Context(), *p, store.Outcome{State: staff.Sent}))
		}
		l.hears()
	}
}

func (l *letterbox) later(by string) {
	l.t.Helper()
	for _, table := range []string{"outgoing", "invitations"} {
		cloudtest.Exec(l.t, l.Owner, "UPDATE cloud."+table+" SET next = next - interval '"+by+"', unsure = unsure - interval '"+by+"', posted = posted - interval '"+by+"'")
	}
}

func (l *letterbox) looksAgain() {
	l.t.Helper()
	cloudtest.Exec(l.t, l.Owner, "UPDATE cloud.outgoing SET next = clock_timestamp()", "UPDATE cloud.invitations SET next = clock_timestamp()")
	l.carries()
}

func (l *letterbox) is(what string, message int, state, reason string) {
	l.t.Helper()
	if got := l.fates[message]; got.state != state || !strings.Contains(got.reason, reason) || reason == "" && got.reason != "" {
		l.t.Errorf("%s: the message is %q for %q, and not %q for %q", what, got.state, got.reason, state, reason)
	}
}

func TestAMessageGoesOnlyToWhoeverWroteInItsExchangeAndMayStillWrite(t *testing.T) {
	t.Parallel()
	l := newLetterbox(t)
	l.joins("bo", "user")
	l.joins("cy", "user")
	goesTo := func(what, item, address string) {
		t.Helper()
		l.drafts = nil
		n := l.writes(item)
		l.carries()
		l.is(what, n, staff.Sent, "")
		if len(l.drafts) != 1 || l.drafts[0].To != address || l.drafts[0].Item != item || l.drafts[0].Text != "a word" {
			t.Errorf("%s: this goes out: %+v", what, l.drafts)
		}
	}
	stays := func(what string, n int, state, reason string) {
		t.Helper()
		l.drafts = nil
		l.carries()
		if l.is(what, n, state, reason); len(l.drafts) != 0 {
			t.Errorf("%s: this goes out: %+v", what, l.drafts)
		}
	}
	const shut = "may not write to the factory any more"
	l.asks(addressOf("bo"), "sto_bo")
	l.asks(addressOf("cy"), "sto_cy")
	goesTo("a member", "sto_bo", addressOf("bo"))
	n := l.writes("sto_bo")
	must(t, l.server.TakeOut(t.Context(), l.ann.ID, "trial", "bo"))
	stays("somebody who was taken out after it was written", n, staff.Failed, shut)

	l.asks(addressOf("eve"), "sto_eve")
	goesTo("a stranger who was let in once", "sto_eve", addressOf("eve"))
	l.joins("eve", "user")
	must(t, l.server.TakeOut(t.Context(), l.ann.ID, "trial", "eve"))
	stays("that stranger after they were a member and taken out", l.writes("sto_eve"), staff.Failed, shut)

	must(t, l.server.SwitchMail(t.Context(), l.ann.ID, "trial", false))
	n = l.writes("sto_cy")
	stays("an address that is off", n, staff.Waits, "switched off")
	must(t, l.server.SwitchMail(t.Context(), l.ann.ID, "trial", true))
	l.looksAgain()
	l.is("once the address is on again", n, staff.Sent, "")

	n = l.writes("sto_script")
	if stays("a request that no mail started", n, "", ""); count(t, connect(t, l.Owner), fmt.Sprint("SELECT count(*) FROM cloud.outgoing WHERE message = ", n)) != 0 {
		t.Error("the server takes a message of a request that no mail started")
	}
}

func TestAMailThatMayHaveGoneOutIsNotSentAgainAfterItsKeyExpired(t *testing.T) {
	t.Parallel()
	l := newLetterbox(t)
	l.joins("bo", "user")
	l.asks(addressOf("bo"), "sto_bo")
	n := l.writes("sto_bo")
	l.next()
	l.hears()
	first := l.next()
	if first == nil || l.next() != nil {
		t.Fatal("a mail that is being sent is given out to be sent twice, or not at all")
	}
	l.later("22 hours")
	again := l.next()
	if again == nil || again.Key != first.Key || string(again.Mail) != string(first.Mail) {
		t.Fatalf("after 22 hours %+v is tried again, and not %+v", again, first)
	}
	must(t, l.server.Posted(t.Context(), *again, store.Outcome{State: staff.Waits, Why: "too fast", Next: time.Now()}))
	l.later("2 hours")
	if p := l.next(); p != nil {
		t.Errorf("after 24 hours %+v is tried again", p)
	}
	l.hears()
	l.is("after its key expired", n, staff.Failed, "not known whether it was sent")
}

func TestMailAboveTheLimitsOfADayAndOfAnExchangeWaits(t *testing.T) {
	t.Parallel()
	l := newLetterbox(t)
	l.joins("bo", "user")
	first := l.asks(addressOf("bo"), "sto_1")
	const exchange, day = "5 mails went out in this exchange without an answer", "the factory sent 50 mails within a day"
	write := func(item, times int) (last int) {
		t.Helper()
		for range times {
			last = l.writes(fmt.Sprint("sto_", item))
		}
		return last
	}
	fifth := write(1, 5)
	seventh := write(1, 2)
	l.carries()
	l.is("the 5th of an exchange", fifth, staff.Sent, "")
	l.is("the 6th of an exchange", seventh-1, staff.Waits, exchange)
	l.is("the 7th of an exchange", seventh, staff.Waits, exchange)
	events := len(l.events)
	l.looksAgain()
	if len(l.events) != events {
		t.Errorf("that a message still waits adds %d events", len(l.events)-events)
	}
	for item := 2; item <= 10; item++ {
		l.asks(addressOf("bo"), fmt.Sprint("sto_", item))
	}
	other := write(2, 1)
	l.carries()
	l.is("another exchange", other, staff.Sent, "")
	l.arrives(store.Mail{Sender: addressOf("bo"), Subject: "Re: sto_1", Answers: []string{first.MessageID}})
	l.raises("sto_1")
	l.looksAgain()
	l.is("the 7th after an answer", seventh, staff.Sent, "")

	write(2, 4)
	for item := 3; item <= 9; item++ {
		write(item, 5)
	}
	last := write(10, 3)
	above := write(10, 1)
	l.carries()
	l.is("the 50th of a day", last, staff.Sent, "")
	l.is("the 51st of a day", above, staff.Waits, day)
	l.later("25 hours")
	l.carries()
	l.is("the 51st a day later", above, staff.Sent, "")
	if n := count(t, connect(t, l.Owner), "SELECT count(*) FROM cloud.outgoing WHERE posted IS NOT NULL"); n != 51 {
		t.Errorf("%d mails went out, and not 51", n)
	}
}

func TestInvitationsAndAnswersShareTheMailsOfADay(t *testing.T) {
	t.Parallel()
	l := newLetterbox(t)
	l.joins("bo", "user")
	_, err := l.server.Invite(t.Context(), l.ann.ID, "trial", addressOf("cy"), "cy", "user", true)
	must(t, err)
	invitation := func() cloud.Invitation {
		t.Helper()
		crew, err := l.server.Members(t.Context(), l.ann.ID, "trial")
		if err != nil || len(crew.Invitations) != 1 {
			t.Fatalf("the open invitations are %+v %v", crew.Invitations, err)
		}
		return crew.Invitations[0]
	}
	again := func() {
		t.Helper()
		_, err := l.server.Again(t.Context(), l.ann.ID, "trial", invitation().ID)
		must(t, err)
	}
	l.carries()
	for range 24 {
		again()
		p := l.next()
		if p == nil {
			t.Fatalf("a mail within the limit does not go out: %+v", invitation())
		}
		must(t, l.server.Posted(t.Context(), *p, store.Outcome{State: staff.Sent}))
	}
	last := 0
	for item := range 5 {
		l.asks(addressOf("bo"), fmt.Sprint("sto_", item))
		for range 5 {
			last = l.writes(fmt.Sprint("sto_", item))
		}
	}
	l.carries()
	l.is("the 50th of a day", last, staff.Sent, "")

	const day = "the factory sent 50 mails within a day"
	l.asks(addressOf("bo"), "sto_more")
	above := l.writes("sto_more")
	again()
	l.carries()
	l.is("an answer above the limit", above, staff.Waits, day)
	if i := invitation(); i.State != staff.Waits || i.Why != day {
		t.Errorf("an invitation above the limit is %q for %q", i.State, i.Why)
	}
	l.later("25 hours")
	l.carries()
	l.is("the answer a day later", above, staff.Sent, "")
	if i := invitation(); i.State != staff.Sent || i.Why != "" {
		t.Errorf("the invitation a day later is %q for %q", i.State, i.Why)
	}
}
