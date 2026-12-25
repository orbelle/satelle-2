package integration

import (
	"net/url"
	"regexp"
	"slices"
	"strings"
	"testing"
)

func (a *assistant) reads(id string) told {
	a.w.t.Helper()
	return a.does("story", map[string]any{"story": id})
}

func (a *assistant) moves(key, id, to string) {
	a.w.t.Helper()
	story := a.reads(id)
	for _, way := range story.Moves {
		if way.To == to {
			a.sends("move", map[string]any{"key": key, "story": id, "for": way.For, "to": to, "reason": "the client wants it"})
			return
		}
	}
	a.w.t.Fatalf("the client is offered no way to %s: %+v", to, story)
}

func TestAnAIClientChangesMovesAndStartsUntilThePersonEndsItsAccess(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.serveThePages()
	m := w.machine("laptop", w.newer)
	m.makeFactory("trial", map[string]string{
		"satelle.toml": settings("trial", "items = 1") + "[session]\ngone_after = \"1h\"\n",
		"workflows/small.toml": "name = \"small\"\nstart = \"draft\"\nstuck = \"aside\"\n[steps.draft]\nagent = \"coder\"\nskill = \"do\"\nwrites = [\"**\"]\ngates = [\"liked\"]\npass = \"bag\"\n" +
			"[steps.bag]\nqueue = \"post\"\npass = \"sent\"\n[steps.sent]\nend = true\n[steps.aside]\npark = true\n[[route]]\nfrom = [\"draft\"]\nto = \"aside\"\n[[route]]\nfrom = [\"aside\"]\nto = \"draft\"\n" +
			"[queues.post]\nworkflow = \"round\"\nstart = \"orchestrator\"\nmin = 1\n",
		"workflows/round.toml": "name = \"round\"\nstart = \"walk\"\n[steps.walk]\ncommand = \"look\"\npass = \"home\"\n[steps.home]\nend = true\ncarried = \"pass\"\n",
	})
	m.works()
	goOn := w.pauses("draft")
	client := w.client()
	id := client.raises(map[string]any{"key": "raise", "title": "A letter", "text": "Dear reader\nmake letter kind | kinder", "repository": "trial"})
	at := func(step string) func() bool { return func() bool { return client.reads(id).Step == step } }

	w.await("an agent works on it", func() bool { return m.status().workers() == 1 })
	client.moves("stop", id, "aside")
	w.await("the client reads that it is set aside", at("aside"))
	const text = "Dear reader\nmake letter kind | kinder\nWrite it in blue."
	client.sends("change", map[string]any{"key": "change", "story": id, "for": client.reads(id).ChangeFor, "title": "A blue letter", "text": text, "category": "", "tags": []string{}, "repository": "trial"})
	w.await("the client reads the new wording", func() bool { s := client.reads(id); return s.Title == "A blue letter" && s.Text == text })
	client.moves("resume", id, "draft")
	goOn()

	var asked told
	w.await("the client reads that the person is asked", func() bool { asked = client.reads(id); return len(asked.Asks) == 1 })
	proposed := client.asksFor("answer", map[string]any{"key": "answer", "story": id, "for": asked.Asks[0].For, "answer": "yes", "reason": "it is blue"})
	if asked.Asks[0].Gate != "liked" || proposed.State != "waits for the person" {
		t.Fatalf("of the question %+v the client is told %+v", asked.Asks, proposed)
	}
	page := w.browser.Open(proposed.Page)
	if !strings.Contains(page.Body, `<option value="yes" selected>`) || !strings.Contains(page.Body, "it is blue</textarea>") {
		t.Errorf("what the client proposes is not filled in for the person:\n%s", page.Body)
	}
	w.carriedOut(w.browser.Submit(page, strings.TrimPrefix(proposed.Page, w.server), url.Values{"answer": {"yes"}, "reason": {"it is blue"}}))
	w.await("the story is in the queue", at("bag"))
	client.sends("start", map[string]any{"key": "start", "queue": "post"})
	w.await("the client reads that the story is sent", at("sent"))

	log := m.log()
	for _, want := range []struct {
		actor, did string
		is         func(entry) bool
	}{
		{"Made-up client for ann", "created", func(e entry) bool { return e.Item == id }},
		{"Made-up client for ann", "moved", func(e entry) bool { return e.Item == id && e.Evidence.To == "aside" }},
		{"Made-up client for ann", "moved", func(e entry) bool { return e.Item == id && e.Evidence.To == "draft" }},
		{"Made-up client for ann", "reworded", func(e entry) bool { return e.Item == id }},
		{"Made-up client for ann", "created", func(e entry) bool { return e.Item != id }},
		{"ann", "finished", func(e entry) bool {
			return e.Item == id && e.Evidence.Gate == "liked" && e.Evidence.Reason == "it is blue"
		}},
	} {
		if !slices.ContainsFunc(log, func(e entry) bool { return e.Actor == want.actor && e.Did == want.did && want.is(e) }) {
			t.Errorf("satelle log does not say all that %s %s: %+v", want.actor, want.did, log)
		}
	}

	if s := m.status().Session; s.There || s.Heard != nil {
		t.Errorf("after the acts of the client the status says of a session %+v", s)
	}

	list := w.browser.Click(w.browser.Open(w.server+"/clients"), "Made-up client")
	number := regexp.MustCompile(`name="client" value="(\d+)" aria-label="End Made-up client"`).FindStringSubmatch(list.Body)
	if number == nil {
		t.Fatalf("the page does not offer to end the client:\n%s", list.Body)
	}
	client.shut = true
	if ended := w.browser.Follow(w.browser.Submit(list, "/clients", url.Values{"client": {number[1]}})); !strings.Contains(ended.Body, "No AI client has access") {
		t.Errorf("after the end the page says:\n%s", ended.Body)
	}
	w.await("the client has to ask the person again", func() bool {
		_, err := client.session.ListTools(t.Context(), nil)
		if err == nil {
			t.Fatal("a client whose access the person ended still reads")
		}
		return strings.Contains(err.Error(), errAsksAgain.Error())
	})
}
