package web_test

import (
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/internal/browsertest"
)

func TestWhatIsStoredIsInTheNextAnswerOfEveryCopy(t *testing.T) {
	t.Parallel()
	c := newClub(t, cloudtest.New(t))
	servers := []string{c.server, c.StartServer(cloudtest.Ann, c.hub).URL}
	browsers := []*browsertest.Browser{c.ann, c.SignIn(servers[1], cloudtest.Ann)}
	var sessions []*mcp.ClientSession
	for i, server := range servers {
		sessions = append(sessions, connected(t, c.Stage, server, browsers[i]))
	}
	overview := func(i int) string {
		text, _ := called(t, sessions[i], "read", object{"factories": []string{"north"}, "parts": object{"stories": object{}, "overview": object{}, "messages": object{}}})
		return text
	}
	open := func(path string) func(int) string {
		return func(i int) string { return browsers[i].Open(servers[i] + "/f/north/" + path).Body }
	}
	asks := map[string]func(int) string{"Active": open("now"), "the list": open("stories"), "the story": open("stories/sto_1"), "an AI client": overview}
	follows := func(what, want string, in []string, do func()) {
		t.Helper()
		for _, name := range slices.Sorted(maps.Keys(asks)) {
			for i := range servers {
				if strings.Contains(asks[name](i), want) {
					t.Fatalf("before %s copy %d already shows %q in %s", what, i+1, want, name)
				}
			}
		}
		do()
		for _, name := range in {
			for i := range servers {
				if got := asks[name](i); !strings.Contains(got, want) {
					t.Errorf("right after %s copy %d does not show %q in %s:\n%s", what, i+1, want, name, got)
				}
			}
		}
	}
	for n := 2; n < 5; n++ {
		title := fmt.Sprintf("Elegy %d", n)
		follows("an event through the hub", title, []string{"Active", "the list", "an AI client"}, func() {
			id := fmt.Sprintf("sto_%d", n)
			c.north.story(id, title)
			(&caller{counter: &counter{t: t, factory: c.north}}).begins(id)
		})
	}
	for i := range servers {
		words := fmt.Sprintf("Mind the metre of copy %d", i+1)
		follows("an act", words, []string{"the story"}, func() {
			page := browsers[i].Open(servers[i] + "/settings")
			act := fmt.Sprintf("/f/north/acts/act_%032d", i+1)
			if sent := browsers[i].Post(page, act, url.Values{"form": {page.Field("form")}, "what": {cloud.ActTell}, "about": {"sto_1"}, "reason": {words}}); sent.Status != http.StatusSeeOther {
				t.Fatalf("the act is answered %d: %s", sent.Status, sent.Body)
			}
		})
	}
}

func TestEachPersonGetsTheirOwnWhenAllAskTogether(t *testing.T) {
	t.Parallel()
	c := newClub(t, cloudtest.New(t))
	type person struct {
		name, role, form string
		browser          *browsertest.Browser
		client           *mcp.ClientSession
	}
	all := []person{{name: "ann", role: "admin", browser: c.ann}}
	for role := range ranks {
		name := nameFor(role)
		all = append(all, person{name: name, role: role, browser: c.member(name, role)})
	}
	for i := range all {
		p := &all[i]
		p.form = p.browser.Open(c.server + "/settings").Field("form")
		p.client = connected(t, c.Stage, c.server, p.browser)
	}
	each := func(do func(p person)) {
		var wait sync.WaitGroup
		defer wait.Wait()
		for range 2 {
			for _, p := range all {
				wait.Go(func() { do(p) })
			}
		}
	}
	for _, path := range []string{"now", "stories", "stories/sto_1", "status", "workflows"} {
		each(func(p person) {
			page := p.browser.Open(c.server + "/f/north/" + path)
			if sees := has(p.role, "see"); path != "stories/sto_1" && (page.Status == http.StatusOK) != sees {
				t.Errorf("%s of %s is answered %d", path, p.role, page.Status)
			} else if !sees || page.Status != http.StatusOK {
				return
			}
			if got := page.Body; !strings.Contains(got, personOf(p.name).Email) && p.name != "ann" || strings.Count(got, "@example.com") != 1 {
				t.Errorf("%s of %s names another person:\n%s", path, p.name, got)
			}
			for _, o := range all {
				if o.form != p.form && strings.Contains(page.Body, o.form) {
					t.Errorf("%s of %s holds a form of %s", path, p.name, o.name)
				}
			}
			if manages := strings.Contains(page.Body, `<a class="to-status" href="/f/north/members">`); path == "now" && manages != has(p.role, "manage") {
				t.Errorf("Active of %s leads to the members: %t", p.role, manages)
			}
			if tells := strings.Contains(page.Body, `value="`+p.form+`"`); path == "stories/sto_1" && has(p.role, "change") && !tells {
				t.Errorf("the story of %s has no form of their own", p.role)
			}
		})
	}
	each(func(p person) {
		r, err := p.client.CallTool(t.Context(), &mcp.CallToolParams{Name: "read", Arguments: object{"factories": []string{"north"}, "parts": object{"runs": object{}, "overview": object{}, "events": object{}}}})
		if err != nil {
			t.Error(err)
			return
		}
		text := r.Content[0].(*mcp.TextContent).Text
		if told := strings.Contains(text, `"applied"`); told != has(p.role, "see") {
			t.Errorf("a client of %s is told of the factory: %t: %s", p.role, told, text)
		}
	})
}
