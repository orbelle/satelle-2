package web_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/cloud/pages"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/ledger"
)

func itemAt(t *testing.T, server, token, id string) (status int, found pages.FoundItem, body string) {
	t.Helper()
	var header []string
	if token != "" {
		header = []string{"Authorization", "Bearer " + token}
	}
	status, _, body = sent(t, http.MethodGet, server+cloud.ItemsPath+id, "", header...)
	if status == http.StatusOK {
		if err := json.Unmarshal([]byte(body), &found); err != nil {
			t.Fatal(err)
		}
	}
	return status, found, body
}

func holding(found pages.FoundItem) (names []string) {
	for _, in := range found.Factories {
		names = append(names, in.Factory+": "+in.Title)
	}
	return names
}

func TestAMachineGetsAnItemFromEachFactoryThatItsPersonMayRead(t *testing.T) {
	t.Parallel()
	s := cloudtest.New(t)
	bob := personOf("bob")
	bobServer := s.StartServer(bob, "https://hub.example").URL
	m := newMaker(t, s)
	bobs := joined(t, signedIn(t, bobServer, m.at.Hub, s.SignIn(bobServer, bob)), "secret")
	bobs.story("sto_same", "Hidden ode")
	bobs.send()

	text, reason := strings.Repeat("It pours. ", 700), strings.Repeat("Worthy <b>&</b>. ", 60)
	north := joined(t, m.at, "north")
	north.must(north.book.Create("sto_same", engine.Created{Title: "Ode to rain", Text: text, Revision: engine.Revision{ID: "rev"}}, patron))
	north.answer(engine.Passed, reason, machine)
	for i := range 12 {
		north.must(north.book.Describe("sto_same", "verse", []string{fmt.Sprintf("mood:%d", i)}, patron))
	}
	north.send()
	south := joined(t, m.at, "south")
	south.story("sto_same", "Ode to sun")
	south.answer(engine.Passed, "", machine)
	south.next()
	south.send()

	status, found, body := itemAt(t, m.server, m.at.Token, "sto_same")
	if want := []string{"north: Ode to rain", "south: Ode to sun"}; status != http.StatusOK || !slices.Equal(holding(found), want) || found.Only != "" || strings.Contains(body, "secret") {
		t.Fatalf("the item is answered %d, and not from %q alone:\n%s", status, want, body)
	}
	in := found.Factories[0]
	if in.Text != text || in.Step != "idea" || found.Factories[1].Step != "inking" {
		t.Errorf("the text of %d bytes comes with %d, at the steps %s and %s", len(text), len(in.Text), in.Step, found.Factories[1].Step)
	}
	if len(in.Results) != 1 || in.Results[0].Gate != "worthy" || in.Results[0].Verdict != string(engine.Passed) || in.Results[0].Reason != reason || in.Results[0].JudgedBy == "" || in.Results[0].At.IsZero() {
		t.Errorf("the results are %+v", in.Results)
	}
	log := slices.DeleteFunc(slices.Clone([]ledger.Event(north.kept)), func(e ledger.Event) bool { return e.Subject != "sto_same" })
	if len(log) <= 10 || encoded(t, in.Log) != encoded(t, log) {
		t.Errorf("the log of %d events comes as %d:\n%s", len(log), len(in.Log), encoded(t, in.Log))
	}
}

func TestAnItemThatThePersonMayNotSeeIsAnsweredAsOneThatDoesNotExist(t *testing.T) {
	t.Parallel()
	s := cloudtest.New(t)
	bob := personOf("bob")
	bobServer := s.StartServer(bob, "https://hub.example").URL
	c := newClub(t, s)
	bobs := joined(t, signedIn(t, bobServer, c.hub, c.SignIn(bobServer, bob)), "secret")
	bobs.story("sto_hidden", "Hidden ode")
	bobs.send()
	follower := signedIn(t, c.server, c.hub, c.member("fo", "user"))
	asker := signedIn(t, c.server, c.hub, c.member("mo", "asker"))
	c.carriesOut()
	_, _, err := c.north.book.Request("sto_own", engine.Created{Title: "A bell", Text: "It rings."}, engine.Actor{Name: "fo", Kind: ledger.KindPerson})
	c.north.must(err)
	c.north.send()

	for what, asked := range map[string]struct{ token, id string }{
		"an item of a factory of somebody else":        {c.at.Token, "sto_hidden"},
		"a story of others for who only follows":       {follower.Token, "sto_1"},
		"a story for who only asks":                    {asker.Token, "sto_1"},
		"a request of somebody else for who only asks": {asker.Token, "sto_own"},
	} {
		status, found, body := itemAt(t, c.server, asked.token, asked.id)
		none, _, absent := itemAt(t, c.server, asked.token, "sto_absent")
		if status != http.StatusOK || none != status || strings.ReplaceAll(body, asked.id, "sto_absent") != absent {
			t.Errorf("%s is answered %d and %s, and one that does not exist %d and %s", what, status, body, none, absent)
		}
		if found.Factories == nil || len(found.Factories) != 0 || !strings.Contains(found.Says, "no factory that this machine may read has "+asked.id) {
			t.Errorf("%s: the answer does not say that no factory has it: %s", what, body)
		}
	}

	_, found, body := itemAt(t, c.server, follower.Token, "sto_own")
	if !slices.Equal(holding(found), []string{"north: A bell"}) {
		t.Fatalf("who only follows gets their own request as %s", body)
	}
	if in := found.Factories[0]; in.Text != "It rings." || in.Step == "" || in.Results != nil || in.Log != nil || !strings.Contains(in.LeftOut, "the right see") {
		t.Errorf("who only follows gets of their own request %s", body)
	}
}

func TestAMachineWithAKeyForOneFactoryGetsItemsOfThatFactoryOnly(t *testing.T) {
	t.Parallel()
	c := newClub(t, cloudtest.New(t))
	south := c.founded("south")
	south.story("sto_south", "Ode to sun")
	south.send()
	m := c.maker()
	m.works = false
	one, _ := m.key("one", "north")
	every, _ := m.key("every", "")
	both := []string{"north: Ode to rain", "south: Ode to rain"}
	for _, asked := range []struct {
		what, token, id, only string
		want                  []string
	}{
		{"a key for north", m.signIn(one).Token, "sto_1", "north", both[:1]},
		{"a key for north", m.signIn(one).Token, "sto_south", "north", nil},
		{"a key for north", m.signIn(one).Token, "sto_absent", "north", nil},
		{"a key for work in north", c.worker("remotes", "north").Token, "sto_1", "north", both[:1]},
		{"a key for every factory", m.signIn(every).Token, "sto_1", "", both},
	} {
		status, found, body := itemAt(t, c.server, asked.token, asked.id)
		if status != http.StatusOK || !slices.Equal(holding(found), asked.want) || found.Only != asked.only {
			t.Errorf("%s gets for %s %d and %s", asked.what, asked.id, status, body)
		}
		if says := strings.Contains(found.Says, "only the factory north was looked in"); says != (asked.only != "") || strings.Contains(body, "south") && asked.only != "" && asked.id != "sto_south" {
			t.Errorf("%s: what was looked in for %s is told as %s", asked.what, asked.id, body)
		}
	}
}

func TestAMachineThatIsNotSignedInGetsNoItem(t *testing.T) {
	t.Parallel()
	c := newClub(t, cloudtest.New(t))
	if status, found, body := itemAt(t, c.server, c.at.Token, "sto_1"); status != http.StatusOK || len(found.Factories) != 1 {
		t.Fatalf("a machine that is signed in gets %d and %s", status, body)
	}
	if status, _, body := sent(t, http.MethodPost, c.server+cloud.RevokePath, "", "Authorization", "Bearer "+c.at.Token); status != http.StatusNoContent {
		t.Fatalf("the sign-out is answered %d and %s", status, body)
	}
	for what, token := range map[string]string{"no token": "", "a wrong token": "wrong", "a token after the sign-out": c.at.Token} {
		if status, _, body := itemAt(t, c.server, token, "sto_1"); status != http.StatusUnauthorized || !strings.Contains(body, "this machine is not signed in") || strings.Contains(body, "Ode to rain") {
			t.Errorf("%s is answered %d and %s", what, status, body)
		}
	}
}
