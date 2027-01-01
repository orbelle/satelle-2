package pages_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/offers/offertest"
	"github.com/orbelle/satelle/v2/cloud/pages"
	"github.com/orbelle/satelle/v2/cloud/query"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/ledger"
	"github.com/orbelle/satelle/v2/staff"
)

func (w *world) asked(after *query.Mark, detailed bool, name string, ask func(context.Context) (pages.Answer, error)) (pages.ReadAnswer, map[string]json.RawMessage) {
	w.t.Helper()
	all := w.answers().Read(w.t.Context(), []pages.Reading{{Factory: "fac_1", After: after, Views: []pages.View{{Name: name, Whole: detailed, Ask: ask}}}}, detailed, func(_ string, err error) error { return err })
	if len(all) != 1 || all[0].Err != nil {
		w.t.Fatalf("the answer is %+v", all)
	}
	var part struct{ Data map[string]json.RawMessage }
	if text, ok := all[0].Parts[name].(json.RawMessage); ok {
		w.must(json.Unmarshal(text, &part))
	}
	return all[0], part.Data
}

func TestAShortStoryAndOverviewNameWhatTheyLeaveOut(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	text, reason := strings.Repeat("It pours. ", 400), strings.Repeat("too dry ", 30)
	w.create("sto_1", engine.Created{Title: "Ode to rain", Text: text})
	w.finish(w.start("sto_1"), engine.Failed, reason, machine)
	story := func(ctx context.Context) (pages.Answer, error) {
		return w.answers().Story(ctx, "fac_1", "sto_1", 0, 0, 0)
	}
	whole, all := w.asked(nil, true, "story", story)
	brief, some := w.asked(nil, false, "story", story)
	if whole.Last.Rest != brief.Last.Rest || whole.Last.Rest == "" {
		t.Errorf("the marks of the same story are %q and %q", whole.Last.Rest, brief.Last.Rest)
	}
	var got pages.StoryAnswer
	read := func(data map[string]json.RawMessage) {
		t.Helper()
		got = pages.StoryAnswer{}
		joined, err := json.Marshal(data)
		w.must(err)
		w.must(json.Unmarshal(joined, &got))
	}
	read(all)
	if got.Text != text || len(got.Ledger.Items) == 0 || got.Gates.Items[0].Reason != reason {
		t.Errorf("in detail the story is %+v", got)
	}
	events := got.Ledger.Total
	read(some)
	cut := slices.IndexFunc(got.More, func(r pages.Rest) bool { return r.Of == "text" })
	if cut < 0 || len(got.Text) != 1500 || got.More[cut].From != 1500 || got.Ledger.Total != events || got.Ledger.Next != 1 || len(got.Ledger.Items) != 0 {
		t.Errorf("in short the story is %+v", got)
	}
	gate := got.Gates.Items[0]
	if len(gate.Reason) != 100 || len(gate.More) != 1 {
		t.Fatalf("in short its gate is %+v", gate)
	}
	for of, want := range map[string]string{"text": text[1500:], gate.More[0].Of: reason} {
		from := 0
		if of == "text" {
			from = got.More[cut].From
		}
		rest, err := w.answers().Text(t.Context(), "fac_1", "sto_1", of, from)
		if w.must(err); !strings.HasPrefix(rest.Data.(pages.TextAnswer).Text, want) {
			t.Errorf("the rest of %s is %q", of, rest.Data)
		}
	}
	overview := func(ctx context.Context) (pages.Answer, error) {
		return w.answers().Overview(ctx, "fac_1", 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0)
	}
	_, all = w.asked(nil, true, "overview", overview)
	_, some = w.asked(nil, false, "overview", overview)
	for name, value := range all {
		var list struct{ Total *int }
		json.Unmarshal(value, &list)
		if empty := list.Total != nil && *list.Total == 0; empty == (some[name] != nil) {
			t.Errorf("%s of the overview is %s in detail and %s in short", name, value, some[name])
		}
	}
	if len(some) == len(all) {
		t.Errorf("nothing of the overview is left out: %s", some)
	}
}

func TestAClockOrAMeterIsNoChangeOfTheMachines(t *testing.T) {
	t.Parallel()
	w := filled(t)
	load := func(ctx context.Context) (pages.Answer, error) {
		return w.answers().Machines(ctx, "fac_1", 0, 0, 0)
	}
	host := func(seen time.Time, offer string) cloud.Host {
		return cloud.Host{ID: 4, Machine: "nut", Signed: cloud.ByPerson, Principal: "ann", Prime: true, Serves: true, Seen: seen, Offer: offertest.Of(offer),
			Agents: []cloud.Agent{{Name: "scribe", Program: "quill", Model: "goose", State: cloud.Working, Checked: seen}}}
	}
	w.source.hosts = []cloud.Host{host(beaten, `{"items":4,"load":{"measures":[{"name":"cpu use","value":40}],"number":4,"most":4,"why":"it has room"}}`)}
	first, all := w.asked(nil, false, "load", load)
	if !first.Changed || !strings.Contains(string(all["machines"]), "nut") {
		t.Fatalf("the machines are %s", all)
	}
	w.source.hosts = []cloud.Host{host(beaten.Add(time.Minute), `{"items":4,"load":{"measures":[{"name":"cpu use","value":95.5}],"number":4,"most":4,"why":"it has room"}}`)}
	if again, _ := w.asked(first.Last, false, "load", load); again.Changed || !slices.Equal(again.Unchanged, []string{"load"}) {
		t.Errorf("a later beat with another load is a change: %+v", again)
	}
	w.source.hosts[0].Agents[0].State = cloud.Failing
	if again, _ := w.asked(first.Last, false, "load", load); !again.Changed || again.Parts["load"] == nil {
		t.Errorf("an agent that fails is no change: %+v", again)
	}
	took, later, answers := 1.5, 7.5, true
	services := cloud.Services{Factory: "fac_1", Copies: []cloud.CopyStands{{Name: cloud.HubName, Heard: beaten, Database: true, Vitals: cloud.Vitals{Started: beaten, DatabaseMS: &took}}}, Hub: cloud.HubStands{Answers: &answers, MS: &took}}
	stand := func(context.Context) (pages.Answer, error) { return pages.Answer{Data: services}, nil }
	first, all = w.asked(nil, false, "services", stand)
	if !first.Changed || !strings.Contains(string(all["copies"]), `"heard":"`) || !strings.Contains(string(all["copies"]), `"database_ms":1.5`) || !strings.Contains(string(all["hub"]), `"ms":1.5`) {
		t.Fatalf("the services are %s", all)
	}
	services.Copies = []cloud.CopyStands{{Name: cloud.HubName, Heard: beaten.Add(time.Minute), Database: true, Vitals: cloud.Vitals{Started: beaten, DatabaseMS: &later}}}
	services.Hub.MS = &later
	if again, _ := w.asked(first.Last, false, "services", stand); again.Changed || !slices.Equal(again.Unchanged, []string{"services"}) {
		t.Errorf("a later beat with other times is a change: %+v", again)
	}
	services.Copies[0].Silent = true
	if again, _ := w.asked(first.Last, false, "services", stand); !again.Changed || again.Parts["services"] == nil {
		t.Errorf("a copy that falls silent is no change: %+v", again)
	}
	failing := func(context.Context) (pages.Answer, error) { return pages.Answer{}, errors.New("no ink") }
	if all := w.answers().Read(t.Context(), []pages.Reading{{Factory: "fac_1", Views: []pages.View{{Name: "load", Ask: failing}}}}, false, func(_ string, err error) error { return err }); all[0].Err == nil {
		t.Errorf("a part that cannot be read is no fault: %+v", all)
	}
}

func TestAnAIClientReadsAQuestionWithoutWordsAsThePageShowsIt(t *testing.T) {
	t.Parallel()
	w := wordless(t)
	question, err := query.ReadShort(map[string]json.RawMessage{"actions": json.RawMessage(`{"give":["title","options"]}`)}, true)
	w.must(err)
	for _, want := range []struct{ title, yes, no string }{
		{`Does "Ode" pass step idea?`, "The story goes to step inking.", "The story goes to step limbo."},
		{`Does "Ode" pass gate patron at step inking?`, "The story goes to step printed once these pass: gate critic, queue monday.", "The story goes to step limbo."},
	} {
		a := w.start("sto_1")
		all := w.answers().Read(t.Context(), []pages.Reading{{Factory: "fac_1", Question: question}}, true, func(_ string, err error) error { return err })
		text, err := json.Marshal(all[0].Parts["actions"])
		w.must(err)
		var part struct {
			Rows []struct {
				Title   string
				Options []struct{ Title, Follows string }
			}
		}
		w.must(json.Unmarshal(text, &part))
		if len(part.Rows) != 1 {
			t.Fatalf("an AI client reads %s", text)
		}
		asked := part.Rows[0]
		w.equal("the title that an AI client reads", []string{asked.Title}, want.title)
		var answers []string
		for _, o := range asked.Options {
			answers = append(answers, o.Title+": "+o.Follows)
		}
		w.equal("the answers that an AI client reads", answers, "yes: "+want.yes, "no: "+want.no)
		w.has("the opened page", w.openedAt(needs, "s-sto_1"), want.title, "Yes "+want.yes, "No "+want.no)
		w.finish(a, engine.Passed, "", patron)
		w.must(w.book.Do(w.next("sto_1"), machine, "desk"))
	}
}

func (w *world) answersOf(h *pages.Pages, part, asks string) (string, query.Shown) {
	w.t.Helper()
	q, err := query.ReadShort(map[string]json.RawMessage{part: json.RawMessage(asks)}, true)
	w.must(err)
	all := h.Read(w.t.Context(), []pages.Reading{{Factory: "fac_1", Question: q}}, true, func(_ string, err error) error { return err })
	if len(all) != 1 || all[0].Err != nil || all[0].Fault != "" || all[0].Behind != "" {
		w.t.Fatalf("%s %s is answered with %+v", part, asks, all)
	}
	text, err := json.Marshal(all[0].Parts)
	w.must(err)
	var rows query.Shown
	w.must(json.Unmarshal(all[0].Parts[part].(json.RawMessage), &rows))
	return string(text), rows
}

func (w *world) ofEachKind() {
	w.t.Helper()
	outside := func(id, way string) {
		_, err := w.book.ReceiveMessage(id, engine.Message{From: "cy", To: "fac", Way: cloud.Mail, WayID: way, Text: "The one in the hall."}, machine)
		w.must(err)
		_, err = w.book.WriteMessage(id, "Which one?", engine.Actor{Name: "ann", Kind: ledger.KindPerson, Roles: []string{engine.Orchestrator}})
		w.must(err)
	}
	w.apply(func(set *engine.Set) {
		wishing(set)
		set.Roles = map[string][]string{"patron": staff.Rights(), "user": {"ask", "follow"}}
		set.People = map[string][]string{"ann": {"patron"}, "cy": {"user"}}
		set.Trial = &engine.Trials{Ends: []string{"inking"}}
	})
	w.create("sto_1", engine.Created{Title: "ode to rain", Text: "It pours.", Category: "verse", Tags: []string{"mood:wet", "long"}, Repository: "desk"})
	w.create("sto_2", engine.Created{Title: "Sonnet of dust", Category: "prose", Tags: []string{"mood:dry"}, Origin: engine.Origin{Source: "mail", Name: "cy", Link: "https://mail.example/1"}})
	w.create("sto_3", engine.Created{Title: "Élégie", Category: "verse"})
	for _, id := range []string{"sto_4", "sto_5"} {
		w.must(w.book.Create(id, engine.Created{Title: "Zeal of " + id, Revision: engine.Revision{ID: "rev"}, Origin: engine.Origin{Source: cloud.Mail, Name: "cy"}}, engine.Actor{Name: "cy", Kind: ledger.KindPerson}))
	}
	w.create("sto_6", engine.Created{Title: "Ballad"})
	w.create("sto_7", engine.Created{Title: "Ballad"})
	w.startsAt("sto_1", "host 7", "attic (host 7)", machine)
	w.work("sto_2")
	w.start("sto_2")
	w.startsAt("sto_2", "host 4", "nut (host 4)", machine)
	w.toInking("sto_3")
	w.finish(w.start("sto_3"), engine.Failed, "the ink ran dry", machine)
	w.start("sto_3")
	first, err := w.book.Tell("sto_4", "Hold it", keeper)
	w.must(err)
	second, err := w.book.Tell("sto_4", "Bin it", keeper)
	w.must(err)
	_, err = w.book.Tell("sto_4", "Print it", keeper)
	w.must(err)
	w.must(w.book.Pause("sto_4", "", time.Time{}, "no paper", keeper))
	w.must(w.book.AnswerWish(first, "It is on hold", keeper))
	w.must(w.book.DeclineWish(second, "sto_2", "It is needed", keeper))
	outside("sto_4", "1")
	outside("sto_5", "2")
	_, err = w.book.Tell("sto_5", "Print it", keeper)
	w.must(err)
	w.must(w.book.Move("sto_5", "binned", "", "no", patron))
	w.printed("sto_6")
	w.queued("sto_7")
	w.must(w.book.Do(w.offer(), patron, ""))
	set, err := engine.Load("testdata/factory")
	w.must(err)
	set.Source, set.Trial = strings.Repeat("b", 40), &engine.Trials{Ends: []string{"inking"}}
	w.must(w.book.Try("sto_8", engine.Created{Tags: []string{"long"}, Revision: engine.Revision{ID: "rev-8"}}, set, patron))
	w.must(w.book.Try("tsk_8", engine.Created{Queue: "monday", Revision: engine.Revision{ID: "rev-8"}}, set, patron))
	w.pleads("ask_1", "Two wishes", "", engine.Origin{Source: "slack", Name: "#shop"})
	w.sows("ask_1", []string{"sto_7"}, seed("sto_9", "The song", "abbey"))
	page := patron
	page.Place = cloud.Web
	for id, by := range []engine.Actor{engine.Client("Claude for ann", "ann"), page, machine} {
		w.must(w.book.Create(fmt.Sprintf("sto_by_%d", id), engine.Created{Title: "By another", Revision: engine.Revision{ID: "rev"}, Process: id == 0}, by))
	}
	w.must(w.book.Note(engine.OpRemoved, "", engine.Removal{Worker: "host 7", Host: "attic (host 7)", At: beaten}, patron))
	plain, zero := w.event("scribbled", "sto_1", "inking", ""), w.event("scribbled", "sto_1", "inking", "")
	plain.Evidence, plain.Host = "plain words", "attic (host 7)"
	zero.Evidence, zero.Host = `{"Reason":"a blot \u0000 and a \\u0000 at the end"}`, "nut (host 4)"
	w.adds(plain, zero)
	w.source.hosts = []cloud.Host{{ID: 4, Machine: "nut", Signed: cloud.ByPerson, Principal: "ann", Serves: true, Seen: beaten}}
}

func TestAnAIClientGetsTheSameAnswerFromTheLiveRowsAsBefore(t *testing.T) {
	t.Parallel()
	now := time.Now().Add(-1000*time.Hour + 30*time.Minute)
	w := newWorldAt(t, func() time.Time { now = now.Add(time.Hour); return now })
	w.ofEachKind()
	h := w.answers()
	w.source.unfilled = true
	text, err := query.Parts()
	w.must(err)
	var list query.PartList
	w.must(json.Unmarshal(text, &list))
	type question struct{ part, asks string }
	var questions []question
	add := func(part, asks string) {
		if q := (question{part, asks}); !slices.Contains(questions, q) {
			questions = append(questions, q)
		}
	}
	const about = `"item":["sto_4","sto_5"]`
	for _, p := range list.Parts {
		first, within := "", ""
		switch p.Name {
		case "stories", "releases", "events", "runs":
		case "messages":
			first, within = `"where":{`+about+`},`, about+","
		default:
			continue
		}
		add(p.Name, `{"where":{`+within+`"id":[]}}`)
		var rows []json.RawMessage
		for skip, more := 0, true; more; more = skip != 0 {
			asks := fmt.Sprintf(`{%s"order":["id"],"skip":%d}`, first, skip)
			add(p.Name, asks)
			_, shown := w.answersOf(h, p.Name, asks)
			if len(shown.Rows) == 0 {
				t.Fatalf("there are no %s", p.Name)
			}
			rows, skip = append(rows, shown.Rows...), shown.Next
		}
		for _, f := range p.Fields {
			if f.Kind == "a list or an object" {
				continue
			}
			if f.Kind != "a list of texts" {
				add(p.Name, fmt.Sprintf(`{%s"order":[%q]}`, first, f.Name))
				add(p.Name, fmt.Sprintf(`{%s"order":["-%s"],"most":3,"skip":2}`, first, f.Name))
			}
			if f.Kind == "a time" && p.Name != "events" {
				for _, length := range []string{"952h", "970h", "1h"} {
					add(p.Name, fmt.Sprintf(`{"where":{%s%q:{"older":%q}}}`, within, f.Name, length))
					add(p.Name, fmt.Sprintf(`{"where":{%s%q:{"newer":%q}}}`, within, f.Name, length))
				}
			}
			for _, row := range rows {
				var values map[string]json.RawMessage
				w.must(json.Unmarshal(row, &values))
				value := values[f.Name]
				if value == nil || strings.Contains(string(value), `u0000`) || p.Name == "messages" && f.Name == "item" {
					continue
				}
				if f.Kind == "a time" || f.Kind == "a number" {
					add(p.Name, fmt.Sprintf(`{"where":{%s%q:{"min":%s}}}`, within, f.Name, value))
					add(p.Name, fmt.Sprintf(`{"where":{%s%q:{"max":%s}}}`, within, f.Name, value))
				}
				add(p.Name, fmt.Sprintf(`{"where":{%s%q:%s}}`, within, f.Name, value))
			}
		}
	}
	add("events", `{"where":{"at":{"newer":"940h"}}}`)
	for _, state := range []string{"new", "open", "answered", "declined"} {
		add("messages", `{"where":{`+about+`,"state":"`+state+`"}}`)
	}
	before := map[question]string{}
	for _, q := range questions {
		before[q], _ = w.answersOf(h, q.part, q.asks)
	}
	w.source.unfilled = false
	w.answersOf(h, "stories", `{}`)
	w.source.held.items.asked()
	for _, q := range questions {
		if after, _ := w.answersOf(h, q.part, q.asks); after != before[q] {
			t.Errorf("%s %s is answered before with\n%s\nand from the live rows with\n%s", q.part, q.asks, before[q], after)
		}
		for _, statement := range w.source.held.items.asked() {
			if strings.Contains(statement, "cloud.state_") {
				t.Errorf("%s %s reads the kept state: %s", q.part, q.asks, statement)
			}
		}
	}
}
