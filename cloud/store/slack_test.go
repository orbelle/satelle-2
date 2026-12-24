package store_test

import (
	"errors"
	"slices"
	"testing"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/cloud/store"
)

func TestTheKeyOfAWorkspaceCannotBeReadFromTheDatabase(t *testing.T) {
	t.Parallel()
	d := manned(t)
	const key = "xoxb-the-key-of-acme"
	held := d.server.Slack("a client secret")
	must(t, held.Connect(t.Context(), d.ann.ID, "trial", "T1", "Acme", "U1", key))
	conn := connect(t, d.Owner)
	if n := count(t, conn, "SELECT count(*) FROM cloud.slack WHERE position('"+key+"'::bytea IN key) > 0 OR to_jsonb(slack)::text LIKE '%"+key+"%'"); n != 0 {
		t.Error("the database holds the key as it is")
	}
	if n := count(t, conn, "SELECT count(*) FROM cloud.acts WHERE to_jsonb(acts)::text LIKE '%"+key+"%'"); n != 0 {
		t.Error("an act holds the key")
	}
	if team, got, err := held.Key(t.Context(), d.ann.ID, "trial"); err != nil || team != "T1" || got != key {
		t.Errorf("with its secret the server reads %q of %q: %v", got, team, err)
	}
	if _, got, err := d.server.Slack("another secret").Key(t.Context(), d.ann.ID, "trial"); !errors.Is(err, store.ErrSlackKey) || got != "" {
		t.Errorf("with another secret the server reads %q: %v", got, err)
	}
	_, err := d.hub.Join(t.Context(), d.prime, "other", cloudtest.Ledger(1, `{"another":true}`)[0], "")
	must(t, err)
	cloudtest.Exec(t, d.Owner, "UPDATE cloud.slack SET factory = (SELECT id FROM cloud.factories WHERE name = 'other')")
	if _, got, err := held.Key(t.Context(), d.ann.ID, "other"); !errors.Is(err, store.ErrSlackKey) || got != "" {
		t.Errorf("moved to another factory the key is read as %q: %v", got, err)
	}
}

func TestWhatComesFromSlackWaitsForAPrimeThatKnowsIt(t *testing.T) {
	t.Parallel()
	d := manned(t)
	held := d.server.Slack("a client secret")
	must(t, held.Connect(t.Context(), d.ann.ID, "trial", "T1", "Acme", "U1", "a key"))
	must(t, held.Listen(t.Context(), d.ann.ID, "trial", "T1", cloud.SlackChannel{ID: "C1", Name: "wishes"}))
	kept, err := held.Take(t.Context(), "T1", store.SlackWord{Channel: "C1", TS: "1.1", Thread: "1.1", Person: "U2", Text: "<@U1> a bell"})
	must(t, err)
	due, err := held.Due(t.Context())
	must(t, err)
	if !kept || len(due) != 1 {
		t.Fatalf("a mention is kept: %v, and %d factories are due", kept, len(due))
	}
	h, taken, err := held.Hold(t.Context(), due[0])
	must(t, err)
	if !taken {
		t.Fatal("nobody may carry for the factory")
	}
	w, found, err := h.Next(t.Context())
	must(t, err)
	if !found {
		t.Fatal("the mention is not found")
	}
	must(t, h.Settle(t.Context(), w, cloudtest.Ann.Email, func(by store.Access, member bool) store.SlackDeed {
		if !member || by.Name != "ann" {
			t.Errorf("it was written by %q, a member: %v", by.Name, member)
		}
		return store.SlackDeed{Acts: []cloud.Act{{ID: "act_heard", What: cloud.ActHeard, About: "sto_1", Reason: "a word"}}}
	}))
	b := cloud.Beat{Term: d.term, Acts: true, Clients: true, Members: true, Services: true}
	if given := d.with(t, d.prime, b).Acts; len(given) != 0 {
		t.Errorf("a prime that does not know Slack is given %+v", given)
	}
	b.Slack = true
	var what []string
	for _, a := range d.with(t, d.prime, b).Acts {
		what = append(what, a.What+" "+a.To+" "+a.At+a.Reason+" by "+a.By)
	}
	if want := []string{"slack connected Acme by ann", "slack listens wishes by ann", "heard  a word by ann"}; !slices.Equal(what, want) {
		t.Errorf("a prime that knows Slack is given %q, and not %q", what, want)
	}
}
