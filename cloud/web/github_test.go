package web_test

import (
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/cloud/githubtest"
	"github.com/orbelle/satelle/v2/internal/browsertest"
)

const (
	githubAt = "/f/north/github"
	choose   = "Choose an installation at GitHub"
	noTie    = "None belongs to the factory yet"
)

func newForge(t *testing.T) *club {
	t.Helper()
	s := cloudtest.New(t)
	s.GitHub = githubtest.New(t)
	c := newClub(t, s)
	s.GitHub.Installs(7, "acme", []string{"mo-at-github"}, githubtest.Repository{ID: 71, Name: "acme/North"}, githubtest.Repository{ID: 72, Name: "acme/barn"}, githubtest.Repository{ID: 73, Name: "acme/shed"})
	s.GitHub.Installs(8, "strangers", []string{"zed-at-github"}, githubtest.Repository{ID: 81, Name: "strangers/vault"})
	s.GitHub.SignsIn("mo-at-github")
	return c
}

func (c *club) opensGitHub(b *browsertest.Browser, factory string) *browsertest.Page {
	c.t.Helper()
	return b.Open(c.server + "/f/" + factory + "/github")
}

func (c *club) choosing(b *browsertest.Browser, factory string) string {
	c.t.Helper()
	page := c.opensGitHub(b, factory)
	link, there := page.Link(choose)
	if !there {
		c.t.Fatalf("the page offers no choice: %d\n%s", page.Status, page.Body)
	}
	return link.String()
}

func (c *club) chooses(b *browsertest.Browser, factory string) *browsertest.Page {
	c.t.Helper()
	return b.Follow(b.Open(c.choosing(b, factory)))
}

func (c *club) asksGitHub(b *browsertest.Browser, factory string, values url.Values) *browsertest.Page {
	c.t.Helper()
	page := b.Open(c.server + "/settings")
	values.Set("form", page.Field("form"))
	return b.Follow(b.Post(page, "/f/"+factory+"/github", values))
}

func (c *club) ties(b *browsertest.Browser, factory string) {
	c.t.Helper()
	page := c.chooses(b, factory)
	if done := b.Follow(b.Submit(page, "/f/"+factory+"/github", url.Values{"do": {"connect"}})); done.Status != http.StatusOK || !strings.Contains(done.Body, noTie) {
		c.t.Fatalf("%s is not connected: %d\n%s", factory, done.Status, done.Body)
	}
}

func saves(repositories ...string) url.Values {
	return url.Values{"do": {"save"}, "repository": repositories}
}

var ticked = regexp.MustCompile(`name="repository" value="(\d+)" checked`)

func tickedOn(page *browsertest.Page) (ids []string) {
	for _, m := range ticked.FindAllStringSubmatch(page.Body, -1) {
		ids = append(ids, m[1])
	}
	return ids
}

func (c *club) refusesGitHub(what string, page *browsertest.Page, status int, says string) {
	c.t.Helper()
	if page.Status != status || !strings.Contains(page.Body, says) {
		c.t.Errorf("%s is answered %d, and not %d with %q:\n%s", what, page.Status, status, says, page.Body)
	}
}

func TestWhoeverManagesConnectsAnInstallationAndConfirmsItsRepositories(t *testing.T) {
	t.Parallel()
	without := newClub(t, cloudtest.New(t))
	for _, path := range []string{githubAt, cloud.GitHubConnectedPath} {
		if page := without.ann.Open(without.server + path); page.Status != http.StatusNotFound {
			t.Errorf("a server with no App answers %s with %d", path, page.Status)
		}
	}
	if page := without.ann.Open(without.server + "/f/north/members"); strings.Contains(page.Body, "/github\"") {
		t.Error("a server with no App names GitHub on Members")
	}

	c := newForge(t)
	seen := ""
	reads := func(page *browsertest.Page) *browsertest.Page {
		seen += page.Body
		return page
	}
	seer, mo := c.member("bo", "seer"), c.member("mo", "manager")
	c.sameAsNone(seer, "seer", githubAt)
	c.refusesGitHub("a change by who does not manage", c.asksGitHub(seer, "north", url.Values{"do": {"disconnect"}}), http.StatusNotFound, "")
	if link, there := reads(c.ann.Open(c.server + "/f/north/members")).Link("GitHub"); !there || link.Path != githubAt {
		t.Errorf("Members leads to %v", link)
	}
	if link, there := reads(c.opensGitHub(mo, "north")).Link("Install the App at GitHub"); !there || link.Path != "/apps/"+githubtest.Slug+"/installations/new" {
		t.Errorf("the page leads to %v to install the App", link)
	}
	c.GitHub.SignsIn("nobody-at-github")
	c.refusesGitHub("who reaches no installation", c.chooses(mo, "north"), http.StatusOK, "You reach no installation")
	c.GitHub.SignsIn("mo-at-github")
	offered := reads(c.chooses(mo, "north"))
	if !strings.Contains(offered.Body, "acme") || strings.Contains(offered.Body, "strangers") {
		t.Errorf("mo is offered %s", offered.Body)
	}
	if page := reads(mo.Follow(mo.Submit(offered, githubAt, url.Values{"do": {"connect"}}))); !strings.Contains(page.Body, noTie) || !slices.Equal(tickedOn(page), []string{"71"}) {
		t.Fatalf("after it is connected %q are ticked: %d\n%s", tickedOn(page), page.Status, page.Body)
	}
	if page := reads(c.asksGitHub(mo, "north", saves("71", "72"))); strings.Contains(page.Body, noTie) || !slices.Equal(tickedOn(page), []string{"72", "71"}) {
		t.Errorf("after the save %q are ticked: %d\n%s", tickedOn(page), page.Status, page.Body)
	}

	c.founded("south")
	c.ties(c.ann, "south")
	c.refusesGitHub("a repository of the other factory", c.asksGitHub(c.ann, "south", saves("72", "73")), http.StatusConflict, "belongs to another factory")
	if page := reads(c.opensGitHub(c.ann, "south")); !strings.Contains(page.Body, noTie) || !strings.Contains(page.Body, "belongs to another factory") || strings.Contains(page.Body, "of north") {
		t.Errorf("after the refusal the page of south says %s", page.Body)
	}
	c.refusesGitHub("a repository outside the installation", c.asksGitHub(mo, "north", saves("71", "81")), http.StatusConflict, "does not reach one of these")

	const gone, paused, away = "The App was uninstalled at GitHub", "The App is suspended at GitHub", "GitHub does not answer now"
	stands := func(want string) {
		t.Helper()
		page := reads(c.opensGitHub(mo, "north"))
		for _, says := range []string{gone, paused, away} {
			if strings.Contains(page.Body, says) != (says == want) {
				t.Errorf("when it should say %q the page is\n%s", want, page.Body)
			}
		}
		if !strings.Contains(page.Body, "acme/barn") {
			t.Errorf("when it says %q the page does not name what is connected", want)
		}
	}
	stands("")
	c.GitHub.Suspends(7, true)
	stands(paused)
	c.refusesGitHub("a save while the App is suspended", c.asksGitHub(mo, "north", saves("71")), http.StatusConflict, "nothing was saved")
	c.GitHub.Suspends(7, false)
	stands("")
	c.GitHub.Fails(githubtest.Away)
	stands(away)
	c.refusesGitHub("a save while GitHub is away", c.asksGitHub(mo, "north", saves("71")), http.StatusBadGateway, "nothing was saved")
	c.GitHub.Fails("")
	stands("")
	if page := reads(c.asksGitHub(c.ann, "north", saves("71", "73"))); !slices.Equal(tickedOn(page), []string{"71", "73"}) {
		t.Errorf("after another choice %q are ticked", tickedOn(page))
	}
	if page := c.asksGitHub(c.ann, "south", saves("72")); !slices.Equal(tickedOn(page), []string{"72"}) {
		t.Errorf("a repository that north gave up is not free: %d\n%s", page.Status, page.Body)
	}
	c.GitHub.Uninstalls(7)
	if page := reads(c.opensGitHub(mo, "north")); !strings.Contains(page.Body, gone) || !strings.Contains(page.Body, "acme/shed") {
		t.Errorf("once the App is uninstalled the page says %s", page.Body)
	}
	if page := reads(c.asksGitHub(mo, "north", url.Values{"do": {"disconnect"}})); !strings.Contains(page.Body, choose) || strings.Contains(page.Body, "acme") {
		t.Errorf("after it is disconnected the page says %d\n%s", page.Status, page.Body)
	}
	c.GitHub.Installs(9, "acme", []string{"mo-at-github"}, githubtest.Repository{ID: 71, Name: "acme/North"})
	c.asksGitHub(c.ann, "south", url.Values{"do": {"disconnect"}})
	c.ties(c.ann, "south")
	if page := c.asksGitHub(c.ann, "south", saves("71")); !slices.Equal(tickedOn(page), []string{"71"}) {
		t.Errorf("a repository of a factory that disconnected is not free: %d\n%s", page.Status, page.Body)
	}

	c.carriesOut()
	var changes []string
	for _, e := range c.north.kept {
		if e.Operation == cloud.OpGitHub {
			changes = append(changes, e.Actor+" "+e.Evidence)
		}
		seen += e.Evidence
	}
	wants := [][]string{{"mo", "connected", "acme"}, {"mo", "added", "acme/North, acme/barn"}, {"ann", "added", "acme/shed"}, {"ann", "removed", "acme/barn"}, {"mo", "disconnected", "acme: acme/North, acme/shed"}}
	if len(changes) != len(wants) {
		t.Fatalf("the ledger holds the changes %q", changes)
	}
	for i, want := range wants {
		for _, word := range want {
			if !strings.Contains(changes[i], word) {
				t.Errorf("the ledger holds %q, which does not say %s", changes[i], word)
			}
		}
	}
	for _, secret := range c.GitHub.Secrets() {
		if strings.Contains(seen+c.Log.String(), secret) {
			t.Errorf("the secret %s is on a page, in the ledger or in the log", secret)
		}
	}
}

func TestAnInstallationIsConnectedOnlyByWhoeverReachesItAndBeganInThatBrowser(t *testing.T) {
	t.Parallel()
	c := newForge(t)
	c.founded("south")
	mo := c.member("mo", "manager")
	const elsewhere, unnamed = "not started in this browser", "has not named this installation"
	connect := func(id string) url.Values { return url.Values{"do": {"connect"}, "installation": {id}} }

	c.refusesGitHub("a connection that another person began", c.ann.Follow(c.ann.Open(c.choosing(mo, "north"))), http.StatusBadRequest, elsewhere)
	other := c.SignIn(c.server, cloudtest.Ann)
	c.refusesGitHub("a connection that began in another browser", other.Follow(other.Open(c.choosing(c.ann, "north"))), http.StatusBadRequest, elsewhere)
	at, err := url.Parse(c.choosing(c.ann, "north"))
	if err != nil {
		t.Fatal(err)
	}
	south, err := url.Parse(c.choosing(c.ann, "south"))
	if err != nil {
		t.Fatal(err)
	}
	of, _, _ := strings.Cut(south.Query().Get("state"), ".")
	_, proof, _ := strings.Cut(at.Query().Get("state"), ".")
	back := c.server + cloud.GitHubConnectedPath
	forged := url.Values{"state": {of + "." + proof}, "code": {c.GitHub.Code(back)}}
	c.refusesGitHub("the proof of another factory", c.ann.Open(back+"?"+forged.Encode()), http.StatusBadRequest, elsewhere)
	c.refusesGitHub("only the number of an installation", c.ann.Open(back+"?installation_id=7&setup_action=install"), http.StatusBadRequest, elsewhere)
	numbered := url.Values{"state": {at.Query().Get("state")}, "installation_id": {"8"}}
	c.refusesGitHub("a number and no code", c.ann.Open(back+"?"+numbered.Encode()), http.StatusBadRequest, "nothing was changed")
	c.refusesGitHub("a number that GitHub never named", c.asksGitHub(c.ann, "north", connect("7")), http.StatusConflict, unnamed)

	numbered.Set("code", c.GitHub.Code(back))
	if page := c.ann.Follow(c.ann.Open(back + "?" + numbered.Encode())); !strings.Contains(page.Body, "acme") || strings.Contains(page.Body, "strangers") {
		t.Errorf("with a number in the address ann is offered %d\n%s", page.Status, page.Body)
	}
	c.refusesGitHub("an installation that the person does not reach", c.asksGitHub(c.ann, "north", connect("8")), http.StatusConflict, unnamed)
	c.refusesGitHub("what was offered to another browser", c.asksGitHub(other, "north", connect("7")), http.StatusConflict, unnamed)
	c.refusesGitHub("what was offered to another person", c.asksGitHub(mo, "north", connect("7")), http.StatusConflict, unnamed)
	c.refusesGitHub("what was offered for another factory", c.asksGitHub(c.ann, "south", connect("7")), http.StatusConflict, unnamed)

	c.chooses(mo, "north")
	c.gives(url.Values{"do": {"role"}, "name": {"mo"}, "role": {"seer"}})
	c.refusesGitHub("who no longer manages", c.asksGitHub(mo, "north", connect("7")), http.StatusNotFound, "")
	conn, err := pgx.Connect(t.Context(), c.Owner)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(t.Context())
	rows := func(table string) (text string) {
		t.Helper()
		if err := conn.QueryRow(t.Context(), "SELECT coalesce(string_agg(to_jsonb(r)::text, ' '), '') FROM cloud."+table+" r").Scan(&text); err != nil {
			t.Fatal(err)
		}
		return text
	}
	if held := rows("github"); held != "" {
		t.Errorf("a refused try connected %s", held)
	}
	offers := rows("github_offers")
	if page := c.asksGitHub(c.ann, "north", connect("7")); !strings.Contains(page.Body, noTie) {
		t.Fatalf("whoever reaches it does not connect it: %d\n%s", page.Status, page.Body)
	}
	c.asksGitHub(c.ann, "north", saves("71"))
	held := offers + rows("github") + rows("github_repositories") + rows("github_offers") + rows("acts")
	if !strings.Contains(offers, "acme") || !strings.Contains(held, "acme/North") {
		t.Errorf("the tables hold %s", held)
	}
	for _, secret := range c.GitHub.Secrets() {
		if strings.Contains(held, secret) {
			t.Errorf("the database holds %s", secret)
		}
	}
}
