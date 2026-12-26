package web_test

import (
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/cloud/githubtest"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/internal/browsertest"
	"github.com/orbelle/satelle/v2/ledger"
)

const deaf = "Issues do not come in yet"

func newTracker(t *testing.T) *club {
	t.Helper()
	c := newForge(t)
	c.ties(c.ann, "north")
	c.confirms("north", "71")
	c.GitHub.Permits("acme/North", "mo-at-github", "write")
	return c
}

func leak(change ...func(*githubtest.Issue)) githubtest.Issue {
	i := githubtest.Issue{Sender: "mo-at-github", Installation: 7, Repository: githubtest.Repository{ID: 71, Name: "acme/North"}, Number: 5,
		Title: "The roof leaks", Text: "Only when it rains.", Writer: "octo"}
	for _, one := range change {
		one(&i)
	}
	return i
}

func (c *club) delivers(what string, i githubtest.Issue, want int) {
	c.t.Helper()
	if status := c.GitHub.Delivers(c.server, i); status != want {
		c.t.Errorf("%s is answered %d, and not %d", what, status, want)
	}
}

func (c *club) issuesKept() int {
	c.t.Helper()
	return c.number("SELECT count(*) FROM cloud.acts WHERE act->>'what' = $1", cloud.ActIssue)
}

func (c *club) fromGitHub() (all []engine.Item) {
	c.t.Helper()
	c.carriesOut()
	c.north.book.View(func(_ engine.Applied, state engine.State) {
		for _, id := range state.Order {
			if it := state.Items[id]; it.Origin.Source == "github" {
				all = append(all, *it)
			}
		}
	})
	return all
}

func (c *club) names(b *browsertest.Browser, label string) *browsertest.Page {
	c.t.Helper()
	return c.asksGitHub(b, "north", url.Values{"do": {"label"}, "label": {label}})
}

func TestALabelledIssueOfARepositoryOfTheFactoryBecomesARequest(t *testing.T) {
	t.Parallel()
	c := newTracker(t)
	octo := c.member("octo", "user")
	for what, change := range map[string]func(*githubtest.Issue){
		"a closed issue":     func(i *githubtest.Issue) { i.Closed = true },
		"another label":      func(i *githubtest.Issue) { i.Label = "bug" },
		"an issue just open": func(i *githubtest.Issue) { i.Action = "opened" },
		"a pull request":     func(i *githubtest.Issue) { i.PullRequest = true },
	} {
		c.delivers(what, leak(change), http.StatusNoContent)
		if n := c.issuesKept(); n != 0 {
			t.Fatalf("%s is kept", what)
		}
	}
	bare := leak(func(i *githubtest.Issue) { i.Number, i.Title, i.Text = 6, "The door creaks", "" })
	c.delivers("a labelled issue", leak(), http.StatusNoContent)
	c.delivers("a labelled issue without a text", bare, http.StatusNoContent)
	all := c.fromGitHub()
	if len(all) != 2 {
		t.Fatalf("two issues are the requests %+v", all)
	}
	slices.SortFunc(all, func(a, b engine.Item) int { return strings.Compare(b.Title, a.Title) })
	for i, want := range []engine.Created{
		{Title: "The roof leaks", Text: "Only when it rains.", Origin: engine.Origin{Source: "github", Name: "octo", Link: leak().Address()}},
		{Title: "The door creaks", Text: "The door creaks", Origin: engine.Origin{Source: "github", Name: "octo", Link: bare.Address()}},
	} {
		it := all[i]
		if it.Title != want.Title || it.Text != want.Text || it.Origin != want.Origin || it.Raised.Kind != ledger.KindSatelle || it.Raised.For != "" {
			t.Errorf("the request is %+v, and not %+v", it, want)
		}
		if page := octo.Open(c.server + "/f/north/stories/" + it.ID); page.Status != http.StatusNotFound {
			t.Errorf("a member with the name of the account that wrote the issue opens the request: %d", page.Status)
		}
		if page := c.ann.Open(c.server + "/f/north/stories/" + it.ID); page.Status != http.StatusOK || !strings.Contains(page.Body, "octo") {
			t.Errorf("the page of the request does not name who wrote the issue: %d\n%s", page.Status, page.Body)
		}
	}
	if page := octo.Open(c.server + "/f/north/"); page.Status != http.StatusOK || strings.Contains(page.Body, "The roof leaks") {
		t.Errorf("the requests of that member are %d\n%s", page.Status, page.Body)
	}
}

func TestTheLabelThatRaisesARequestIsTheOneThatAManagerNames(t *testing.T) {
	t.Parallel()
	c := newTracker(t)
	mo, seer := c.member("mo", "manager"), c.member("bo", "seer")
	named := func(label string) {
		t.Helper()
		if page := c.opensGitHub(mo, "north"); page.Status != http.StatusOK || !strings.Contains(page.Body, `name="label" value="`+label+`"`) || strings.Contains(page.Body, deaf) {
			t.Errorf("the page does not name the label %s: %d\n%s", label, page.Status, page.Body)
		}
	}
	number := 0
	labelled := func(label string, raises bool) {
		t.Helper()
		number++
		before := c.issuesKept()
		c.delivers("the label "+label, leak(func(i *githubtest.Issue) { i.Number, i.Label = number, label }), http.StatusNoContent)
		if raised := c.issuesKept() != before; raised != raises {
			t.Errorf("that the label %s raises a request is %v", label, raised)
		}
	}
	named("request")
	labelled("request", true)
	labelled("For Satelle", false)
	c.refusesGitHub("a label by who does not manage", c.names(seer, "theirs"), http.StatusNotFound, "")
	c.refusesGitHub("a blank label", c.names(mo, "  "), http.StatusBadRequest, "nothing was saved")
	named("request")
	if page := c.names(mo, " For Satelle "); page.Status != http.StatusOK {
		t.Errorf("a manager names a label and is answered %d\n%s", page.Status, page.Body)
	}
	named("For Satelle")
	labelled("request", false)
	labelled("for satelle", true)
	c.carriesOut()
	if !slices.ContainsFunc(c.north.kept, func(e ledger.Event) bool {
		return e.Operation == cloud.OpGitHub && e.Actor == "mo" && strings.Contains(e.Evidence, "For Satelle")
	}) {
		t.Error("the ledger does not say that mo named the label")
	}
}

func TestALabelFromSomebodyWithoutWriteAccessRaisesNothing(t *testing.T) {
	t.Parallel()
	c := newTracker(t)
	for i, permission := range []string{"read", "none", "", "write", "admin"} {
		person := "with-" + permission
		if permission != "" {
			c.GitHub.Permits("acme/North", person, permission)
		}
		before := c.issuesKept()
		c.delivers("a label of an account with the permission "+permission, leak(func(l *githubtest.Issue) { l.Number, l.Sender = 10+i, person }), http.StatusNoContent)
		if raised := c.issuesKept() != before; raised != (permission == "write" || permission == "admin") {
			t.Errorf("that an account with the permission %q raises a request is %v", permission, raised)
		}
	}
	before := c.issuesKept()
	c.GitHub.Fails(githubtest.Away)
	c.delivers("a label while GitHub is away", leak(), http.StatusBadGateway)
	if n := c.issuesKept(); n != before || !strings.Contains(c.Log.String(), "a labelled issue was not taken over") {
		t.Errorf("while GitHub is away %d issues are kept, and the log says\n%s", n-before, c.Log.String())
	}
	c.GitHub.Fails("")
	c.delivers("the same event sent again", leak(), http.StatusNoContent)
	if n := c.issuesKept(); n != before+1 {
		t.Errorf("the event that is sent again raises %d requests", n-before)
	}
}

func TestAnIssueIsTakenOnceHoweverOftenItsLabelIsPutOn(t *testing.T) {
	t.Parallel()
	c := newTracker(t)
	c.delivers("a labelled issue", leak(), http.StatusNoContent)
	c.delivers("the same event", leak(), http.StatusNoContent)
	if n := c.issuesKept(); n != 1 {
		t.Errorf("one event that came twice is kept %d times", n)
	}
	if all := c.fromGitHub(); len(all) != 1 {
		t.Fatalf("one issue is the requests %+v", all)
	}
	c.delivers("the same event after a machine took it", leak(), http.StatusNoContent)
	c.delivers("the label put on again", leak(func(i *githubtest.Issue) { i.Again, i.Text = 1, "Also when it snows." }), http.StatusNoContent)
	if n := c.issuesKept(); n != 2 {
		t.Errorf("a later event of the issue is not kept: %d", n)
	}
	if all := c.fromGitHub(); len(all) != 1 || all[0].Text != leak().Text {
		t.Errorf("after the label was put on again the requests are %+v", all)
	}
}

func TestAnEventWithoutAValidSignatureChangesNothing(t *testing.T) {
	t.Parallel()
	c := newTracker(t)
	body := leak().Event()
	other := leak(func(i *githubtest.Issue) { i.Number = 6 }).Event()
	for what, signature := range map[string]string{
		"no signature":                "",
		"a signature of another key":  githubtest.Sign("another-secret", body),
		"a signature of another body": githubtest.Sign(c.GitHub.WebhookSecret, other),
	} {
		if status := c.GitHub.Posts(c.server, "issues", body, signature); status != http.StatusUnauthorized {
			t.Errorf("an event with %s is answered %d", what, status)
		}
	}
	if n, asked := c.issuesKept(), c.GitHub.Questions(); n != 0 || asked != 0 {
		t.Errorf("%d issues are kept, and GitHub was asked %d times", n, asked)
	}
	for event, one := range map[string]struct {
		body   string
		status int
	}{"ping": {`{"zen":"Keep it"}`, http.StatusNoContent}, "issues": {"payload=1", http.StatusBadRequest}} {
		if status := c.GitHub.Posts(c.server, event, []byte(one.body), githubtest.Sign(c.GitHub.WebhookSecret, []byte(one.body))); status != one.status {
			t.Errorf("the signed event %s with %s is answered %d", event, one.body, status)
		}
	}
	large := []byte(strings.Repeat(" ", 1<<20+1))
	if status := c.GitHub.Posts(c.server, "issues", large, githubtest.Sign(c.GitHub.WebhookSecret, large)); status != http.StatusRequestEntityTooLarge {
		t.Errorf("an event that is too large is answered %d", status)
	}
}

func TestAServerWithoutTheWebhookSecretConnectsAndSaysThatNoIssuesComeIn(t *testing.T) {
	t.Parallel()
	s := cloudtest.New(t)
	s.GitHub = githubtest.New(t)
	s.GitHub.WebhookSecret = ""
	c := newClub(t, s)
	c.GitHub.Installs(7, "acme", []string{"ann-at-github"}, githubtest.Repository{ID: 71, Name: "acme/North"})
	c.GitHub.SignsIn("ann-at-github")
	c.GitHub.Permits("acme/North", "mo-at-github", "write")
	if page := c.opensGitHub(c.ann, "north"); !strings.Contains(page.Body, deaf) {
		t.Errorf("before it is connected the page does not say that issues do not come in:\n%s", page.Body)
	}
	c.ties(c.ann, "north")
	c.confirms("north", "71")
	if page := c.names(c.ann, "wanted"); page.Status != http.StatusOK || !strings.Contains(page.Body, deaf) || !strings.Contains(page.Body, `value="wanted"`) {
		t.Errorf("the connected page is %d\n%s", page.Status, page.Body)
	}
	c.delivers("an event", leak(func(i *githubtest.Issue) { i.Label = "wanted" }), http.StatusNotFound)
	if n := c.issuesKept(); n != 0 {
		t.Errorf("%d issues are kept", n)
	}
}

func TestAnEventOfARepositoryOfNoFactoryLeavesNoTrace(t *testing.T) {
	t.Parallel()
	c := newTracker(t)
	c.GitHub.Permits("acme/barn", "mo-at-github", "admin")
	c.GitHub.Permits("strangers/vault", "mo-at-github", "admin")
	c.delivers("a repository that was not chosen", leak(func(i *githubtest.Issue) { i.Repository = githubtest.Repository{ID: 72, Name: "acme/barn"} }), http.StatusNoContent)
	c.delivers("a repository of another installation", leak(func(i *githubtest.Issue) {
		i.Installation, i.Repository = 8, githubtest.Repository{ID: 81, Name: "strangers/vault"}
	}), http.StatusNoContent)
	c.delivers("another installation with the repository", leak(func(i *githubtest.Issue) { i.Installation = 8 }), http.StatusNoContent)
	kept := leak(func(i *githubtest.Issue) { i.Title = "The issue that is kept" })
	c.delivers("the repository of the factory", kept, http.StatusNoContent)
	if page := c.asksGitHub(c.ann, "north", url.Values{"do": {"disconnect"}}); page.Status != http.StatusOK {
		t.Fatalf("the factory is not disconnected: %d", page.Status)
	}
	c.delivers("a repository of a factory that disconnected", leak(), http.StatusNoContent)
	tables := c.tables()
	if !strings.Contains(tables["the table acts"], kept.Title) {
		t.Errorf("the issue of the factory is in no table, so they were not read:\n%s", tables["the table acts"])
	}
	for table, text := range tables {
		if strings.Contains(text, leak().Title) {
			t.Errorf("%s holds an issue of nobody:\n%s", table, text)
		}
	}
	if strings.Contains(c.Log.String(), leak().Title) {
		t.Errorf("the log holds an issue of nobody:\n%s", c.Log.String())
	}
}
