package web_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/client"
	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/cloud/query"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/ledger"
	"github.com/orbelle/satelle/v2/staff"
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
		version := a.cost("POST /v1/query", func() string {
			return fmt.Sprint(a.told(`"applied":{"give":["version"]}`)["applied"].Rows[0]["version"])
		}).body
		for name, parts := range map[string]string{
			"item": `"item":{"where":{"id":"sto_00000007"}}`, "applied": `"applied":{}`, "workflows": fmt.Sprintf(`"workflows":{"where":{"id":%q}}`, version), "record": `"record":{"where":{"id":9}}`,
		} {
			a.cost("POST /v1/query", func() string { return fmt.Sprint(a.told(parts)) })
			got := a.cost("POST /v1/query", func() string { return fmt.Sprint(len(a.told(parts)[name].Rows)) })
			if was, there := read[name]; got.body != "1" || got.rows == 0 || there && (was.statements != got.statements || was.rows != got.rows) {
				t.Errorf("for %s %+v is read with 200 open stories and %+v with %d", name, was, got, open)
			}
			read[name] = got
		}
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
			if who == "a machine" {
				if whole := a.told(`"item":{"where":{"id":"sto_1"}}`)["item"].Rows; len(whole) != 1 {
					t.Errorf("the whole story is %d rows", len(whole))
				}
				rows = slices.Concat(rows, sent.Take())
			}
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

func storied(t *testing.T) (events []ledger.Event, first string) {
	t.Helper()
	f := &factory{t: t}
	set, err := engine.Load("../pages/testdata/factory")
	f.must(err)
	everyPage(set)
	set.Commit = engine.Commit{Title: "The first ways", Date: time.Now().UTC().Truncate(time.Second)}
	set.Source, set.Trial = "beef", &engine.Trials{Ends: []string{"inking"}}
	f.book, err = engine.Open(&f.kept, "nut", time.Now)
	f.must(err)
	_, err = f.book.Bring(set, engine.Brought{As: engine.AsFirst, Reason: "a new factory"}, "", patron)
	f.must(err)
	f.book.View(func(applied engine.Applied, _ engine.State) { first = applied.Current })
	f.must(f.book.Member(staff.Joined, staff.Membership{Who: "di", Role: "patron", Maker: "ann"}, engine.Actor{Name: "di", Kind: ledger.KindPerson}))
	f.must(f.book.TakeRunning(nil, "taken over", machine))
	f.must(f.book.SetRunning([]engine.RunningChange{{Key: engine.RunningMax, Machine: "nut", To: "3"}}, "it is strong", func(engine.Running) error { return nil }, patron))
	coder := engine.Account{Agent: "scribe", Program: "quill", Model: "goose"}
	f.must(f.book.Note(engine.OpLimitSaid, "", engine.LimitSaid{AtMachine: engine.AtMachine{Account: coder, ID: 1, Host: "nut"}, Until: time.Now().Add(time.Hour), Named: true, Reason: "dry"}, machine))
	life := func(id string, more ...string) {
		f.must(f.book.Create(id, engine.Created{Title: "Ode of " + id, Text: "It pours.", Repository: "desk", Tags: append([]string{"mood:wet"}, more...),
			Revision: engine.Revision{ID: "rev", Base: "base", Change: "change", Paths: []string{"ode"}, Files: []engine.FileChange{{To: "0f", Patch: "digest"}}}}, patron))
	}
	life("sto_1")
	f.answer(engine.Passed, "it is worthy", machine)
	f.next()
	_, err = f.book.Tell("sto_1", "Hold it", patron)
	f.must(err)
	life("sto_2")
	f.must(f.book.Move("sto_2", "binned", "", "it is over", patron))
	for i, id := range []string{"sto_asks", "sto_declined", "sto_plain"} {
		_, _, err = f.book.Request(id, engine.Created{Title: "Wish " + id, Text: "More rain.", Process: i < 2, Origin: engine.Origin{Source: "mail", Name: "zoe", Link: "https://mail.example/" + id}}, patron)
		f.must(err)
	}
	f.must(f.book.Decline("sto_declined", "it is wet enough", patron))
	f.must(f.book.Take([]string{"sto_asks"}, "sto_taken", engine.Created{Reason: "it is dry"}, patron))
	_, err = f.book.WriteMessage("sto_plain", "How much rain?", engine.Actor{Name: "ann", Kind: ledger.KindPerson, Roles: []string{engine.Orchestrator}})
	f.must(err)
	for _, text := range []string{"A lot.", "And snow."} {
		_, err = f.book.ReceiveMessage("sto_plain", engine.Message{From: "zoe", To: "ann", Way: "mail", WayID: text, Text: text}, machine)
		f.must(err)
	}
	f.must(f.book.Pause("sto_plain", "", time.Time{}, "it drips", engine.Actor{Name: "ann", Kind: ledger.KindPerson, Roles: []string{engine.Orchestrator}}))
	next := *set
	next.Source = "c0ffee"
	next.Commit = engine.Commit{Title: "More ways", Date: time.Now().UTC().Truncate(time.Second)}
	next.Workflows = maps.Clone(set.Workflows)
	next.Workflows["more"] = engine.Workflow{Name: "more", Start: "idea", Steps: set.Workflows["essay"].Steps, Routes: set.Workflows["essay"].Routes}
	f.must(f.book.Try("tri_1", engine.Created{Title: "Trial", Revision: engine.Revision{ID: "rev"}, Reason: "it may fit"}, &next, patron))
	_, err = f.book.Bring(&next, engine.Brought{As: engine.AsRepair, Reason: "more ways", Cannot: "it cannot be loaded"}, "", patron)
	f.must(err)
	does := func(id string, verdict engine.Verdict, by engine.Actor) {
		t.Helper()
		due, err := f.book.Due()
		f.must(err)
		i := slices.IndexFunc(due, func(a engine.Action) bool { return a.Item == id && a.Kind != engine.KindWait })
		f.must(f.book.Do(due[i], machine, "nut"))
		if verdict != "" {
			r := due[i].Answer(verdict, "it is "+string(verdict))
			if by.Kind != ledger.KindPerson {
				r.Session, r.Family = "ses-"+r.Gate, "bards"
			}
			f.must(f.book.Finish(r, by))
		}
	}
	for i, story := range []string{"sto_printed", "sto_carried", "sto_parked"} {
		life(story)
		does(story, engine.Passed, machine)
		does(story, "", machine)
		if story == "sto_parked" {
			does(story, engine.Failed, machine)
			does(story, "", machine)
			break
		}
		does(story, engine.Passed, machine)
		does(story, engine.Passed, machine)
		does(story, engine.Passed, patron)
		does(story, "", machine)
		due, err := f.book.Due()
		f.must(err)
		offer := due[slices.IndexFunc(due, func(a engine.Action) bool { return a.Kind == engine.KindOffer })]
		offer.Item = fmt.Sprintf("tsk_%d", i+1)
		f.must(f.book.Do(offer, patron, ""))
		if i == 0 {
			does(offer.Item, engine.Passed, machine)
			does(offer.Item, "", machine)
			does(story, "", machine)
		}
	}
	return f.kept, first
}

func spare(row object) object {
	for name, value := range row {
		text := fmt.Sprint(value)
		if at, err := time.Parse(time.RFC3339Nano, text); err == nil {
			row[name] = at.Format(time.RFC3339)
		}
		if text == "" || text == "[]" {
			delete(row, name)
		}
	}
	return row
}

func TestAMachineGetsWhatAWholeLedgerWorksOut(t *testing.T) {
	t.Parallel()
	events, first := storied(t)
	a := largeOf(t, events).asker()
	whole := kept(events)
	book, err := engine.Open(&whole, "nut", time.Now)
	if err != nil {
		t.Fatal(err)
	}
	is := func(what string, got, want any) {
		t.Helper()
		var plain any
		text, err := json.Marshal(want)
		if err != nil || json.Unmarshal(text, &plain) != nil {
			t.Fatal(what, err)
		}
		if fmt.Sprint(got) != fmt.Sprint(plain) || plain == nil {
			t.Errorf("a machine gets %s as\n%v\nand the ledger says\n%v", what, got, plain)
		}
	}
	text, err := a.machine.Query(t.Context(), "north", json.RawMessage(`{"version":1,"parts":{"item":{"where":{"id":["sto_1","sto_2","sto_asks","sto_declined","sto_plain","sto_taken","tri_1","sto_printed","tsk_1","sto_carried","tsk_2","sto_parked","sto_nowhere"]}}}}`))
	if err != nil {
		t.Fatal(err)
	}
	var said struct {
		Parts struct {
			Item struct {
				Rows []struct {
					ID    string
					State json.RawMessage
				}
			}
		}
	}
	if err := json.Unmarshal(text, &said); err != nil {
		t.Fatal(err)
	}
	for _, row := range said.Parts.Item.Rows {
		got, err := engine.ReadItem(row.State)
		if err != nil {
			t.Fatal(err)
		}
		want, _, err := book.Item(row.ID)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("a machine gets %s as\n%+v\nand the ledger says\n%+v", row.ID, got, want)
		}
	}
	applied := a.told(`"applied":{}`)["applied"].Rows[0]
	book.View(func(now engine.Applied, state engine.State) {
		if len(said.Parts.Item.Rows) != len(state.Order) || len(state.Order) != 12 {
			t.Errorf("a machine gets %d whole stories of %d", len(said.Parts.Item.Rows), len(state.Order))
		}
		is("the version", applied["version"], now.Current)
		is("the members", applied["members"], now.Members)
		is("how it was brought", applied["brought"], now.Brought[now.Current])
		is("the settings", applied["running"], map[string]any{"taken": true, "values": now.Running.All()})
		is("the limits", applied["limits"], slices.Collect(maps.Values(state.Limits)))
		if len(now.Members) == 0 || len(now.Running.All()) == 0 || len(state.Limits) != 1 {
			t.Errorf("the ledger holds %v, %v and %v", now.Members, now.Running.All(), state.Limits)
		}
		for _, version := range []string{first, now.Current} {
			row := a.told(fmt.Sprintf(`"workflows":{"where":{"id":%q}}`, version))["workflows"].Rows[0]
			set := now.Sets[version]
			is("the set", row["set"], set)
			is("its commit", row["commit"], map[string]any{"Source": set.Source, "Title": set.Commit.Title, "Date": set.Commit.Date})
			if version == now.Current {
				is("the applied commit", applied["commit"], row["commit"])
			}
		}
		const parts = `"stories":{"order":["id"]},"releases":{"order":["id"]}`
		question, err := query.Read([]byte(`{"version":1,"parts":{` + parts + `}}`))
		if err != nil {
			t.Fatal(err)
		}
		line, err := question.Tell().Whole(&query.Facts{At: time.Now(), Applied: now, State: state, Reads: func(string) error { return nil }})
		if err != nil {
			t.Fatal(err)
		}
		for who, got := range map[string]map[string]rowsSaid{"a machine": a.told(parts), "a client": a.asClient(parts)} {
			for part, most := range map[string]int{"stories": 10, "releases": 2} {
				if len(got[part].Rows) != most || len(line.Parts[part].Rows) != most {
					t.Fatalf("%s gets %d of the %s, and the ledger holds %d", who, len(got[part].Rows), part, len(line.Parts[part].Rows))
				}
				for i, text := range line.Parts[part].Rows {
					var want object
					if err := json.Unmarshal(text, &want); err != nil {
						t.Fatal(err)
					}
					if row := got[part].Rows[i]; !reflect.DeepEqual(row, spare(want)) {
						t.Errorf("%s gets of the %s\n%v\nand the ledger says\n%v", who, part, row, want)
					}
				}
			}
		}
		for part, text := range map[string]json.RawMessage{"stories": line.Parts["stories"].Rows[0], "releases": line.Parts["releases"].Rows[0]} {
			var fields map[string]any
			if err := json.Unmarshal(text, &fields); err != nil {
				t.Fatal(err)
			}
			for name := range fields {
				got := a.told(fmt.Sprintf(`%q:{"give":["id",%q],"order":["id"]}`, part, name))[part].Rows
				for i, text := range line.Parts[part].Rows {
					var all object
					if err := json.Unmarshal(text, &all); err != nil {
						t.Fatal(err)
					}
					want := spare(object{"id": all["id"], name: all[name]})
					if i >= len(got) || !reflect.DeepEqual(got[i], want) {
						t.Errorf("asked only for %s of the %s a machine gets %v, and the ledger says %v", name, part, got, want)
					}
				}
			}
		}
		if got := a.told(`"stories":{"where":{"parked":true},"give":["id"]}`)["stories"].Rows; fmt.Sprint(got) != "[map[id:sto_parked]]" {
			t.Errorf("the parked stories are %v", got)
		}
	})
}

func TestAMachineGetsEachFieldOfTheListOfStories(t *testing.T) {
	t.Parallel()
	events, _ := storied(t)
	a := largeOf(t, events).asker()
	whole := kept(events)
	book, err := engine.Open(&whole, "nut", time.Now)
	if err != nil {
		t.Fatal(err)
	}
	rows := a.told(`"items":{}`)["items"].Rows
	book.View(func(applied engine.Applied, state engine.State) {
		if len(rows) != len(state.Order) {
			t.Fatalf("a machine gets %d of %d", len(rows), len(state.Order))
		}
		told := map[string]bool{}
		for i, id := range state.Order {
			it, row := state.Items[id], rows[i]
			origin := it.Source(cloud.Means)
			carries := []string{}
			for _, carried := range it.Carries {
				carries = append(carries, carried.Item)
			}
			want := map[string]any{"id": id, "title": it.Title, "workflow": it.Workflow, "step": it.Step, "ended": it.Ended, "category": it.Category, "tags": append([]string{}, it.Tags...), "repository": it.Repository,
				"branch": it.Branch, "queue": it.Queue, "carries": carries, "commit": applied.Sets[it.Version].Source, "trial": it.Trial, "source": origin.Source, "source_name": origin.Name, "source_link": origin.Link,
				"from": append([]string{}, it.From...), "stories": state.Linked(it.Stories), "new_messages": it.New(), "process": it.Process, "became": engine.Became(state, it)}
			for name, value := range want {
				text, _ := json.Marshal(value)
				var plain any
				json.Unmarshal(text, &plain)
				if text := string(text); row[name] == nil && (text == `""` || text == "[]" || text == "null") {
					continue
				}
				if fmt.Sprint(row[name]) != fmt.Sprint(plain) {
					t.Errorf("a machine gets %s of %s as %v, and the ledger says %v", name, id, row[name], plain)
				}
				told[name] = told[name] || !reflect.ValueOf(value).IsZero()
				delete(row, name)
			}
			if len(row) != 0 {
				t.Errorf("a machine gets of %s also %v", id, row)
			}
		}
		for _, name := range []string{"new_messages", "became", "stories", "from", "trial", "commit", "process", "ended", "tags", "source_link"} {
			if !told[name] {
				t.Errorf("no story has anything as %s", name)
			}
		}
	})
	if got := a.told(`"items":{"where":{"new_messages":{"min":1},"commit":["beef","c0ffee"]},"give":["id"],"order":["-new_messages"]}`)["items"].Rows; fmt.Sprint(got) != "[map[id:sto_plain]]" {
		t.Errorf("the stories with new messages are %v", got)
	}
}

func TestAnEventComesAsItWasRecordedWithItsHash(t *testing.T) {
	t.Parallel()
	events, _ := storied(t)
	a := largeOf(t, events).asker()
	text, err := a.machine.Query(t.Context(), "north", json.RawMessage(`{"version":1,"parts":{"record":{"where":{"id":[1,7,100000]}}}}`))
	if err != nil {
		t.Fatal(err)
	}
	var said struct {
		Parts struct {
			Record struct {
				Rows []struct {
					ID         uint64
					Hash, Prev string
					Event      ledger.Event
				}
			}
		}
	}
	if err := json.Unmarshal(text, &said); err != nil {
		t.Fatal(err)
	}
	rows := said.Parts.Record.Rows
	if len(rows) != 2 {
		t.Fatalf("two events are %d rows: %s", len(rows), text)
	}
	for i, at := range []uint64{1, 7} {
		want, before := events[at-1], ""
		if at > 1 {
			before = events[at-2].Hash
		}
		if got := rows[i]; got.ID != at || got.Hash != want.Hash || got.Event != want || got.Prev != before {
			t.Errorf("event %d comes as %+v, and was recorded as %+v", at, got, want)
		}
		if err := ledger.Continue(at-1, before, []ledger.Event{rows[i].Event}); err != nil {
			t.Errorf("event %d does not follow the one before: %v", at, err)
		}
	}
}
