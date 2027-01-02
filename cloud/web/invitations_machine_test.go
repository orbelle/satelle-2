package web_test

import (
	"encoding/json"
	"fmt"
	"html"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/client"
	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/cloud/store"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/staff"
)

func (c *club) asksInvitations(at client.SignIn, ask cloud.AskInvitations) (status int, body string) {
	c.t.Helper()
	status, _, body = sent(c.t, http.MethodPost, c.server+cloud.InvitationsPath, encoded(c.t, ask), "Authorization", "Bearer "+at.Token)
	return status, strings.TrimSpace(body)
}

func (c *club) refusesInvitations(what string, at client.SignIn, ask cloud.AskInvitations, status int, want string) {
	c.t.Helper()
	if got, body := c.asksInvitations(at, ask); got != status || !strings.Contains(body, want) {
		c.t.Errorf("%s with %+v is answered %d, and not %d with %s:\n%s", what, ask, got, status, want, body)
	}
}

func (c *club) toldInvitations(at client.SignIn, ask cloud.AskInvitations) (told cloud.InvitationsTold) {
	c.t.Helper()
	status, body := c.asksInvitations(at, ask)
	if err := json.Unmarshal([]byte(body), &told); err != nil || status != http.StatusOK {
		c.t.Fatalf("%+v is answered %d: %v\n%s", ask, status, err, body)
	}
	return told
}

func (c *club) onlyInvitation(at client.SignIn) cloud.InvitationTold {
	c.t.Helper()
	all := c.toldInvitations(at, cloud.AskInvitations{Factory: "north"}).Invitations
	if len(all) != 1 {
		c.t.Fatalf("there is not one open invitation: %+v", all)
	}
	return all[0]
}

func (c *club) leavesInvitations(what string, do func()) {
	c.t.Helper()
	held := func() string {
		all := c.tables()
		return all["the table invitations"] + "\n" + all["the table acts"]
	}
	before := held()
	do()
	if after := held(); after != before {
		c.t.Errorf("%s changes\n%s\nto\n%s", what, before, after)
	}
}

func inviting(name, role string) cloud.AskInvitations {
	return cloud.AskInvitations{Factory: "north", Do: cloud.InvitationInvite, Address: personOf(name).Email, Name: name, Role: role}
}

func everyAsk(factory string, invitation int64) []cloud.AskInvitations {
	invite := inviting("eve", "user")
	invite.Factory = factory
	return []cloud.AskInvitations{{Factory: factory}, invite, {Factory: factory, Do: cloud.InvitationAgain, Invitation: invitation}, {Factory: factory, Do: cloud.InvitationWithdraw, Invitation: invitation}}
}

func TestAMachineInvitesAPersonListsSendsAgainAndWithdraws(t *testing.T) {
	t.Parallel()
	c := newMailClub(t)
	list := cloud.AskInvitations{Factory: "north"}
	if status, body := c.asksInvitations(c.at, list); status != http.StatusOK || body != `{"invitations":[]}` {
		t.Errorf("a factory with no invitation is answered %d:\n%s", status, body)
	}
	c.refusesInvitations("a request that is none", c.at, cloud.AskInvitations{Factory: "north", Do: "save"}, http.StatusBadRequest, "do is none of")

	stands := func(mail string) (i cloud.InvitationTold) {
		t.Helper()
		testutil.Until(t, 50*time.Millisecond, "the mail is listed as "+mail, func() bool { i = c.onlyInvitation(c.at); return i.Mail == mail }, c.Log.String)
		return i
	}
	old := c.toldInvitations(c.at, inviting("bo", "user")).Link
	if got := c.mailedLink(1); old == "" || got != old || !slices.Equal(c.Mail.Sent()[0].To, []string{personOf("bo").Email}) {
		t.Fatalf("the mail to %q has the link %q, and the answer %q", c.Mail.Sent()[0].To, got, old)
	}
	first := stands("sent")
	if left := time.Until(first.Expires); first.ID == 0 || left > store.InvitationLife || left < store.InvitationLife-time.Hour {
		t.Errorf("the invitation %d holds for %s", first.ID, left)
	}
	if want := (cloud.InvitationTold{ID: first.ID, Address: personOf("bo").Email, Name: "bo", Role: "user", By: "ann", Expires: first.Expires, Mail: "sent"}); first != want {
		t.Errorf("the list holds %+v, and not %+v", first, want)
	}
	if _, body := c.asksInvitations(c.at, list); strings.Contains(body, cloud.InvitationPath) || strings.Contains(body, old[strings.LastIndex(old, "/")+1:]) {
		t.Errorf("the list holds a link:\n%s", body)
	}
	bo, page := c.signsIn("bo", strings.TrimPrefix(old, c.server))
	if page.Status != http.StatusOK {
		t.Errorf("the link of the answer opens %d:\n%s", page.Status, page.Body)
	}

	report := c.Mail.Report("email.bounced", c.Mail.Sent()[0], time.Now(), map[string]any{"bounce": map[string]string{"message": "The mailbox is full"}})
	c.Mail.Suppresses(personOf("bo").Email)
	if status := c.Mail.Posts(t, c.server, report, c.Mail.Sign(report, time.Now())); status != http.StatusNoContent {
		t.Fatalf("the report of a bounce is answered %d", status)
	}
	if back := stands("came back"); back.Why != "The mailbox is full" {
		t.Errorf("the mail came back for the reason %q", back.Why)
	}

	fresh := c.toldInvitations(c.at, cloud.AskInvitations{Factory: "north", Do: cloud.InvitationAgain, Invitation: first.ID}).Link
	if got := c.mailedLink(2); fresh == "" || fresh == old || got != fresh {
		t.Fatalf("the second mail has the link %q, and the answer %q after %q", got, fresh, old)
	}
	if left := c.Mail.Suppressed(); len(left) != 0 || c.number("SELECT count(*) FROM cloud.stopped") != 0 {
		t.Errorf("nothing goes yet to an address that is sent to again: %q", left)
	}
	for link, want := range map[string]int{old: http.StatusNotFound, fresh: http.StatusOK} {
		if got := bo.Open(link); got.Status != want {
			t.Errorf("%s opens %d, and not %d", link, got.Status, want)
		}
	}

	if status, body := c.asksInvitations(c.at, cloud.AskInvitations{Factory: "north", Do: cloud.InvitationWithdraw, Invitation: stands("sent").ID}); status != http.StatusOK || body != "{}" {
		t.Errorf("a withdrawal is answered %d:\n%s", status, body)
	}
	if left := c.toldInvitations(c.at, list).Invitations; len(left) != 0 {
		t.Errorf("after the withdrawal %+v is open", left)
	}
	if _, page := c.signsIn("bo", strings.TrimPrefix(fresh, c.server)); page.Status != http.StatusForbidden {
		t.Errorf("the link of a withdrawn invitation lets its person sign in: %d\n%s", page.Status, page.Body)
	}
}

func TestAMachineGetsTheLinkWhereTheServerSendsNoMail(t *testing.T) {
	t.Parallel()
	c := newClub(t, cloudtest.New(t))
	link := c.toldInvitations(c.at, inviting("bo", "user")).Link
	bo, page := c.signsIn("bo", strings.TrimPrefix(link, c.server))
	if page.Status != http.StatusOK {
		t.Fatalf("the link %q opens %d", link, page.Status)
	}
	i := c.onlyInvitation(c.at)
	if i.Mail != "not mailed" || i.Why != "" {
		t.Errorf("an invitation that nothing mailed says %q for %q", i.Mail, i.Why)
	}
	c.leavesInvitations("a mail that cannot be sent", func() {
		c.refusesInvitations("a server without mail", c.at, cloud.AskInvitations{Factory: "north", Do: cloud.InvitationAgain, Invitation: i.ID}, http.StatusConflict, "This server sends no mail")
	})
	if got := bo.Open(link); got.Status != http.StatusOK {
		t.Errorf("the link then opens %d", got.Status)
	}
}

func TestWhoeverDoesNotManageAFactoryReachesNoneOfItsInvitations(t *testing.T) {
	t.Parallel()
	c := newClub(t, cloudtest.New(t))
	c.founded("south")
	signs := func(name, role string) client.SignIn { return signedIn(t, c.server, c.hub, c.member(name, role)) }
	seer, asker, mo := signs("bo", "seer"), signs("al", "asker"), signs("mo", "manager")
	c.invites("dee", "user")
	north := c.onlyInvitation(mo).ID
	c.toldInvitations(c.at, cloud.AskInvitations{Factory: "south", Do: cloud.InvitationInvite, Address: personOf("dee").Email, Name: "dee", Role: "user"})
	south := c.toldInvitations(c.at, cloud.AskInvitations{Factory: "south"}).Invitations[0].ID
	c.leavesInvitations("who may not", func() {
		for _, ask := range everyAsk("north", north) {
			c.refusesInvitations("a seer", seer, ask, http.StatusForbidden, `{"fault":"bo has not got the right manage in the factory north, and nothing was changed"}`)
		}
		for who, of := range map[string]struct {
			at      client.SignIn
			factory string
			id      int64
		}{"an asker": {asker, "north", north}, "a person of another factory": {mo, "south", south}} {
			none := everyAsk("nowhere", of.id)
			for i, ask := range everyAsk(of.factory, of.id) {
				status, body := c.asksInvitations(of.at, ask)
				if no, text := c.asksInvitations(of.at, none[i]); status != http.StatusNotFound || no != status || text != body || !strings.Contains(body, "no such factory has joined") {
					t.Errorf("%s with %+v is answered %d, and for a factory that is not there %d:\n%s\n%s", who, ask, status, no, body, text)
				}
			}
		}
	})
}

func TestASignInForOneFactoryOrForWorkOnlyReachesNoFurtherAtInvitations(t *testing.T) {
	t.Parallel()
	c := newMailClub(t)
	c.founded("south")
	person := c.maker()
	person.works = false
	keyed := func(name, factory string) client.SignIn {
		key, _ := person.key(name, factory)
		return person.signIn(key)
	}
	south, north, worker, device := keyed("of-south", "south"), keyed("of-north", "north"), c.worker("works", "north"), c.asDevice()
	c.toldInvitations(north, inviting("bo", "user"))
	c.mailedLink(1)
	testutil.Until(t, 50*time.Millisecond, "the mail went out", func() bool { return c.onlyInvitation(north).Mail == "sent" }, c.Log.String)
	open := c.onlyInvitation(north)
	c.leavesInvitations("a limited sign-in", func() {
		for _, ask := range everyAsk("north", open.ID) {
			c.refusesInvitations("a key for south", south, ask, http.StatusForbidden, "for the factory south only")
		}
		for _, ask := range everyAsk("south", open.ID)[2:] {
			c.refusesInvitations("an invitation of north in south", south, ask, http.StatusConflict, "That invitation is not open any more.")
		}
		for what, at := range map[string]client.SignIn{"a key for work": worker, "a sign-in as a device": device} {
			if got := c.onlyInvitation(at); got != open {
				t.Errorf("%s is told %+v, and not %+v", what, got, open)
			}
			for _, ask := range everyAsk("north", open.ID)[1:] {
				c.refusesInvitations(what, at, ask, http.StatusForbidden, "signed in for work only, and changes nothing of the invitations")
			}
		}
	})
	c.toldInvitations(north, cloud.AskInvitations{Factory: "north", Do: cloud.InvitationAgain, Invitation: open.ID})
	c.toldInvitations(north, cloud.AskInvitations{Factory: "north", Do: cloud.InvitationWithdraw, Invitation: c.onlyInvitation(north).ID})
	if left := c.toldInvitations(north, cloud.AskInvitations{Factory: "north"}).Invitations; len(left) != 0 {
		t.Errorf("a key for north leaves %+v open", left)
	}
}

func TestAMachineInvitesToManageOnlyWhenItSaysThatThisIsMeant(t *testing.T) {
	t.Parallel()
	c := newClub(t, cloudtest.New(t))
	for _, role := range []string{"manager", "admin"} {
		ask := inviting("x-"+role, role)
		c.leavesInvitations("an invitation that is not said to be meant", func() {
			c.refusesInvitations("a role that manages", c.at, ask, http.StatusConflict, "the role "+role+" has the right manage")
		})
		ask.Sure = true
		if told := c.toldInvitations(c.at, ask); told.Link == "" {
			t.Errorf("an invitation as %s that is meant has no link", role)
		}
	}
	if told := c.toldInvitations(c.at, inviting("bo", "seer")); told.Link == "" {
		t.Error("an invitation to a role without the right manage has no link")
	}
}

func TestAMachineIsRefusedAnInvitationForTheReasonThatMembersGives(t *testing.T) {
	t.Parallel()
	c := newMailClub(t)
	c.member("bo", "user")
	c.toldInvitations(c.at, inviting("cy", "user"))
	over := c.onlyInvitation(c.at).ID
	c.toldInvitations(c.at, cloud.AskInvitations{Factory: "north", Do: cloud.InvitationWithdraw, Invitation: over})
	c.invites("dee", "user")

	member, spaced, nobody := inviting("bo", "user"), inviting("eve", "user"), inviting("eve", "user")
	member.Name, spaced.Name, nobody.Address = "bob", "eve adams", "nobody"
	for what, ask := range map[string]cloud.AskInvitations{
		"the address of a member":        member,
		"a role that is not described":   inviting("eve", "king"),
		"a name with a space":            spaced,
		"an address that is none":        nobody,
		"an invitation that is open":     inviting("dee", "user"),
		"sending again what is over":     {Factory: "north", Do: cloud.InvitationAgain, Invitation: over},
		"withdrawing what is over again": {Factory: "north", Do: cloud.InvitationWithdraw, Invitation: over},
	} {
		status, body := c.asksInvitations(c.at, ask)
		var fault cloud.Fault
		if err := json.Unmarshal([]byte(body), &fault); err != nil || fault.Text == "" {
			t.Errorf("%s is answered %d without a reason:\n%s", what, status, body)
			continue
		}
		page := c.asks(c.ann, "north", url.Values{"do": {ask.Do}, "address": {ask.Address}, "name": {ask.Name}, "role": {ask.Role}, "invitation": {fmt.Sprint(ask.Invitation)}})
		if page.Status != status || !strings.Contains(html.UnescapeString(page.Body), fault.Text) {
			t.Errorf("%s is refused by the call with %d %q, and by Members with %d:\n%s", what, status, fault.Text, page.Status, page.Body)
		}
	}
}

func TestTheLedgerNamesAnInvitationOfAMachineAsOneFromMembers(t *testing.T) {
	t.Parallel()
	c := newClub(t, cloudtest.New(t))
	link := c.toldInvitations(c.at, inviting("bo", "user")).Link
	c.toldInvitations(c.at, cloud.AskInvitations{Factory: "north", Do: cloud.InvitationWithdraw, Invitation: c.onlyInvitation(c.at).ID})
	c.invites("bo", "user")
	c.gives(url.Values{"do": {"withdraw"}, "invitation": {c.invitation("bo")}})
	c.carriesOut()
	var all []string
	for _, e := range c.north.kept {
		if e.Operation == staff.Invited || e.Operation == staff.Withdrawn {
			all = append(all, fmt.Sprintf("%s %s %s", e.Operation, e.Actor, e.Evidence))
		}
	}
	if len(all) != 4 || !slices.Equal(all[:2], all[2:]) || !strings.HasPrefix(all[0], staff.Invited+" ann ") || !strings.HasPrefix(all[1], staff.Withdrawn+" ann ") || !strings.Contains(all[0], `"bo"`) {
		t.Fatalf("for the machine and then for Members the ledger holds\n%s", strings.Join(all, "\n"))
	}
	for _, hidden := range []string{personOf("bo").Email, link[strings.LastIndex(link, "/")+1:]} {
		if strings.Contains(strings.Join(all, "\n"), hidden) {
			t.Errorf("the ledger holds %s", hidden)
		}
	}
}
