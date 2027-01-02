package web_test

import (
	"encoding/hex"
	"maps"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/client"
	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/cloud/githubtest"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/internal/browsertest"
)

const (
	githubAt = "/f/north/github"
	choose   = "Connect at GitHub"
	install  = "Install the App at GitHub"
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
	if done := c.chooses(b, factory); done.Status != http.StatusOK || !strings.Contains(done.Body, ">Disconnect<") {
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
	if link, there := reads(c.opensGitHub(mo, "north")).Link(install); !there || link.Path != "/apps/"+githubtest.Slug+"/installations/new" {
		t.Errorf("the page leads to %v to install the App", link)
	}
	c.GitHub.SignsIn("nobody-at-github")
	c.refusesGitHub("who reaches no installation", c.chooses(mo, "north"), http.StatusOK, "You reach no installation")
	c.GitHub.SignsIn("mo-at-github")
	if page := reads(c.chooses(mo, "north")); !strings.Contains(page.Body, "<h2>acme</h2>") || strings.Contains(page.Body, "strangers") || strings.Contains(page.Body, noTie) || !slices.Equal(tickedOn(page), []string{"71"}) {
		t.Fatalf("after mo comes back from GitHub %q are ticked: %d\n%s", tickedOn(page), page.Status, page.Body)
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
	wants := [][]string{{"mo", "connected", "acme"}, {"mo", "added", "acme/North"}, {"mo", "added", "acme/barn"}, {"ann", "added", "acme/shed"}, {"ann", "removed", "acme/barn"}, {"mo", "disconnected", "acme: acme/North, acme/shed"}}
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
	c.GitHub.ComesBack(back, 7)
	begun, there := c.opensGitHub(c.ann, "north").Link(install)
	if !there {
		t.Fatal("the page does not lead to the installation")
	}
	c.refusesGitHub("an installation that began in another browser", other.Follow(other.Open(begun.String())), http.StatusBadRequest, elsewhere)
	numbered := url.Values{"state": {at.Query().Get("state")}, "installation_id": {"8"}}
	c.refusesGitHub("a number and no code", c.ann.Open(back+"?"+numbered.Encode()), http.StatusBadRequest, "nothing was changed")
	c.refusesGitHub("a number that GitHub never named", c.asksGitHub(c.ann, "north", connect("7")), http.StatusConflict, unnamed)

	numbered.Set("code", c.GitHub.Code(back))
	if page := c.ann.Follow(c.ann.Open(back + "?" + numbered.Encode())); strings.Contains(page.Body, ">Disconnect<") || !strings.Contains(page.Body, "acme") || strings.Contains(page.Body, "strangers") {
		t.Errorf("with a number in the address ann is offered %d\n%s", page.Status, page.Body)
	}
	c.refusesGitHub("an installation that the person does not reach", c.asksGitHub(c.ann, "north", connect("8")), http.StatusConflict, unnamed)
	c.refusesGitHub("what was offered to another browser", c.asksGitHub(other, "north", connect("7")), http.StatusConflict, unnamed)
	c.refusesGitHub("what was offered to another person", c.asksGitHub(mo, "north", connect("7")), http.StatusConflict, unnamed)
	c.refusesGitHub("what was offered for another factory", c.asksGitHub(c.ann, "south", connect("7")), http.StatusConflict, unnamed)

	begins, err := url.Parse(c.choosing(mo, "north"))
	if err != nil {
		t.Fatal(err)
	}
	returns := func(installation string) *browsertest.Page {
		return mo.Follow(mo.Open(back + "?" + url.Values{"state": {begins.Query().Get("state")}, "installation_id": {installation}, "code": {c.GitHub.Code(back)}}.Encode()))
	}
	if page := returns("8"); !strings.Contains(page.Body, `aria-label="Connect acme"`) {
		t.Fatalf("mo is not offered what they reach: %d\n%s", page.Status, page.Body)
	}
	c.gives(url.Values{"do": {"role"}, "name": {"mo"}, "role": {"seer"}})
	c.refusesGitHub("who no longer manages", c.asksGitHub(mo, "north", connect("7")), http.StatusNotFound, "")
	c.refusesGitHub("who no longer manages and comes back from GitHub", returns("7"), http.StatusNotFound, "")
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
	if page := c.asksGitHub(c.ann, "north", connect("7")); !slices.Equal(tickedOn(page), []string{"71"}) {
		t.Fatalf("whoever reaches it does not connect it: %d\n%s", page.Status, page.Body)
	}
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

func TestOneVisitToGitHubConnectsAFactoryWithTheRepositoriesThatItNames(t *testing.T) {
	t.Parallel()
	c := newForge(t)
	c.GitHub.Installs(9, "abbey", []string{"mo-at-github"}, githubtest.Repository{ID: 91, Name: "abbey/north"})
	c.GitHub.ComesBack(c.server+cloud.GitHubConnectedPath, 7)
	page := c.ann.Follow(c.ann.Click(c.opensGitHub(c.ann, "north"), install))
	if page.Status != http.StatusOK || !strings.Contains(page.Body, "<h2>acme</h2>") || strings.Contains(page.Body, noTie) || !slices.Equal(tickedOn(page), []string{"71"}) {
		t.Errorf("after the installation %q are ticked: %d at %s\n%s", tickedOn(page), page.Status, page.URL, page.Body)
	}
}

func TestWhoeverReachesSeveralInstallationsConnectsOneOfThemWithoutAnotherVisit(t *testing.T) {
	t.Parallel()
	c := newForge(t)
	c.GitHub.Installs(9, "abbey", []string{"mo-at-github"}, githubtest.Repository{ID: 91, Name: "abbey/north"})
	var offered *browsertest.Page
	c.leavesGitHub("a return with several installations", func() { offered = c.chooses(c.ann, "north") })
	for _, want := range []string{`aria-label="Connect abbey"`, `aria-label="Connect acme"`} {
		if !strings.Contains(offered.Body, want) {
			t.Errorf("the page does not offer %s:\n%s", want, offered.Body)
		}
	}
	page := c.ann.Follow(c.ann.Submit(offered, githubAt, url.Values{"do": {"connect"}, "installation": {"7"}}))
	if !strings.Contains(page.Body, "<h2>acme</h2>") || strings.Contains(page.Body, noTie) || !slices.Equal(tickedOn(page), []string{"71"}) {
		t.Errorf("after Connect %q are ticked: %d\n%s", tickedOn(page), page.Status, page.Body)
	}
}

func TestAConnectionTakesTheRepositoriesThatThePageTicks(t *testing.T) {
	t.Parallel()
	c := newForge(t)
	c.GitHub.Installs(7, "acme", []string{"mo-at-github"}, githubtest.Repository{ID: 71, Name: "acme/home"}, githubtest.Repository{ID: 72, Name: "acme/Barn"}, githubtest.Repository{ID: 73, Name: "acme/shed"}, githubtest.Repository{ID: 74, Name: "acme/other"})
	c.GitHub.Installs(9, "guests", []string{"mo-at-github"})
	connect := url.Values{"do": {"connect"}, "installation": {"7"}}
	c.chooses(c.ann, "north")
	c.asksGitHub(c.ann, "north", connect)
	c.confirms("north", "73")
	for name, homes := range map[string]func(set *engine.Set){
		"abbey": func(set *engine.Set) { set.Own = []string{"home"} },
		"crypt": func(set *engine.Set) { set.Applies.Repository = "home" },
	} {
		set, err := engine.Load("../pages/testdata/factory")
		if err != nil {
			t.Fatal(err)
		}
		everyPage(set)
		set.Repositories = []string{name, "barn", "shed"}
		homes(set)
		c.founded(name).applies(set)
		c.chooses(c.ann, name)
		c.GitHub.Fails(githubtest.Away)
		c.asksGitHub(c.ann, name, connect)
		c.GitHub.Fails("")
		page := c.opensGitHub(c.ann, name)
		ticked := tickedOn(page)
		if !strings.Contains(page.Body, noTie) || !slices.Equal(ticked, []string{"72", "71"}) {
			t.Fatalf("before the first save of %s %q are ticked: %d\n%s", name, ticked, page.Status, page.Body)
		}
		c.asksGitHub(c.ann, name, url.Values{"do": {"disconnect"}})
		c.chooses(c.ann, name)
		if page = c.asksGitHub(c.ann, name, connect); strings.Contains(page.Body, noTie) || !slices.Equal(tickedOn(page), ticked) {
			t.Errorf("the connection gives %s %q, and the page ticked %q: %d\n%s", name, tickedOn(page), ticked, page.Status, page.Body)
		}
		c.asksGitHub(c.ann, name, url.Values{"do": {"disconnect"}})
	}
	if page := c.opensGitHub(c.ann, "north"); !slices.Equal(tickedOn(page), []string{"73"}) {
		t.Errorf("the other factory has %q left", tickedOn(page))
	}
}

func TestAnInstallationThatWaitsForAnOwnerConnectsNothing(t *testing.T) {
	t.Parallel()
	c := newForge(t)
	c.GitHub.ComesBack(c.server+cloud.GitHubConnectedPath, 0)
	c.leavesGitHub("an installation that waits", func() {
		page := c.ann.Follow(c.ann.Click(c.opensGitHub(c.ann, "north"), install))
		if page.Status != http.StatusOK || !strings.Contains(page.Body, "waits for whoever owns the organisation") {
			t.Errorf("the page does not say that the installation waits: %d at %s\n%s", page.Status, page.URL, page.Body)
		}
	})
}

func (c *club) maker() maker {
	return maker{t: c.t, server: c.server, browser: c.ann, at: c.at, works: true}
}

func (c *club) worker(name, factory string) client.SignIn {
	c.t.Helper()
	key, _ := c.maker().key(name, factory)
	return c.maker().signIn(key)
}

func (c *club) confirms(factory string, repositories ...string) {
	c.t.Helper()
	if page := c.asksGitHub(c.ann, factory, saves(repositories...)); page.Status != http.StatusOK || strings.Contains(page.Body, noTie) {
		c.t.Fatalf("the repositories of %s are not saved: %d\n%s", factory, page.Status, page.Body)
	}
}

func (c *club) gitTokens() (all []string) {
	if c.GitHub == nil {
		return nil
	}
	for _, secret := range c.GitHub.Secrets() {
		if _, permissions, _ := c.GitHub.Given(secret); permissions["contents"] != "" {
			all = append(all, secret)
		}
	}
	return all
}

func (c *club) getsTokenFor(at client.SignIn, factory string, want ...int64) {
	c.t.Helper()
	c.getsTokenWith(at, factory, map[string]string{"contents": "write", "pull_requests": "write", "statuses": "write", "metadata": "read"}, want...)
}

func (c *club) getsTokenWith(at client.SignIn, factory string, rights map[string]string, want ...int64) {
	c.t.Helper()
	given, err := at.GitToken(c.t.Context(), factory)
	if err != nil {
		c.t.Fatalf("a machine of %s gets no token: %v", factory, err)
	}
	repositories, permissions, ends := c.GitHub.Given(given.Token)
	slices.Sort(repositories)
	if !slices.Equal(repositories, want) || !maps.Equal(permissions, rights) {
		c.t.Errorf("the token of %s is for %v with %v, and not for %v with %v", factory, repositories, permissions, want, rights)
	}
	if !given.Ends.Equal(ends) || ends.IsZero() {
		c.t.Errorf("the answer says that the token ends at %v, and GitHub ends it at %v", given.Ends, ends)
	}
	if "http://"+given.Host != c.GitHub.URL {
		c.t.Errorf("the answer says that the token is for the host %q, and GitHub is at %s", given.Host, c.GitHub.URL)
	}
}

func (c *club) getsNoToken(what string, at client.SignIn, factory string, status int, says string) (answer string) {
	c.t.Helper()
	before := len(c.gitTokens())
	given, err := at.GitToken(c.t.Context(), factory)
	if client.Status(err) != status || !strings.Contains(err.Error(), says) || given.Token != "" {
		c.t.Fatalf("%s is answered %v, and not %d with %q", what, err, status, says)
	}
	if len(c.gitTokens()) != before {
		c.t.Errorf("for %s GitHub gave a token", what)
	}
	return err.Error()
}

func TestAMachineThatWorksForAFactoryGetsATokenThatWritesOnlyToItsRepositories(t *testing.T) {
	t.Parallel()
	c := newForge(t)
	c.founded("south")
	c.ties(c.ann, "north")
	c.asksGitHub(c.ann, "north", saves())
	c.getsNoToken("a factory with no repository yet", c.at, "north", http.StatusConflict, "no repository")
	c.confirms("north", "71", "72")
	c.ties(c.ann, "south")
	c.confirms("south", "73")
	worker := c.worker("remotes", "north")
	c.getsTokenFor(c.at, "north", 71, 72)
	c.getsTokenFor(worker, "north", 71, 72)
	c.getsTokenFor(c.at, "south", 73)
	c.confirms("north", "71")
	c.getsTokenFor(worker, "north", 71)
	c.confirms("north", "71", "72")
	c.GitHub.Installs(7, "acme", []string{"mo-at-github"}, githubtest.Repository{ID: 72, Name: "acme/barn"}, githubtest.Repository{ID: 73, Name: "acme/shed"})
	c.getsTokenFor(worker, "north", 72)
	c.GitHub.Installs(7, "acme", []string{"mo-at-github"}, githubtest.Repository{ID: 73, Name: "acme/shed"})
	c.getsNoToken("a factory whose repositories are all lost", worker, "north", http.StatusConflict, "no repository")
}

func TestAMachineGetsATokenWithTheRightsThatTheInstallationHasAccepted(t *testing.T) {
	t.Parallel()
	c := newForge(t)
	c.ties(c.ann, "north")
	c.confirms("north", "71", "72")
	for _, one := range []struct {
		accepted []string
		rights   map[string]string
	}{
		{[]string{"contents", "pull_requests", "statuses"}, map[string]string{"contents": "write", "pull_requests": "write", "statuses": "write", "metadata": "read"}},
		{[]string{"contents", "statuses"}, map[string]string{"contents": "write", "statuses": "write", "metadata": "read"}},
		{[]string{"contents", "pull_requests"}, map[string]string{"contents": "write", "pull_requests": "write", "metadata": "read"}},
		{[]string{"contents"}, map[string]string{"contents": "write", "metadata": "read"}},
		{[]string{"contents", "pull_requests", "statuses", "actions"}, map[string]string{"contents": "write", "pull_requests": "write", "statuses": "write", "actions": "write", "metadata": "read"}},
		{[]string{"contents", "actions"}, map[string]string{"contents": "write", "actions": "write", "metadata": "read"}},
		{[]string{"contents", "pull_requests", "statuses", "actions", "workflows"}, map[string]string{"contents": "write", "pull_requests": "write", "statuses": "write", "actions": "write", "metadata": "read"}},
	} {
		c.GitHub.Accepts(7, one.accepted...)
		c.getsTokenWith(c.at, "north", one.rights, 71, 72)
	}
	c.GitHub.Accepts(7, "pull_requests", "statuses")
	c.getsNoToken("a factory whose installation has not accepted contents", c.at, "north", http.StatusBadGateway, "GitHub gave no token")
}

func TestAMachineWhoseSignInEndedOrIsForAnotherFactoryGetsNoGitToken(t *testing.T) {
	t.Parallel()
	c := newForge(t)
	c.founded("south")
	c.ties(c.ann, "north")
	c.confirms("north", "71")
	revoked, expired, left, other := c.worker("revoked", "north"), c.worker("expired", "north"), signedIn(t, c.server, c.hub, c.ann), c.worker("other", "south")
	for _, at := range []client.SignIn{revoked, expired, left} {
		c.getsTokenFor(at, "north", 71)
	}
	if err := c.at.RevokeKey(t.Context(), "revoked"); err != nil {
		t.Fatal(err)
	}
	cloudtest.Exec(t, c.Owner, "UPDATE cloud.credentials SET expires = clock_timestamp() WHERE key = (SELECT id FROM cloud.keys WHERE name = 'expired')")
	if status, _, body := sent(t, http.MethodPost, c.server+cloud.RevokePath, "", "Authorization", "Bearer "+left.Token); status != http.StatusNoContent {
		t.Fatalf("the machine is not signed out: %d %s", status, body)
	}
	nobody := c.at
	nobody.Token = ""
	for what, at := range map[string]client.SignIn{"no sign-in": nobody, "a sign-in whose key was revoked": revoked, "a sign-in that ended": expired, "a machine that signed out": left} {
		c.getsNoToken(what, at, "north", http.StatusUnauthorized, "")
	}
	c.getsNoToken("a machine of another factory", other, "north", http.StatusForbidden, "for the factory south only")
	c.getsNoToken("a factory that is not there", c.at, "nothing", http.StatusNotFound, "no such factory")
	c.getsTokenFor(c.at, "north", 71)
}

func TestTheAnswerToAMachineSaysWhyAFactoryHasNoGitToken(t *testing.T) {
	t.Parallel()
	const noApp, untied, gone, paused, away, refused = "this server has no GitHub App", "its page GitHub connects it", "was uninstalled at GitHub", "is suspended at GitHub", "GitHub does not answer now", "GitHub gave no token"
	says := func(c *club, status int, want string) {
		t.Helper()
		answer := c.getsNoToken("a factory of which it should say "+want, c.at, "north", status, want)
		for _, cause := range []string{noApp, untied, gone, paused, away, refused} {
			if cause != want && strings.Contains(answer, cause) {
				t.Errorf("when it should say only %q it says %q", want, answer)
			}
		}
	}
	says(newClub(t, cloudtest.New(t)), http.StatusConflict, noApp)

	c := newForge(t)
	says(c, http.StatusConflict, untied)
	c.ties(c.ann, "north")
	c.confirms("north", "71")
	c.GitHub.Suspends(7, true)
	says(c, http.StatusConflict, paused)
	c.GitHub.Suspends(7, false)
	c.getsTokenFor(c.at, "north", 71)
	for _, how := range []string{githubtest.Away, githubtest.Garbled} {
		c.GitHub.Fails(how)
		says(c, http.StatusBadGateway, away)
	}
	c.GitHub.Fails("")
	c.GitHub.Accepts(7, "pull_requests", "statuses")
	says(c, http.StatusBadGateway, refused)
	if !strings.Contains(c.Log.String(), "with status 422") {
		t.Errorf("the log does not say what GitHub answered:\n%s", c.Log.String())
	}
	c.GitHub.Accepts(7, "contents", "pull_requests", "statuses")
	c.getsTokenFor(c.at, "north", 71)
	c.GitHub.Uninstalls(7)
	says(c, http.StatusConflict, gone)
}

func (c *club) tables() map[string]string {
	c.t.Helper()
	conn, err := pgx.Connect(c.t.Context(), c.Owner)
	if err != nil {
		c.t.Fatal(err)
	}
	defer conn.Close(c.t.Context())
	rows, err := conn.Query(c.t.Context(), "SELECT tablename::text FROM pg_tables WHERE schemaname = 'cloud'")
	if err != nil {
		c.t.Fatal(err)
	}
	tables, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		c.t.Fatal(err)
	}
	all := map[string]string{}
	for _, table := range tables {
		var text string
		if err := conn.QueryRow(c.t.Context(), "SELECT coalesce(string_agg(to_jsonb(r)::text, ' '), '') FROM "+pgx.Identifier{"cloud", table}.Sanitize()+" r").Scan(&text); err != nil {
			c.t.Fatal(err)
		}
		all["the table "+table] = text
	}
	return all
}

func TestAGitTokenIsInNoTableLogPageOrLedger(t *testing.T) {
	t.Parallel()
	c := newForge(t)
	c.ties(c.ann, "north")
	c.confirms("north", "71")
	worker := c.worker("remotes", "north")
	c.getsTokenFor(c.at, "north", 71)
	c.getsTokenFor(worker, "north", 71)
	for _, how := range []string{githubtest.Away, githubtest.Garbled} {
		c.GitHub.Fails(how)
		c.getsNoToken("a machine while GitHub is "+how, worker, "north", http.StatusBadGateway, "does not answer")
	}
	c.GitHub.Fails("")
	c.GitHub.Accepts(7, "pull_requests", "statuses")
	c.getsNoToken("a machine while GitHub refuses", worker, "north", http.StatusBadGateway, "gave no token")
	c.GitHub.Accepts(7, "contents", "pull_requests", "statuses")
	c.carriesOut()

	places := map[string]string{"the log": c.Log.String()}
	for _, path := range []string{"github", "machines", "changes"} {
		page := c.ann.Open(c.server + "/f/north/" + path)
		if page.Status != http.StatusOK {
			t.Errorf("the page %s is answered %d", path, page.Status)
		}
		places["the page "+path] = page.Body
	}
	for _, e := range c.north.kept {
		places["the ledger"] += e.Evidence
	}
	maps.Copy(places, c.tables())
	for _, place := range []string{"the page github", "the ledger", "the table github_repositories"} {
		if !strings.Contains(places[place], "acme/North") {
			t.Errorf("%s does not name what is connected, so it was not read:\n%s", place, places[place])
		}
	}
	if len(c.gitTokens()) != 2 || !strings.Contains(places["the log"], "got no token for git") {
		t.Errorf("%d tokens were given, and the log says\n%s", len(c.gitTokens()), places["the log"])
	}
	for _, secret := range c.GitHub.Secrets() {
		for place, text := range places {
			if strings.Contains(text, secret) || strings.Contains(text, hex.EncodeToString([]byte(secret))) {
				t.Errorf("%s holds the secret %s", place, secret)
			}
		}
	}
}
