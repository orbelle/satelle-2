package pages_test

import (
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/staff"
)

var aTick = regexp.MustCompile(`(?s)<label><input type="checkbox" name="repository" value="(\d+)"([^>]*)> <span>(.*?)</span></label>`)

func TestTheGitHubPageMarksWhatTheFactoryNamesAndSaysHowTheInstallationStands(t *testing.T) {
	t.Parallel()
	const at = home + "github"
	w := layout(t)
	w.source.crew, w.source.rights = staffed(), staff.Rights()
	if strings.Contains(w.page(membersAt), at) {
		t.Error("a server with no App at GitHub offers the page")
	}
	w.source.crew.GitHub = true
	if !strings.Contains(w.page(membersAt), `<a href="`+at+`">GitHub</a>`) {
		t.Error("Members does not lead to the page")
	}
	shows := func(when string, wants, hidden []string) {
		t.Helper()
		page := w.page(at)
		for _, want := range wants {
			if !strings.Contains(page, want) {
				t.Errorf("%s the page does not say %q", when, want)
			}
		}
		for _, not := range append(hidden, `id="refresh"`, `http-equiv="refresh"`) {
			if strings.Contains(page, not) {
				t.Errorf("%s the page says %q", when, not)
			}
		}
	}
	ticks := func(when string, want ...string) {
		t.Helper()
		var got []string
		for _, m := range aTick.FindAllStringSubmatch(w.page(at), -1) {
			got = append(got, strings.Join(strings.Fields(m[1]+" "+m[2]+" "+words(m[3])), " "))
		}
		if !slices.Equal(got, want) {
			t.Errorf("%s the repositories are %q, and not %q", when, got, want)
		}
	}
	const (
		choose  = `<a href="https://github.example/in?a=1">Connect at GitHub</a>`
		install = `<a href="https://github.example/new">Install the App at GitHub</a>`
		waits   = "waits for whoever owns the organisation"
		none    = "You reach no installation"
		gone    = "The App was uninstalled at GitHub"
		paused  = "The App is suspended at GitHub"
		away    = "GitHub does not answer now"
		lost    = "does not reach these any more"
		deaf    = "Issues do not come in yet"
	)
	link := &cloud.GitHubLink{Choose: "https://github.example/in?a=1", Install: "https://github.example/new"}
	w.source.github = link
	shows("before it is connected", []string{choose, install}, []string{none, waits, "Disconnect", ">Connect<"})
	if page := w.page(at); strings.Count(page, choose) != 1 || strings.Count(page, install) != 1 || strings.Index(page, install) > strings.Index(page, choose) {
		t.Errorf("the page does not show the two steps, each once and in their order:\n%s", page)
	}
	if !strings.Contains(w.page(at+"?waits=1"), waits) {
		t.Error("whoever asked an owner for the installation is not told that it waits")
	}
	if !strings.Contains(w.page(at+"?none=1"), none) {
		t.Error("whoever reaches no installation is not told so")
	}
	shows("on a server that hears nothing from GitHub", []string{deaf, choose}, nil)
	link.Hears = true
	shows("on a server that hears GitHub", []string{choose}, []string{deaf, `name="label"`})
	link.Offers = []cloud.GitHubInstallation{{ID: 7, Account: "acme"}, {ID: 8, Account: "ann"}}
	shows("with offers", []string{`name="installation" value="7"`, `aria-label="Connect acme"`, `aria-label="Connect ann"`}, []string{none})

	w.apply(func(set *engine.Set) {
		set.Repositories = []string{"abbey", "main"}
		set.Own = []string{"main"}
	})
	*link = cloud.GitHubLink{Installation: 7, Account: "acme", Label: "for <satelle>", Repositories: []cloud.GitHubRepository{
		{ID: 1, Name: "acme/Abbey"}, {ID: 2, Name: "acme/barn"}, {ID: 3, Name: "acme/main", Elsewhere: true}, {ID: 4, Name: "acme/scriptorium"}}}
	const named = " named by this factory"
	ticks("before the first save", "1 checked acme/Abbey"+named, "2 acme/barn", "3 disabled acme/main"+named+" belongs to another factory", "4 checked acme/scriptorium"+named)
	shows("before the first save", []string{"None belongs to the factory yet", "Disconnect"}, []string{gone, paused, away, lost, choose})
	link.Repositories[1].Connected = true
	link.Repositories = append(link.Repositories, cloud.GitHubRepository{ID: 5, Name: "acme/shed", Connected: true, Lost: true})
	ticks("after a save", "1 acme/Abbey"+named, "2 checked acme/barn", "3 disabled acme/main"+named+" belongs to another factory", "4 acme/scriptorium"+named)
	shows("after a save", []string{lost, "<li>acme/shed</li>"}, []string{"None belongs to the factory yet"})

	const label = `name="label" value="for &lt;satelle&gt;"`
	shows("when it is connected to a server that hears nothing", []string{deaf, label}, nil)
	link.Hears = true
	shows("when it is connected to a server that hears GitHub", []string{label}, []string{deaf})

	link.Repositories = []cloud.GitHubRepository{{ID: 2, Name: "acme/barn", Connected: true}}
	for says, stands := range map[string]*bool{gone: &link.Gone, paused: &link.Suspended, away: &link.Fault} {
		*stands = true
		others := slices.DeleteFunc([]string{gone, paused, away, `type="checkbox"`}, func(other string) bool { return other == says })
		shows("when it says "+says, []string{says, "<li>acme/barn</li>", "Disconnect"}, others)
		*stands = false
	}
	w.source.rights = []string{"manage"}
	shows("for whoever only manages", []string{"acme/barn", "Disconnect"}, nil)
	w.source.rights = []string{"see"}
	if got := w.get(at); got.Code != http.StatusNotFound {
		t.Errorf("whoever does not manage opens the page: %d", got.Code)
	}
}

func TestAConnectionTakesTheRepositoriesThatThePageTicks(t *testing.T) {
	t.Parallel()
	w := layout(t)
	w.apply(func(set *engine.Set) {
		set.Repositories = []string{"abbey", "main"}
		set.Own = []string{"main"}
	})
	link := &cloud.GitHubLink{Installation: 7, Account: "acme", Repositories: []cloud.GitHubRepository{
		{ID: 1, Name: "acme/Abbey"}, {ID: 2, Name: "acme/barn"}, {ID: 3, Name: "acme/main", Elsewhere: true}, {ID: 4, Name: "acme/scriptorium"}}}
	w.source.github = link
	adds := func(w *world, when string, want ...string) {
		t.Helper()
		w.source.added = nil
		got := w.post(offered{action: home + "github", fields: url.Values{"do": {"connect"}, "installation": {"7"}}})
		if got.Code != http.StatusSeeOther || !slices.Equal(w.source.added, want) {
			t.Errorf("%s a connection is answered %d and adds %q, and not %q", when, got.Code, w.source.added, want)
		}
	}
	adds(w, "when GitHub names the repositories", "fac_1 7 1", "fac_1 7 4")
	link.Fault = true
	adds(w, "when GitHub does not answer")
	link.Fault = false
	unread, _ := unreadWorld(t)
	unread.source.github = link
	adds(unread, "while the factory is being read")
}
