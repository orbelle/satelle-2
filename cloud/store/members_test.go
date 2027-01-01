package store_test

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/cloud/store"
	"github.com/orbelle/satelle/v2/ledger"
	"github.com/orbelle/satelle/v2/staff"
)

type table = map[string][]string

var roles = table{"admin": staff.Rights(), "developer": {"ask", "follow", "see", "change"}, "user": {"ask", "follow"}}

func applied(events []ledger.Event, roles, people table) []ledger.Event {
	evidence, _ := json.Marshal(map[string]any{"Version": "one", "Set": map[string]any{"Roles": roles, "People": people}})
	return ledger.Append(events, ledger.Event{At: "2026-12-22T01:02:03.5Z", Actor: "ann", ActorKind: ledger.KindPerson, Operation: staff.Applied, Subject: "one", Evidence: string(evidence)})
}

func (d *desk) describes(roles, people table) {
	d.t.Helper()
	d.events = applied(d.events, roles, people)
	_, err := d.hub.Add(d.t.Context(), d.prime, "trial", d.term, d.events[len(d.events)-1:])
	must(d.t, err)
}

func manned(t *testing.T) *desk {
	d := newDesk(t)
	d.describes(roles, table{"ann": {"admin"}})
	return d
}

func addressOf(name string) string { return name + "@example.com" }

func (d *desk) invite(name, role string) string {
	d.t.Helper()
	secret, err := d.server.Invite(d.t.Context(), d.ann.ID, "trial", addressOf(name), name, role, false)
	must(d.t, err)
	return secret
}

func (d *desk) signedIn(name string) (store.Account, string) {
	d.t.Helper()
	session, err := d.server.SignIn(d.t.Context(), "sub-"+name, addressOf(name))
	must(d.t, err)
	who, err := d.server.Session(d.t.Context(), session)
	must(d.t, err)
	return who, session
}

func (d *desk) joins(name, role string) (store.Account, string) {
	d.t.Helper()
	secret := d.invite(name, role)
	who, session := d.signedIn(name)
	_, err := d.server.Accept(d.t.Context(), who.ID, secret)
	must(d.t, err)
	return who, session
}

func (d *desk) roleOf(name string) string {
	d.t.Helper()
	crew, err := d.server.Members(d.t.Context(), d.ann.ID, "trial")
	must(d.t, err)
	for _, p := range crew.People {
		if p.Name == name {
			return p.Role
		}
	}
	return ""
}

func says(t *testing.T, err error, want string) {
	t.Helper()
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("it says %v, and not %q", err, want)
	}
}

func TestTheMakerManagesAndTheLastWhoManagesCannotLeaveOrBeLowered(t *testing.T) {
	t.Parallel()
	d := manned(t)
	if got := d.roleOf("ann"); got != "admin" {
		t.Errorf("the maker is a member as %q", got)
	}
	const last = "the last member with the right manage"
	says(t, d.server.TakeOut(t.Context(), d.ann.ID, "trial", "ann"), last)
	says(t, d.server.SetRole(t.Context(), d.ann.ID, "trial", "ann", "user"), last)
	offered := func() (stays string, roles []string) {
		t.Helper()
		crew, err := d.server.Members(t.Context(), d.ann.ID, "trial")
		must(t, err)
		return crew.People[0].Stays, crew.People[0].Roles
	}
	if stays, can := offered(); !strings.Contains(stays, last) || !slices.Equal(can, []string{"admin"}) {
		t.Errorf("the last who manages is told %q and can be given %q", stays, can)
	}
	bo, _ := d.joins("bo", "admin")
	if stays, can := offered(); stays != "" || !slices.Equal(can, []string{"admin", "developer", "user"}) {
		t.Errorf("one of two who manage is told %q and can be given %q", stays, can)
	}
	for range 5 {
		var all sync.WaitGroup
		var failed [2]error
		all.Go(func() { failed[0] = d.server.SetRole(t.Context(), d.ann.ID, "trial", "ann", "user") })
		all.Go(func() { failed[1] = d.server.SetRole(t.Context(), bo.ID, "trial", "bo", "user") })
		all.Wait()
		if (failed[0] == nil) == (failed[1] == nil) {
			t.Fatalf("both gave their right away at once: %v", failed)
		}
		if failed[0] == nil {
			must(t, d.server.SetRole(t.Context(), bo.ID, "trial", "ann", "admin"))
		} else {
			must(t, d.server.SetRole(t.Context(), d.ann.ID, "trial", "bo", "admin"))
		}
	}
	must(t, d.server.TakeOut(t.Context(), bo.ID, "trial", "ann"))
	if _, err := d.server.Members(t.Context(), d.ann.ID, "trial"); !errors.Is(err, cloud.ErrNotFound) {
		t.Errorf("the maker was taken out, and still reads the factory: %v", err)
	}
	says(t, d.server.TakeOut(t.Context(), bo.ID, "trial", "bo"), last)
	if _, err := d.server.Invite(t.Context(), d.ann.ID, "trial", addressOf("cy"), "cy", "user", false); !errors.Is(err, cloud.ErrNotFound) {
		t.Errorf("who was taken out invites: %v", err)
	}
}

func TestAnInvitationIsGoodOnceForSevenDaysAndForItsAddress(t *testing.T) {
	t.Parallel()
	d := manned(t)
	accept := func(who store.Account, secret string) error {
		_, err := d.server.Accept(t.Context(), who.ID, secret)
		return err
	}
	no := func(what string, who store.Account, secret string) {
		t.Helper()
		if _, err := d.server.Invitation(t.Context(), who.ID, secret); !errors.Is(err, cloud.ErrNotFound) {
			t.Errorf("%s, and it is shown: %v", what, err)
		}
		if err := accept(who, secret); !errors.Is(err, cloud.ErrNotFound) {
			t.Errorf("%s, and it is accepted: %v", what, err)
		}
	}
	owner := connect(t, d.Owner)
	secret, other := d.invite("bo", "developer"), d.invite("cy", "user")
	if n := count(t, owner, "SELECT count(*) FROM cloud.invitations WHERE expires BETWEEN made + interval '6 days 23 hours' AND made + interval '7 days 1 hour'"); n != 2 {
		t.Errorf("%d of 2 invitations are good for 7 days", n)
	}
	bo, _ := d.signedIn("bo")
	cy, _ := d.signedIn("cy")
	no("it is for another address", cy, secret)
	no("nobody made it", bo, "made up")
	if i, err := d.server.Invitation(t.Context(), bo.ID, secret); err != nil || i.Factory != "trial" || i.Name != "bo" || i.Role != "developer" || i.By != "ann" {
		t.Errorf("the invitation is shown as %+v %v", i, err)
	}
	var all sync.WaitGroup
	var failed [2]error
	for i := range failed {
		all.Go(func() { failed[i] = accept(bo, secret) })
	}
	all.Wait()
	if (failed[0] == nil) == (failed[1] == nil) {
		t.Errorf("it was accepted twice at once with %v", failed)
	}
	no("it was used", bo, secret)
	crew, err := d.server.Members(t.Context(), d.ann.ID, "trial")
	if err != nil || len(crew.Invitations) != 1 || crew.Invitations[0].Name != "cy" {
		t.Fatalf("the open invitations are %+v %v", crew.Invitations, err)
	}
	must(t, d.server.Withdraw(t.Context(), d.ann.ID, "trial", crew.Invitations[0].ID))
	no("it was taken back", cy, other)
	says(t, d.server.Withdraw(t.Context(), d.ann.ID, "trial", crew.Invitations[0].ID), "not open any more")
	if _, err := d.server.SignIn(t.Context(), "sub-cy", addressOf("cy")); !errors.Is(err, cloud.ErrNotFound) {
		t.Errorf("whoever is neither invited nor a member signs in: %v", err)
	}
	if n := count(t, owner, "SELECT count(*) FROM cloud.invitations WHERE address <> ''"); n != 0 {
		t.Errorf("%d invitations that are over keep an address", n)
	}
	late := d.invite("cy", "user")
	cy, session := d.signedIn("cy")
	cloudtest.Exec(t, d.Owner, "UPDATE cloud.invitations SET expires = clock_timestamp() WHERE used IS NULL AND ended IS NULL")
	no("it is too old", cy, late)
	if _, err := d.server.Session(t.Context(), session); !errors.Is(err, cloud.ErrNotFound) {
		t.Errorf("the sign-in of a guest outlives the invitation: %v", err)
	}

	mails := func(name string) string {
		t.Helper()
		secret, err := d.server.Invite(t.Context(), d.ann.ID, "trial", addressOf(name), name, "user", true)
		must(t, err)
		return secret
	}
	open := func() cloud.Invitation {
		t.Helper()
		crew, err := d.server.Members(t.Context(), d.ann.ID, "trial")
		if err != nil || len(crew.Invitations) != 1 {
			t.Fatalf("the open invitations are %+v %v", crew.Invitations, err)
		}
		return crew.Invitations[0]
	}
	goOut := func() (secrets []string) {
		t.Helper()
		for {
			p, err := d.server.NextPosting(t.Context(), func(draft store.Draft) ([]byte, error) {
				secrets = append(secrets, draft.Secret)
				return []byte("{}"), nil
			})
			must(t, err)
			if p == nil {
				return secrets
			}
		}
	}
	first := mails("dee")
	dee, _ := d.signedIn("dee")
	cloudtest.Exec(t, d.Owner, "UPDATE cloud.invitations SET expires = expires - interval '6 days'")
	before := open()
	again, err := d.server.Again(t.Context(), d.ann.ID, "trial", before.ID)
	must(t, err)
	no("it was sent again", dee, first)
	if left := time.Until(open().Expires); left < 7*24*time.Hour-time.Hour || left > 7*24*time.Hour+time.Hour {
		t.Errorf("an invitation that was sent again is good for %s", left)
	}
	if sent := goOut(); !slices.Equal(sent, []string{again}) {
		t.Errorf("after Send again %d mails go out, and not only the one with the new link", len(sent))
	}
	must(t, accept(dee, again))
	_, err = d.server.Again(t.Context(), d.ann.ID, "trial", before.ID)
	says(t, err, "not open any more")

	mails("eve")
	must(t, d.server.Withdraw(t.Context(), d.ann.ID, "trial", open().ID))
	used := mails("fay")
	fay, _ := d.signedIn("fay")
	must(t, accept(fay, used))
	if sent := goOut(); len(sent) != 0 {
		t.Errorf("%d mails go out for invitations that were taken back or used", len(sent))
	}
}

func TestANameOfAFactoryStaysWithOnePerson(t *testing.T) {
	t.Parallel()
	d := manned(t)
	invite := func(address, name, role string) error {
		_, err := d.server.Invite(t.Context(), d.ann.ID, "trial", address, name, role, false)
		return err
	}
	for name, want := range map[string]string{"": "one word", "b o": "one word", "bo@home": "one word", "b\x00": "one word", "orchestrator": "name of a role", "user": "name of a role", "ann": "Another person has"} {
		says(t, invite(addressOf("bo"), name, "user"), want)
	}
	says(t, invite(addressOf("bo"), "bo", "boss"), "describe no role")
	says(t, invite("bo", "bo", "user"), "no address")
	says(t, invite(cloudtest.Ann.Email, "anna", "user"), "a member already")
	bo, _ := d.joins("bo", "user")
	says(t, invite(addressOf("bo"), "bob", "user"), "a member already")
	must(t, d.server.TakeOut(t.Context(), d.ann.ID, "trial", "bo"))
	says(t, invite(addressOf("other"), "bo", "user"), "Another person has or had the name bo")
	says(t, invite(addressOf("bo"), "bob", "user"), "was a member as bo")
	if again, _ := d.joins("bo", "developer"); again.ID != bo.ID || d.roleOf("bo") != "developer" {
		t.Errorf("bo joins again as account %d with the role %q", again.ID, d.roleOf("bo"))
	}
	cloudtest.Exec(t, d.Owner, "INSERT INTO cloud.accounts (namespace, subject, email, principal) VALUES ('stand-in', 'sub-di', 'di@example.com', 'di')",
		"INSERT INTO cloud.factories (account, name) SELECT id, 'trial' FROM cloud.accounts WHERE principal = 'di'")
	says(t, invite(addressOf("di"), "di", "user"), "could not tell the two apart")

	bare := newDesk(t)
	_, err := bare.server.Invite(t.Context(), bare.ann.ID, "trial", addressOf("bo"), "bo", "user", false)
	says(t, err, "describe no role")
}

func TestAMachineLeavesWithTheRightsOfItsPerson(t *testing.T) {
	t.Parallel()
	d := manned(t)
	d.describes(table{"admin": staff.Rights(), "developer": roles["developer"], "user": roles["user"], "earlier": {"ask", "follow", "see", "change", "answer", "manage"}}, table{"ann": {"admin"}})
	bo, _ := d.joins("bo", "earlier")
	reads := func(token string) bool {
		t.Helper()
		who, err := d.hub.Who(t.Context(), token)
		if errors.Is(err, cloud.ErrNotFound) {
			return false
		}
		must(t, err)
		_, err = d.hub.Events(t.Context(), who, "trial", 0)
		if err != nil && !errors.Is(err, cloud.ErrNotFound) {
			t.Fatal(err)
		}
		_, beat := d.hub.Beat(t.Context(), who, "trial", cloud.Beat{})
		if (err == nil) != (beat == nil) {
			t.Errorf("the machine reads with %v and beats with %v", err, beat)
		}
		return err == nil
	}
	machine, keyed := d.token(t, bo.ID, ""), d.withKey(t, d.key(t, bo.ID, "first", ""), "")
	who, err := d.hub.Who(t.Context(), machine)
	must(t, err)
	_, err = d.hub.Join(t.Context(), who, "trial", d.events[0], "")
	must(t, err)
	if _, err := d.hub.Join(t.Context(), who, "made by bo", cloudtest.Ledger(1, "{}")[0], ""); !errors.Is(err, cloud.ErrNotFound) {
		t.Errorf("a machine of a member makes a factory: %v", err)
	}
	d.beat(t, d.prime, true)
	if !d.beat(t, who, false).Prime {
		t.Fatal("the machine of bo is not prime")
	}
	for name, token := range map[string]string{"a machine": machine, "a key": keyed} {
		if !reads(token) {
			t.Errorf("%s of an admin does not reach the factory", name)
		}
	}
	hosts, err := d.server.Hosts(t.Context(), d.ann.ID, "trial")
	must(t, err)
	if !slices.ContainsFunc(hosts, func(h cloud.Host) bool { return h.ID == who.Host && h.Principal == "bo" }) {
		t.Errorf("the machine of bo is not named as theirs: %+v", hosts)
	}
	must(t, d.server.SetRole(t.Context(), d.ann.ID, "trial", "bo", "developer"))
	for name, token := range map[string]string{"a machine": machine, "a key": keyed} {
		if !reads(token) {
			t.Errorf("%s of a person with change does not reach the factory", name)
		}
	}
	if n := d.beat(t, who, false); n.Prime || n.Hosts[slices.IndexFunc(n.Hosts, func(h cloud.Host) bool { return h.This })].Does != staff.Work {
		t.Errorf("without manage the machine is prime, or does not work: %+v", n)
	}
	for _, change := range []func() error{
		func() error { return d.server.SetRole(t.Context(), d.ann.ID, "trial", "bo", "user") },
		func() error { return d.server.TakeOut(t.Context(), d.ann.ID, "trial", "bo") },
	} {
		must(t, change())
		for name, token := range map[string]string{"a machine": machine, "a key": keyed} {
			if reads(token) {
				t.Errorf("%s reaches the factory without the rights of its person", name)
			}
		}
	}
	anns := d.token(t, d.ann.ID, "")
	if !reads(anns) {
		t.Error("a machine of the maker does not reach the factory")
	}
	d.joins("cy", "admin")
	must(t, d.server.SetRole(t.Context(), d.ann.ID, "trial", "ann", "user"))
	if reads(anns) {
		t.Error("a machine of the maker keeps the rights that the maker lost")
	}
}

func TestAChangeOfAMemberWaitsForAPrimeThatKnowsItAndCannotBeTakenBack(t *testing.T) {
	t.Parallel()
	d := manned(t)
	d.invite("bo", "user")
	if got := d.given(); len(got) != 0 {
		t.Errorf("a prime that does not know it is given %q", got)
	}
	waits := column(t, connect(t, d.Owner), "SELECT id FROM cloud.acts")
	if len(waits) != 1 {
		t.Fatalf("%d changes wait", len(waits))
	}
	must(t, d.server.TakeBack(t.Context(), d.ann, "trial", waits[0]))
	given := d.with(t, d.prime, cloud.Beat{Term: d.term, Acts: true, Members: true}).Acts
	if len(given) != 1 || given[0].Back || given[0].What != cloud.ActMember || given[0].By != "ann" || given[0].About != "bo" || given[0].To != staff.Invited || given[0].At != "user" || given[0].Maker != "ann" {
		t.Errorf("the prime is given %+v", given)
	}
	if text, _ := json.Marshal(given); strings.Contains(string(text), "@") {
		t.Errorf("the change holds an address: %s", text)
	}
	d.settle(waits[0])
	if given := d.with(t, d.prime, cloud.Beat{Term: d.term, Acts: true, Members: true}).Acts; len(given) != 0 {
		t.Errorf("what is recorded is given again: %+v", given)
	}
	must(t, d.server.SwitchMail(t.Context(), d.ann.ID, "trial", true))
	waits = column(t, connect(t, d.Owner), "SELECT id FROM cloud.acts WHERE event IS NULL")
	if len(waits) != 1 {
		t.Fatalf("%d changes of the mail wait", len(waits))
	}
	must(t, d.server.TakeBack(t.Context(), d.ann, "trial", waits[0]))
	if given := d.with(t, d.prime, cloud.Beat{Term: d.term, Acts: true, Members: true}).Acts; len(given) != 0 {
		t.Errorf("a prime that knows no mail is given %+v", given)
	}
	given = d.with(t, d.prime, cloud.Beat{Term: d.term, Acts: true, Mail: true}).Acts
	if len(given) != 1 || given[0].Back || given[0].What != cloud.ActMail || given[0].To != cloud.MailOn || given[0].By != "ann" {
		t.Errorf("the prime that knows mail is given %+v", given)
	}
}

func TestAnotherOwnerSparesTheMembersOfAFactory(t *testing.T) {
	t.Parallel()
	d := manned(t)
	_, bos := d.joins("bo", "user")
	_, anns := d.stage.ann(t)
	must(t, d.server.SetRole(t.Context(), d.ann.ID, "trial", "ann", "admin"))
	next := d.Open(t, cloudtest.Person{Subject: "sub-di", Email: "di@example.com", Principal: "di"}, silent)
	defer next.Close()
	if who, err := next.Session(t.Context(), bos); err != nil || who.Principal != "bo" || !slices.Equal(who.In("trial").Rights, []string{"ask", "follow"}) {
		t.Errorf("the session of a member has %+v %v", who, err)
	}
	if who, err := next.Session(t.Context(), anns); err != nil || who.Owner {
		t.Errorf("the earlier owner, who is a member, has %+v %v", who, err)
	}
	third := d.Open(t, cloudtest.Person{Subject: "sub-ed", Email: "ed@example.com", Principal: "ann"}, silent)
	defer third.Close()
	if _, err := third.Session(t.Context(), anns); !errors.Is(err, cloud.ErrNotFound) {
		t.Errorf("a session goes on in an account that went to another person: %v", err)
	}
}

func TestTheMakerWhomTheSettingsDoNotNameTakesBackAnAnswerThatAMachineHas(t *testing.T) {
	t.Parallel()
	d := newDesk(t)
	d.describes(roles, table{"eve": {"admin"}})
	must(t, d.server.Send(t.Context(), d.ann, "trial", cloud.Act{ID: "act_reply", What: cloud.ActReply, About: "sto_1", For: 7, Answer: "1"}))
	d.given()
	must(t, d.server.TakeBack(t.Context(), d.ann, "trial", "act_reply"))
	given := d.with(t, d.prime, cloud.Beat{Term: d.term, Acts: true}).Acts
	if len(given) != 2 || given[1].What != cloud.ActTakeBack || given[1].To != "act_reply" || given[0].Maker != "ann" || given[1].Maker != "ann" {
		t.Errorf("the prime is given %+v", given)
	}
}

func TestTheSettingsInForceAreThoseOfTheLastApply(t *testing.T) {
	t.Parallel()
	d := newDesk(t)
	if e, found, err := d.server.Settings(t.Context(), d.ann.ID, "trial"); found || err != nil {
		t.Errorf("before the first apply the settings are those of event %d, %v", e.Sequence, err)
	}
	d.describes(table{"boss": {"manage"}}, table{"ann": {"boss"}})
	d.describes(roles, table{"ann": {"admin"}})
	last := d.events[len(d.events)-1]
	if e, found, err := d.server.Settings(t.Context(), d.ann.ID, "trial"); !found || err != nil || e != last {
		t.Errorf("the settings are those of event %d, %v, and not of %d", e.Sequence, err, last.Sequence)
	}
	bo, _ := d.joins("bo", "user")
	must(t, d.server.TakeOut(t.Context(), d.ann.ID, "trial", "bo"))
	if _, _, err := d.server.Settings(t.Context(), bo.ID, "trial"); !errors.Is(err, cloud.ErrNotFound) {
		t.Errorf("who is no member and asks for the settings is told %v", err)
	}
}

func TestTheRolesThatWereAppliedBeforeThisReleaseAreKnown(t *testing.T) {
	t.Parallel()
	d := cloudtest.Empty(t)
	pool, err := store.Schema[:12].SetUp(t.Context(), d.Setup(cloudtest.Ann), nil, silent)
	must(t, err)
	pool.Close()
	cloudtest.Exec(t, d.Owner, "INSERT INTO cloud.accounts (namespace, subject, email, principal) VALUES ('stand-in', 'sub-ann', 'ann@example.com', 'ann')",
		"INSERT INTO cloud.factories (account, name) SELECT id, 'trial' FROM cloud.accounts")
	events := applied(applied(cloudtest.Ledger(1, "{}"), table{"boss": {"manage"}}, table{"ann": {"boss"}}), roles, table{"ann": {"admin"}})
	conn := connect(t, d.Owner)
	for _, e := range events {
		text, err := json.Marshal(e)
		must(t, err)
		_, err = conn.Exec(t.Context(), "INSERT INTO cloud.events (factory, sequence, hash, event) SELECT id, $1, $2, $3 FROM cloud.factories", int64(e.Sequence), e.Hash, string(text))
		must(t, err)
	}
	server := d.Open(t, cloudtest.Ann, silent)
	defer server.Close()
	crew, err := server.Members(t.Context(), accountIn(t, d), "trial")
	if err != nil || !slices.Equal(crew.Roles, []string{"admin", "developer", "user"}) || len(crew.People) != 1 || crew.People[0].Role != "admin" {
		t.Errorf("the members are %+v %v", crew, err)
	}
}

func accountIn(t *testing.T, d cloudtest.Database) int64 {
	t.Helper()
	return count(t, connect(t, d.Owner), "SELECT id FROM cloud.accounts")
}
