package pages_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/pages"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/ledger"
	"github.com/orbelle/satelle/v2/staff"
)

func TestWhoeverOnlyFollowsReadsTheirOwnRequestsAndNoCountOfOthers(t *testing.T) {
	t.Parallel()
	w := filled(t)
	w.apply(func(set *engine.Set) {
		set.Roles = map[string][]string{"patron": {}, "user": {"ask", "follow"}, "admin": staff.Rights()}
		set.People = map[string][]string{"ann": {"patron", "admin"}, "cy": {"user"}}
		set.Requests = &engine.Requests{Workflow: "essay", Talk: &engine.Talk{Agent: "scribe", Skill: "advise", Turns: 5, Talks: 5}}
		set.Inbox = &engine.Inbox{Workflow: "essay", Status: []engine.InboxStatus{{Name: "open", Steps: []string{"idea", "inking", "shelf", "limbo"}, New: true}, {Name: "over", Steps: []string{"printed", "binned"}}}}
	})
	cy := engine.Actor{Name: "cy", Kind: ledger.KindPerson}
	w.must(w.book.Create("sto_90", engine.Created{Title: "A bell for the door", Text: "It **rings**.", Tags: []string{"epic:secret"}}, cy))
	_, _, err := w.book.Request("sto_91", engine.Created{Title: "A mat"}, engine.Client("Claude for cy", "cy"))
	w.must(err)
	w.must(w.book.Say("sto_90", "How loud?", cy))
	turn, err := w.book.TalkBegin("sto_90", w.talk().Open, "ses-1", "scribe", "", machine)
	w.must(err)
	w.must(w.book.TalkFail("sto_90", turn, "the folder on nut is missing", machine))
	w.must(w.book.Create("sto_92", engine.Created{Title: "Not a request of theirs"}, engine.Client("cy", "ann")))
	told := func(id string, by engine.Actor, what cloud.Act, reason string, full bool) {
		w.must(w.book.Note(cloud.OpRefused, "", map[string]any{"Reason": reason, "Full": full}, engine.Actor{Name: by.Name, Kind: by.Kind, Act: id}))
		what.ID, what.Event, what.Made = id, uint64(len(w.source.events["fac_1"])), time.Now()
		w.source.acts = append(w.source.acts, what)
	}
	story := &cloud.Story{Title: "A lamp"}
	told(idOf(1), cy, cloud.Act{By: "cy", What: cloud.ActNew, Story: story}, "no new story is taken: 17 stories wait of 16", true)
	told(idOf(2), patron, cloud.Act{By: "ann", What: cloud.ActNew, Story: story}, "no", false)
	w.must(w.book.Note("host.asked-again", "sto_92", map[string]string{}, engine.Actor{Name: "Claude for cy", Kind: ledger.KindAgent, Act: idOf(4)}))
	w.source.acts = append(w.source.acts, cloud.Act{ID: idOf(4), By: "Claude for cy", Person: "cy", What: cloud.ActRequest, Story: &cloud.Story{Text: "A rug", Link: "https://mail.example/1"}, Event: uint64(len(w.source.events["fac_1"])), Made: time.Now()})
	w.source.hosts = []cloud.Host{{ID: 4, Machine: "nut", Prime: true, Serves: true, Seen: time.Now()}}
	before := w.get("/f/").Body.String()
	w.source.staffed, w.source.person = true, "cy"

	seen := map[string]string{}
	shows := func(path string, want ...string) {
		t.Helper()
		seen[path] = w.page(path)
		w.shows(path, want...)
		seen[path] = words(seen[path])
	}
	shows("/f/", "Scriptorium")
	shows("/f/fac_1/", "Your requests", "A bell for the door", "A mat", "sto_90")
	shows("/f/fac_1/stories/sto_90", "A bell for the door", "It rings .", "How loud?", "The agent could not answer")
	shows("/f/fac_1/acts/"+idOf(1), "was refused : no new request is taken now")
	shows("/f/fac_1/acts/"+idOf(4), "new request A rug")
	if seen["changes"] = w.page(changes); !strings.Contains(seen["changes"], `"seen":{}`) {
		t.Errorf("an asking of whoever only follows answers %s", seen["changes"])
	}
	answers := w.answers()
	reads := func(name string, a pages.Answer, err error) string {
		t.Helper()
		w.must(err)
		data, err := json.Marshal(a)
		w.must(err)
		seen[name] = string(data)
		return string(data)
	}
	ctx := t.Context()
	a, err := answers.Factories(ctx, 1)
	if got := reads("factories", a, err); !strings.Contains(got, "fac_1") || strings.Contains(got, "needs_a_person") {
		t.Errorf("the factories are %s", got)
	}
	a, err = answers.Stories(ctx, "fac_1", pages.Filter{}, 1)
	if got := reads("stories", a, err); !strings.Contains(got, `"total":2`) || !strings.Contains(got, "sto_90") || !strings.Contains(got, "sto_91") {
		t.Errorf("the stories are %s", got)
	}
	a, err = answers.Stories(ctx, "fac_1", pages.Filter{Words: "bell"}, 1)
	if got := reads("the search", a, err); !strings.Contains(got, `"total":1`) || !strings.Contains(got, "sto_90") {
		t.Errorf("the search for bell gives %s", got)
	}
	a, err = answers.Story(ctx, "fac_1", "sto_91", 1, 1, 1)
	reads("story", a, err)
	a, err = answers.Text(ctx, "fac_1", "sto_90", "text", 0)
	if got := reads("text", a, err); !strings.Contains(got, "It **rings**.") {
		t.Errorf("the text is %s", got)
	}
	a, err = answers.Act(ctx, "fac_1", idOf(1))
	reads("act", a, err)
	a, err = answers.Act(ctx, "fac_1", idOf(4))
	reads("the act of a request that somebody else made before", a, err)
	a, err = answers.Form(ctx, "fac_1")
	reads("form", a, err)
	for name, text := range seen {
		for _, hidden := range []string{"sto_1\"", "sto_2", "sto_92", "epic:secret", "nut", "17 stories", "last event", "machine", "Ledger", "inked", "scribe"} {
			if strings.Contains(text, hidden) {
				t.Errorf("%s shows %q:\n%s", name, hidden, text)
			}
		}
	}

	nothing := w.get("/f/fac_9/").Body.String()
	for _, path := range []string{"now", "needs", "running", "stopped", "hold", "waiting", "machines", "machines/schedule-dust", "schedules", "schedules/schedule-dust", "tasks", "tasks/workflow-press", "workflows/workflow-press", "agents", "epics", "stories", "inbox", "performance", "workflows", "stories?q=bell", "before/x", "queues/monday",
		"stories/sto_2", "stories/sto_92", "stories/none", "acts/" + idOf(2), "acts/" + idOf(9)} {
		if got := w.get("/f/fac_1/" + path); got.Code != http.StatusNotFound || got.Body.String() != nothing {
			t.Errorf("%s answers %d: %s", path, got.Code, got.Body)
		}
	}
	w.apply(func(set *engine.Set) {
		set.Roles = map[string][]string{"patron": {}, "user": {"ask", "follow"}, "admin": staff.Rights()}
		set.People = map[string][]string{"ann": {"patron", "admin"}, "cy": {"user"}}
		set.Requests = &engine.Requests{Workflow: "essay"}
	})
	if got := w.get(asked); got.Code != http.StatusNotFound || got.Body.String() != nothing {
		t.Errorf("in a factory without an inbox its page answers %d: %s", got.Code, got.Body)
	}
	w.shows(home, "Your requests", "A bell for the door")
	w.hides(home, "Inbox", "SUBSTRATE")
	refuses := func(name string, got, none error) {
		t.Helper()
		if got == nil || none == nil || got.Error() != none.Error() {
			t.Errorf("%s says %v, and of what is not there %v", name, got, none)
		}
	}
	_, theirs := answers.Story(ctx, "fac_1", "sto_2", 1, 1, 1)
	_, none := answers.Story(ctx, "fac_1", "none", 1, 1, 1)
	refuses("story", theirs, none)
	_, theirs = answers.Text(ctx, "fac_1", "sto_2", "text", 0)
	refuses("text", theirs, none)
	_, theirs = answers.Act(ctx, "fac_1", idOf(2))
	_, none = answers.Act(ctx, "fac_1", idOf(9))
	refuses("act", theirs, none)
	for _, factory := range []string{"fac_1", "fac_9"} {
		if _, err := answers.Overview(ctx, factory, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1); fmt.Sprint(err) != pages.ErrNotFound.Error() {
			t.Errorf("the overview of %s says %v", factory, err)
		}
	}

	mark := between(w.page("/f/"), `data-mark="`, `"`)
	w.must(w.book.Create("sto_93", engine.Created{Title: "Another"}, patron))
	w.source.beat(cloud.Host{ID: 5, Machine: "attic", Serves: true})
	if again := between(w.page("/f/"), `data-mark="`, `"`); mark == "" || again != mark {
		t.Error("the mark of the list tells cy that something happened in the factory")
	}
	if !strings.Contains(before, "last event") {
		t.Errorf("whoever sees the factory has no tile of it:\n%s", before)
	}

	w.source.rights = []string{engine.RightFollow}
	for _, what := range []string{cloud.ActNew, cloud.ActRequest} {
		if _, err := answers.Ask(ctx, "fac_1", cloud.Act{ID: idOf(3), What: what, Story: &cloud.Story{Title: "A lamp", Text: "A lamp"}}); err == nil || !strings.Contains(err.Error(), "the right ask") {
			t.Errorf("whoever may not ask is answered %v to %s", err, what)
		}
	}
	if slices.ContainsFunc(w.source.acts, func(a cloud.Act) bool { return a.ID == idOf(3) }) {
		t.Error("the request of whoever may not ask was sent")
	}
}

func TestWhoeverHandedInCodeReadsWhatBecameOfItAndNothingElse(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.apply(func(set *engine.Set) {
		drafting(set)
		set.Roles = map[string][]string{"patron": {}, "user": {"ask", "follow"}, "admin": staff.Rights()}
		set.People = map[string][]string{"ann": {"patron", "admin"}, "cy": {"user"}}
	})
	w.handsIn("sto_90", engine.Actor{Name: "cy", Kind: ledger.KindPerson})
	w.handsIn("sto_91", patron)
	w.drafts("sto_90", "sto_bell")
	w.source.staffed, w.source.person = true, "cy"
	page := w.page("/f/fac_1/stories/sto_90")
	_, section, _ := strings.Cut(page, "<h2>Commit handed in</h2>")
	w.saysWhatBecame("their own request", section)
	a, err := w.answers().Story(t.Context(), "fac_1", "sto_90", 1, 1, 1)
	w.must(err)
	data, err := json.Marshal(a)
	w.must(err)
	for _, want := range []string{`"kept":["bell.go"]`, `"changed":["rope.go"]`, `"not_taken":[".satelle/scripts/ring"]`, "the rope was too short", "it rings well"} {
		if !strings.Contains(string(data), want) {
			t.Errorf("the answer to a client lacks %q: %s", want, data)
		}
	}
	for _, hidden := range []string{"sto_bell", "scribe", "grumbler", "desk", "sto_91"} {
		if strings.Contains(page, hidden) || strings.Contains(string(data), hidden) {
			t.Errorf("whoever only follows is shown %q:\n%s\n%s", hidden, words(page), data)
		}
	}

	code := &cloud.Code{Repository: "abbey", Branch: "bell", Commit: strings.Repeat("2", 40)}
	w.source.rights = []string{engine.RightAsk, engine.RightFollow}
	if _, err := w.answers().Ask(t.Context(), "fac_1", cloud.Act{ID: idOf(1), What: cloud.ActHandIn, About: "sto_91", Code: code}); err == nil || !strings.Contains(err.Error(), "the right change") {
		t.Errorf("whoever hands in code for the request of somebody else is answered %v", err)
	}
	_, err = w.answers().Ask(t.Context(), "fac_1", cloud.Act{ID: idOf(2), What: cloud.ActHandIn, About: "sto_90", Code: code})
	w.must(err)
	if len(w.source.acts) != 1 || w.source.acts[0].About != "sto_90" {
		t.Errorf("the acts are %+v", w.source.acts)
	}
}

func TestWhoTakesBackAnAnswerIsJudgedByTheirRights(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.apply(func(set *engine.Set) {
		set.Roles = map[string][]string{"patron": {}, "admin": staff.Rights(), "clerk": {"follow", "answer"}, "judge": {"see", "answer"}, "viewer": {"ask", "see"}}
		set.People = map[string][]string{"ann": {"patron", "admin"}, "bo": {"judge"}, "cy": {"viewer"}, "di": {"clerk"}}
	})
	w.source.staffed = true
	answers := func(id string, n int) cloud.Act {
		t.Helper()
		action := w.asks(id, choosing)
		w.source.person = "di"
		at := home + "acts/" + idOf(n)
		sent := w.post(offered{at, url.Values{"what": {cloud.ActReply}, "about": {id}, "for": {fmt.Sprint(action)}, "option": {"1"}}, ""})
		if sent.Code != http.StatusSeeOther || sent.Header().Get("Location") != at {
			t.Fatalf("whoever answers and may not see the factory is led to %d %s: %s", sent.Code, sent.Header().Get("Location"), sent.Body)
		}
		w.source.acts[len(w.source.acts)-1].By = "di"
		return w.last()
	}

	first := answers("sto_1", 1)
	at := home + "acts/" + first.ID
	if !offersBack(w.page(at), first) {
		t.Errorf("the answer of di has no button:\n%s", words(w.page(at)))
	}
	if body := w.page(at); strings.Contains(body, "http-equiv") || !strings.Contains(body, `<a href="">Look again</a>`) {
		t.Errorf("the page with the button loads itself again, or has no link that does:\n%s", body)
	}
	w.source.person = "cy"
	if got := w.post(backOf(first)); got.Code != http.StatusNotFound || w.last().Back {
		t.Errorf("whoever may only see takes back an answer with %d", got.Code)
	}
	w.source.person = "bo"
	if got := w.post(backOf(first)); got.Code != http.StatusSeeOther || got.Header().Get("Location") != atNow || !w.last().Back {
		t.Errorf("whoever may answer takes back the answer of another with %d %s", got.Code, got.Header().Get("Location"))
	}

	second := answers("sto_2", 2)
	at = home + "acts/" + second.ID
	w.carries(second)
	if !offersBack(w.page(at), second) {
		t.Errorf("the answer of di has no button after a machine took it:\n%s", words(w.page(at)))
	}
	w.start("sto_2")
	if body := w.page(at); offersBack(body, second) || !strings.Contains(words(body), "work has begun") || strings.Contains(body, "worthy") {
		t.Errorf("after work began the page of the act says %s", words(body))
	}
	if got := w.post(backOf(second)); got.Code != http.StatusSeeOther || got.Header().Get("Location") != at {
		t.Errorf("whoever takes it back too late is led to %d %s", got.Code, got.Header().Get("Location"))
	}
	if body := w.page(at); !strings.Contains(words(body), "it is too late to take it back: work on it began at ") || strings.Contains(body, "worthy") {
		t.Errorf("whoever takes it back too late reads %s", words(body))
	}
}

func TestWhoeverMayAskSendsAMessageToTheOrchestratorFromThePage(t *testing.T) {
	t.Parallel()
	w := filled(t)
	w.apply(func(set *engine.Set) {
		set.Roles = map[string][]string{"patron": {}, "user": {"ask", "follow"}, "reader": {"see"}, "admin": staff.Rights()}
		set.People = map[string][]string{"ann": {"patron", "admin"}, "cy": {"user"}, "di": {"reader"}}
	})
	w.source.staffed, w.source.person = true, "cy"
	led := ""
	tells := func(n int, about, text string) (code int, stored int) {
		t.Helper()
		got := w.post(offered{home + "acts/" + idOf(n), url.Values{"what": {cloud.ActTell}, "about": {about}, "reason": {text}}, ""})
		led = got.Header().Get("Location")
		return got.Code, len(w.source.acts)
	}
	if code, stored := tells(1, "sto_2", "Hold it"); code != http.StatusSeeOther || stored != 1 {
		t.Fatalf("whoever may ask is answered %d, and %d acts are stored", code, stored)
	}
	if led != home+"acts/"+idOf(1) {
		t.Errorf("whoever may not see the factory is led to %s", led)
	}
	if a := w.last(); a.What != cloud.ActTell || a.About != "sto_2" || a.Reason != "Hold it" {
		t.Errorf("this was stored: %+v", a)
	}
	w.source.acts[0].By = "cy"
	w.shows(home+"acts/"+idOf(1), "message to the orchestrator")
	for what, c := range map[string][2]string{"no text": {"sto_2", " \n"}, "no story": {"", "Hold it"}} {
		if code, stored := tells(2, c[0], c[1]); code != http.StatusBadRequest || stored != 1 {
			t.Errorf("with %s it answers %d, and %d acts are stored", what, code, stored)
		}
	}
	w.source.person = "di"
	if code, stored := tells(3, "sto_2", "Hold it"); code != http.StatusForbidden || stored != 1 {
		t.Errorf("whoever may only see is answered %d, and %d acts are stored", code, stored)
	}
	w.source.person = "ann"
	if code, stored := tells(4, "sto_2", "Hold it"); code != http.StatusSeeOther || stored != 2 || led != listed+"/sto_2#messages" {
		t.Errorf("whoever sees the factory is answered %d and led to %s, and %d acts are stored", code, led, stored)
	}
}

func TestWhoeverOnlyFollowsSeesNoRepositoryInTheMenuOrOnThePageStories(t *testing.T) {
	t.Parallel()
	w := housed(t)
	w.source.crew = staffed()
	w.shows(home, "Repos loft 3")
	w.source.staffed, w.source.person = true, "cy"
	hides := func(path string) {
		t.Helper()
		w.hides(path, "Repos", "loft", "abbey", "quiet")
	}
	w.source.rights = []string{"follow"}
	hides(home)
	nothing := w.get("/f/fac_9/").Body.String()
	for _, name := range []string{"loft", "quiet", "none"} {
		if got := w.get(listed + "?repository=" + name); got.Code != http.StatusNotFound || got.Body.String() != nothing {
			t.Errorf("the repository %s answers %d: %s", name, got.Code, got.Body)
		}
	}
	w.source.rights = []string{"follow", "manage"}
	hides(membersAt)
	w.equal("the menu of whoever follows and manages", textsOf(viewsOf(w.page(membersAt))), "Your requests", "Members")
}

func TestTheRequestsOfWhoeverFollowsComeByThemselvesOnceTheFactoryIsRead(t *testing.T) {
	t.Parallel()
	w, _ := unreadWorld(t)
	w.source.rights = []string{engine.RightFollow}
	d := w.desk(home)
	if got := d.open(home); got != "page" {
		t.Errorf("the page asks for %q when it is opened", got)
	}
	d.is("at first", readSoFar(0)+" && document.querySelector('h1').textContent === 'Your requests'")
	if got := d.tick(9 * time.Second); got != "" {
		t.Errorf("within 10 seconds the page asks for %q", got)
	}
	if got := d.tick(time.Second + 2*time.Minute); got != strings.TrimSpace(strings.Repeat("changes ", 13)) {
		t.Errorf("in the next two minutes the page asks for %q", got)
	}
	w.round()
	w.restart()
	d.Run("void tick(10000)", nil)
	d.Wait(readSoFar(500) + " && window.tick")
	if got := d.requests(); got != "changes page" {
		t.Errorf("once more was read the page asks for %q", got)
	}
	w.makes()
	w.restart()
	d.Run("void tick(10000)", nil)
	d.Wait("!document.querySelector('[data-reading]') && document.querySelector('h1')?.textContent === 'Your requests' && window.tick")
	d.requests()
	if got := d.tick(10 * time.Minute); got != "" {
		t.Errorf("once the requests have come the page asks for %q", got)
	}
}
