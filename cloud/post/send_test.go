package post_test

import (
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/cloud/post"
	"github.com/orbelle/satelle/v2/cloud/posttest"
	"github.com/orbelle/satelle/v2/cloud/store"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/internal/pgtest"
	"github.com/orbelle/satelle/v2/ledger"
	"github.com/orbelle/satelle/v2/staff"
)

func TestMain(m *testing.M) { os.Exit(pgtest.Main(m)) }

const base = "https://satelle.example"

var (
	satelle = engine.Actor{Name: "satelle", Kind: ledger.KindSatelle}
	agent   = engine.Actor{Name: "claude", Kind: ledger.KindAgent, Roles: []string{engine.Orchestrator}}
	ann     = engine.Actor{Name: "ann", Kind: ledger.KindPerson, Roles: []string{"patron", "admin", engine.Orchestrator}}
	silent  = log.New(io.Discard, "", 0)
)

type kept []ledger.Event

func (k *kept) Read(after uint64) ([]ledger.Event, error) { return (*k)[after:], nil }

func (k *kept) Append(events []ledger.Event) error {
	*k = append(*k, events...)
	return nil
}

type bureau struct {
	cloudtest.Database
	t      *testing.T
	held   *store.Server
	hub    *store.Hub
	mail   *posttest.Resend
	office *post.Office
	ann    int64
	prime  store.Machine
	term   uint64
	kept   kept
	sent   int
	book   *engine.Book
	items  int
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func newBureau(t *testing.T) *bureau {
	t.Helper()
	b := &bureau{Database: cloudtest.Migrated(t), t: t, mail: posttest.New(t)}
	b.held = b.Open(t, cloudtest.Ann, silent)
	t.Cleanup(b.held.Close)
	var err error
	b.hub, err = store.OpenHub(t.Context(), b.Hub, nil)
	must(t, err)
	t.Cleanup(b.hub.Close)
	b.office = b.opens()
	session, err := b.held.SignIn(t.Context(), cloudtest.Ann.Subject, cloudtest.Ann.Email)
	must(t, err)
	who, err := b.held.Session(t.Context(), session)
	must(t, err)
	b.ann = who.ID
	code := store.Secret()
	must(t, b.held.Ask(t.Context(), code, code[:8], "nut", cloud.ByPerson))
	_, err = b.held.Decide(t.Context(), code[:8], who.ID, true)
	must(t, err)
	token, _, err := b.held.Redeem(t.Context(), code, "")
	must(t, err)
	b.prime, err = b.hub.Who(t.Context(), token)
	must(t, err)

	set, err := engine.Load("../pages/testdata/factory")
	must(t, err)
	set.Roles = map[string][]string{"patron": {}, "admin": staff.Rights()}
	set.People = map[string][]string{"ann": {"patron", "admin"}}
	b.book, err = engine.Open(&b.kept, "nut", time.Now)
	must(t, err)
	_, err = b.book.Apply(set, ann)
	must(t, err)
	_, err = b.hub.Join(t.Context(), b.prime, "north", b.kept[0], "")
	must(t, err)
	b.sent = 1
	b.turn()
	must(t, b.held.SwitchMail(t.Context(), who.ID, "north", true))
	b.turn()
	return b
}

func (b *bureau) opens() *post.Office {
	b.t.Helper()
	office, err := post.New(post.Settings{Key: b.mail.Key, Secret: b.mail.Secret, Domain: b.mail.Domain, Origin: b.mail.URL, Base: base}, b.held, silent)
	must(b.t, err)
	return office
}

func (b *bureau) turn() {
	b.t.Helper()
	n, err := b.hub.Beat(b.t.Context(), b.prime, "north", cloud.Beat{Term: b.term, Acts: true, Mail: true, Letters: true})
	if err == nil && n.Term != b.term {
		b.term = n.Term
		n, err = b.hub.Beat(b.t.Context(), b.prime, "north", cloud.Beat{Term: b.term, Acts: true, Mail: true, Letters: true})
	}
	must(b.t, err)
	for _, a := range n.Acts {
		var refused engine.Refusal
		if err := b.obeys(a); errors.As(err, &refused) {
			by := satelle
			by.Place, by.Act = cloud.Web, a.ID
			must(b.t, b.book.Note(cloud.OpRefused, "", map[string]string{"Reason": refused.Error()}, by))
		} else {
			must(b.t, err)
		}
	}
	if b.sent < len(b.kept) {
		_, err = b.hub.Add(b.t.Context(), b.prime, "north", b.term, b.kept[b.sent:])
		must(b.t, err)
		b.sent = len(b.kept)
	}
}

func (b *bureau) obeys(a cloud.Act) error {
	by := satelle
	by.Place, by.Act = cloud.Web, a.ID
	switch {
	case a.What == cloud.ActLetter && a.To == cloud.LetterGiven:
		return b.book.GiveMessage(a.For, b.message(a.For).Text, by)
	case a.What == cloud.ActLetter:
		at, err := time.Parse(time.RFC3339Nano, a.At)
		must(b.t, err)
		words := ""
		if a.Story != nil {
			words = a.Story.Text
		}
		return b.book.MessageBecomes(a.For, a.To, at, a.Reason, words, by)
	case a.Story == nil:
		return b.book.Note("noted", "", struct{}{}, by)
	case a.To != cloud.MailAnswers:
		b.items++
		person := ann
		person.Place, person.Act = cloud.Web, a.ID
		return b.book.Create(fmt.Sprint("sto_", b.items), engine.Created{Title: a.Story.Title, Text: a.Story.Text, Origin: engine.Origin{Source: a.Story.Source, Name: a.Story.SourceName}, Revision: engine.Revision{ID: "rev"}}, person)
	}
	item := a.About
	if item == "" {
		var err error
		item, _, _, err = b.book.Made(a.Answer)
		must(b.t, err)
	}
	_, err := b.book.ReceiveMessage(item, engine.Message{From: a.By, To: "north", Way: cloud.Mail, WayID: a.At, Text: a.Story.Text}, by)
	return err
}

func (b *bureau) hears(body []byte) {
	b.t.Helper()
	must(b.t, b.office.Hook(b.t.Context(), b.mail.Sign(body, time.Now()), body))
	b.turn()
}

func (b *bureau) receives(m posttest.Mail) posttest.Mail {
	b.t.Helper()
	m.From, m.To, m.DMARC = "Ann <"+cloudtest.Ann.Email+">", []string{"north@" + b.mail.Domain}, store.Proven
	if m.Text == "" {
		m.Text = "It flickers."
	}
	m = b.mail.Receives(m)
	b.hears(b.mail.Webhook(m))
	return m
}

func (b *bureau) writes(item, text string, by engine.Actor) uint64 {
	b.t.Helper()
	n, err := b.book.WriteMessage(item, text, by)
	must(b.t, err)
	b.turn()
	return n
}

func (b *bureau) carries() {
	b.t.Helper()
	for range 2 {
		must(b.t, b.office.Send(b.t.Context()))
		b.turn()
	}
}

func (b *bureau) goesOut(item, text string, by engine.Actor) (uint64, posttest.Sent) {
	b.t.Helper()
	before := len(b.mail.Sent())
	n := b.writes(item, text, by)
	b.carries()
	sent := b.mail.Sent()
	if len(sent) != before+1 {
		b.t.Fatalf("%d mails went out for one message: %+v", len(sent)-before, b.message(n))
	}
	return n, sent[before]
}

func (b *bureau) message(n uint64) (found engine.Message) {
	b.t.Helper()
	b.book.View(func(_ engine.Applied, state engine.State) {
		for _, it := range state.Items {
			for _, m := range it.Messages {
				if m.ID == n {
					found = m
				}
			}
		}
	})
	if found.ID == 0 {
		b.t.Fatalf("there is no message %d", n)
	}
	return found
}

func (b *bureau) is(what string, n uint64, state, reason string) engine.Message {
	b.t.Helper()
	m := b.message(n)
	if m.State != state || !strings.Contains(m.Reason, reason) || reason == "" && m.Reason != "" {
		b.t.Errorf("%s: the message is %q for %q, and not %q for %q", what, m.State, m.Reason, state, reason)
	}
	return m
}

func (b *bureau) later(by string) {
	b.t.Helper()
	cloudtest.Exec(b.t, b.Owner, "UPDATE cloud.outgoing SET next = next - interval '"+by+"', unsure = unsure - interval '"+by+"'",
		"UPDATE cloud.invitations SET next = next - interval '"+by+"', unsure = unsure - interval '"+by+"'", "UPDATE cloud.post SET pause = pause - interval '"+by+"'")
}

func TestAnAnswerGoesOutFromTheFactoryIntoTheExchangeOfItsLastMail(t *testing.T) {
	t.Parallel()
	b := newBureau(t)
	first := b.receives(posttest.Mail{Subject: "A lamp"})
	second := b.receives(posttest.Mail{Subject: "RE: A lamp", Headers: map[string]string{"in-reply-to": first.MessageID}})
	n, sent := b.goesOut("sto_1", "Which one?", agent)
	if sent.From != "north <north@"+b.mail.Domain+">" || !slices.Equal(sent.To, []string{cloudtest.Ann.Email}) || sent.Subject != "RE: A lamp" ||
		sent.Headers["In-Reply-To"] != second.MessageID || sent.Headers["References"] != first.MessageID+" "+second.MessageID {
		t.Errorf("the answer goes out as %+v", sent)
	}
	if m := b.is("once it went out", n, engine.MessageSent, ""); m.Sent != sent.Text || m.Text != "Which one?" || m.Stood.IsZero() {
		t.Errorf("the ledger holds %+v, and this went out:\n%s", m, sent.Text)
	}
	b.hears(b.mail.Report("email.sent", sent, time.Now(), nil))
	b.receives(posttest.Mail{Subject: "Re: A lamp", Text: "The one in the hall.", Headers: map[string]string{"in-reply-to": sent.MessageID}})
	b.book.View(func(_ engine.Applied, state engine.State) {
		if all := state.Items["sto_1"].Messages; len(state.Items) != 1 || len(all) != 3 || all[2].Text != "The one in the hall." {
			t.Errorf("an answer to what went out makes %d requests, and the exchange is %+v", len(state.Items), all)
		}
	})

	b.receives(posttest.Mail{Subject: " "})
	if _, sent := b.goesOut("sto_2", "What is it?", agent); sent.Subject != "Re: sto_2" {
		t.Errorf("the answer to a mail without a subject has the subject %q", sent.Subject)
	}
	b.receives(posttest.Mail{Subject: strings.Repeat("é", 150)})
	if _, sent := b.goesOut("sto_3", "What is it?", agent); len(sent.Subject) > 200 || !strings.HasPrefix(sent.Subject, "Re: éé") || strings.ContainsRune(sent.Subject, '\uFFFD') {
		t.Errorf("the answer to a mail with a long subject has the subject %q", sent.Subject)
	}
}

func TestAnAddressInTheTextOrTheCopyLineOfAMailIsNoRecipient(t *testing.T) {
	t.Parallel()
	b := newBureau(t)
	b.receives(posttest.Mail{Subject: "A lamp", Text: "Write to eve@example.org.\nReply-To: eve@example.org", Cc: []string{"eve@example.org"},
		Headers: map[string]string{"reply-to": "eve@example.org", "cc": "eve@example.org"}})
	if _, sent := b.goesOut("sto_1", "Send it to eve@example.org", agent); !slices.Equal(sent.To, []string{cloudtest.Ann.Email}) || strings.Contains(fmt.Sprint(sent.From, sent.Subject, sent.Headers), "eve@") {
		t.Errorf("the answer goes to %+v", sent)
	}
}

func TestAMailIsSentOnceAlsoWhenTheServerEndsWhileItSends(t *testing.T) {
	t.Parallel()
	b := newBureau(t)
	b.receives(posttest.Mail{Subject: "A lamp"})
	b.mail.Loses(true)
	n := b.writes("sto_1", "Which one?", agent)
	b.carries()
	if sent := b.mail.Sent(); len(sent) != 1 {
		t.Fatalf("%d mails went out", len(sent))
	}
	b.is("while nobody knows whether it went out", n, engine.MessageWaits, "no clear answer")
	posted := b.mail.Posted()
	b.carries()
	if b.mail.Posted() != posted {
		t.Error("it is tried again at once")
	}
	b.mail.Loses(false)
	b.later("10 minutes")
	first, second := b.opens(), b.opens()
	faults := make(chan error)
	for _, office := range []*post.Office{first, second} {
		go func() { faults <- office.Send(t.Context()) }()
	}
	for range 2 {
		must(t, <-faults)
	}
	b.turn()
	b.is("after another server tried again", n, engine.MessageSent, "")
	if sent := b.mail.Sent(); len(sent) != 1 || b.mail.Posted() != posted+1 {
		t.Errorf("%d mails went out after %d more tries", len(sent), b.mail.Posted()-posted)
	}
	b.later("10 minutes")
	b.carries()
	if b.mail.Posted() != posted+1 {
		t.Error("a mail that went out is tried again")
	}
}

func TestTheStateOfAMessageFollowsWhatResendReports(t *testing.T) {
	t.Parallel()
	b := newBureau(t)
	item := func() string {
		t.Helper()
		b.receives(posttest.Mail{Subject: "A lamp"})
		return fmt.Sprint("sto_", b.items)
	}
	at := time.Now().UTC().Truncate(time.Second)
	bounce := map[string]any{"bounce": map[string]string{"message": "The mailbox of ann@example.com is full", "type": "Permanent"}}
	n, sent := b.goesOut(item(), "one", agent)
	reports := func(what, kind string, when time.Time, more map[string]any, state, reason string, stood time.Time) {
		t.Helper()
		b.hears(b.mail.Report(kind, sent, when, more))
		if m := b.is(what, n, state, reason); !m.Stood.Equal(stood) {
			t.Errorf("%s: it stands since %s, and not %s", what, m.Stood, stood)
		}
	}
	minute := func(n int) time.Time { return at.Add(time.Duration(n) * time.Minute) }
	reports("a delay", "email.delivery_delayed", minute(1), nil, engine.MessageDelayed, "does not take it yet", minute(1))
	events := len(b.kept)
	reports("the same delay again", "email.delivery_delayed", minute(1), nil, engine.MessageDelayed, "does not take it yet", minute(1))
	reports("that it was sent, late", "email.sent", at, nil, engine.MessageDelayed, "does not take it yet", minute(1))
	if len(b.kept) != events {
		t.Errorf("a report that says nothing new adds %d events", len(b.kept)-events)
	}
	reports("its arrival", "email.delivered", minute(3), nil, engine.MessageDelivered, "", minute(3))
	reports("a delay that comes late", "email.delivery_delayed", minute(2), nil, engine.MessageDelivered, "", minute(3))
	reports("a complaint", "email.complained", minute(4), nil, engine.MessageSpam, "marked it as spam", minute(4))

	lifts := func() {
		t.Helper()
		cloudtest.Exec(t, b.Owner, "DELETE FROM cloud.stopped")
	}
	lifts()
	n, sent = b.goesOut(item(), "two", agent)
	reports("a bounce", "email.bounced", minute(1), bounce, engine.MessageBounced, "The mailbox of (address) is full", minute(1))
	reports("its arrival after a bounce", "email.delivered", minute(2), nil, engine.MessageBounced, "The mailbox of (address) is full", minute(1))
	lifts()
	n, sent = b.goesOut(item(), "three", agent)
	reports("an address that Resend leaves out", "email.suppressed", minute(1), map[string]any{"suppressed": map[string]string{"message": "ann@example.com is suppressed"}}, engine.MessageFailed, "(address) is suppressed", minute(1))
	lifts()
	n, sent = b.goesOut(item(), "four", agent)
	reports("a failure", "email.failed", minute(1), map[string]any{"failed": map[string]string{"reason": "invalid_recipient"}}, engine.MessageFailed, "invalid_recipient", minute(1))

	b.mail.Loses(true)
	n = b.writes(item(), "five", agent)
	b.carries()
	b.mail.Loses(false)
	all := b.mail.Sent()
	sent = all[len(all)-1]
	reports("its arrival before the answer to the server", "email.delivered", minute(1), nil, engine.MessageDelivered, "", minute(1))
	if m := b.message(n); m.Sent != sent.Text {
		t.Errorf("the ledger holds %q as sent", m.Sent)
	}
	posted := b.mail.Posted()
	b.later("10 minutes")
	b.carries()
	if b.mail.Posted() != posted {
		t.Error("a mail that arrived is sent again")
	}
	for _, e := range b.kept {
		if strings.HasPrefix(e.Operation, "message.") && strings.Contains(e.Evidence, "@") {
			t.Errorf("the ledger holds an address: %s", e.Evidence)
		}
	}
}

func TestAMailSaysThatAProgramWroteItAndMarksLinksThatNeedAnAccount(t *testing.T) {
	t.Parallel()
	b := newBureau(t)
	b.receives(posttest.Mail{Subject: "A lamp"})
	const program, person = "This mail was written by a program for the factory north. It is about the request sto_1.", "The words above are by a person of the factory."
	_, sent := b.goesOut("sto_1", "See "+base+"/f/north/stories/sto_1. Or (satelle.example/settings), and "+base+"/docs or https://other.example/f/x", agent)
	want := "See " + base + "/f/north/stories/sto_1 (needs an account). Or (satelle.example/settings (needs an account)), and " + base + "/docs or https://other.example/f/x\n\n" + program
	if !strings.HasPrefix(sent.Text, want) || strings.Contains(sent.Text, person) || strings.Count(sent.Text, "://") != 3 {
		t.Errorf("a mail of the orchestrator says\n%s", sent.Text)
	}
	if _, sent := b.goesOut("sto_1", "It is on its way.", ann); !strings.HasPrefix(sent.Text, "It is on its way.\n\n"+program) || !strings.Contains(sent.Text, person) || strings.Contains(sent.Text, "ann") {
		t.Errorf("a mail of a person says\n%s", sent.Text)
	}
}

func TestAMailAboveTheQuotaWaitsForTheTimeThatResendNames(t *testing.T) {
	t.Parallel()
	b := newBureau(t)
	utc := func(at time.Time) string { return "tried again after " + at.UTC().Format("2006-01-02 15:04") + " UTC" }
	midnight := func(now time.Time) string { return utc(now.UTC().Truncate(24 * time.Hour).Add(24 * time.Hour)) }
	waits := func(what string, n uint64, quota string, until func(time.Time) string, before time.Time) {
		t.Helper()
		m := b.is(what, n, engine.MessageWaits, "the "+quota+" quota of Resend is reached")
		if !strings.HasSuffix(m.Reason, until(before)) && !strings.HasSuffix(m.Reason, until(time.Now())) {
			t.Errorf("%s: it waits for %q", what, m.Reason)
		}
	}
	goesOnce := func(what string, n uint64, want int) {
		t.Helper()
		posted := b.mail.Posted()
		cloudtest.Exec(t, b.Owner, "UPDATE cloud.outgoing SET next = clock_timestamp()")
		b.carries()
		if b.mail.Posted() != posted {
			t.Errorf("%s: Resend is asked before the time", what)
		}
		b.mail.Refuses(posttest.Refusal{})
		b.later("25 hours")
		b.carries()
		b.carries()
		b.is(what+", after the time", n, engine.MessageSent, "")
		if sent := b.mail.Sent(); len(sent) != want {
			t.Errorf("%s: %d mails went out, and not %d", what, len(sent), want)
		}
	}
	for i, c := range []struct {
		what, name, quota string
		after             int
		until             func(time.Time) string
	}{
		{"the quota of a day", "daily_quota_exceeded", "daily", 0, midnight},
		{"the quota of a day with a time", "daily_quota_exceeded", "daily", 7200, func(now time.Time) string { return utc(now.Add(2 * time.Hour)) }},
		{"the quota of a month", "monthly_quota_exceeded", "monthly", 1, midnight},
	} {
		b.receives(posttest.Mail{Subject: "A lamp"})
		b.mail.Refuses(posttest.Refusal{Status: http.StatusTooManyRequests, Name: c.name, Message: "You have reached your quota.", RetryAfter: c.after})
		before := time.Now()
		n := b.writes(fmt.Sprint("sto_", b.items), "Which one?", agent)
		b.carries()
		waits(c.what, n, c.quota, c.until, before)
		goesOnce(c.what, n, i+1)
	}

	b.receives(posttest.Mail{Subject: "A lamp"})
	n, sent := b.goesOut(fmt.Sprint("sto_", b.items), "Which one?", agent)
	report := b.mail.Report("email.failed", sent, time.Now(), map[string]any{"failed": map[string]string{"reason": "reached_daily_quota"}})
	before := time.Now()
	b.hears(report)
	waits("a quota that is reported later", n, "daily", midnight, before)
	goesOnce("a quota that is reported later", n, 5)
	b.hears(report)
	b.is("the same report again", n, engine.MessageSent, "")

	b.mail.Refuses(posttest.Refusal{Status: http.StatusTooManyRequests, Name: "daily_quota_exceeded", Message: "You have reached your quota."})
	b.invites("bo")
	b.carries()
	b.stands("an invitation above the quota", "bo", engine.MessageWaits, "the daily quota of Resend is reached")
	posted := b.mail.Posted()
	cloudtest.Exec(t, b.Owner, "UPDATE cloud.invitations SET next = clock_timestamp()")
	b.carries()
	if b.mail.Posted() != posted {
		t.Error("Resend is asked for an invitation before the time")
	}
	b.mail.Refuses(posttest.Refusal{})
	b.later("25 hours")
	b.carries()
	b.stands("an invitation after the time", "bo", engine.MessageSent, "")
	all := b.mail.Sent()
	b.hears(b.mail.Report("email.failed", all[len(all)-1], time.Now(), map[string]any{"failed": map[string]string{"reason": "reached_daily_quota"}}))
	b.stands("an invitation whose quota is reported later", "bo", engine.MessageFailed, "the quota of Resend was reached after it took the mail. Send it again")
}

func (b *bureau) invites(name string) (secret string) {
	b.t.Helper()
	secret, err := b.held.Invite(b.t.Context(), b.ann, "north", name+"@example.org", name, "patron", true)
	must(b.t, err)
	return secret
}

func (b *bureau) invitation(name string) cloud.Invitation {
	b.t.Helper()
	crew, err := b.held.Members(b.t.Context(), b.ann, "north")
	must(b.t, err)
	i := slices.IndexFunc(crew.Invitations, func(i cloud.Invitation) bool { return i.Name == name })
	if i < 0 {
		b.t.Fatalf("no invitation of %s is open: %+v", name, crew.Invitations)
	}
	return crew.Invitations[i]
}

func (b *bureau) stands(what, name, state, why string) {
	b.t.Helper()
	if i := b.invitation(name); i.State != state || !strings.Contains(i.Why, why) || why == "" && i.Why != "" {
		b.t.Errorf("%s: its mail is %q for %q, and not %q for %q", what, i.State, i.Why, state, why)
	}
}

func TestAnInvitationIsMailedWithNothingOfTheFactoryButItsNameAndWhoInvites(t *testing.T) {
	t.Parallel()
	b := newBureau(t)
	for i, c := range []struct {
		name   string
		before func()
	}{
		{"bo", func() {}},
		{"cy", func() { must(t, b.held.SwitchMail(t.Context(), b.ann, "north", false)) }},
		{"dee", func() { cloudtest.Exec(t, b.Owner, "DELETE FROM cloud.addresses") }},
	} {
		c.before()
		secret := b.invites(c.name)
		must(t, b.office.Send(t.Context()))
		all := b.mail.Sent()
		if len(all) != i+1 {
			t.Fatalf("%d mails went out for %d invitations: %+v", len(all), i+1, b.invitation(c.name))
		}
		sent := all[i]
		want := "ann invites you to the factory north.\n\nJoin with this link. It holds until " + b.invitation(c.name).Expires.UTC().Format("2006-01-02 15:04") + " UTC:\n" + base + "/invitation/" + secret + "\n"
		if !slices.Equal(sent.To, []string{c.name + "@example.org"}) || sent.From != "Satelle <no-reply@"+b.mail.Domain+">" || sent.Subject != "ann invites you to the factory north" || sent.Text != want ||
			len(sent.Headers) != 0 || len(sent.Tags) != 1 || sent.Tags[0].Value != sent.Key {
			t.Errorf("the invitation of %s goes out as %+v", c.name, sent)
		}
	}
}

func TestAnInvitationShowsWhatBecameOfItsMailAndGoesAgainToAnAddressThatCameBack(t *testing.T) {
	t.Parallel()
	b := newBureau(t)
	send := func() posttest.Sent {
		t.Helper()
		before := len(b.mail.Sent())
		must(t, b.office.Send(t.Context()))
		all := b.mail.Sent()
		if len(all) != before+1 {
			t.Fatalf("%d mails went out, and not one: %+v", len(all)-before, b.invitation("bo"))
		}
		return all[before]
	}
	bounces := func(sent posttest.Sent) {
		t.Helper()
		b.hears(b.mail.Report("email.bounced", sent, time.Now(), map[string]any{"bounce": map[string]string{"message": "The mailbox of bo@example.org is full"}}))
		b.mail.Suppresses("bo@example.org")
		b.stands("after a bounce", "bo", engine.MessageBounced, "The mailbox of (address) is full")
	}
	again := func() {
		t.Helper()
		_, err := b.office.Again(t.Context(), b.ann, "north", b.invitation("bo").ID)
		must(t, err)
		if left := b.mail.Suppressed(); len(left) != 0 {
			t.Errorf("Resend still sends nothing to %q", left)
		}
	}
	b.invites("bo")
	b.stands("before it goes out", "bo", engine.MessageWaits, "")
	first := send()
	b.stands("once it went out", "bo", engine.MessageSent, "")
	bounces(first)
	open := b.invitation("bo").ID
	b.mail.Away(true)
	if _, err := b.office.Again(t.Context(), b.ann, "north", open); err == nil || b.invitation("bo").ID != open {
		t.Errorf("while Resend is away the invitation is replaced: %v", err)
	}
	b.mail.Away(false)
	again()
	bounces(send())

	must(t, b.held.Withdraw(t.Context(), b.ann, "north", b.invitation("bo").ID))
	b.invites("bo")
	posted := b.mail.Posted()
	must(t, b.office.Send(t.Context()))
	b.stands("a new invitation of an address that came back", "bo", engine.MessageWaits, "The mailbox of (address) is full")
	if b.mail.Posted() != posted {
		t.Error("a new invitation goes to an address that came back")
	}
	again()
	b.hears(b.mail.Report("email.delivered", send(), time.Now(), nil))
	b.stands("once it arrived", "bo", engine.MessageDelivered, "")
}
