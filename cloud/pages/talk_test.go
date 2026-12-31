package pages_test

import (
	"context"
	"html"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/internal/browsertest"
	"github.com/orbelle/satelle/v2/ledger"
	"github.com/orbelle/satelle/v2/web/assets"
)

const wish = "/f/fac_1/stories/sto_90"

func advised(t *testing.T, talk *engine.Talk) *world {
	t.Helper()
	w := newWorld(t)
	w.apply(func(set *engine.Set) {
		set.Roles = map[string][]string{"patron": {"ask", "see", "change", "manage"}, "user": {"ask", "follow"}, "viewer": {"ask", "see"}}
		set.People = map[string][]string{"ann": {"patron"}, "cy": {"user"}, "di": {"viewer"}}
		set.Requests = &engine.Requests{Workflow: "essay", Talk: talk}
	})
	w.must(w.book.Create("sto_90", engine.Created{Title: "A bell for the door", Text: "It rings."}, w.actor("cy")))
	w.source.staffed = true
	return w
}

func (w *world) actor(name string) (by engine.Actor) {
	w.t.Helper()
	w.book.View(func(applied engine.Applied, _ engine.State) { by, _ = applied.Person(name) })
	return by
}

func (w *world) talk() (talk engine.Talked) {
	w.book.View(func(_ engine.Applied, state engine.State) { talk = state.Items["sto_90"].Talk })
	return talk
}

func (w *world) thinks() uint64 {
	w.t.Helper()
	turn, err := w.book.TalkBegin("sto_90", w.talk().Open, "ses-1", "scribe", "", machine)
	w.must(err)
	return turn
}

func (w *world) says(by, text, answer string, drafts ...engine.NewStory) {
	w.t.Helper()
	w.must(w.book.Say("sto_90", text, w.actor(by)))
	w.must(w.book.TalkAnswer("sto_90", w.thinks(), answer, drafts, machine))
}

func (w *world) talkForms(person string) map[string]offered {
	w.t.Helper()
	w.source.person = person
	found := map[string]offered{}
	for _, m := range regexp.MustCompile(`(?s)<form class="[^"]*"(?: data-given)? method="post" action="([^"]*)">(.*?)</form>`).FindAllStringSubmatch(w.lands(wish, "Person", person).Body.String(), -1) {
		o := offered{html.UnescapeString(m[1]), url.Values{}, words(m[2])}
		for _, f := range regexp.MustCompile(`<input [^>]*>`).FindAllString(m[2], -1) {
			o.fields.Set(attribute(f, "name"), attribute(f, "value"))
		}
		for _, f := range regexp.MustCompile(`(?s)<textarea name="([^"]*)"[^>]*>\n?(.*?)</textarea>`).FindAllStringSubmatch(m[2], -1) {
			o.fields.Set(f[1], html.UnescapeString(f[2]))
		}
		switch what := o.fields.Get("what"); what {
		case cloud.ActTalk, cloud.ActWording, cloud.ActRaise:
			found[what] = o
		}
	}
	return found
}

func (w *world) sends(o offered, more ...string) cloud.Act {
	w.t.Helper()
	if got := w.post(o, more...); got.Code != http.StatusSeeOther || got.Header().Get("Location") != wish+"#talk" {
		w.t.Fatalf("the act is answered with %d %s: %s", got.Code, got.Header().Get("Location"), got.Body)
	}
	a := &w.source.acts[len(w.source.acts)-1]
	a.By = w.source.person
	return *a
}

var talks = &engine.Talk{Agent: "scribe", Skill: "advise", Turns: 9, Talks: 9}

func TestATalkStandsOnThePageOfTheRequestInItsOrder(t *testing.T) {
	t.Parallel()
	w := advised(t, talks)
	sent := w.sends(w.talkForms("cy")[cloud.ActTalk], "reason", "I want it\r\nloud")
	if sent.Reason != "I want it\nloud" || sent.About != "sto_90" {
		t.Errorf("the word that was sent is %+v", sent)
	}
	w.shows(wish, "cy asked: word to the agent. It waits , since", "Look again")
	if forms := w.talkForms("cy"); len(forms) != 0 {
		t.Errorf("while a word is on its way there are the forms %v", forms)
	}
	by := w.actor("cy")
	by.Act = sent.ID
	w.must(w.book.Say("sto_90", sent.Reason, by))
	w.source.acts[0].Event = uint64(len(w.source.events["fac_1"]))
	w.shows(wish, "The last word waits for the agent, since")
	turn := w.thinks()
	if body := w.page(wish); !strings.Contains(words(body), "The agent is at work on an answer, since") || !strings.Contains(body, `http-equiv="refresh"`) || strings.Contains(body, "scribe") {
		t.Errorf("whoever only follows reads, while the agent works,\n%s", body)
	}
	w.source.person = "ann"
	w.shows(wish, "The agent scribe is at work on an answer, since", "wrote to the agent I want it loud")
	w.must(w.book.TalkAnswer("sto_90", turn, "How **loud**? <script>x</script>", nil, machine))
	w.must(w.book.Say("sto_90", "As a gong", w.actor("ann")))
	w.must(w.book.TalkFail("sto_90", w.thinks(), "/srv/secret-place is missing", machine))

	order := func(person string, want ...string) {
		t.Helper()
		w.source.person = person
		text, from := words(w.page(wish)), 0
		for _, s := range append([]string{"You talk with an agent of this factory, not with a person."}, want...) {
			at := strings.Index(text[from:], s)
			if at < 0 {
				t.Fatalf("%s does not read %q after what comes before it:\n%s", person, s, text)
			}
			from += at
		}
	}
	order("cy", "cy,", "I want it loud", "the agent,", "How loud ?", "ann,", "As a gong", "The agent could not answer", "Send to the agent")
	order("ann", "I want it loud", "scribe, an agent,", "How loud ?", "As a gong", "The agent could not answer: /srv/secret-place is missing", "Send to the agent")
	w.source.person = "cy"
	if body := w.page(wish); strings.Contains(body, "secret-place") || strings.Contains(body, "scribe") || strings.Contains(body, "<script>x") {
		t.Errorf("whoever only follows reads\n%s", body)
	}
}

func TestARequestHasNoFieldForATalkThatTheFactoryDoesNotName(t *testing.T) {
	t.Parallel()
	w := advised(t, nil)
	for _, person := range []string{"cy", "ann"} {
		if forms := w.talkForms(person); len(forms) != 0 {
			t.Errorf("%s is offered %v", person, forms)
		}
		w.hides(wish, "Talk with an agent")
	}
	w = advised(t, &engine.Talk{Agent: "scribe", Skill: "advise", Turns: 1, Talks: 1})
	if forms := w.talkForms("di"); len(forms) != 0 {
		t.Errorf("whoever may only look is offered %v", forms)
	}
	field := w.talkForms("cy")[cloud.ActTalk]
	for person, want := range map[string]int{"cy": http.StatusSeeOther, "ann": http.StatusSeeOther, "di": http.StatusForbidden} {
		w.source.person = person
		if got := w.post(field, "reason", "a word"); got.Code != want {
			t.Errorf("a word of %s is answered with %d: %s", person, got.Code, got.Body)
		}
	}
	w.must(w.book.Create("sto_91", engine.Created{Title: "Of ann"}, w.actor("ann")))
	w.source.person = "cy"
	if got := w.post(field, "about", "sto_91"); got.Code != http.StatusNotFound {
		t.Errorf("a word about what cy may not see is answered with %d", got.Code)
	}
	w.source.acts = nil
	w.says("cy", "a word", "an answer")
	if forms := w.talkForms("cy"); len(forms) != 0 {
		t.Errorf("after the last word of the day cy is offered %v", forms)
	}
	w.shows(wish, "this talk had its 1 words in 24 hours, and takes the next one at 20")
}

func TestADraftIsOfferedForChangeAndOnlyWithTheRightForRaising(t *testing.T) {
	t.Parallel()
	w := advised(t, talks)
	w.says("cy", "draft it", "here", engine.NewStory{ID: "sto_95", Created: engine.Created{Title: "A gong", Text: "- AC1: it *rings*"}})
	forms := w.talkForms("cy")
	if _, raises := forms[cloud.ActRaise]; raises || forms[cloud.ActWording].fields.Get("title") != "A gong" || forms[cloud.ActWording].fields.Get("text") != "- AC1: it *rings*" {
		t.Fatalf("whoever asked is offered %+v", forms)
	}
	raise := w.talkForms("ann")[cloud.ActRaise]
	w.source.person = "cy"
	if got := w.post(raise); got.Code != http.StatusForbidden || len(w.source.acts) != 0 {
		t.Errorf("cy raises the draft: %d with %+v", got.Code, w.source.acts)
	}
	sent := w.sends(forms[cloud.ActWording], "title", "A bigger gong", "text", "AC1: it rings\r\nAC2: loud")
	if sent.Story == nil || sent.Story.Title != "A bigger gong" || sent.Story.Text != "AC1: it rings\nAC2: loud" || sent.To != "sto_95" {
		t.Fatalf("the change that was sent is %+v with %+v", sent, sent.Story)
	}
	w.must(w.book.Note(cloud.OpRefused, "sto_90", map[string]string{"Reason": "it was changed since"}, engine.Actor{Name: "cy", Kind: ledger.KindPerson, Place: cloud.Web, Act: sent.ID}))
	w.source.acts[0].Event = uint64(len(w.source.events["fac_1"]))
	back := w.talkForms("cy")[cloud.ActWording]
	if back.fields.Get("title") != "A bigger gong" || back.fields.Get("text") != "AC1: it rings\nAC2: loud" || back.action == forms[cloud.ActWording].action {
		t.Errorf("after a refusal the field holds %+v", back)
	}
	w.shows(wish, "was refused : it was changed since")

	w.must(w.book.WordDraft("sto_90", "sto_95", w.talk().Drafts[0].Worded, "A bigger gong", "It rings", w.actor("cy")))
	act := w.sends(w.talkForms("ann")[cloud.ActRaise])
	w.must(w.book.RaiseDraft(act.About, act.To, act.For, w.actor("ann")))
	w.source.acts = nil
	w.source.person = "ann"
	if body := w.page(wish); !strings.Contains(body, `raised as <a href="/f/fac_1/stories/sto_95">`) {
		t.Errorf("the draft does not lead to its story:\n%s", body)
	}
	w.source.person = "cy"
	if body := w.page(wish); !strings.Contains(body, "raised as sto_95") || strings.Contains(body, "stories/sto_95") {
		t.Errorf("cy is led to a story they may not open:\n%s", body)
	}
}

func TestTheLabelsOfADraftNameTheirTopicAndLeadOnlyWhoeverSeesTheStories(t *testing.T) {
	t.Parallel()
	w := advised(t, talks)
	w.says("cy", "draft it", "here", engine.NewStory{ID: "sto_95", Created: engine.Created{Title: "A gong", Text: "It rings", Category: "plea", Repository: "abbey", Tags: []string{"epic:bells"}}})
	for person, leads := range map[string]bool{"ann": true, "cy": false} {
		_, draft, _ := strings.Cut(w.readBy(person, wish), `<article id="sto_95">`)
		draft, _, _ = strings.Cut(draft, "</article>")
		for _, label := range []string{"<b>category</b>:plea", "<b>repository</b>:abbey", "<b>epic</b>:bells"} {
			if !strings.Contains(draft, label) {
				t.Errorf("%s does not read %s at the draft:\n%s", person, label, draft)
			}
		}
		if strings.Contains(draft, "stories?category=plea") != leads {
			t.Errorf("the labels lead %s to the stories: %v is wanted in\n%s", person, leads, draft)
		}
	}
}

func TestAnOwnRequestWithAFormForContributorsIsNotLoadedAgainByItself(t *testing.T) {
	t.Parallel()
	w := advised(t, talks)
	w.apply(func(set *engine.Set) {
		set.Roles = map[string][]string{"patron": {"ask", "see", "change", "manage"}, "user": {"ask", "follow"}, "writer": {"contribute"}}
		set.People = map[string][]string{"ann": {"patron"}, "cy": {"user"}, "di": {"writer"}}
		set.Requests = &engine.Requests{Workflow: "essay", Talk: talks}
	})
	w.must(w.book.Say("sto_90", "How loud?", w.actor("cy")))
	body := w.readBy("cy", wish)
	w.has("the page of the own request", words(body), "Contributors cy", "The last word waits for the agent, since", "Look again")
	if strings.Contains(body, `http-equiv="refresh"`) {
		t.Errorf("a name that is being typed is lost when the page loads again:\n%s", body)
	}
}

func TestADraftThatNobodyTouchesIsShownAsItIsNowAndTypedWordsStay(t *testing.T) {
	t.Parallel()
	w := advised(t, talks)
	w.says("cy", "draft it", "here", engine.NewStory{ID: "sto_95", Created: engine.Created{Title: "A gong", Text: "It rings"}})
	d := w.desk(wish)
	const title, words = "document.querySelectorAll('#talk input[name=title]')", "document.querySelector('#talk > form textarea')"
	d.Run(words+".value = 'my own'", nil)
	d.change(func() {
		w.must(w.book.WordDraft("sto_90", "sto_95", w.talk().Drafts[0].Worded, "A bigger gong", "It rings", w.actor("cy")))
	})
	d.tick(10 * time.Second)
	d.Wait(title + "[0].value === 'A bigger gong'")
	d.is("one form for the draft", title+".length === 1")
	d.is("the words that were typed", words+".value === 'my own'")
}

func TestATalkIsReadAndWrittenOnAPhoneWithoutScripts(t *testing.T) {
	t.Parallel()
	w := advised(t, talks)
	w.says("cy", strings.Repeat("Averylongwordthatdoesnotend", 9), "It could be\n\n```\n"+strings.Repeat("a line of code ", 20)+"\n```", engine.NewStory{ID: "sto_95", Created: engine.Created{Title: strings.Repeat("Gong", 40), Text: "- AC1: it rings"}})
	mux := http.NewServeMux()
	mux.Handle(assets.Prefix, assets.Handler())
	mux.HandleFunc("/f/", func(rw http.ResponseWriter, r *http.Request) {
		person := "ann"
		if c, err := r.Cookie("person"); err == nil {
			person = c.Value
		}
		w.handler.ServeHTTP(rw, r.WithContext(context.WithValue(r.Context(), personKey{}, person)))
	})
	mux.HandleFunc("/as/{person}", func(rw http.ResponseWriter, r *http.Request) {
		http.SetCookie(rw, &http.Cookie{Name: "person", Value: r.PathValue("person"), Path: "/"})
		http.Redirect(rw, r, wish, http.StatusSeeOther)
	})
	ts := httptest.NewServer(mux)
	t.Cleanup(ts.Close)
	c := browsertest.NewChromium(t)
	c.Scripts(false)
	for _, person := range []string{"cy", "ann"} {
		for _, scheme := range []string{"light", "dark"} {
			c.Look(360, 740, scheme, "no-preference")
			c.Open(ts.URL + "/as/" + person)
			var wide, small bool
			c.Run("document.documentElement.scrollWidth > innerWidth", &wide)
			c.Run("Array.from(document.querySelectorAll('#talk button, #talk summary')).some(e => e.getBoundingClientRect().height < 24)", &small)
			if wide || small {
				t.Errorf("for %s in %s the page is too wide: %v, and has something too small to press: %v", person, scheme, wide, small)
			}
		}
	}
	c.Click("#talk summary")
	c.Wait("document.querySelector('#talk details input[name=title]').getBoundingClientRect().height > 0")
	c.Run("document.querySelector('#talk > form textarea').value = 'louder'", nil)
	c.Click("#talk > form button")
	c.Wait("location.hash === '#talk' && document.body.textContent.includes('Look again')")
	if a := w.last(); a.What != cloud.ActTalk || a.Reason != "louder" {
		t.Errorf("without scripts the page sent %+v", a)
	}
	w.source.acts = nil
	w.says("ann", "louder", "As loud as it can be")
	c.Click("#talk a")
	c.Wait("document.body.textContent.includes('As loud as it can be')")
}
