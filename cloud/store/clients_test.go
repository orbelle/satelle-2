package store_test

import (
	"errors"
	"slices"
	"testing"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/cloud/store"
)

func (s stage) client(t *testing.T, account int64) store.Tokens {
	t.Helper()
	code, err := s.server.Allow(t.Context(), account, "Trial", "client", "https://client.example/back", "challenge")
	must(t, err)
	tokens, err := s.server.RedeemCode(t.Context(), code, "client", "https://client.example/back", "challenge")
	must(t, err)
	return tokens
}

func (s stage) reads(t *testing.T, token string) bool {
	t.Helper()
	_, _, err := s.server.Client(t.Context(), token)
	if err != nil && !errors.Is(err, cloud.ErrNotFound) {
		t.Fatal(err)
	}
	return err == nil
}

func TestAC2AnotherOwnerEndsTheClientsOfTheEarlier(t *testing.T) {
	t.Parallel()
	s := open(t)
	ann, _ := s.ann(t)
	held := s.client(t, ann)
	if !s.reads(t, held.Access) {
		t.Fatal("AC2: the client that was allowed does not read")
	}
	s.Open(t, cloudtest.Ann, silent).Close()
	if !s.reads(t, held.Access) {
		t.Error("AC2: a new start with the same owner ends the client")
	}
	s.Open(t, cloudtest.Person{Subject: "sub-bob", Email: "bob@example.com", Principal: "bob"}, silent).Close()
	if n := count(t, connect(t, s.Owner), "SELECT count(*) FROM cloud.clients"); n != 0 || s.reads(t, held.Access) {
		t.Errorf("AC2: after another owner %d clients of the earlier are left", n)
	}
}

func TestAC2AccessEndsWithItsTimeAndASpentRefreshTokenEndsIt(t *testing.T) {
	t.Parallel()
	s := open(t)
	ann, _ := s.ann(t)
	refused := func(what string, err error) {
		t.Helper()
		if !errors.Is(err, cloud.ErrNotFound) {
			t.Errorf("AC2: %s: %v", what, err)
		}
	}
	code, err := s.server.Allow(t.Context(), ann, "", "client", "https://client.example/back", "challenge")
	must(t, err)
	cloudtest.Exec(t, s.Owner, "UPDATE cloud.clients SET expires = now() - interval '1 second'")
	_, err = s.server.RedeemCode(t.Context(), code, "client", "https://client.example/back", "challenge")
	refused("a code that is too old", err)
	if list, err := s.server.Clients(t.Context(), ann); err != nil || len(list) != 0 {
		t.Errorf("AC2: a client that never came back is listed: %v %v", list, err)
	}

	first := s.client(t, ann)
	cloudtest.Exec(t, s.Owner, "UPDATE cloud.clients SET expires = now() - interval '1 second'")
	if s.reads(t, first.Access) {
		t.Error("AC2: an access token is good after its time")
	}
	second, err := s.server.Renew(t.Context(), first.Refresh, "client")
	must(t, err)
	_, err = s.server.Renew(t.Context(), first.Refresh, "client")
	refused("a refresh token at once a second time", err)
	if !s.reads(t, second.Access) {
		t.Error("AC2: two renewals that race end the access")
	}
	cloudtest.Exec(t, s.Owner, "UPDATE cloud.clients SET renewed = now() - interval '2 minutes'")
	_, err = s.server.Renew(t.Context(), first.Refresh, "client")
	refused("a spent refresh token later", err)
	if s.reads(t, second.Access) {
		t.Error("AC2: a refresh token that somebody else may hold leaves the access as it is")
	}

	third := s.client(t, ann)
	cloudtest.Exec(t, s.Owner, "UPDATE cloud.clients SET until = now() - interval '1 second'")
	_, err = s.server.Renew(t.Context(), third.Refresh, "client")
	refused("a refresh token after 30 days", err)
	conn := connect(t, s.Owner)
	for _, secret := range []string{code, first.Access, second.Refresh, third.Access, third.Refresh} {
		var held bool
		must(t, conn.QueryRow(t.Context(), "SELECT EXISTS (SELECT FROM cloud.clients c WHERE strpos(c::text, $1) > 0)", secret).Scan(&held))
		if held {
			t.Error("AC2: a secret is stored as it is")
		}
	}
}

func (s stage) claude(t *testing.T, account int64) (client int64, token string) {
	t.Helper()
	token = s.client(t, account).Access
	c, who, err := s.server.Client(t.Context(), token)
	must(t, err)
	if c.Name != "Trial" || who.ID != account || who.Principal != "ann" {
		t.Fatalf("the client is %+v of %+v", c, who)
	}
	return c.ID, token
}

func TestAC2AccessToChangeEndsWithTheClient(t *testing.T) {
	t.Parallel()
	d := newDesk(t)
	client, _ := d.claude(t, d.ann.ID)
	let := func(account, client int64, factory string, yes bool) {
		t.Helper()
		must(t, d.server.LetChange(t.Context(), account, client, factory, yes))
	}
	changes := func(want int64) {
		t.Helper()
		if n := count(t, connect(t, d.Owner), "SELECT count(*) FROM cloud.client_factories"); n != want {
			t.Errorf("AC2: %d accesses to change are kept, and not %d", n, want)
		}
	}
	send := func(id string) error {
		return d.server.SendFor(t.Context(), client, d.ann, "Trial for ann", "trial", cloud.Act{ID: id, What: cloud.ActStart, About: "post"}, false)
	}
	if err := send("act_a"); !errors.Is(err, store.ErrNoChange) {
		t.Errorf("AC2: a client that only reads sends an act: %v", err)
	}
	let(d.ann.ID, client, "south", true)
	let(d.ann.ID, client+1, "trial", true)
	let(d.ann.ID+1, client, "trial", true)
	cloudtest.Exec(t, d.Owner, "INSERT INTO cloud.accounts (namespace, subject, email, principal) VALUES ('stand-in', 'sub-bob', 'bob@example.com', 'bob')",
		"INSERT INTO cloud.factories (account, name) SELECT id, 'bobs' FROM cloud.accounts WHERE principal = 'bob'")
	let(d.ann.ID, client, "bobs", true)
	changes(0)
	let(d.ann.ID, client, "trial", true)
	let(d.ann.ID, client, "trial", true)
	changes(1)
	must(t, send("act_a"))
	if list, err := d.server.Clients(t.Context(), d.ann.ID); err != nil || len(list) != 1 || !slices.Equal(list[0].Changes, []string{"trial"}) {
		t.Errorf("AC2: the clients are %+v %v", list, err)
	}
	let(d.ann.ID+1, client, "trial", false)
	changes(1)
	let(d.ann.ID, client, "trial", false)
	if err := send("act_b"); !errors.Is(err, store.ErrNoChange) {
		t.Errorf("AC2: after the end of its access a client sends an act: %v", err)
	}
	if err := d.server.TakeBackFor(t.Context(), client, d.ann, "Trial for ann", "trial", "act_a"); !errors.Is(err, store.ErrNoChange) {
		t.Errorf("AC2: after the end of its access a client takes an act back: %v", err)
	}
	let(d.ann.ID, client, "trial", true)
	must(t, d.server.EndClient(t.Context(), d.ann.ID, client))
	changes(0)
}
