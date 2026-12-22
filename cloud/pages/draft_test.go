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

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/ledger"
)

const fresh = "/f/fac_1/new"

type written struct {
	action string
	fields url.Values
	offers map[string][]string
	body   string
}

var (
	writeForm = regexp.MustCompile(`(?s)<form class="write" method="post" action="([^"]*)">(.*?)</form>`)
	fieldTag  = regexp.MustCompile(`<input [^>]*>`)
	optionTag = regexp.MustCompile(`<option value="([^"]*)"( selected)?>`)
	listTag   = regexp.MustCompile(`(?s)<(?:datalist id|select name)="([^"]*)">(.*?)</(?:datalist|select)>`)
	areaTag   = regexp.MustCompile(`(?s)<textarea name="text"[^>]*>\n(.*?)</textarea>`)
)

func attribute(tag, name string) string {
	m := regexp.MustCompile(` ` + name + `="([^"]*)"`).FindStringSubmatch(tag)
	if m == nil {
		return ""
	}
	return html.UnescapeString(m[1])
}

func (w *world) written(body string) written {
	w.t.Helper()
	m := writeForm.FindStringSubmatch(body)
	if m == nil {
		w.t.Fatalf("the page has no form for a story:\n%s", body)
	}
	f := written{html.UnescapeString(m[1]), url.Values{}, map[string][]string{}, m[2]}
	for _, tag := range fieldTag.FindAllString(m[2], -1) {
		f.fields.Add(attribute(tag, "name"), attribute(tag, "value"))
	}
	for _, list := range listTag.FindAllStringSubmatch(m[2], -1) {
		for _, o := range optionTag.FindAllStringSubmatch(list[2], -1) {
			f.offers[list[1]] = append(f.offers[list[1]], html.UnescapeString(o[1]))
			if o[2] != "" {
				f.fields.Set(list[1], html.UnescapeString(o[1]))
			}
		}
	}
	f.fields.Set("text", html.UnescapeString(areaTag.FindStringSubmatch(m[2])[1]))
	return f
}

func (f written) holds(s cloud.Story) bool {
	tags := slices.DeleteFunc(slices.Clone(f.fields["tag"]), func(tag string) bool { return tag == "" })
	return f.fields.Get("title") == s.Title && f.fields.Get("text") == s.Text && f.fields.Get("category") == s.Category && f.fields.Get("repository") == s.Repository && slices.Equal(tags, s.Tags)
}

func (f written) with(s cloud.Story) written {
	f.fields = url.Values{"form": f.fields["form"], "seed": f.fields["seed"], "for": f.fields["for"],
		"title": {s.Title}, "text": {s.Text}, "category": {s.Category}, "repository": {s.Repository}, "tag": append(slices.Clone(s.Tags), "", " ")}
	return f
}

func (w *world) submit(f written, send bool) *httptest.ResponseRecorder {
	w.t.Helper()
	fields := url.Values{}
	for name, values := range f.fields {
		fields[name] = values
	}
	if send {
		fields.Set("do", "send")
	}
	r := httptest.NewRequest("POST", f.action, strings.NewReader(fields.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	w.handler.ServeHTTP(rec, r)
	return rec
}

func (w *world) refuse(a cloud.Act, reason string) {
	w.t.Helper()
	w.must(w.book.Note(cloud.OpRefused, a.About, map[string]string{"Reason": reason}, engine.Actor{Name: "ann", Kind: ledger.KindPerson, Place: cloud.Web, Act: a.ID}))
}

var poem = cloud.Story{Title: `A "new" <ode>`, Text: "\n# Rain\n\n</textarea><b>It pours</b> & pours.\n", Category: "epic verse", Tags: []string{"mood:very wet", "long"}, Repository: "attic"}

func TestAC1StoriesLeadsToAFormThatOffersWhatTheFactoryKnows(t *testing.T) {
	t.Parallel()
	w := filled(t)
	set, err := engine.Load("testdata/factory")
	w.must(err)
	set.People = map[string][]string{"ann": {"patron"}}
	set.Repositories = []string{"attic", "cellar"}
	set.Rules.Rule = []engine.Rule{{Category: "elegy", Tag: "ruled", Repository: "attic", Workflow: "essay"}}
	set.Waiting = &engine.Waiting{Min: 9, Max: 9, Last: 1, Window: 1, Categories: []string{"urgent"}, Tags: []string{"now"}}
	_, err = w.book.Apply(set, patron)
	w.must(err)
	b, page := w.browse(listed)
	page = b.Click(page, "New story")
	if page.URL.Path != fresh || page.Status != http.StatusOK || !strings.Contains(page.Body, `aria-current="page">Stories</a>`) {
		t.Fatalf("AC1: the link leads to %s with %d:\n%s", page.URL, page.Status, page.Body)
	}
	f := w.written(page.Body)
	for _, name := range []string{"title", "category", "repository", "tag", "text"} {
		if !strings.Contains(f.body, ` name="`+name+`"`) {
			t.Errorf("AC1: the form has no field %s", name)
		}
	}
	for list, want := range map[string][]string{
		"categories": {"elegy", "urgent", "verse", "prose"}, "repository": {"", "attic", "cellar"}, "tags": {"ruled", "now", "mood:dry", "mood:wet", "long"},
	} {
		if !slices.Equal(f.offers[list], want) {
			t.Errorf("AC1: %s offers %q, and not %q", list, f.offers[list], want)
		}
	}
	if body := w.get(listed, "Person", "eve").Body.String(); strings.Contains(body, "New story") {
		t.Error("AC1: eve, whom the factory does not name, is led to the form")
	}
	if body := w.get(fresh, "Person", "eve").Body.String(); writeForm.MatchString(body) || !strings.Contains(body, "Only a person whom this factory names") {
		t.Errorf("AC1: eve has the form:\n%s", body)
	}
}

func TestAC2TheRefusalShowsTheReasonAndAllThatWasTyped(t *testing.T) {
	t.Parallel()
	w := filled(t)
	typed := w.written(w.page(fresh)).with(poem)
	sent := w.submit(typed, true)
	at := sent.Header().Get("Location")
	if sent.Code != http.StatusSeeOther || len(w.source.acts) != 1 || at != "/f/fac_1/acts/"+w.source.acts[0].ID {
		t.Fatalf("AC2: %d %s %+v", sent.Code, at, w.source.acts)
	}
	a := w.source.acts[0]
	if a.What != cloud.ActNew || a.About != "" || a.Story == nil || fmt.Sprint(*a.Story) != fmt.Sprint(poem) {
		t.Errorf("AC2: the act is %+v with %+v", a, a.Story)
	}
	w.shows(at, `new story A "new" <ode>`, "It waits , since")
	if writeForm.MatchString(w.page(at)) {
		t.Error("AC2: an act that waits is offered to be sent again")
	}
	if again := w.submit(typed, true); again.Header().Get("Location") != at || len(w.source.acts) != 1 {
		t.Errorf("AC2: the same form twice makes %d acts", len(w.source.acts))
	}
	edited := poem
	edited.Text += "And more."
	if other := w.submit(typed.with(edited), true); other.Header().Get("Location") == at || len(w.source.acts) != 2 {
		t.Error("AC2: a form that was edited after going back is dropped")
	}

	w.refuse(a, "no new story is taken: the backlog is full")
	w.shows(at, "It was refused : no new story is taken: the backlog is full")
	f := w.written(w.page(at))
	if !f.holds(poem) || f.action != fresh {
		t.Errorf("AC2: what was typed is lost: %s %v", f.action, f.fields)
	}
	if got := w.submit(f, true).Header().Get("Location"); got == at || len(w.source.acts) != 3 {
		t.Errorf("AC2: sent again it is the act that was refused: %s", got)
	}
	last := w.source.acts[2]
	w.must(w.book.Create("sto_new", engine.Created{Title: last.Story.Title}, engine.Actor{Name: "ann", Kind: ledger.KindPerson, Place: cloud.Web, Act: last.ID}))
	body := w.page("/f/fac_1/acts/" + last.ID)
	if !strings.Contains(body, `<a href="/f/fac_1/stories/sto_new">A &#34;new&#34; &lt;ode&gt;</a>`) || !strings.Contains(words(body), "It was carried out") || writeForm.MatchString(body) {
		t.Errorf("AC2: the page of the act does not lead to the story:\n%s", body)
	}
	bad := w.written(w.page(fresh)).with(cloud.Story{Title: "a\x00b"})
	if got := w.submit(bad, true); got.Code != http.StatusBadRequest || len(w.source.acts) != 3 {
		t.Errorf("AC2: what is no text answers %d", got.Code)
	}
}

func TestAC3AStoryHasTheFormOnlyWhenItCanBeChanged(t *testing.T) {
	t.Parallel()
	w := filled(t)
	const quiet, busy = "/f/fac_1/stories/sto_5", "/f/fac_1/stories/sto_2"
	w.must(w.book.Reword("sto_5", engine.Created{Title: poem.Title, Text: poem.Text, Category: poem.Category, Tags: poem.Tags, Repository: poem.Repository}, patron))
	w.must(w.book.Revise("sto_5", engine.Revision{ID: "rev"}, patron))
	first := w.get(quiet)
	f := w.written(first.Body.String())
	if !f.holds(poem) || f.action != quiet || !strings.Contains(first.Body.String(), "<details><summary>Change it</summary>") {
		t.Errorf("AC3: the form holds %s %v", f.action, f.fields)
	}
	if again := w.get(quiet, "If-None-Match", first.Header().Get("ETag")); again.Code != http.StatusNotModified {
		t.Errorf("AC3: the page of a story that has not changed answers %d", again.Code)
	}
	if writeForm.MatchString(w.page(busy)) {
		t.Error("AC3: a story that is worked on has the form")
	}
	w.shows(busy, "sto_2 cannot be revised while the work of step inking is under way")
	if body := w.get(quiet, "Person", "eve").Body.String(); writeForm.MatchString(body) || strings.Contains(body, "Change it") {
		t.Error("AC3: eve, whom the factory does not name, has the form")
	}

	changed := poem
	changed.Title = "Ode, again"
	w.start("sto_5")
	seen := w.submit(f.with(changed), false).Body.String()
	kept := w.written(seen)
	if !kept.holds(changed) || kept.fields.Get("for") != f.fields.Get("for") || !strings.Contains(seen, "<details open>") {
		t.Errorf("AC3: after a preview, when work has begun, the form holds %v", kept.fields)
	}
	sent := w.submit(kept, true)
	if len(w.source.acts) != 1 {
		t.Fatalf("AC3: it answers %d, and the acts are %+v", sent.Code, w.source.acts)
	}
	a := w.source.acts[0]
	if a.What != cloud.ActChange || a.About != "sto_5" || fmt.Sprint(a.For) != f.fields.Get("for") || fmt.Sprint(*a.Story) != fmt.Sprint(changed) {
		t.Errorf("AC3: the act is %+v with %+v", a, a.Story)
	}
	w.shows(quiet, "ann asked: change of the story waits")
	w.refuse(a, "gate worthy is under way")
	if again := w.written(w.page(sent.Header().Get("Location"))); !again.holds(changed) || again.action != quiet {
		t.Errorf("AC3: the page of the refusal holds %s %v", again.action, again.fields)
	}
	w.shows(quiet, "ann asked: change of the story was refused : gate worthy is under way")
	f.fields.Del("for")
	if got := w.submit(f, true); got.Code != http.StatusBadRequest || len(w.source.acts) != 1 {
		t.Errorf("AC3: a change that does not say what it was made for answers %d", got.Code)
	}
}

func TestAC4ThePreviewShowsWhatThePageOfTheStoryShows(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	text := "# Rain\n\n- it *pours*\n- <script>alert(1)</script>\n\n[a](javascript:alert(1))"
	w.create("sto_1", engine.Created{Title: "Ode", Text: text})
	want := `<div class="md">` + w.shown("sto_1") + "</div>"
	if !strings.Contains(want, "<h1>Rain</h1>") || strings.Contains(want, "<script") {
		t.Fatalf("AC4: the page shows %s", want)
	}
	if !strings.Contains(w.page(listed+"?open=sto_1"), want) {
		t.Error("AC4: the opened row shows something else")
	}
	rec := w.submit(w.written(w.page(fresh)).with(cloud.Story{Text: strings.ReplaceAll(text, "\n", "\r\n")}), false)
	body := rec.Body.String()
	if _, preview, ok := strings.Cut(body, `id="preview"`); rec.Code != http.StatusOK || !ok || !strings.Contains(preview, want) {
		t.Errorf("AC4: the preview answers %d and shows something else:\n%s", rec.Code, body)
	}
	if f := w.written(body); f.fields.Get("text") != text || !strings.Contains(f.body, `formaction="/f/fac_1/new#preview"`) {
		t.Errorf("AC4: after the preview the form holds %v", f.fields)
	}
	if len(w.source.acts) != 0 {
		t.Error("AC4: a preview is stored")
	}
}
