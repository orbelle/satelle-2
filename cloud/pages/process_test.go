package pages_test

import (
	"encoding/json"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/pages"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/ledger"
	"github.com/orbelle/satelle/v2/staff"
)

const wanted = home + "process"

func ruled(set *engine.Set) {
	set.Repositories = []string{"desk"}
	set.Workflows["custom"] = engine.Workflow{Name: "custom", Start: "said",
		Steps:  map[string]engine.Step{"said": {}, "ruled": {Command: "rule", Pass: "kept"}, "kept": {End: true}},
		Routes: []engine.Route{{From: []string{"said"}, To: "ruled"}, {From: []string{"said"}, To: "kept"}}}
	set.Workflows["wish"] = engine.Workflow{Name: "wish", Start: "heard",
		Steps: map[string]engine.Step{"heard": {Agent: "scribe", Skill: "hear", Pass: "granted"}, "granted": {End: true}, "denied": {End: true}}}
	set.Rules.Rule = append(set.Rules.Rule, engine.Rule{Category: "custom", Workflow: "custom"})
	set.Roles = map[string][]string{"patron": staff.Rights(), "maker": {"ask", "follow", "see", "change", "answer"}, "user": {"ask", "follow"}}
	set.People = map[string][]string{"ann": {"patron"}, "bo": {"maker"}, "cy": {"user"}}
	set.Requests = &engine.Requests{Workflow: "wish", Taken: "granted", Declined: "denied"}
	set.Applies = &engine.Applies{Workflow: "custom", By: []string{"patron"}, Manage: true, Repository: "desk", Branch: "main"}
}

func (w *world) wishes(id, title, text, name string) {
	w.t.Helper()
	_, _, err := w.book.Request(id, engine.Created{Title: title, Text: text, Category: "verse", Process: true}, engine.Client("Claude for "+name, name))
	w.must(err)
}

func takeForm(body string) (action string) {
	if m := regexp.MustCompile(`id="take" method="post" action="([^"]*)"`).FindStringSubmatch(body); m != nil {
		return m[1]
	}
	return ""
}

func TestTheRequestsAboutTheProcessAreOneListThatThoseWithManageTakeFrom(t *testing.T) {
	t.Parallel()
	w := filled(t)
	w.source.staffed, w.source.person = true, "ann"
	if got := w.get(wanted); got.Code != http.StatusNotFound || strings.Contains(w.page(home+"now"), `href="`+wanted) {
		t.Errorf("a factory that does not set it answers %d", got.Code)
	}
	w.apply(ruled)
	w.create("sto_80", engine.Created{Title: "Fewer rules", Category: "custom", Repository: "desk"})
	w.wishes("sto_90", "One gate less", "The critic is *slow*.", "cy")
	w.wishes("sto_91", "A softer pen", "It scratches.", "bo")
	w.wishes("sto_92", "No more ink", "It stains.", "cy")
	list := []string{"Requests about the process 3", "sto_90 One gate less heard operator raised ", "sto_91 A softer pen heard operator raised ", "No more ink"}

	w.source.person = "bo"
	w.shows(wanted, list...)
	w.has("the opened request", w.openedAt(wanted, "s-sto_90"), "The critic is slow .", "Asked by")
	opened := w.unfoldedAt(wanted, "sto_90")
	w.showsField("the opened request", opened, "Who asked", "cy")
	w.has("the opened request", words(opened), "Tags category :verse")
	w.shows(home+"now", "Process 3", "Actions 3")
	if body := w.viewAs("bo", wanted, "sto_90"); !strings.Contains(body, "One gate less") || strings.Contains(body, "<form class=\"write\"") || strings.Contains(body, "checkbox") || strings.Contains(body, "Decline") {
		t.Errorf("whoever has not the right manage gets a form:\n%s", words(body))
	}
	w.same("a story of the process, for bo", w.offers(home+"stories/sto_80", "bo"), "Name Add")
	for _, a := range []url.Values{
		{"what": {cloud.ActTake}, "about": {cloud.AboutProcess}, "item": {"sto_90"}},
		{"what": {cloud.ActDecline}, "about": {"sto_90"}, "reason": {"no"}},
	} {
		if got := w.post(offered{home + "acts/" + idOf(9), a, ""}); got.Code != http.StatusForbidden || len(w.source.acts) != 0 {
			t.Errorf("bo sends %v and is answered %d", a, got.Code)
		}
	}

	w.source.person = "ann"
	w.shows(wanted, append(list, "Take up those that are ticked, as one story Requests One gate less A softer pen No more ink")...)
	w.has("the opened request, for ann", w.openedAt(wanted, "s-sto_90"), "whoever asked reads the reason. Reason Decline")
	if boxes := strings.Count(between(w.page(wanted), `id="take"`, "</form>"), `type="checkbox" name="item"`); boxes != 3 {
		t.Errorf("of three requests %d can be ticked", boxes)
	}
	for person, may := range map[string]bool{"ann": true, "bo": false} {
		w.source.person = person
		s, _ := told[pages.StoryAnswer](w)(w.answers().Story(t.Context(), "fac_1", "sto_80", 1, 1, 1))
		if got := slices.ContainsFunc(s.Moves, func(m pages.MoveAnswer) bool { return m.To == "ruled" }); got != may {
			t.Errorf("%s may move a story of the process: %t, and the moves are %+v", person, got, s.Moves)
		}
	}
	w.source.person = "ann"
	action := takeForm(w.page(wanted))
	fields := url.Values{"what": {cloud.ActTake}, "about": {cloud.AboutProcess}}
	if got := w.post(offered{action, fields, ""}); got.Code != http.StatusBadRequest || len(w.source.acts) != 0 {
		t.Errorf("taking none is answered %d", got.Code)
	}
	fields["item"] = []string{"sto_90", "sto_91"}
	if got := w.post(offered{action, fields, ""}, "title", "A lighter desk", "text", "Both at once.", "reason", "good ideas"); got.Code != http.StatusSeeOther {
		t.Fatalf("taking two is answered %d: %s", got.Code, got.Body)
	}
	a := w.last()
	if a.What != cloud.ActTake || !slices.Equal(a.Items, []string{"sto_90", "sto_91"}) || a.Story.Title != "A lighter desk" || a.Story.Text != "Both at once." || a.Reason != "good ideas" {
		t.Errorf("what is sent is %+v", a)
	}
	w.shows(wanted, "ann asked: take up sto_90, sto_91 waits", "sto_90 One gate less heard operator sent raised ", "sto_91 A softer pen heard operator sent raised ")
	for _, id := range a.Items {
		w.has("the opened request that is taken up", w.openedAt(wanted, "s-"+id), "What was sent waits for a machine: take up sto_90, sto_91")
	}
	ann := engine.Actor{Name: "ann", Kind: ledger.KindPerson, Place: cloud.Web, Act: a.ID}
	w.must(w.book.Take(a.Items, "sto_93", engine.Created{Title: a.Story.Title, Text: a.Story.Text, Reason: a.Reason}, ann))
	w.shows(wanted, "Requests about the process 1", "No more ink")
	w.hides(wanted, "One gate less", "A softer pen")
	w.shows(home+"stories/sto_93", "A lighter desk", "Both at once.", "sto_90, asked by cy", "sto_91, asked by bo", "created sto_93, which takes up sto_90, sto_91")
	w.shows(home+"stories/sto_90", "sto_93 takes it up: good ideas; sto_93 is at said", "created sto_93, which takes up sto_90, sto_91")

	if way := regexp.MustCompile(`aria-current="step"><td><[^>]+>[a-z]+<`).FindString(w.page(home + "stories/sto_90")); !strings.HasSuffix(way, ">granted<") {
		t.Errorf("the way of a request that was taken up ends at %q", way)
	}

	decline := w.form(wanted, "Decline")
	if got := w.post(decline, "reason", " "); got.Code != http.StatusBadRequest {
		t.Errorf("a decline with no reason is answered %d", got.Code)
	}
	if got := w.post(decline, "reason", "we need it"); got.Code != http.StatusSeeOther {
		t.Fatalf("a decline is answered %d: %s", got.Code, got.Body)
	}
	if a := w.last(); a.What != cloud.ActDecline || a.About != "sto_92" || a.Reason != "we need it" {
		t.Errorf("what is sent is %+v", a)
	}
}

func TestWhoeverAskedReadsWhatBecameOfTheirRequestAndNothingElse(t *testing.T) {
	t.Parallel()
	w := filled(t)
	w.apply(ruled)
	w.wishes("sto_90", "One gate less", "The critic is slow.", "cy")
	w.wishes("sto_91", "A secret wish", "Nobody else reads this.", "bo")
	w.wishes("sto_92", "No more ink", "It stains.", "cy")
	w.source.staffed, w.source.person = true, "cy"
	reads := func(id, want string) {
		t.Helper()
		w.shows(home+"stories/"+id, "About the process: "+want)
		w.shows(home, "About the process: "+want)
		a, err := w.answers().Story(t.Context(), "fac_1", id, 1, 1, 1)
		w.must(err)
		data, err := json.Marshal(a)
		w.must(err)
		var got struct{ Data pages.OwnAnswer }
		w.must(json.Unmarshal(data, &got))
		if !got.Data.Process || got.Data.Became != want {
			t.Errorf("an AI client of cy reads %s", data)
		}
		for name, text := range map[string]string{"the page": w.page(home + "stories/" + id), "the list": w.page(home), "the answer": string(data)} {
			for _, hidden := range []string{"sto_91", "A secret wish", "Nobody else", "scribe"} {
				if strings.Contains(text, hidden) {
					t.Errorf("%s of %s shows %q", name, id, hidden)
				}
			}
		}
	}
	reads("sto_90", "waits for somebody with the right manage to take it up or decline it")
	w.must(w.book.Take([]string{"sto_90", "sto_91"}, "sto_93", engine.Created{Reason: "a good idea"}, patron))
	w.must(w.book.Decline("sto_92", "we need it", patron))
	reads("sto_92", "was declined: we need it")
	w.equal("the declined request in the list", []string{inPlaces(w.line(home, "s-sto_92"))}, "sto_92 | No more ink | denied ended asked AGE ago About the process: was declined: we need it | AGE")
	reads("sto_90", "sto_93 takes it up: a good idea; sto_93 is at said")
	w.must(w.book.Move("sto_93", "kept", "", "the gate is gone", patron))
	reads("sto_90", "sto_93 takes it up: a good idea; sto_93 ended at kept: the gate is gone")
	_, err := w.book.Tell("sto_90", "Is it gone for good?", keeper)
	w.must(err)
	w.must(w.book.Move("sto_5", "binned", "", "no", patron))
	reads("sto_90", "sto_93 takes it up: a good idea; sto_93 ended at kept: the gate is gone")
	for _, path := range []string{wanted, home + "stories/sto_93", home + "stories/sto_91"} {
		if got := w.get(path); got.Code != http.StatusNotFound {
			t.Errorf("cy asks for %s and is answered %d", path, got.Code)
		}
	}
}

func TestAnActionOfAProcessStorySaysWhetherTheOrchestratorMayAnswerIt(t *testing.T) {
	t.Parallel()
	const counts, passes = "The first answer counts.", "The orchestrator can only pass this on."
	for name, may := range map[string]bool{"it may not lead one": false, "it may lead one": true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := newWorld(t)
			w.source.staffed, w.source.person = true, "ann"
			w.apply(func(set *engine.Set) {
				ruled(set)
				set.Actions = &engine.Actions{First: engine.ForOrchestrator}
				set.Applies.Orchestrator = may
			})
			w.create("sto_80", engine.Created{Title: "Fewer rules", Category: "custom", Repository: "desk"})
			_, err := w.book.Ask("sto_80", choosing, keeper)
			w.must(err)
			got := w.openedAt(needs, "s-sto_80")
			w.has("the action", got, "who :orchestrator")
			if strings.Contains(got, counts) != may || strings.Contains(got, passes) == may {
				t.Errorf("the orchestrator may answer it: %t, and the page says %s", may, got)
			}
		})
	}
}

func TestTheAnswerToAGateOfAProcessStoryIsTakenBackOnlyByThoseWithManage(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.source.staffed, w.source.person = true, "ann"
	w.apply(func(set *engine.Set) {
		ruled(set)
		set.Workflows["essay"].Steps["ruled"] = engine.Step{Command: "rule", Pass: "printed"}
		set.Applies.Workflow = "essay"
	})
	w.source.beat(working(4, "nut"))
	w.create("sto_80", engine.Created{Title: "Fewer rules", Repository: "desk"})
	w.toPatron("sto_80")
	if got := w.post(w.form(needs, "Yes No"), "answer", "yes"); got.Code != http.StatusSeeOther {
		t.Fatalf("the answer of ann is answered %d: %s", got.Code, got.Body)
	}
	verdict := w.last()
	for person, may := range map[string]bool{"ann": true, "bo": false} {
		row := w.viewAs(person, needs, verdict.ID)
		w.has("the row under Actions for "+person, words(row), "ann asked this at")
		for where, body := range map[string]string{"the row under Actions": row, "the page of the answer": w.as(person, home+"acts/"+verdict.ID)} {
			if offersBack(body, verdict) != may {
				t.Errorf("%s lets %s take the answer back: %t", where, person, !may)
			}
		}
	}
	back := offered{home + "acts/" + verdict.ID + "/back", url.Values{}, ""}
	w.source.person = "bo"
	if got := w.post(back); got.Code != http.StatusForbidden || w.last().Back {
		t.Errorf("bo takes the answer back and is answered %d", got.Code)
	}
	w.source.person = "ann"
	if got := w.post(back); got.Code != http.StatusSeeOther || got.Header().Get("Location") != atNow || !w.last().Back {
		t.Errorf("ann takes the answer back and is answered %d %s", got.Code, got.Header().Get("Location"))
	}
	if left := rowsOf(w.page(needs)); left[verdict.ID] != "" || left["s-sto_80"] == "" {
		t.Error("the list Actions keeps the answer that was taken back, or lacks its question")
	}
}

func TestADeclinedRequestSaysInTheListThatItWaitsAndThenLeavesIt(t *testing.T) {
	t.Parallel()
	w := filled(t)
	w.apply(ruled)
	w.wishes("sto_90", "One gate less", "The critic is slow.", "cy")
	declines := func() cloud.Act {
		t.Helper()
		got := w.post(w.form(wanted, "Decline"), "reason", "we need it")
		if to := got.Header().Get("Location"); got.Code != http.StatusSeeOther || to != wanted {
			t.Fatalf("a decline is answered %d and leads to %q: %s", got.Code, to, got.Body)
		}
		w.has("the row once it is declined", words(w.line(wanted, "s-sto_90")), "One gate less heard operator sent raised ")
		w.has("the request once it is declined", w.openedAt(wanted, "s-sto_90"), "What was sent waits for a machine: decline sto_90")
		return w.last()
	}
	w.refuse(declines(), "a story takes it up now")
	w.has("the row once the decline was refused", words(w.line(wanted, "s-sto_90")), "One gate less heard operator refused raised ")
	w.has("the request once the decline was refused", w.openedAt(wanted, "s-sto_90"), "What was sent decline sto_90 was refused: a story takes it up now")
	a := declines()
	w.must(w.book.Decline("sto_90", a.Reason, engine.Actor{Name: "ann", Kind: ledger.KindPerson, Place: cloud.Web, Act: a.ID}))
	w.equal("the list once it is carried out", entriesOf(w.page(wanted)))
	w.shows(wanted, "No request about the process is open.")
}
