package pages_test

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/pages"
	"github.com/orbelle/satelle/v2/cloud/query"
	"github.com/orbelle/satelle/v2/engine"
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
		return cloud.Host{ID: 4, Machine: "nuc", Signed: cloud.ByPerson, Principal: "ann", Prime: true, Serves: true, Seen: seen, Offer: json.RawMessage(offer),
			Agents: []cloud.Agent{{Name: "scribe", Program: "quill", Model: "goose", State: cloud.Working, Checked: seen}}}
	}
	w.source.hosts = []cloud.Host{host(beaten, `{"items":4,"load":{"measures":[{"name":"cpu use","value":40}],"number":4,"most":4,"why":"it has room"}}`)}
	first, all := w.asked(nil, false, "load", load)
	if !first.Changed || !strings.Contains(string(all["machines"]), "nuc") {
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
