package pages_test

import (
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/pages"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/ledger"
	"github.com/orbelle/satelle/v2/staff"
)

func newStudio(t *testing.T) *world {
	t.Helper()
	w := newWorld(t)
	w.source.staffed = true
	w.apply(func(set *engine.Set) {
		set.Roles = map[string][]string{"patron": {}, "admin": staff.Rights(), "writer": {"contribute"}, "user": {"ask", "follow"}, "guest": {"see"}}
		set.People = map[string][]string{"ann": {"patron", "admin"}, "bo": {"patron", "writer"}, "cy": {"user"}, "di": {"patron", "writer"}, "gus": {"guest"}}
	})
	return w
}

func by(name string) engine.Actor { return engine.Actor{Name: name, Kind: ledger.KindPerson} }

func (w *world) readBy(name, path string) string {
	w.t.Helper()
	w.source.person = name
	got := w.get(path, "Person", name)
	if got.Code != http.StatusOK {
		w.t.Fatalf("%s answers %s with %d: %s", path, name, got.Code, got.Body)
	}
	return got.Body.String()
}

func (w *world) formFor(name, path, text string) offered {
	w.t.Helper()
	all := forms(w.readBy(name, path))
	i := slices.IndexFunc(all, func(o offered) bool { return strings.Contains(o.text, text) })
	if i < 0 {
		w.t.Fatalf("%s has no form %q for %s: %+v", path, text, name, all)
	}
	return all[i]
}

func TestAContributorIsOfferedTheActsOfTheirOwnStoriesOnly(t *testing.T) {
	t.Parallel()
	w := newStudio(t)
	const own, other = listed + "/sto_1", listed + "/sto_2"
	for _, id := range []string{"sto_1", "sto_2"} {
		w.create(id, engine.Created{Title: "Ode"})
		w.toPatron(id)
	}
	w.must(w.book.Contributor("sto_1", "bo", false, patron))

	offers := func(name, path string) (found []string) {
		t.Helper()
		body := w.readBy(name, path)
		for _, o := range forms(body) {
			if o.fields.Get("what") != cloud.ActContributor {
				found = append(found, o.text)
			}
		}
		if strings.Contains(body, "Change it") || strings.Contains(body, "cannot be revised while") {
			found = append(found, "Change")
		}
		return found
	}
	w.same("their own story", offers("bo", own), "Reason Yes No", "Change")
	w.same("a story of somebody else", offers("bo", other))
	w.same("whoever may change", offers("ann", other), "Reason Yes No", "Change")
	w.same("whoever only sees", offers("gus", own))

	client := func(id string) pages.StoryAnswer {
		t.Helper()
		s, _ := told[pages.StoryAnswer](w)(w.answers().Story(t.Context(), "fac_1", id, 1, 1, 1))
		return s
	}
	w.source.person = "bo"
	if s := client("sto_1"); len(s.Moves) != 1 || len(s.Asks) != 1 {
		t.Errorf("a client of bo is offered %+v and %+v at their own story", s.Moves, s.Asks)
	}
	if s := client("sto_2"); len(s.Moves) != 0 || len(s.Asks) != 0 || s.ChangeFor != 0 {
		t.Errorf("a client of bo is offered %+v and %+v at the story of ann", s.Moves, s.Asks)
	}

	const denied = "This needs the right change, and bo has it by none of their roles (patron, writer); the right contribute holds only for the stories that they contribute to, and ann can add them to sto_2."
	o := w.formFor("ann", other, "Yes No")
	w.source.person = "bo"
	if got := w.post(o, "answer", "yes", "reason", "why"); got.Code != http.StatusForbidden || strings.TrimSpace(got.Body.String()) != denied {
		t.Errorf("bo answers the gate of the story of ann, and is answered %d: %s", got.Code, got.Body)
	}
	words := offered{action: other, fields: url.Values{"do": {"send"}, "title": {"Mine"}, "for": {"9"}, "seed": {"one"}}}
	if got := w.post(words); got.Code != http.StatusForbidden || strings.TrimSpace(got.Body.String()) != denied {
		t.Errorf("bo changes the story of ann, and is answered %d: %s", got.Code, got.Body)
	}
	if _, err := w.answers().Ask(t.Context(), "fac_1", cloud.Act{ID: idOf(1), What: cloud.ActMove, About: "sto_2", To: "binned", For: 9}); err == nil || err.Error() != denied {
		t.Errorf("a client of bo moves the story of ann, and is told %v", err)
	}
	start := offered{action: home + "acts/" + idOf(2), fields: url.Values{"what": {cloud.ActStart}, "about": {"monday"}}}
	if got := w.post(start); got.Code != http.StatusForbidden || !strings.Contains(got.Body.String(), "This needs the right change") {
		t.Errorf("bo starts a queue, and is answered %d: %s", got.Code, got.Body)
	}
	if len(w.source.acts) != 0 {
		t.Fatalf("what was refused is stored: %+v", w.source.acts)
	}

	if got := w.post(w.field(own, "bo"), "reason", "Hold it"); got.Code != http.StatusSeeOther || len(w.source.acts) != 1 || w.last().What != cloud.ActTell {
		t.Errorf("bo writes about their own story, and is answered %d: %s", got.Code, got.Body)
	}

	w.source.acts = nil
	var entered uint64
	w.book.View(func(_ engine.Applied, state engine.State) { entered = state.Items["sto_1"].EnteredBy })
	w.source.person = "di"
	w.must(w.book.Contributor("sto_1", "di", false, patron))
	w.ask(cloud.Act{ID: idOf(3), What: cloud.ActMove, About: "sto_1", To: "binned", For: entered})
	at := home + "acts/" + idOf(3)
	if body := w.readBy("bo", at); !strings.Contains(body, ">Decline</button>") || strings.Contains(body, ">Confirm</button>") {
		t.Errorf("bo is not offered to decline alone what a client of di proposes for their story:\n%s", body)
	}
	if body := w.readBy("gus", at); strings.Contains(body, ">Decline</button>") {
		t.Errorf("whoever only sees is offered to decline:\n%s", body)
	}
	w.source.person = "bo"
	if got := w.post(offered{at + "/back", url.Values{}, ""}); got.Code != http.StatusSeeOther || !w.source.acts[0].Back {
		t.Errorf("bo declines what a client of di proposes for their story, and is answered %d", got.Code)
	}
}

func TestTheFilterMineListsTheStoriesOnePersonContributesTo(t *testing.T) {
	t.Parallel()
	w := newStudio(t)
	raise := func(id, name string) {
		t.Helper()
		w.must(w.book.Create(id, engine.Created{Title: "Ode", Revision: engine.Revision{ID: "rev-" + id}}, by(name)))
	}
	for id, name := range map[string]string{"sto_1": "bo", "sto_2": "ann", "sto_3": "ann", "sto_4": "bo", "sto_5": "di"} {
		raise(id, name)
	}
	w.must(w.book.Contributor("sto_2", "bo", false, patron))
	w.toInking("sto_2")
	w.must(w.book.Move("sto_4", "binned", "", "no", patron))
	lists := func(name, query string, want ...string) string {
		t.Helper()
		body := w.readBy(name, listed+query)
		if got := slices.Sorted(slices.Values(ids(body))); !slices.Equal(got, want) {
			t.Errorf("%q lists %q for %s, and not %q", query, got, name, want)
		}
		return body
	}
	every := lists("bo", "", "sto_1", "sto_2", "sto_3", "sto_5")
	mine := lists("bo", hrefOf(t, every, "Mine"), "sto_1", "sto_2")
	lists("bo", "?mine=1&ended=1", "sto_1", "sto_2", "sto_4")
	lists("bo", "?mine=1&step=inking", "sto_2")
	lists("ann", "?mine=1", "sto_2", "sto_3")
	lists("di", "?mine=1", "sto_5")
	lists("gus", "?mine=1")
	if !strings.Contains(mine, `type="hidden" name="mine" value="1"`) {
		t.Error("the form does not keep the filter")
	}
	lists("bo", hrefOf(t, mine, "Mine"), "sto_1", "sto_2", "sto_3", "sto_5")
	lists("bo", hrefOf(t, mine, "clear all"), "sto_1", "sto_2", "sto_3", "sto_5")
	w.must(w.book.Contributor("sto_2", "bo", true, patron))
	lists("bo", "?mine=1", "sto_1")
}

func TestThePageOfAStoryShowsItsContributorsAndLetsThemAddAndTakeOut(t *testing.T) {
	t.Parallel()
	w := newStudio(t)
	const story = listed + "/sto_1"
	w.create("sto_1", engine.Created{Title: "Ode"})
	w.must(w.book.Contributor("sto_1", "bo", false, patron))
	shows := func(name, path string, want ...string) string {
		t.Helper()
		body := w.readBy(name, path)
		w.has(path+" for "+name, words(body), want...)
		return body
	}
	offers := func(name, path string) (found []string) {
		t.Helper()
		for _, o := range forms(w.readBy(name, path)) {
			if o.fields.Get("what") == cloud.ActContributor {
				found = append(found, strings.TrimSpace(o.text+" "+o.fields.Get("at")))
			}
		}
		return found
	}
	shows("gus", story, "Contributors ann bo", "contributor-added bo")
	w.same("whoever only sees", offers("gus", story))
	w.same("whoever contributes to another story", offers("di", story))
	w.same("a contributor", offers("bo", story), "bo Take out bo", "Name Add")
	w.same("whoever may change", offers("ann", story), "bo Take out bo", "Name Add")

	add := w.formFor("bo", story, "Name Add")
	if got := w.post(add, "at", ""); got.Code != http.StatusBadRequest {
		t.Errorf("a form without a name is answered %d", got.Code)
	}
	if got := w.post(add, "at", "di"); got.Code != http.StatusSeeOther {
		t.Fatalf("bo adds di, and is answered %d: %s", got.Code, got.Body)
	}
	if a := w.source.acts[0]; a.What != cloud.ActContributor || a.About != "sto_1" || a.To != cloud.ContributorAdd || a.At != "di" {
		t.Errorf("the act is %+v", a)
	}
	shows("bo", story, "add contributor di waits")
	if got := w.post(w.formFor("bo", story, "Name Add"), "at", "gus"); got.Code != http.StatusSeeOther || len(w.source.acts) != 2 {
		t.Errorf("a second name is answered %d, and the acts are %+v", got.Code, w.source.acts)
	}
	if got := w.post(w.formFor("ann", story, "Take out")); got.Code != http.StatusSeeOther || w.source.acts[2].To != cloud.ContributorOut || w.source.acts[2].At != "bo" {
		t.Errorf("ann takes bo out, and is answered %d: %+v", got.Code, w.source.acts)
	}
	w.source.person = "di"
	if got := w.post(add, "at", "di"); got.Code != http.StatusForbidden || !strings.Contains(got.Body.String(), "This needs the right change") || !strings.Contains(got.Body.String(), "ann or bo can add them to sto_1") {
		t.Errorf("di adds themselves, and is answered %d: %s", got.Code, got.Body)
	}

	w.must(w.book.Create("sto_2", engine.Created{Title: "A mat"}, by("cy")))
	const mat = listed + "/sto_2"
	shows("cy", mat, "Contributors cy")
	if got := w.post(w.formFor("cy", mat, "Name Add"), "at", "bo"); got.Code != http.StatusSeeOther {
		t.Errorf("whoever raised it and only follows adds bo, and is answered %d: %s", got.Code, got.Body)
	}
	var refused []string
	for _, id := range []string{"sto_1", "sto_none"} {
		got := w.post(offered{home + "acts/" + idOf(1), url.Values{"what": {cloud.ActContributor}, "about": {id}, "to": {cloud.ContributorAdd}, "at": {"cy"}}, ""})
		if got.Code != http.StatusForbidden {
			t.Errorf("cy adds themselves to %s, and is answered %d", id, got.Code)
		}
		refused = append(refused, got.Body.String())
	}
	if refused[0] != refused[1] {
		t.Errorf("cy is told of a story that they may not see: %q", refused)
	}

	w.apply(func(set *engine.Set) {
		set.Roles = map[string][]string{"patron": {}, "admin": {"ask", "follow", "see", "change", "answer", "manage"}}
		set.People = map[string][]string{"ann": {"patron", "admin"}}
	})
	shows("ann", story, "Contributors ann bo")
	w.same("where no role names the right", offers("ann", story))
}
