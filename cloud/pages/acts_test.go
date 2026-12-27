package pages_test

import (
	"fmt"
	"html"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/pages"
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
	for _, m := range aReply.FindAllStringSubmatch(body, -1) {
		o := offered{html.UnescapeString(m[1]), url.Values{}, words(aLabel.FindString(m[2]))}
		for _, f := range field.FindAllStringSubmatch(m[2], -1) {
			o.fields.Set(f[1], html.UnescapeString(f[2]))
		}
		for _, b := range aButton.FindAllStringSubmatch(m[2], -1) {
			o.text += " " + b[4]
		}
		if o.fields.Get("what") == cloud.ActAnswer {
			found = append(found, o)
		}
	}
	return found
}

func (w *world) offers(path string, person ...string) (texts []string) {
	w.t.Helper()
	for _, o := range forms(w.lands(path, append([]string{"Person"}, person...)...).Body.String()) {
		texts = append(texts, o.text)
	}
	return texts
}

func (w *world) offersOpened(path string, person ...string) (texts []string) {
	w.t.Helper()
	w.same("the closed entries of "+path, w.offers(path, person...))
	for _, to := range leadsOf(w.page(path)) {
		texts = append(texts, w.offers(to, person...)...)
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
	body := w.page(path)
	all := forms(body)
	for _, to := range leadsOf(body) {
		all = append(all, forms(w.page(to))...)
	}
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

func TestTheViewsOfferTheAnswersAndTheQueues(t *testing.T) {
	t.Parallel()
	w := filled(t)
	w.same("a story at work", w.offers("/f/fac_1/stories/sto_2", "ann"))
	w.same("a story that asks", w.offers("/f/fac_1/stories/sto_1", "ann"), "Reason Yes No")
	w.same("a story set aside", w.offers("/f/fac_1/stories/sto_3", "ann"))
	w.same("Actions", w.offersOpened(home+"needs", "ann"), "Reason Yes No", "Start monday")
	w.same("the search", w.offersOpened(listed, "ann"), "Reason Yes No", "Start monday")
	w.same("the filter of a queue", w.offersOpened(filter("queues/monday"), "ann"), "Start monday")
	w.same("the queue", w.offers(home+"queues/monday", "ann"), "Start monday")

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
	w.shows(home, "Actions 2")
	w.shows(home+"queues/monday", "queue monday holds 1 and starts with 2")
	got := w.offersOpened("/f/fac_1/needs", "ann")
	w.same("a step that is gone", got, "Reason Yes No")
	w.same("an early queue", w.offers(home+"queues/monday", "ann"), "Start monday")
}

const again = `<noscript><meta http-equiv="refresh" content="2"></noscript>`

func (w *world) judges(a cloud.Act) {
	w.t.Helper()
	var asks engine.Attempt
	w.book.View(func(_ engine.Applied, state engine.State) {
		for _, open := range state.Items[a.About].Open {
			if open.Event() == a.For {
				asks = open
			}
		}
	})
	v := engine.Failed
	if a.Answer == cloud.Yes {
		v = engine.Passed
	}
	w.must(w.book.Finish(asks.Answer(v, a.Reason), as(a)))
	for i := range w.source.acts {
		if w.source.acts[i].ID == a.ID {
			w.source.acts[i].Event = uint64(len(w.source.events["fac_1"]))
		}
	}
}

func TestAC2ThePageShowsTheResultOrTheReasonOfTheRefusal(t *testing.T) {
	t.Parallel()
	w := filled(t)
	const story = "/f/fac_1/stories/sto_1"
	f := w.form(story, "Yes No")
	sent := w.post(f, "answer", "yes", "reason", "it rains")
	at := f.action
	if to := sent.Header().Get("Location"); sent.Code != http.StatusSeeOther || to != home+"now" || len(w.source.acts) != 1 {
		t.Fatalf("AC2: %d %s %+v", sent.Code, to, w.source.acts)
	}
	a := w.source.acts[0]
	if a.What != cloud.ActAnswer || a.About != "sto_1" || a.Answer != cloud.Yes || a.For == 0 || a.Reason != "it rains" {
		t.Errorf("AC2: the act is %+v", a)
	}
	w.shows(at, "answer yes", "ann asked this", "It waits , since", "Reason: it rains", "Take back")
	w.shows(story, "ann asked: answer yes waits")
	if !strings.Contains(w.page(at), again) || strings.Contains(w.page(story), "http-equiv") {
		t.Error("AC2: only the page of an act that waits asks again by itself")
	}

	w.source.settles = func() { w.judges(a) }
	w.shows(at, "It was carried out", "Ode to rain")
	w.hides(at, "Take back")
	if strings.Contains(w.page(at), "http-equiv") {
		t.Error("AC2: the page of an act that is settled asks again")
	}
	w.shows(story, "ann asked: answer yes was carried out")

	w.must(w.book.Note(cloud.OpRefused, "sto_1", map[string]string{"Reason": "it cannot be"}, engine.Actor{Name: "ann", Kind: ledger.KindPerson, Act: "act_" + strings.Repeat("0", 32)}))
	w.source.acts = append(w.source.acts, cloud.Act{ID: "act_" + strings.Repeat("0", 32), By: "ann", What: cloud.ActAnswer, About: "sto_1", Answer: cloud.No, For: a.For, Made: time.Now()})
	w.shows("/f/fac_1/acts/act_"+strings.Repeat("0", 32), "It was refused : it cannot be")
	w.shows(story, "ann asked: answer no was refused : it cannot be")
	w.hides(story, "was carried out")
	if w.get("/f/fac_1/acts/act_"+strings.Repeat("1", 32)).Code != http.StatusNotFound {
		t.Error("AC2: an act that nobody asked has a page")
	}
}

func TestAC4APageReadTwiceKnowsTheActsOfWhatCameInBetween(t *testing.T) {
	t.Parallel()
	w := filled(t)
	const story = listed + "/sto_1"
	w.post(w.form(story, "Yes No"), "answer", "yes")
	settled := w.source.acts[0]
	w.source.settles = func() { w.judges(settled) }
	raced := w.page(story)
	if !strings.Contains(words(raced), "ann asked: answer yes was carried out") {
		t.Errorf("AC4: the page that was read twice does not show what came in between:\n%s", words(raced))
	}
	if got, want := fmt.Sprint(forms(raced)), fmt.Sprint(forms(w.page(story))); got != want {
		t.Errorf("AC4: the page that was read twice asks for %s, and the next one for %s", got, want)
	}
}

func TestNoPageMovesCancelsOrHoldsAStory(t *testing.T) {
	t.Parallel()
	w := filled(t)
	var entered uint64
	w.book.View(func(_ engine.Applied, state engine.State) { entered = state.Items["sto_3"].EnteredBy })
	proposed := cloud.Act{ID: idOf(9), What: cloud.ActMove, About: "sto_3", To: "binned", For: entered, Reason: "it is lost"}
	w.ask(proposed)
	if len(w.source.acts) != 1 || !w.source.acts[0].Waiting() {
		t.Fatalf("what an AI client asks for is stored as %+v", w.source.acts)
	}
	at := home + "acts/" + idOf(9)
	w.shows(at, "move to binned", "Only a person may do this", "satelle move sto_3 binned", "it is lost", "Decline")
	w.hides(at, "Confirm")
	moves := func(to string) url.Values {
		return url.Values{"what": {cloud.ActMove}, "about": {"sto_3"}, "to": {to}, "for": {fmt.Sprint(entered)}, "reason": {"why"}}
	}
	for _, person := range []string{"ann", "bo", "eve"} {
		w.source.person = person
		for name, o := range map[string]offered{
			"a move":                {home + "acts/" + idOf(1), moves("inking"), ""},
			"a move to an end":      {home + "acts/" + idOf(2), moves("binned"), ""},
			"a hold":                {home + "acts/" + idOf(3), url.Values{"what": {cloud.ActHold}, "about": {"sto_2"}, "reason": {"why"}}, ""},
			"a hold with no reason": {home + "acts/" + idOf(4), url.Values{"what": {cloud.ActHold}, "about": {"sto_2"}}, ""},
			"taking off a hold":     {home + "acts/" + idOf(5), url.Values{"what": {cloud.ActUnhold}, "about": {"sto_2"}}, ""},
			"a confirmation":        {at, moves("binned"), ""},
		} {
			got := w.post(o)
			if got.Code != http.StatusForbidden || !strings.Contains(got.Body.String(), "No page moves, cancels or holds a story. Write to the orchestrator on the page of the story, or do it at a terminal.") {
				t.Errorf("%s of %s answers %d: %s", name, person, got.Code, got.Body)
			}
			if len(w.source.acts) != 1 || !w.source.acts[0].Waiting() {
				t.Fatalf("after %s of %s this is stored: %+v", name, person, w.source.acts)
			}
		}
	}
	w.source.person = "ann"
	if got := w.post(offered{at + "/back", url.Values{}, ""}); got.Code != http.StatusSeeOther || !w.source.acts[0].Back {
		t.Errorf("declining the move answers %d, and stored is %+v", got.Code, w.source.acts)
	}
}

func TestAC3OnlyAPersonTheFactoryNamesSeesTheActsTheyMayDo(t *testing.T) {
	t.Parallel()
	w := filled(t)
	w.same("AC3: ann, who has the role", w.offers("/f/fac_1/stories/sto_1", "ann"), "Reason Yes No")
	w.same("AC3: ann", w.offersOpened(home+"needs", "ann"), "Reason Yes No", "Start monday")
	w.same("AC3: ann", w.offers(home+"queues/monday", "ann"), "Start monday")
	w.same("AC3: bo, who has no role", w.offers("/f/fac_1/stories/sto_1", "bo"))
	w.same("AC3: bo", w.offersOpened(home+"needs", "bo"), "Start monday")
	w.same("AC3: bo", w.offers(home+"queues/monday", "bo"), "Start monday")
	for _, path := range []string{home, home + "needs", home + "needs?open=sto_3", home + "queues/monday", filter("queues/monday"), "/f/fac_1/stories/sto_1", "/f/fac_1/stories/sto_3"} {
		w.same("AC3: eve, whom the factory does not name", w.offers(path, "eve"))
		w.hides(path, "satelle move", "satelle answer", "satelle start", "REASON")
	}
}

func TestAC4AnActThatDoesNotSayWhatItWasMadeForIsNotStored(t *testing.T) {
	t.Parallel()
	w := filled(t)
	const story = "/f/fac_1/stories/sto_1"
	for _, wrong := range []string{"", "0", "-1", "soon", "9223372036854775808", "99999999999999999999"} {
		if got := w.post(w.form(story, "Yes No"), "for", wrong, "answer", "yes"); got.Code != http.StatusBadRequest {
			t.Errorf("AC4: an answer, made for %q, answers %d", wrong, got.Code)
		}
	}
	for name, o := range map[string]offered{
		"another kind": {fields: url.Values{"what": {"burn"}}}, "no answer": {fields: url.Values{"what": {cloud.ActAnswer}, "answer": {"maybe"}}},
		"about nothing": {fields: url.Values{"about": {""}}}, "a byte that is no text": {fields: url.Values{"reason": {"\x00"}}}, "another ID": {action: "/f/fac_1/acts/one"},
		"a setting without a key": {fields: url.Values{"what": {cloud.ActSetting}, "about": {cloud.AboutMachine("nuc")}, "reason": {"why"}, "back": {""}}},
	} {
		f := w.form(story, "Yes No")
		f.fields.Set("answer", "yes")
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
	w.same("AC4: a question whose answer waits", w.offers(story, "ann"))
	w.refuse(w.source.acts[0], "the shop is closed")
	if again := w.form(story, "Yes No"); again.action == yes.action {
		t.Error("AC4: a later page asks for the same act")
	}
}

func TestMachinesHasALineForEachRemoteAndNoLineOffersAnAct(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	const home = "/f/fac_1/machines"
	w.hides(home, "Remotes")
	w.apply(func(set *engine.Set) {
		set.People = map[string][]string{"ann": {"patron"}, "bo": {}}
		set.Remotes = map[string]engine.Remote{"far": {Most: 3, Tries: 1, By: []string{"patron"}}, "near": {Most: 1, Tries: 1}}
	})
	satelle := engine.Actor{Name: "satelle", Kind: ledger.KindSatelle}
	for _, id := range []string{"rem_works", "rem_comes", "rem_over"} {
		w.must(w.book.StartRemote(id, "far", "sto_1 waits <long>", satelle))
	}
	for id, host := range map[string]string{"rem_works": "host 7", "rem_over": "host 9"} {
		w.must(w.book.JoinRemote(id, host, satelle))
	}
	w.must(w.book.EndRemote("rem_over", engine.Ending{Reason: "it did not answer", Failed: true}, satelle))
	w.must(w.book.RemoteEnded("rem_over", satelle))
	w.create("sto_1", engine.Created{Title: "One"})
	run := w.next("sto_1")
	w.must(w.book.Do(run, machine, "host 7"))
	w.source.hosts = []cloud.Host{{ID: 4, Machine: "nuc", Prime: true, Serves: true},
		{ID: 7, Machine: "box", Serves: true, Offer: []byte(`{"items":1,"remote":"rem_works"}`)},
		{ID: 9, Machine: "old", Gone: true, Offer: []byte(`{"items":1,"remote":"rem_over"}`)}}

	w.has("AC6: a remote that has joined", w.closed("machine-7"), "m7 — everything —")
	w.has("AC6: the open row", w.opened("machine-7"), "State works", "Remote far rem_works has joined Started by satelle Started", "Runs for less than a minute Why sto_1 waits <long>", "Works on One step :"+run.Step)
	w.has("AC6: a remote that comes", w.closed("machine-rem_comes"), "rem_comes — everything — —")
	w.has("AC6: the open row", w.opened("machine-rem_comes"), "State coming Remote far rem_comes is coming Started by satelle", "Why sto_1 waits <long>")
	joined := w.source.hosts
	w.source.hosts = joined[:1]
	rows := rowsOf(w.page(home))
	if _, listed := rows["machine-rem_works"]; listed || rows["machine-rem_comes"] == "" {
		t.Errorf("without the machine that a remote joined as, the machines are %v", slices.Collect(maps.Keys(rows)))
	}
	w.source.hosts = joined
	remotes := func(when, want string) {
		t.Helper()
		if got := words(between(w.page(home), "<h2>Remotes</h2>", "</section>")); got != want {
			t.Errorf("%s the part Remotes is %q, and not %q", when, got, want)
		}
		for _, person := range []string{"ann", "bo", "eve"} {
			w.same(when+" for "+person, w.offers(home, person))
		}
	}
	remotes("with remotes on", "Remote State Machines Limit far on 2 3 near on 0 1")
	listed := w.source.hosts
	w.source.beat(listed[0])
	rows = rowsOf(w.page(home))
	for key, want := range map[string]bool{"machine-7": false, "machine-rem_works": false, "machine-rem_comes": true} {
		if _, ok := rows[key]; ok != want {
			t.Errorf("once the machine of a remote has left the list, %s is listed: %t", key, ok)
		}
	}
	remotes("once the machine of a remote has left the list", "Remote State Machines Limit far on 2 3 near on 0 1")
	w.source.beat(listed...)
	w.hides(home, "it did not answer", "rem_over")
	if _, ok := rowsOf(w.page(home))["machine-9"]; ok {
		t.Error("AC6: a remote that has ended is listed")
	}
	said, _ := told[pages.MachinesAnswer](w)(w.answers().Machines(t.Context(), "fac_1", 1, 1, 1))
	var answered []string
	for _, m := range said.Machines.Items {
		answered = append(answered, m.Machine+": "+m.Remote)
	}
	if text := strings.Join(answered, "\n"); !strings.Contains(text, "box: remote rem_works of far has joined") || !strings.Contains(text, "rem_comes: remote rem_comes of far is coming") {
		t.Errorf("AC6: the answer for a client holds the remotes\n%s", text)
	}

	w.must(w.book.SwitchRemotes(false, "", patron))
	remotes("with remotes off", "Remote State Machines Limit far off 2 3 near off 0 1")

	w.must(w.book.SwitchRemotes(true, "", patron))
	w.apply(func(set *engine.Set) {
		set.People = map[string][]string{"ann": {"patron"}, "bo": {}}
		set.Remotes = map[string]engine.Remote{"far": {Most: 3, Tries: 1, By: []string{"patron"}}, "near": {Most: 1, Tries: 1, Off: true}}
	})
	remotes("with one that the file has off", "Remote State Machines Limit far on 2 3 near off 0 1")
}

func TestAPersonIsOfferedOnlyWhatTheirRolesAllow(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.source.staffed = true
	w.apply(func(set *engine.Set) {
		set.Roles = map[string][]string{"patron": {}, "user": {"ask", "follow"}, "developer": {"ask", "follow", "see", "change"},
			"admin": {"ask", "follow", "see", "change", "answer", "manage"}}
		set.People = map[string][]string{"ann": {"patron", "admin"}, "bo": {"patron", "developer"}, "cy": {"patron", "user"}}
	})
	w.asks("sto_1", errand)
	w.create("sto_2", engine.Created{Title: "Ode"})
	w.asks("sto_3", permit)
	const story = "/f/fac_1/stories/sto_2"
	for person, may := range map[string]struct{ change, answer bool }{"ann": {true, true}, "bo": {true, false}} {
		if got := w.fields(story, person); len(got) != 1 {
			t.Errorf("%s is offered to write to the orchestrator: %+v", person, got)
		}
		if body := w.get(story, "Person", person).Body.String(); strings.Contains(body, "Change it") != may.change {
			t.Errorf("%s is offered to change the story: %t", person, !may.change)
		}
		for id, reason := range map[string]string{"sto_1": errand.Reason, "sto_3": permit.Reason} {
			detail := w.detail(id, person)
			w.has("the action for "+person, words(detail), reason)
			if aReply.MatchString(detail) != may.answer {
				t.Errorf("%s is offered to answer the action of %s: %t", person, id, !may.answer)
			}
		}
	}
	var entered uint64
	w.book.View(func(_ engine.Applied, state engine.State) { entered = state.Items["sto_2"].EnteredBy })
	move := func(i int) cloud.Act {
		return cloud.Act{ID: idOf(i), What: cloud.ActMove, About: "sto_2", To: "binned", For: entered}
	}
	w.source.person = "bo"
	s, _ := told[pages.StoryAnswer](w)(w.answers().Story(t.Context(), "fac_1", "sto_2", 1, 1, 1))
	if len(s.Moves) == 0 {
		t.Error("a client of bo is offered no move")
	}
	w.ask(move(0))
	if a := w.source.acts[len(w.source.acts)-1]; a.ID != idOf(0) || !a.Waiting() {
		t.Errorf("the move that a client of bo sends is kept as %+v", a)
	}
	w.source.person = "cy"
	for _, path := range []string{story, "/f/fac_1/needs", "/f/fac_1/changes"} {
		if got := w.get(path); got.Code != http.StatusNotFound {
			t.Errorf("%s answers cy with %d", path, got.Code)
		}
	}
	if _, err := w.answers().Story(t.Context(), "fac_1", "sto_2", 1, 1, 1); err == nil {
		t.Error("a client of cy reads the story of another")
	}
	if _, err := w.answers().Ask(t.Context(), "fac_1", move(1)); err == nil || !strings.Contains(err.Error(), "the right change") || len(w.source.acts) != 1 {
		t.Errorf("the move that a client of cy sends is answered with %v, and %d acts are kept", err, len(w.source.acts))
	}
}

func TestAnActionThatWaitsForTheOrchestratorIsOfferedToWhoeverMayChange(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.apply(func(set *engine.Set) {
		set.Actions = &engine.Actions{First: engine.ForOrchestrator}
		set.Roles = map[string][]string{"patron": {}, "user": {"ask", "follow"}, "developer": {"see", "change"}, "admin": {"see", "change", "answer", "manage"}}
		set.People = map[string][]string{"ann": {"patron", "admin"}, "bo": {"patron", "developer"}, "cy": {"patron", "user"}}
	})
	action := w.asks("sto_1", errand)
	offers := func(state string, want map[string]bool) {
		t.Helper()
		for person, may := range want {
			if aReply.MatchString(w.detail("sto_1", person)) != may {
				t.Errorf("%s: %s is offered to answer the action: %t", state, person, !may)
			}
		}
	}
	offers("unmarked", map[string]bool{"ann": true, "bo": true})
	w.must(w.book.Release(action, "the key of the mill", keeper))
	offers("only for the operator", map[string]bool{"ann": true, "bo": false})
}

func TestTheLedgerOfAStoryNamesTheMessageThatAnActWasDoneFor(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.create("sto_1", engine.Created{Title: "Ode"})
	long := strings.Repeat("Hold it. ", 100)
	first, err := w.book.Tell("sto_1", long, keeper)
	w.must(err)
	second, err := w.book.Tell("sto_1", "Bin it", keeper)
	w.must(err)
	holds := keeper
	holds.Wish = first
	w.must(w.book.Pause("sto_1", "", time.Time{}, "no paper", holds))
	w.must(w.book.AnswerWish(first, "It is on hold", keeper))
	w.must(w.book.DeclineWish(second, "sto_2", "It is needed", keeper))
	did := []struct{ did, reason string }{
		{fmt.Sprintf("declined message %d", second), "It is needed; what else would be affected: sto_2"},
		{fmt.Sprintf("answered message %d", first), "It is on hold"},
		{fmt.Sprintf("paused for message %d", first), "no paper"},
		{fmt.Sprintf("message %d to the orchestrator", second), "Bin it"},
		{fmt.Sprintf("message %d to the orchestrator", first), "Hold it. Hold it."},
	}
	a, _ := told[pages.StoryAnswer](w)(w.answers().Story(t.Context(), "fac_1", "sto_1", 1, 1, 1))
	for i, want := range did {
		w.shows(home+"stories/sto_1", want.did, want.reason)
		if e := a.Ledger.Items[i]; e.Did != want.did || !strings.HasPrefix(e.Reason, want.reason) {
			t.Errorf("event %d is told as %q with %q, and not as %+v", e.Event, e.Did, e.Reason, want)
		}
	}
	if e := a.Ledger.Items[4]; !slices.Contains(e.More, pages.Rest{Of: fmt.Sprintf("event %d", first)}) {
		t.Errorf("a long message that was cut does not say where the rest is: %+v", e.More)
	}
}

func TestAnAnswerThatWaitsForItsPersonSaysThatTheOrchestratorWasFirst(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.apply(func(set *engine.Set) {
		questioned(set)
		gate := set.Gates["patron"]
		gate.Orchestrator = true
		set.Gates["patron"] = gate
	})
	question := w.wonders("sto_1")
	id := "act_" + strings.Repeat("a", 32)
	w.source.acts = []cloud.Act{{ID: id, By: "Claude for ann", Proposed: "Claude for ann", What: cloud.ActAnswer, About: "sto_1", For: question, Answer: cloud.No, Made: time.Now()}}
	w.must(w.book.Reply(question, engine.ReplyYes, "it scans", conductor))
	w.shows(home+"acts/"+id, fmt.Sprintf("action %d is closed: satelle as orchestrator answered it first, with yes", question))
}
