package web_test

import (
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/cloud/posttest"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/internal/browsertest"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/ledger"
)

const mailPage = "/f/north/mail"

func newMailClub(t *testing.T) *club {
	t.Helper()
	s := cloudtest.New(t)
	s.Mail = posttest.New(t)
	return newClub(t, s)
}

func (c *club) mails(b *browsertest.Browser, values url.Values) *browsertest.Page {
	c.t.Helper()
	form := url.Values{"form": {b.Open(c.server + "/settings").Field("form")}}
	for name, value := range values {
		form[name] = value
	}
	return b.Post(b.Open(c.server+"/settings"), mailPage, form)
}

func (c *club) switchesOn() {
	c.t.Helper()
	if done := c.mails(c.ann, url.Values{"do": {"on"}}); done.Status != http.StatusSeeOther {
		c.t.Fatalf("the mail is not switched on: %d\n%s", done.Status, done.Body)
	}
}

func (c *club) toNorth(m posttest.Mail) posttest.Mail {
	if m.To == nil {
		m.To = []string{"north@" + c.Mail.Domain}
	}
	if m.Text == "" {
		m.Text = "It flickers."
	}
	return c.Mail.Receives(m)
}

func (c *club) number(query string, args ...any) (n int) {
	c.t.Helper()
	conn, err := pgx.Connect(c.t.Context(), c.Owner)
	if err != nil {
		c.t.Fatal(err)
	}
	defer conn.Close(c.t.Context())
	if err := conn.QueryRow(c.t.Context(), query, args...).Scan(&n); err != nil {
		c.t.Fatal(err)
	}
	return n
}

func (c *club) rows(m posttest.Mail) int {
	c.t.Helper()
	return c.number("SELECT count(*) FROM cloud.mails WHERE mail = $1", m.ID)
}

func TestOnlyWhoeverManagesSwitchesTheMailOnAndDealsWithWhatIsHeld(t *testing.T) {
	t.Parallel()
	c := newMailClub(t)
	if page := c.ann.Open(c.server + "/f/north/members"); !strings.Contains(page.Body, `href="`+mailPage+`"`) {
		t.Errorf("the page of the members does not lead to the mail:\n%s", page.Body)
	}
	c.switchesOn()
	for _, subject := range []string{"First", "Second", "Third"} {
		if status := c.Mail.Delivers(t, c.server, c.toNorth(posttest.Mail{From: "Eve <eve@example.org>", Subject: subject + " <b>", DMARC: "pass"})); status != http.StatusNoContent {
			t.Fatalf("the hook answers %d", status)
		}
	}
	for role := range ranks {
		b := c.member(nameFor(role), role)
		if has(role, "manage") {
			if page := b.Open(c.server + mailPage); page.Status != http.StatusOK || !strings.Contains(page.Body, "eve@example.org") {
				t.Errorf("%s may manage, and is shown %d", role, page.Status)
			}
			continue
		}
		c.sameAsNone(b, role, mailPage)
		for _, do := range []string{"on", "off", "in", "drop"} {
			if page := c.mails(b, url.Values{"do": {do}, "mail": {"1"}}); page.Status != http.StatusNotFound {
				t.Errorf("%s asks for %s and is answered %d", role, do, page.Status)
			}
		}
	}
	page := c.ann.Open(c.server + mailPage)
	ids := map[string]string{}
	for _, row := range regexp.MustCompile(`<tr><td>eve@example\.org</td><td data-label="Subject">(\w+) &lt;b&gt;</td><td data-label="When">\d{4}-[^<]+ UTC</td><td data-label="Why it is held">no member of the factory [^<]+</td>.*?name="mail" value="(\d+)"`).FindAllStringSubmatch(page.Body, -1) {
		ids[row[1]] = row[2]
	}
	if len(ids) != 3 || !strings.Contains(page.Body, "north@"+c.Mail.Domain) {
		t.Fatalf("the mail page shows %v:\n%s", ids, page.Body)
	}
	if invite := c.ann.Open(c.server + "/f/north/members?mail=" + ids["Third"]); !strings.Contains(invite.Body, `value="eve@example.org"`) {
		t.Errorf("to invite the sender the address is not filled in:\n%s", invite.Body)
	}
	for do, subject := range map[string]string{"in": "First", "drop": "Second"} {
		if done := c.mails(c.ann, url.Values{"do": {do}, "mail": {ids[subject]}}); done.Status != http.StatusSeeOther {
			t.Errorf("%s is answered %d", do, done.Status)
		}
	}
	held, taken, _ := strings.Cut(c.ann.Open(c.server+mailPage).Body, "<h2>Taken</h2>")
	if strings.Contains(held, "First") || strings.Contains(held+taken, "Second") || !strings.Contains(held, "Third") || !strings.Contains(taken, "First") {
		t.Errorf("after one was let in and one dropped the page shows\n%s\n%s", held, taken)
	}
	if done := c.mails(c.ann, url.Values{"do": {"off"}}); done.Status != http.StatusSeeOther || !strings.Contains(c.ann.Open(c.server+mailPage).Body, "is switched off") {
		t.Errorf("the mail is not switched off: %d", done.Status)
	}
	late := c.toNorth(posttest.Mail{From: "eve@example.org", Subject: "Late", DMARC: "pass"})
	if status := c.Mail.Delivers(t, c.server, late); status != http.StatusNoContent || c.rows(late) != 0 || c.Mail.Fetched(late.ID) != 0 {
		t.Errorf("a mail to an address that is off is answered %d and leaves %d rows", status, c.rows(late))
	}
}

func TestTheHookTakesAMailOnceAndIsAskedAgainWhenResendIsAway(t *testing.T) {
	t.Parallel()
	c := newMailClub(t)
	c.switchesOn()
	m := c.toNorth(posttest.Mail{From: cloudtest.Ann.Email, Subject: "A lamp", DMARC: "pass"})
	body := c.Mail.Webhook(m)
	bad := c.Mail.Sign(body, time.Now())
	bad.Set("svix-signature", "v1,AAAA")
	for what, h := range map[string]http.Header{"with a false signature": bad, "with none": {}, "that is old": c.Mail.Sign(body, time.Now().Add(-6*time.Minute))} {
		if status := c.Mail.Posts(t, c.server, body, h); status != http.StatusUnauthorized {
			t.Errorf("a webhook %s is answered %d", what, status)
		}
	}
	if c.rows(m) != 0 || c.Mail.Fetched(m.ID) != 0 {
		t.Error("a webhook that was refused changed something")
	}
	c.Mail.Away(true)
	if status := c.Mail.Delivers(t, c.server, m); status != http.StatusServiceUnavailable || c.rows(m) != 0 {
		t.Errorf("while the API is away the webhook is answered %d", status)
	}
	c.Mail.Away(false)
	var all sync.WaitGroup
	for range 4 {
		all.Go(func() {
			if status := c.Mail.Delivers(t, c.server, m); status != http.StatusNoContent {
				t.Errorf("the webhook is answered %d", status)
			}
		})
	}
	all.Wait()
	if n, acts := c.rows(m), c.number("SELECT count(*) FROM cloud.acts WHERE act->'story'->>'title' = 'A lamp'"); n != 1 || acts != 1 {
		t.Errorf("a mail that was delivered four times is there %d times and makes %d requests", n, acts)
	}
	other := []byte(`{"type":"email.delivered","data":{"email_id":"x"}}`)
	if status := c.Mail.Posts(t, c.server, other, c.Mail.Sign(other, time.Now())); status != http.StatusNoContent {
		t.Errorf("another event is answered %d", status)
	}
	if strings.Contains(c.Log.String(), cloudtest.Ann.Email) || strings.Contains(c.Log.String(), "A lamp") {
		t.Errorf("the log holds the words of a mail:\n%s", c.Log.String())
	}
}

func TestAMailToAnotherDomainIsDoneAndLeavesNoTrace(t *testing.T) {
	t.Parallel()
	c := newMailClub(t)
	c.switchesOn()
	before := c.Log.String()
	for _, to := range []string{"north@other.example", "north@sub." + c.Mail.Domain, "north@" + c.Mail.Domain + ".other.example"} {
		m := c.toNorth(posttest.Mail{From: "secret@example.org", To: []string{to}, Subject: "For others", DMARC: "pass"})
		if status := c.Mail.Delivers(t, c.server, m); status != http.StatusNoContent {
			t.Errorf("a mail to %s is answered %d", to, status)
		}
		if c.Mail.Fetched(m.ID) != 0 {
			t.Errorf("the mail to %s was fetched", to)
		}
	}
	if n := c.number("SELECT count(*) FROM cloud.mails"); n != 0 || c.Log.String() != before {
		t.Errorf("mail for others leaves %d rows and in the log\n%s", n, c.Log.String())
	}
	m := c.toNorth(posttest.Mail{From: "eve@example.org", To: []string{"list@other.example"}, ReceivedFor: []string{"North@" + strings.ToUpper(c.Mail.Domain)}, DMARC: "pass"})
	if c.Mail.Delivers(t, c.server, m); c.rows(m) != 1 {
		t.Error("a mail that was forwarded to the factory is not taken")
	}
}

func TestMailThatCameWhileTheServerWasAwayIsTakenOverOnce(t *testing.T) {
	t.Parallel()
	c := newMailClub(t)
	c.Mail.Page = 2
	marked := func() bool { return c.number("SELECT count(*) FROM cloud.post") == 1 }
	testutil.Until(t, 10*time.Millisecond, "the first server has looked", marked, c.Log.String)
	c.switchesOn()
	ago := func(minutes int) time.Time { return time.Now().Add(-time.Duration(minutes) * time.Minute) }
	cloudtest.Exec(t, c.Owner, "UPDATE cloud.addresses SET since = since - interval '6 hours'")
	from := func(minutes int, m posttest.Mail) posttest.Mail {
		m.From, m.DMARC, m.At, m.Subject = cloudtest.Ann.Email, "pass", ago(minutes), fmt.Sprint("sent before ", minutes)
		return c.toNorth(m)
	}
	taken := from(170, posttest.Mail{})
	c.Mail.Delivers(t, c.server, taken)
	missed := []posttest.Mail{from(200, posttest.Mail{}), from(180, posttest.Mail{}), from(100, posttest.Mail{}), from(2, posttest.Mail{})}
	others := from(150, posttest.Mail{To: []string{"north@other.example"}})
	cloudtest.Exec(t, c.Owner, "UPDATE cloud.post SET mark = clock_timestamp() - interval '4 hours'")
	old := "SELECT count(*) FROM cloud.post WHERE mark < clock_timestamp() - interval '3 hours'"

	c.Mail.Away(true)
	c.StartServer(cloudtest.Ann, c.hub)
	testutil.Until(t, 10*time.Millisecond, "a pass has failed", func() bool { return strings.Contains(c.Log.String(), "was not all taken over") }, c.Log.String)
	if c.number(old) != 1 || c.rows(missed[0]) != 0 {
		t.Fatal("a pass that failed counts as made")
	}
	c.Mail.Away(false)
	c.StartServer(cloudtest.Ann, c.hub)
	c.StartServer(cloudtest.Ann, c.hub)
	testutil.Until(t, 10*time.Millisecond, "a pass is made", func() bool { return c.number(old) == 0 }, c.Log.String)
	for _, m := range append(missed, taken) {
		if n := c.rows(m); n != 1 {
			t.Errorf("the mail %q is there %d times", m.Subject, n)
		}
	}
	if n := c.number("SELECT count(*) FROM cloud.acts WHERE act->>'to' = 'asks'"); n != 5 {
		t.Errorf("5 mails make %d requests", n)
	}
	if c.Mail.Fetched(taken.ID) != 1 || c.Mail.Fetched(others.ID) != 0 {
		t.Errorf("the mail that was there is fetched %d times, and the one of others %d times", c.Mail.Fetched(taken.ID), c.Mail.Fetched(others.ID))
	}
}

func TestNothingGoesToAnAddressThatBouncedUntilAManagerSaysSo(t *testing.T) {
	t.Parallel()
	c := newMailClub(t)
	c.switchesOn()
	n, err := c.at.Beat(t.Context(), "north", cloud.Beat{Acts: true, Mail: true, Letters: true})
	if err != nil {
		t.Fatal(err)
	}
	next := 0
	turn := func() {
		t.Helper()
		if n, err = c.at.Beat(t.Context(), "north", cloud.Beat{Term: n.Term, Acts: true, Mail: true, Letters: true}); err != nil {
			t.Fatal(err)
		}
		for _, a := range n.Acts {
			by := engine.Actor{Name: "satelle", Kind: ledger.KindSatelle, Place: cloud.Web, Act: a.ID}
			switch {
			case a.What == cloud.ActLetter && a.To == cloud.LetterGiven:
				err = c.north.book.GiveMessage(a.For, "Which one?", by)
			case a.What == cloud.ActLetter:
				err = c.north.book.MessageBecomes(a.For, a.To, time.Now(), a.Reason, "", by)
			case a.Story != nil:
				next++
				person := patron
				person.Place, person.Act = cloud.Web, a.ID
				err = c.north.book.Create(fmt.Sprint("sto_mail_", next), engine.Created{Title: a.Story.Title, Origin: engine.Origin{Source: cloud.Mail, Name: "ann"}, Revision: engine.Revision{ID: "rev"}}, person)
			default:
				err = c.north.book.Note("noted", "", struct{}{}, by)
			}
			if err != nil {
				t.Fatal(err)
			}
		}
		if len(c.north.kept) != c.north.sent {
			if _, err := c.at.Send(t.Context(), "north", n.Term, c.north.kept[c.north.sent:]); err != nil {
				t.Fatal(err)
			}
			c.north.sent = len(c.north.kept)
		}
	}
	turn()
	asks := func() (item string) {
		t.Helper()
		if status := c.Mail.Delivers(t, c.server, c.toNorth(posttest.Mail{From: cloudtest.Ann.Email, Subject: "A lamp", DMARC: "pass"})); status != http.StatusNoContent {
			t.Fatalf("the hook answers %d", status)
		}
		turn()
		return fmt.Sprint("sto_mail_", next)
	}
	writes := func(item string) uint64 {
		t.Helper()
		writer := patron
		writer.Roles = append(slices.Clone(writer.Roles), engine.Orchestrator)
		message, err := c.north.book.WriteMessage(item, "Which one?", writer)
		if err != nil {
			t.Fatal(err)
		}
		return message
	}
	until := func(what string, message uint64, state string) {
		t.Helper()
		testutil.Until(t, 50*time.Millisecond, what, func() bool {
			turn()
			is := false
			c.north.book.View(func(_ engine.Applied, all engine.State) {
				for _, it := range all.Items {
					is = is || slices.ContainsFunc(it.Messages, func(m engine.Message) bool {
						return m.ID == message && m.State == state && (state != engine.MessageWaits || m.Reason != "")
					})
				}
			})
			return is
		}, c.Log.String)
	}
	changer := c.member("bo", "changer")
	for i, report := range []string{"email.bounced", "email.complained"} {
		first := writes(asks())
		until("it went out", first, engine.MessageSent)
		sent := c.Mail.Sent()
		body := c.Mail.Report(report, sent[len(sent)-1], time.Now(), nil)
		if status := c.Mail.Posts(t, c.server, body, c.Mail.Sign(body, time.Now())); status != http.StatusNoContent {
			t.Fatalf("a report is answered %d", status)
		}
		c.Mail.Suppresses(cloudtest.Ann.Email)
		held := writes(asks())
		until("the next one waits after "+report, held, engine.MessageWaits)
		page := c.ann.Open(c.server + mailPage)
		row := regexp.MustCompile(`<tr><td>ann@example\.com</td><td data-label="When">\d{4}-[^<]+ UTC</td><td data-label="Why">[^<]+</td>.*?name="mail" value="(\d+)"><button type="submit" name="do" value="resume">Send again</button>`).FindStringSubmatch(page.Body)
		if row == nil {
			t.Fatalf("the page does not list the address:\n%s", page.Body)
		}
		resume := url.Values{"do": {"resume"}, "mail": {row[1]}}
		stopped := func() int { return c.number("SELECT count(*) FROM cloud.stopped") }
		if done := c.mails(changer, resume); done.Status != http.StatusNotFound || stopped() != 1 {
			t.Errorf("somebody without the right manage is answered %d", done.Status)
		}
		c.Mail.Away(true)
		if done := c.mails(c.ann, resume); done.Status != http.StatusServiceUnavailable || stopped() != 1 {
			t.Errorf("while Resend is away it is answered %d", done.Status)
		}
		c.Mail.Away(false)
		if len(c.Mail.Sent()) != 2*i+1 {
			t.Errorf("%d mails went out before a person said so", len(c.Mail.Sent()))
		}
		if done := c.mails(c.ann, resume); done.Status != http.StatusSeeOther || len(c.Mail.Suppressed()) != 0 || stopped() != 0 {
			t.Errorf("whoever manages is answered %d, and Resend leaves out %q", done.Status, c.Mail.Suppressed())
		}
		until("it goes out once a person said so", held, engine.MessageSent)
	}
}

func TestThePageOfTheMailSwitchesToTheMailOfAnotherFactory(t *testing.T) {
	t.Parallel()
	c := newMailClub(t)
	c.founded("south")
	b := chromium(t, c.Stage, c.server, mailPage)
	b.Click("button.factory")
	b.Wait("document.querySelector('#factories').matches(':popover-open') && document.querySelectorAll('#factories .factory-stand').length === 2")
	b.Wait("document.querySelector('#factories [aria-current]').textContent.includes('north')")
	b.Click("#factories li a:not([aria-current])")
	b.Wait("location.pathname === '/f/south/mail' && document.querySelector('h1').textContent === 'Mail to south' && document.querySelector('.factory').title === 'south'")
}
