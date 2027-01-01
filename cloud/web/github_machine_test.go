package web_test

import (
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/client"
	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/cloud/githubtest"
)

func (c *club) saysGitHub(what string, at client.SignIn, ask string, status int, want string) {
	c.t.Helper()
	got, _, body := sent(c.t, http.MethodPost, c.server+"/v1/github", ask, "Authorization", "Bearer "+at.Token)
	if body = strings.TrimSpace(body); got != status || status == http.StatusOK && body != want || !strings.Contains(body, want) {
		c.t.Errorf("%s is answered %d, and not %d with %s:\n%s", what, got, status, want, body)
	}
}

func (c *club) heldOfGitHub() string {
	c.t.Helper()
	all := c.tables()
	return all["the table github"] + "\n" + all["the table github_repositories"] + "\n" + all["the table acts"]
}

func (c *club) leavesGitHub(what string, do func()) {
	c.t.Helper()
	before := c.heldOfGitHub()
	do()
	if after := c.heldOfGitHub(); after != before {
		c.t.Errorf("%s changes\n%s\nto\n%s", what, before, after)
	}
}

func (c *club) entriesOfGitHub() (all []string) {
	c.t.Helper()
	c.carriesOut()
	for _, e := range c.north.kept {
		if e.Operation == cloud.OpGitHub {
			all = append(all, e.Actor+" "+e.Evidence)
		}
	}
	return all
}

func (c *club) asDevice() client.SignIn {
	c.t.Helper()
	var asked cloud.Device
	var got cloud.Credential
	post(c.t, c.server+cloud.DevicePath, cloud.Asked{Machine: "shelf", Device: true}, &asked)
	cloudtest.Confirm(c.ann, c.server, asked.Word, "approve")
	if status := post(c.t, c.server+cloud.TokenPath, cloud.Redeem{Code: asked.Code}, &got); status != http.StatusOK {
		c.t.Fatalf("the sign-in for work ended with %d", status)
	}
	return client.SignIn{Server: c.server, Hub: c.hub, Principal: got.Principal, Token: got.Token}
}

func TestAMachineIsToldWhatItsFactoryHasAtGitHub(t *testing.T) {
	t.Parallel()
	without := newClub(t, cloudtest.New(t))
	without.saysGitHub("a server with no App", without.at, `{"factory":"north"}`, http.StatusConflict, "this server has no GitHub App")

	c := newForge(t)
	c.saysGitHub("a factory that is not connected", c.at, `{"factory":"north","repositories":["acme/barn"]}`, http.StatusOK, `{"connected":false,"repositories":[],"named":[{"name":"acme/barn","is":"unreached"}]}`)
	c.founded("south")
	c.ties(c.ann, "north")
	c.ties(c.ann, "south")
	c.confirms("north", "71")
	c.confirms("south", "73")
	const tell = `{"factory":"north"}`
	c.saysGitHub("a factory that is connected", c.at, tell, http.StatusOK, `{"connected":true,"organisation":"acme","repositories":[{"name":"acme/North"}]}`)
	c.saysGitHub("a question about repositories", c.at, `{"factory":"north","repositories":["ACME/north","acme/barn","strangers/vault","strangers/barn","barn","acme/shed"]}`, http.StatusOK,
		`{"connected":true,"organisation":"acme","repositories":[{"name":"acme/North"}],"named":[{"name":"ACME/north","is":"belongs"},{"name":"acme/barn","is":"free"},{"name":"strangers/vault","is":"unreached"},{"name":"strangers/barn","is":"unreached"},{"name":"barn","is":"unreached"},{"name":"acme/shed","is":"elsewhere"}]}`)
	c.saysGitHub("a request that is none", c.at, `{"factory":"north","do":"save"}`, http.StatusBadRequest, "do is none of")

	c.GitHub.Suspends(7, true)
	c.saysGitHub("a factory whose App is suspended", c.at, tell, http.StatusOK, `{"connected":true,"organisation":"acme","suspended":true,"repositories":[{"name":"acme/North"}]}`)
	c.GitHub.Suspends(7, false)
	c.GitHub.Fails(githubtest.Away)
	c.saysGitHub("a question while GitHub is away", c.at, tell, http.StatusBadGateway, "GitHub does not answer now")
	c.GitHub.Fails("")
	c.GitHub.Installs(7, "acme", nil, githubtest.Repository{ID: 72, Name: "acme/barn"})
	c.saysGitHub("a factory that lost a repository", c.at, tell, http.StatusOK, `{"connected":true,"organisation":"acme","repositories":[{"name":"acme/North","lost":true}]}`)
	c.GitHub.Uninstalls(7)
	c.saysGitHub("a factory whose App is uninstalled", c.at, tell, http.StatusOK, `{"connected":true,"organisation":"acme","uninstalled":true,"repositories":[{"name":"acme/North"}]}`)
}

func TestAMachineConnectsAFactoryWithoutAVisitToGitHub(t *testing.T) {
	t.Parallel()
	c := newForge(t)
	c.founded("south")
	c.ties(c.ann, "south")
	c.confirms("south", "73")
	c.leavesGitHub("a request that cannot be done", func() {
		c.saysGitHub("a connection to no organisation", c.at, `{"factory":"north","do":"connect","repositories":["acme/barn"]}`, http.StatusBadRequest, "has to name the organisation")
		c.GitHub.Fails(githubtest.Away)
		c.saysGitHub("a connection while GitHub is away", c.at, `{"factory":"north","do":"connect","organisation":"acme"}`, http.StatusBadGateway, "nothing was changed")
		c.GitHub.Fails("")
	})

	const connect = `{"factory":"north","do":"connect","organisation":"Acme","repositories":["acme/shed","strangers/vault","acme/Barn","acme/barn"]}`
	const connected = `{"connected":true,"organisation":"acme","repositories":[{"name":"acme/barn"}],"named":[{"name":"acme/shed","is":"elsewhere"},{"name":"strangers/vault","is":"unreached"},{"name":"acme/Barn","is":"belongs"},{"name":"acme/barn","is":"belongs"}]}`
	c.saysGitHub("a connection", c.at, connect, http.StatusOK, connected)
	c.leavesGitHub("the same request again", func() { c.saysGitHub("the same request again", c.at, connect, http.StatusOK, connected) })
	c.getsTokenFor(c.at, "north", 72)
	c.getsTokenFor(c.at, "south", 73)
	c.saysGitHub("a repository more", c.at, `{"factory":"north","do":"connect","repositories":["acme/north"]}`, http.StatusOK,
		`{"connected":true,"organisation":"acme","repositories":[{"name":"acme/barn"},{"name":"acme/North"}],"named":[{"name":"acme/north","is":"belongs"}]}`)
	c.getsTokenFor(c.at, "north", 71, 72)

	byMachine := c.entriesOfGitHub()
	c.asksGitHub(c.ann, "north", url.Values{"do": {"disconnect"}})
	c.ties(c.ann, "north")
	c.confirms("north", "71", "72")
	byPage := c.entriesOfGitHub()
	if len(byMachine) != 3 || len(byPage) != 7 || !slices.Equal(slices.Sorted(slices.Values(byMachine)), slices.Sorted(slices.Values(byPage[4:]))) {
		t.Errorf("for a machine the ledger holds %q, and for the page after it %q", byMachine, byPage)
	}
	for i, want := range []string{"acme", "acme/barn", "acme/North"} {
		if !strings.HasPrefix(byMachine[i], "ann ") || !strings.Contains(byMachine[i], want) {
			t.Errorf("the ledger holds %q, which does not say that ann connected %s", byMachine[i], want)
		}
	}
}

func TestAnOrganisationIsFoundByTheNameThatItHasNow(t *testing.T) {
	t.Parallel()
	c := newForge(t)
	c.founded("south")
	c.ties(c.ann, "south")
	c.GitHub.Installs(7, "acme-works", nil, githubtest.Repository{ID: 72, Name: "acme-works/barn"})
	c.GitHub.Installs(9, "acme", nil, githubtest.Repository{ID: 91, Name: "acme/barn"})
	c.leavesGitHub("the name that it had", func() {
		c.saysGitHub("the name that it had", c.at, `{"factory":"north","do":"connect","organisation":"acme","repositories":["acme/barn"]}`, http.StatusConflict, "is connected to an installation of acme,")
	})
	c.saysGitHub("the name that it has", c.at, `{"factory":"north","do":"connect","organisation":"acme-works","repositories":["acme-works/barn"]}`, http.StatusOK,
		`{"connected":true,"organisation":"acme-works","repositories":[{"name":"acme-works/barn"}],"named":[{"name":"acme-works/barn","is":"belongs"}]}`)
	c.leavesGitHub("a second organisation", func() {
		c.saysGitHub("a second organisation", c.at, `{"factory":"north","do":"connect","organisation":"acme"}`, http.StatusConflict, "is connected to acme-works already")
	})
}

func TestAMachineTakesARepositoryOutAndDisconnectsItsFactory(t *testing.T) {
	t.Parallel()
	c := newForge(t)
	c.founded("south")
	c.ties(c.ann, "south")
	c.ties(c.ann, "north")
	c.confirms("north", "71", "72")
	c.leavesGitHub("a removal that cannot be done", func() {
		c.saysGitHub("a repository that it does not have", c.at, `{"factory":"north","do":"remove","repositories":["acme/shed"]}`, http.StatusConflict, "does not belong to this factory")
		c.saysGitHub("two repositories", c.at, `{"factory":"north","do":"remove","repositories":["acme/barn","acme/North"]}`, http.StatusBadRequest, "takes out one repository")
	})
	c.saysGitHub("a removal", c.at, `{"factory":"north","do":"remove","repositories":["acme/Barn"]}`, http.StatusOK,
		`{"connected":true,"organisation":"acme","repositories":[{"name":"acme/North"}],"named":[{"name":"acme/Barn","is":"free"}]}`)
	c.saysGitHub("the other factory", c.at, `{"factory":"south","do":"connect","repositories":["acme/barn"]}`, http.StatusOK,
		`{"connected":true,"organisation":"acme","repositories":[{"name":"acme/barn"}],"named":[{"name":"acme/barn","is":"belongs"}]}`)
	c.GitHub.Fails(githubtest.Away)
	c.saysGitHub("a disconnection while GitHub is away", c.at, `{"factory":"north","do":"disconnect"}`, http.StatusOK, `{"connected":false,"repositories":[]}`)
	c.GitHub.Fails("")
	c.getsNoToken("a factory that is disconnected", c.at, "north", http.StatusConflict, "is not connected to GitHub")
	c.saysGitHub("the repository that it had", c.at, `{"factory":"south","repositories":["acme/North"]}`, http.StatusOK,
		`{"connected":true,"organisation":"acme","repositories":[{"name":"acme/barn"}],"named":[{"name":"acme/North","is":"free"}]}`)
	c.saysGitHub("the other factory", c.at, `{"factory":"south","do":"remove","repositories":["acme/barn"]}`, http.StatusOK,
		`{"connected":true,"organisation":"acme","repositories":[],"named":[{"name":"acme/barn","is":"free"}]}`)

	byMachine := c.entriesOfGitHub()
	c.ties(c.ann, "north")
	c.confirms("north", "71", "72")
	c.confirms("north", "71")
	c.asksGitHub(c.ann, "north", url.Values{"do": {"disconnect"}})
	if all := c.entriesOfGitHub(); len(byMachine) != 5 || len(all) != 10 || !slices.Equal(byMachine, all[5:]) {
		t.Errorf("for a machine the ledger holds %q, and for the page after it %q", byMachine, all)
	}
}

func TestWhoeverDoesNotManageAFactoryChangesNothingOfItAtGitHub(t *testing.T) {
	t.Parallel()
	c := newForge(t)
	c.founded("south")
	c.ties(c.ann, "south")
	c.confirms("south", "73")
	signs := func(name, role string) client.SignIn { return signedIn(t, c.server, c.hub, c.member(name, role)) }
	seer, asker, mo := signs("bo", "seer"), signs("al", "asker"), signs("mo", "manager")
	c.leavesGitHub("who may not", func() {
		for _, ask := range []string{`{"factory":%q}`, `{"factory":%q,"do":"connect","organisation":"acme","repositories":["acme/barn"]}`, `{"factory":%q,"do":"remove","repositories":["acme/shed"]}`, `{"factory":%q,"do":"disconnect"}`} {
			c.saysGitHub("a seer with "+ask, seer, fmt.Sprintf(ask, "north"), http.StatusForbidden, "bo has not got the right manage in the factory north")
			c.saysGitHub("an asker with "+ask, asker, fmt.Sprintf(ask, "north"), http.StatusNotFound, "no such factory has joined")
			c.saysGitHub("a stranger with "+ask, mo, fmt.Sprintf(ask, "south"), http.StatusNotFound, "no such factory has joined")
		}
		for _, organisation := range []string{"acme", "nobodys"} {
			c.saysGitHub("who manages no factory of "+organisation, mo, fmt.Sprintf(`{"factory":"north","do":"connect","organisation":%q,"repositories":["acme/barn"]}`, organisation), http.StatusConflict,
				`{"fault":"no factory that mo manages, and that this sign-in reaches, is connected to an installation of `+organisation+`, and nothing was changed. A person connects one at GitHub first, on the page GitHub of a factory"}`)
		}
	})
}

func TestASignInForOneFactoryOrForWorkOnlyReachesNoFurtherAtGitHub(t *testing.T) {
	t.Parallel()
	c := newForge(t)
	c.founded("south")
	c.ties(c.ann, "south")
	person := c.maker()
	person.works = false
	keyed := func(name, factory string) client.SignIn {
		key, _ := person.key(name, factory)
		return person.signIn(key)
	}
	south, north, worker, device, left := keyed("of-south", "south"), keyed("of-north", "north"), c.worker("works", "north"), c.asDevice(), signedIn(t, c.server, c.hub, c.ann)
	const connect = `{"factory":"north","do":"connect","organisation":"acme","repositories":["acme/barn"]}`
	changes := []string{connect, `{"factory":"north","do":"remove","repositories":["acme/barn"]}`, `{"factory":"north","do":"disconnect"}`}
	c.leavesGitHub("a key for one factory", func() {
		c.saysGitHub("a key for north", north, connect, http.StatusConflict, "that this sign-in reaches")
		for _, ask := range append(changes, `{"factory":"north"}`) {
			c.saysGitHub("a key for south with "+ask, south, ask, http.StatusForbidden, "for the factory south only")
		}
	})
	const barn = `{"connected":true,"organisation":"acme","repositories":[{"name":"acme/barn"}]`
	c.saysGitHub("a person", c.at, connect, http.StatusOK, barn+`,"named":[{"name":"acme/barn","is":"belongs"}]}`)
	c.leavesGitHub("a sign-in for work", func() {
		for what, at := range map[string]client.SignIn{"a key for work": worker, "a sign-in as a device": device} {
			c.saysGitHub(what, at, `{"factory":"north"}`, http.StatusOK, barn+"}")
			for _, ask := range changes {
				c.saysGitHub(what+" with "+ask, at, ask, http.StatusForbidden, "for work only")
			}
		}
	})
	c.saysGitHub("a key for north, once it is connected", north, `{"factory":"north","do":"connect","repositories":["acme/shed"]}`, http.StatusOK,
		`{"connected":true,"organisation":"acme","repositories":[{"name":"acme/barn"},{"name":"acme/shed"}],"named":[{"name":"acme/shed","is":"belongs"}]}`)

	if _, err := c.at.Beat(t.Context(), "north", cloud.Beat{}); err != nil {
		t.Fatal(err)
	}
	if _, err := left.Join(t.Context(), "north", c.north.kept[0], ""); err != nil {
		t.Fatal(err)
	}
	hosts, err := left.Hosts(t.Context(), "north")
	i := slices.IndexFunc(hosts, func(h cloud.Host) bool { return h.This })
	if err != nil || i < 0 {
		t.Fatalf("the machine is not in %+v: %v", hosts, err)
	}
	cloudtest.Exec(t, c.Owner, fmt.Sprintf("UPDATE cloud.hosts SET removed = clock_timestamp() WHERE host = %d", hosts[i].ID))
	c.leavesGitHub("a machine that is gone", func() {
		c.saysGitHub("a machine that was removed", left, changes[2], http.StatusNotFound, "this machine was removed from this factory")
		if status, _, body := sent(t, http.MethodPost, c.server+cloud.RevokePath, "", "Authorization", "Bearer "+north.Token); status != http.StatusNoContent {
			t.Fatalf("the machine is not signed out: %d %s", status, body)
		}
		c.saysGitHub("a machine that signed out", north, changes[2], http.StatusUnauthorized, "not signed in")
	})
}
