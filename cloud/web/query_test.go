package web_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud/client"
	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/ledger"
)

const aStep = `"stories":{"where":{"id":"sto_1"}},"work":{"where":{"id":"sto_1"}},"messages":{"where":{"item":"sto_1"}},"runs":{"where":{"item":"sto_1"}},"events":{"where":{"item":"sto_1"}}`

type rowsSaid struct {
	Rows  []object
	Total int
	Next  int
}

type asker struct {
	*large
	machine client.SignIn
	token   string
}

func (l *large) asker() *asker {
	l.t.Helper()
	_, token, _ := granted(l.t, l.server, l.browser)
	return &asker{l, signedIn(l.t, l.server, l.server, l.browser), token}
}

func (a *asker) asMachine(parts string) (map[string]rowsSaid, error) {
	a.t.Helper()
	text, err := a.machine.Query(a.t.Context(), "north", json.RawMessage(`{"version":1,"parts":{`+parts+`}}`))
	if err != nil {
		return nil, err
	}
	var said struct {
		Behind string
		Parts  map[string]rowsSaid
	}
	if err := json.Unmarshal(text, &said); err != nil || said.Behind != "" {
		a.t.Fatalf("%s is answered with %s: %v", parts, text, err)
	}
	return said.Parts, nil
}

func (a *asker) asClient(parts string) map[string]rowsSaid {
	a.t.Helper()
	status, _, body := rpc(a.t, a.server, a.token, "tools/call", `{"name":"read","arguments":{"factories":["north"],"detailed":true,"parts":{`+parts+`}}}`)
	var said struct {
		Result struct {
			IsError bool
			Content []struct{ Text string }
		}
	}
	if err := json.Unmarshal([]byte(body), &said); err != nil || status != http.StatusOK || said.Result.IsError {
		a.t.Fatalf("%s is answered to a client with %d %s: %v", parts, status, body, err)
	}
	var got struct {
		Data struct {
			Factories []struct{ Parts map[string]rowsSaid }
		}
	}
	if err := json.Unmarshal([]byte(said.Result.Content[0].Text), &got); err != nil || len(got.Data.Factories) != 1 {
		a.t.Fatalf("a client reads %s: %v", body, err)
	}
	return got.Data.Factories[0].Parts
}

func (a *asker) told(parts string) map[string]rowsSaid {
	a.t.Helper()
	got, err := a.asMachine(parts)
	if err != nil {
		a.t.Fatal(err)
	}
	return got
}

func TestAQuestionReadsAsManyRowsWith200OpenStoriesAsWith2000(t *testing.T) {
	t.Parallel()
	const (
		stories = `"stories":{"where":{"parked":true,"workflow":"essay","since":{"newer":"300h"}},"order":["-since","title"],"most":7}`
		events  = `"events":{"where":{"did":"finished","machine":"nut"},"give":["at","item"],"order":["-at"],"most":9}`
	)
	read := map[string]cost{}
	for _, open := range []int{200, 2000} {
		a := newLarge(t, 14*open, open).asker()
		for name, parts := range map[string]string{"stories": stories, "events": events} {
			for who, ask := range map[string]func(string) map[string]rowsSaid{"POST /v1/query": a.told, "/mcp": a.asClient} {
				a.cost(who, func() string { return fmt.Sprint(ask(parts)) })
				got := a.cost(who, func() string { return fmt.Sprint(len(ask(parts)[name].Rows)) })
				if want := map[string]string{"stories": "7", "events": "9"}[name]; got.body != want || got.statements == 0 || got.rows == 0 {
					t.Errorf("with %d open stories %s gives %s rows of %s from %d rows in %d statements", open, who, got.body, name, got.rows, got.statements)
				}
				if was, there := read[who+name]; there && was != got {
					t.Errorf("%s reads for %s %+v with 200 open stories and %+v with 2000", who, name, was, got)
				}
				read[who+name] = got
			}
		}
	}
	t.Logf("%+v", read)
}

func oneAmong(t *testing.T, others int) []ledger.Event {
	t.Helper()
	f := &factory{t: t}
	set, err := engine.Load("../pages/testdata/factory")
	f.must(err)
	f.book, err = engine.Open(&f.kept, "nut", time.Now)
	f.must(err)
	_, err = f.book.Apply(set, patron)
	f.must(err)
	life := func(id string) (events []ledger.Event) {
		from := len(f.kept)
		f.must(f.book.Create(id, engine.Created{Title: "Ode of " + id, Text: "It pours.", Tags: []string{"mood:wet"},
			Revision: engine.Revision{ID: "rev", Base: "base", Change: "change", Paths: []string{"ode"}, Files: []engine.FileChange{{To: "0f", Patch: "digest"}}}}, patron))
		f.must(f.book.Describe(id, "verse", []string{"mood:wet"}, patron))
		f.answer(engine.Passed, "it is worthy", machine)
		f.next()
		_, err := f.book.Tell(id, "Hold it", patron)
		f.must(err)
		return f.kept[from:]
	}
	life("sto_1")
	early := life("sto_other")
	next := *set
	next.Workflows = map[string]engine.Workflow{"essay": set.Workflows["essay"], "press": set.Workflows["press"], "more": set.Workflows["essay"]}
	_, err = f.book.Apply(&next, patron)
	f.must(err)
	late := life("sto_other_2")
	events := f.kept
	for i := range others {
		for _, e := range [][]ledger.Event{early, late}[i%2] {
			e.Subject = fmt.Sprintf("sto_other_%d", i+3)
			events = ledger.Append(events, e)
		}
	}
	return events
}

func TestAQuestionAboutOneStoryReadsNoOther(t *testing.T) {
	t.Parallel()
	read := map[string]int{}
	for _, others := range []int{200, 2000} {
		l := largeOf(t, oneAmong(t, others))
		cloudtest.Exec(t, l.Owner, "UPDATE cloud.live_items SET stopped = 2, fault = 'no ink', program = '' WHERE id = 'sto_other_7'")
		address, sent := cloudtest.Rows(t, l.Server)
		l.Server = address
		l.restart()
		a := l.asker()
		for who, ask := range map[string]func(string) map[string]rowsSaid{"a machine": a.told, "a client": a.asClient} {
			ask(aStep)
			sent.Take()
			got := ask(aStep)
			rows := sent.Take()
			for part, want := range map[string]int{"stories": 1, "work": 1, "messages": 1, "runs": 1} {
				if len(got[part].Rows) != want {
					t.Errorf("%s gets for %s %v", who, part, got[part])
				}
			}
			if files := fmt.Sprint(got["work"].Rows[0]["files"]); files != "[map[patch:digest path:ode to:0f]]" {
				t.Errorf("%s gets the files %s", who, files)
			}
			if len(got["events"].Rows) < 5 {
				t.Errorf("%s gets the events %v", who, got["events"])
			}
			for _, row := range rows {
				if other := slices.IndexFunc(row, func(column []byte) bool { return bytes.Contains(column, []byte("sto_other")) }); other >= 0 {
					t.Errorf("for a question of %s about sto_1 the database sends %.300s", who, row[other])
				}
			}
			if was := read[who]; len(rows) == 0 || was != 0 && was != len(rows) {
				t.Errorf("for %s the database sends %d rows with %d other stories, and %d with a tenth", who, len(rows), others, was)
			}
			read[who] = len(rows)
		}
	}
	t.Logf("%v", read)
}

func TestAQuestionIsAnsweredOnceTheRowsAreThere(t *testing.T) {
	t.Parallel()
	for name, before := range map[string][]string{
		"no live rows": {"DELETE FROM cloud.live_events", "DELETE FROM cloud.live_items", "DELETE FROM cloud.live_revisions", "DELETE FROM cloud.live_schedules", "DELETE FROM cloud.live_sets", "DELETE FROM cloud.live_values", "DELETE FROM cloud.live"},
		"rows of the release before it": {"DELETE FROM cloud.live_events", "UPDATE cloud.live SET named = NULL",
			"UPDATE cloud.live_items i SET worded = (SELECT max(e.sequence) FROM cloud.events e WHERE e.factory = i.factory AND e.event::json->>'Subject' = i.id AND e.event::json->>'Operation' = 'engine.described')"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			l := largeOf(t, oneAmong(t, 300))
			a := l.asker()
			cloudtest.Exec(t, l.Owner, before...)
			if _, err := a.asMachine(aStep); client.Status(err) != http.StatusConflict || !strings.Contains(fmt.Sprint(err), "still being filled") {
				t.Errorf("a machine is answered with %v", err)
			}
			if _, _, early := rpc(t, l.server, a.token, "tools/call", `{"name":"read","arguments":{"factories":["north"],"parts":{`+aStep+`}}}`); !strings.Contains(early, "being read") && !strings.Contains(early, "still being filled") {
				t.Errorf("a client is answered with\n%s", early)
			}
			l.Settle()
			if got := a.asClient(aStep); len(got["work"].Rows) != 1 || got["work"].Rows[0]["text"] != "It pours." {
				t.Errorf("a client gets the work %v", got["work"])
			}
			all := 0
			for _, e := range l.events {
				if e.Subject == "sto_1" {
					all++
				}
			}
			if got := a.told(aStep); len(got["events"].Rows) != all || len(got["work"].Rows) != 1 || got["work"].Rows[0]["text"] != "It pours." {
				t.Errorf("a machine gets %d of %d events and the work %v", len(got["events"].Rows), all, got["work"])
			}
			from := len(l.events)
			for _, e := range l.events[:from] {
				if e.Subject == "sto_other_2" {
					e.Subject = "sto_late"
					l.events = ledger.Append(l.events, e)
				}
			}
			cloudtest.Hold(t, l.Server, l.id, l.events[from:])
			l.Settle()
			got := a.told(`"work":{"where":{"id":["sto_other_2","sto_late"]},"give":["text","revision","base","change","files"]}`)["work"].Rows
			for _, row := range got {
				delete(row, "id")
			}
			if len(got) != 2 || got[1]["text"] != "It pours." || fmt.Sprint(got[0]) != fmt.Sprint(got[1]) {
				t.Errorf("the same story is read from filled rows and from rows that were written with its events as %v", got)
			}
		})
	}
}
