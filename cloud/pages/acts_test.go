package pages_test

import (
	"fmt"
	"html"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/ledger"
)

type offered struct {
	action string
	fields url.Values
	text   string
}

func forms(body string) (found []offered) {
	field := regexp.MustCompile(`<input type="hidden" name="([^"]*)" value="([^"]*)">`)
	for _, m := range regexp.MustCompile(`(?s)<form class="filters" method="post" action="([^"]*)">(.*?)</form>`).FindAllStringSubmatch(body, -1) {
		o := offered{html.UnescapeString(m[1]), url.Values{}, words(m[2])}
		for _, f := range field.FindAllStringSubmatch(m[2], -1) {
			o.fields.Set(f[1], html.UnescapeString(f[2]))
		}
		found = append(found, o)
	}
	return found
}

func (w *world) offers(path string, person ...string) (texts []string) {
	w.t.Helper()
	for _, o := range forms(w.get(path, append([]string{"Person"}, person...)...).Body.String()) {
		texts = append(texts, o.text)
	}
	return texts
}

func (w *world) post(o offered, more ...string) *httptest.ResponseRecorder {
	w.t.Helper()
	for i := 0; i < len(more); i += 2 {
		o.fields.Set(more[i], more[i+1])
	}
	r := httptest.NewRequest("POST", o.action, strings.NewReader(o.fields.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	w.handler.ServeHTTP(rec, r)
	return rec
}

func (w *world) form(path, text string) offered {
	w.t.Helper()
	all := forms(w.page(path))
	i := slices.IndexFunc(all, func(o offered) bool { return strings.Contains(o.text, text) })
	if i < 0 {
		w.t.Fatalf("%s has no form %q: %+v", path, text, all)
	}
	return all[i]
}

func (w *world) same(what string, got []string, want ...string) {
	w.t.Helper()
	if !slices.Equal(got, want) {
		w.t.Errorf("%s: the forms are %q, and not %q", what, got, want)
	}
}

func TestAC1AStoryOffersItsRoutesAndNeedsYouItsAnswersAndQueues(t *testing.T) {
	t.Parallel()
	w := filled(t)
	w.same("AC1: a story at work", w.offers("/f/fac_1/stories/sto_2", "ann"), "Reason Move to binned")
	w.same("AC1: a story that asks", w.offers("/f/fac_1/stories/sto_1", "ann"), "Reason Yes No", "Reason Move to binned")
	w.same("AC1: a story set aside", w.offers("/f/fac_1/stories/sto_3", "ann"), "Reason Move to inking", "Reason Move to binned")
	w.same("AC1: Needs You", w.offers("/f/fac_1/needs", "ann"), "Reason Yes No", "Reason Move to inking", "Reason Move to binned", "Start monday")

	set, err := engine.Load("testdata/factory")
	w.must(err)
	set.People = map[string][]string{"ann": {"patron"}}
	monday := set.Queues["monday"]
	monday.Start, monday.Min = "auto", 2
	set.Queues["monday"] = monday
	essay := set.Workflows["essay"]
	essay.Steps["penning"] = essay.Steps["inking"]
	delete(essay.Steps, "inking")
	idea := essay.Steps["idea"]
	idea.Pass = "penning"
	essay.Steps["idea"] = idea
	shelf := essay.Steps["shelf"]
	shelf.Fail = "penning"
	essay.Steps["shelf"] = shelf
	set.Groups = nil
	_, err = w.book.Apply(set, patron)
	w.must(err)
	w.shows("/f/fac_1/needs", "Needs You: 2", "monday may be started now queue monday holds 1 and starts with 2")
	got := w.offers("/f/fac_1/needs", "ann")
	w.same("AC1: Needs You with an early queue and a step that is gone", got, "Reason Yes No", "Go on at idea penning shelf Reason Move to inking", "Reason Move to binned", "Start monday")
}

func TestAC2ThePageShowsTheResultOrTheReasonOfTheRefusal(t *testing.T) {
	t.Parallel()
	w := filled(t)
	const story = "/f/fac_1/stories/sto_3"
	f := w.form(story, "Move to inking")
	sent := w.post(f, "reason", "try again")
	at := sent.Header().Get("Location")
	if sent.Code != http.StatusSeeOther || at != f.action || len(w.source.acts) != 1 {
		t.Fatalf("AC2: %d %s %+v", sent.Code, at, w.source.acts)
	}
	a := w.source.acts[0]
	if a.What != cloud.ActMove || a.About != "sto_3" || a.To != "inking" || a.For == 0 || a.Reason != "try again" {
		t.Errorf("AC2: the act is %+v", a)
	}
	w.shows(at, "move to inking", "ann asked this", "It waits , since", "Reason: try again", "Take it back")
	w.shows(story, "ann asked: move to inking waits")
	if w.get(at).Header().Get("Refresh") == "" || w.get(story).Header().Get("Refresh") != "" {
		t.Error("AC2: only the page of an act that waits asks again by itself")
	}

	by := engine.Actor{Name: "ann", Kind: ledger.KindPerson, Roles: patron.Roles, Place: cloud.Web, Act: a.ID}
	w.source.settles = func() {
		w.must(w.book.MoveSince("sto_3", a.For, a.To, "", a.Reason, by))
		w.source.acts[0].Event = uint64(len(w.source.events["fac_1"]))
	}
	w.shows(at, "It was carried out", "Lost limerick")
	w.hides(at, "Take it back")
	if w.get(at).Header().Get("Refresh") != "" {
		t.Error("AC2: the page of an act that is settled asks again")
	}
	w.shows(story, "ann asked: move to inking was carried out")

	w.must(w.book.Note(cloud.OpRefused, "sto_3", map[string]string{"Reason": "it cannot be"}, engine.Actor{Name: "ann", Kind: ledger.KindPerson, Act: "act_" + strings.Repeat("0", 32)}))
	w.source.acts = append(w.source.acts, cloud.Act{ID: "act_" + strings.Repeat("0", 32), By: "ann", What: cloud.ActMove, About: "sto_3", To: "binned", Made: time.Now()})
	w.shows("/f/fac_1/acts/act_"+strings.Repeat("0", 32), "It was refused : it cannot be")
	w.shows(story, "ann asked: move to binned was refused : it cannot be")
	w.hides(story, "was carried out")
	if w.get("/f/fac_1/acts/act_"+strings.Repeat("1", 32)).Code != http.StatusNotFound {
		t.Error("AC2: an act that nobody asked has a page")
	}
}

func TestAC4APageReadTwiceKnowsTheActsOfWhatCameInBetween(t *testing.T) {
	t.Parallel()
	w := filled(t)
	const needs = "/f/fac_1/needs"
	w.post(w.form("/f/fac_1/stories/sto_2", "Move to binned"))
	w.post(w.form("/f/fac_1/stories/sto_3", "Move to binned"))
	old, settled := w.source.acts[0], w.source.acts[1]
	by := engine.Actor{Name: "ann", Kind: ledger.KindPerson, Roles: patron.Roles, Place: cloud.Web}
	by.Act = old.ID
	w.must(w.book.Note(cloud.OpRefused, "sto_2", map[string]string{"Reason": "not yet"}, by))
	w.source.acts[0].Event = uint64(len(w.source.events["fac_1"]))
	w.hides(needs, "Sonnet of dust", "not yet")

	w.source.settles = func() {
		by.Act = settled.ID
		w.must(w.book.MoveSince("sto_3", settled.For, settled.To, "", "", by))
		w.source.acts[1].Event = uint64(len(w.source.events["fac_1"]))
		w.finish(w.book.Begun(func(a engine.Action) bool { return a.Item == "sto_2" })[0], engine.Passed, "", machine)
		w.finish(w.start("sto_2"), engine.Passed, "", machine)
		w.start("sto_2")
	}
	raced := w.page(needs)
	for _, want := range []string{"Sonnet of dust", "ann asked: move to binned was refused : not yet"} {
		if !strings.Contains(words(raced), want) {
			t.Errorf("AC4: the page that was read twice does not show %q:\n%s", want, words(raced))
		}
	}
	if got, want := fmt.Sprint(forms(raced)), fmt.Sprint(forms(w.page(needs))); got != want {
		t.Errorf("AC4: the page that was read twice asks for %s, and the next one for %s", got, want)
	}
}

func TestAC3OnlyAPersonTheFactoryNamesSeesTheActsTheyMayDo(t *testing.T) {
	t.Parallel()
	w := filled(t)
	w.same("AC3: ann, who has the role", w.offers("/f/fac_1/stories/sto_3", "ann"), "Reason Move to inking", "Reason Move to binned")
	w.same("AC3: ann", w.offers("/f/fac_1/needs", "ann"), "Reason Yes No", "Reason Move to inking", "Reason Move to binned", "Start monday")
	w.same("AC3: bo, who has no role", w.offers("/f/fac_1/stories/sto_3", "bo"), "Reason Move to inking")
	w.same("AC3: bo", w.offers("/f/fac_1/needs", "bo"), "Reason Move to inking", "Start monday")
	for _, path := range []string{"/f/fac_1/needs", "/f/fac_1/stories/sto_1", "/f/fac_1/stories/sto_3"} {
		w.same("AC3: eve, whom the factory does not name", w.offers(path, "eve"))
		w.hides(path, "satelle move", "satelle answer", "satelle start", "REASON")
	}
}

func TestAC4AnActThatDoesNotSayWhatItWasMadeForIsNotStored(t *testing.T) {
	t.Parallel()
	w := filled(t)
	const story = "/f/fac_1/stories/sto_1"
	for _, text := range []string{"Move to binned", "Yes No"} {
		for _, wrong := range []string{"", "0", "-1", "soon", "9223372036854775808", "99999999999999999999"} {
			if got := w.post(w.form(story, text), "for", wrong, "answer", "yes"); got.Code != http.StatusBadRequest {
				t.Errorf("AC4: %s, made for %q, answers %d", text, wrong, got.Code)
			}
		}
	}
	for name, o := range map[string]offered{
		"another kind": {fields: url.Values{"what": {"burn"}}}, "no answer": {fields: url.Values{"what": {cloud.ActAnswer}, "answer": {"maybe"}}},
		"nowhere to go": {fields: url.Values{"to": {""}}}, "about nothing": {fields: url.Values{"about": {""}}}, "a byte that is no text": {fields: url.Values{"reason": {"\x00"}}}, "another ID": {action: "/f/fac_1/acts/one"},
	} {
		f := w.form(story, "Move to binned")
		for field, v := range o.fields {
			f.fields[field] = v
		}
		if o.action != "" {
			f.action = o.action
		}
		if got := w.post(f); got.Code != http.StatusBadRequest {
			t.Errorf("AC4: %s answers %d", name, got.Code)
		}
	}
	if len(w.source.acts) != 0 {
		t.Fatalf("AC4: it was stored: %+v", w.source.acts)
	}
	yes := w.form(story, "Yes No")
	for _, answer := range []string{"yes", "no", "yes"} {
		if got := w.post(yes, "answer", answer); got.Code != http.StatusSeeOther {
			t.Errorf("AC4: a whole form answers %d", got.Code)
		}
	}
	if len(w.source.acts) != 1 || w.source.acts[0].Answer != "yes" || fmt.Sprint(w.source.acts[0].For) != yes.fields.Get("for") {
		t.Errorf("AC4: one form that is sent three times is %+v", w.source.acts)
	}
	if again := w.form(story, "Yes No"); again.action == yes.action {
		t.Error("AC4: a later page asks for the same act")
	}
}
