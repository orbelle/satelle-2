package web_test

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/staff"
)

type caller struct {
	*counter
	session *mcp.ClientSession
}

func (c *counter) caller() *caller {
	c.t.Helper()
	return &caller{c, connected(c.t, c.Stage, c.server, c.browser)}
}

func newCaller(t *testing.T) *caller {
	t.Helper()
	c := newCounter(t).caller()
	c.lets(c.refused("raise", map[string]any{"factory": "north", "key": "first", "title": "Ode"}), "allow")
	return c
}

func (c *caller) does(tool string, args map[string]any) (page string, data map[string]any) {
	c.t.Helper()
	text, fault := called(c.t, c.session, tool, args)
	var got struct {
		Page string
		Data map[string]any
	}
	if err := json.Unmarshal([]byte(text), &got); err != nil || fault {
		c.t.Fatalf("%s %v answers %s", tool, args, text)
	}
	return got.Page, got.Data
}

func (c *caller) refused(tool string, args map[string]any) string {
	c.t.Helper()
	text, fault := called(c.t, c.session, tool, args)
	if !fault {
		c.t.Errorf("%s %v is not refused: %s", tool, args, text)
	}
	return text
}

func (c *caller) lets(refusal, decision string) {
	c.t.Helper()
	at := regexp.MustCompile(`http://\S+/clients/change\?\S+`).FindString(refusal)
	if at == "" {
		c.t.Fatalf("AC2: the refusal names no address: %s", refusal)
	}
	if done := c.browser.Submit(c.browser.Open(at), "/clients/change", url.Values{"decision": {decision}}); done.Status != http.StatusSeeOther || done.Header.Get("Location") != "/clients" {
		c.t.Fatalf("AC2: %s answers %d:\n%s", decision, done.Status, done.Body)
	}
}

type row struct {
	ID, By, Person string
	Client         *int64
	Act            cloud.Act
}

func (c *counter) rows(table string) []row {
	c.t.Helper()
	conn, err := pgx.Connect(c.t.Context(), c.Owner)
	if err != nil {
		c.t.Fatal(err)
	}
	defer conn.Close(c.t.Context())
	found, err := conn.Query(c.t.Context(), "SELECT id, principal, person, client, act FROM cloud."+table+" ORDER BY made")
	if err != nil {
		c.t.Fatal(err)
	}
	all, err := pgx.CollectRows(found, pgx.RowToStructByPos[row])
	if err != nil {
		c.t.Fatal(err)
	}
	return all
}

func (c *caller) moves() (to map[string]any) {
	c.t.Helper()
	_, story := c.does("story", map[string]any{"factory": "north", "story": "sto_1"})
	return story["moves"].([]any)[0].(map[string]any)
}

func TestAC1EachToolSendsItsAct(t *testing.T) {
	t.Parallel()
	c := newCaller(t)
	c.keepsRequestsAboutTheProcess()
	wording := cloud.Story{Title: "Ode", Text: "It pours.", Category: "verse", Tags: []string{"long"}, Repository: "attic"}
	words := map[string]any{"title": " Ode ", "text": "It pours.", "category": "verse", "tags": []string{"long", ""}, "repository": "attic"}
	calls := []struct {
		tool string
		args map[string]any
		want cloud.Act
	}{
		{"raise", words, cloud.Act{What: cloud.ActNew, Story: &wording}},
		{"request", map[string]any{"text": " \r\nAn ode,\r\nplease. \n", "title": "Rain", "source": "mail", "link": "https://mail.example/1", "repository": "attic", "branch": "rain", "commit": strings.Repeat("b", 40)},
			cloud.Act{What: cloud.ActRequest, Story: &cloud.Story{Title: "Rain", Text: " \r\nAn ode,\r\nplease. \n", Source: "mail", Link: "https://mail.example/1"}, Code: &cloud.Code{Repository: "attic", Branch: "rain", Commit: strings.Repeat("b", 40)}}},
		{"hand_in", map[string]any{"story": "sto_1", "repository": "attic", "branch": "rain", "commit": strings.Repeat("a", 40), "fork": "https://forge.example/ann/attic.git"},
			cloud.Act{What: cloud.ActHandIn, About: "sto_1", Code: &cloud.Code{Repository: "attic", Branch: "rain", Commit: strings.Repeat("a", 40), Fork: "https://forge.example/ann/attic.git"}}},
		{"request", map[string]any{"text": "One gate less, please.", "process": true},
			cloud.Act{What: cloud.ActRequest, Process: true, Story: &cloud.Story{Text: "One gate less, please."}}},
		{"change", maps.Collect(both(words, map[string]any{"story": "sto_1", "for": 2})), cloud.Act{What: cloud.ActChange, About: "sto_1", For: 2, Story: &wording}},
		{"move", map[string]any{"story": "sto_1", "for": 2, "to": "inking", "at": "idea", "reason": "go on"}, cloud.Act{What: cloud.ActMove, About: "sto_1", For: 2, To: "inking", At: "idea", Reason: "go on"}},
		{"answer", map[string]any{"story": "sto_1", "for": 2, "answer": "no", "reason": "too wet"}, cloud.Act{What: cloud.ActAnswer, About: "sto_1", For: 2, Answer: cloud.No, Reason: "too wet"}},
		{"start", map[string]any{"queue": "monday"}, cloud.Act{What: cloud.ActStart, About: "monday"}},
	}
	var ids []string
	for i := range 2 * len(calls) {
		call := calls[i/2]
		call.args["factory"], call.args["key"] = "north", fmt.Sprint(call.tool, i)
		tool, args := call.tool, call.args
		if i%2 == 1 {
			if link := args["link"]; link != nil {
				args["link"], call.want.Story.Link = "https://mail.example/2", "https://mail.example/2"
			}
			tool, args = "do", viaDo(call.tool, args)
		}
		page, data := c.does(tool, args)
		id, _ := data["act"].(string)
		ids = append(ids, id)
		rows := c.rows("acts")
		if len(rows) != i+1 {
			t.Fatalf("AC1: after %s %v %d acts are stored", tool, args, len(rows))
		}
		got := rows[i]
		call.want.ID = id
		if !reflect.DeepEqual(got.Act, call.want) || got.By != "Made-up client for ann" || got.Person != "ann" || got.Client == nil {
			t.Errorf("AC1: %s stores %+v of %+v", call.tool, got, got.Act.Story)
		}
		if page != c.server+"/f/north/acts/"+id || data["state"] != "waits for a machine" {
			t.Errorf("AC5: %s answers %s %v", call.tool, page, data)
		}
	}
	for name, wrong := range map[string]struct {
		tool string
		args map[string]any
	}{
		"no key":              {"start", map[string]any{"key": "", "queue": "monday"}},
		"a long key":          {"start", map[string]any{"key": strings.Repeat("k", 201), "queue": "monday"}},
		"no queue":            {"start", map[string]any{"queue": ""}},
		"another answer":      {"answer", map[string]any{"story": "sto_1", "for": 2, "answer": "maybe"}},
		"an answer to none":   {"answer", map[string]any{"story": "sto_1", "for": 0, "answer": "yes"}},
		"a move to nowhere":   {"move", map[string]any{"story": "sto_1", "for": 2, "to": ""}},
		"a blank request":     {"request", map[string]any{"text": " \n"}},
		"code with no commit": {"request", map[string]any{"text": "An ode", "repository": "attic", "branch": "rain"}},
		"a process with code": {"request", map[string]any{"text": "One gate less", "process": true, "repository": "attic", "branch": "rain", "commit": strings.Repeat("b", 40)}},
		"code of a stranger":  {"hand_in", map[string]any{"story": "sto_1", "repository": "attic", "branch": "rain", "commit": strings.Repeat("a", 40), "fork": "https://elsewhere.example/ann/attic.git"}},
		"a zero byte":         {"raise", map[string]any{"title": "a\x00b"}},
		"a change with less":  {"change", map[string]any{"story": "sto_1", "for": 2, "title": "Ode"}},
	} {
		args := map[string]any{"factory": "north", "key": "wrong " + name}
		maps.Copy(args, wrong.args)
		c.refused(wrong.tool, args)
		c.refused("do", viaDo(wrong.tool, args))
	}
	if n := len(c.rows("acts")) + len(c.rows("proposals")); n != 2*len(calls) {
		t.Errorf("AC1: %d acts are stored after what was refused", n)
	}

	page, action := c.story()
	c.browser.Submit(page, action, url.Values{"reason": {"mine"}})
	other := c.counter.caller()
	other.lets(other.refused("start", map[string]any{"factory": "north", "key": "x", "queue": "monday"}), "allow")
	for name, back := range map[string]func() string{
		"the person": func() string {
			return c.refused("take_back", map[string]any{"factory": "north", "act": action[strings.LastIndex(action, "/")+1:]})
		},
		"another": func() string { return other.refused("take_back", map[string]any{"factory": "north", "act": ids[0]}) },
	} {
		if said := back(); !strings.Contains(said, "This client sent no such act") {
			t.Errorf("AC1: to take back the act of %s is answered with %s", name, said)
		}
	}
	for tool, args := range map[string]map[string]any{"take_back": {"factory": "north", "act": ids[0]}, "do": viaDo("take_back", map[string]any{"factory": "north", "act": ids[1]})} {
		if _, data := c.does(tool, args); data["state"] != "taken back" {
			t.Errorf("AC1: an act that was taken back by %s is %v", tool, data)
		}
	}
}

func (c *caller) keepsRequestsAboutTheProcess() {
	c.t.Helper()
	set, err := engine.Load("../pages/testdata/factory")
	if err != nil {
		c.t.Fatal(err)
	}
	set.Workflows["custom"] = engine.Workflow{Name: "custom", Start: "ruled", Steps: map[string]engine.Step{"ruled": {Command: "rule", Pass: "kept"}, "kept": {End: true}}}
	set.Rules.Rule = append(set.Rules.Rule, engine.Rule{Category: "custom", Workflow: "custom"})
	set.Requests = &engine.Requests{Workflow: "essay", Branches: map[string][]string{"attic": {"https://forge.example/*/attic.git"}}, Taken: "printed", Declined: "binned"}
	set.Applies = &engine.Applies{Workflow: "custom", By: []string{"patron"}, Manage: true, Repository: "attic", Branch: "main"}
	set.Roles = map[string][]string{"patron": staff.Rights()}
	set.People = map[string][]string{"ann": {"patron"}}
	if _, err := c.factory.book.Apply(set, patron); err != nil {
		c.t.Fatal(err)
	}
	c.factory.send()
}

func both(a, b map[string]any) func(func(string, any) bool) {
	all := maps.Clone(a)
	maps.Copy(all, b)
	return maps.All(all)
}

func TestAC2AccessToChangeIsGivenForOneFactoryAndEnded(t *testing.T) {
	t.Parallel()
	c := newCounter(t).caller()
	joined(t, c.factory.at, "south")
	raise := func(factory string) map[string]any {
		return map[string]any{"factory": factory, "key": "one", "title": "Ode"}
	}
	for tool, args := range changesOf {
		with := maps.Collect(both(args, map[string]any{"factory": "north"}))
		if tool != "take_back" {
			with["key"] = tool
		}
		if said := c.refused(tool, with); !strings.Contains(said, "ann has not let this client change north") {
			t.Errorf("AC2: %s of a client that only reads answers %s", tool, said)
		} else if by := c.refused("do", viaDo(tool, with)); by != said {
			t.Errorf("the act %s of a client that only reads answers %s, and the tool %s", tool, by, said)
		}
	}
	c.does("stories", map[string]any{"factory": "north"})
	refusal := c.refused("raise", raise("north"))
	at := regexp.MustCompile(`http://\S+/clients/change\?\S+`).FindString(refusal)
	page := c.browser.Open(at)
	for _, want := range []string{"<h1>Let Made-up client change north?</h1>", "<strong>client.example</strong>", "It may change no other factory by this"} {
		if !strings.Contains(page.Body, want) {
			t.Errorf("AC2: the page does not say %s:\n%s", want, page.Body)
		}
	}
	c.lets(refusal, "deny")
	c.refused("raise", raise("north"))
	form, _ := page.Form("/clients/change")
	form.Set("decision", "allow")
	form.Set("form", "")
	if got := c.browser.Post(page, "/clients/change", form); got.Status != http.StatusForbidden {
		t.Errorf("AC2: a form of another site answers %d", got.Status)
	}
	for _, wrong := range []string{"/clients/change?client=1&factory=west", "/clients/change?client=99&factory=north", "/clients/change"} {
		if got := c.browser.Open(c.server + wrong); got.Status != http.StatusNotFound {
			t.Errorf("AC2: %s answers %d", wrong, got.Status)
		}
	}
	if n := len(c.rows("acts")); n != 0 {
		t.Errorf("AC2: %d acts are stored without access", n)
	}
	c.lets(refusal, "allow")
	c.does("raise", raise("north"))
	c.refused("raise", raise("south"))
	c.refused("do", viaDo("raise", raise("south")))

	list := opened(t, c.browser, c.server+"/clients", "client")
	if !strings.Contains(list.Body, "End the changes of Made-up client to north") || strings.Contains(list.Body, "End the changes of Made-up client to south") {
		t.Errorf("AC2: the list of clients is\n%s", list.Body)
	}
	if asks := c.browser.Click(list, "let it change south"); !strings.Contains(asks.Body, "change south?") {
		t.Errorf("AC2: the list leads to\n%s", asks.Body)
	}
	c.browser.Submit(list, "/clients/change", url.Values{"decision": {"deny"}})
	c.refused("raise", map[string]any{"factory": "north", "key": "two", "title": "Ode"})
	c.refused("do", viaDo("raise", map[string]any{"factory": "north", "key": "two", "title": "Ode"}))
	c.does("stories", map[string]any{"factory": "north"})
	if n := len(c.rows("acts")); n != 1 {
		t.Errorf("AC2: %d acts are stored", n)
	}
}

func TestAC4WhatIsForAPersonWaitsOnItsPage(t *testing.T) {
	t.Parallel()
	c := newCaller(t)
	move := c.moves()
	if move["to"] != "binned" || move["only_the_person"] != true {
		t.Fatalf("AC4: the story offers %v", move)
	}
	bin := func(key string) (string, string) {
		t.Helper()
		page, data := c.does("do", viaDo("move", map[string]any{"factory": "north", "key": key, "story": "sto_1", "for": move["for"], "to": "binned", "reason": "it is <dry>\nand old"}))
		if data["state"] != "waits for the person" {
			t.Errorf("AC4: the client is told %v", data)
		}
		return page, data["act"].(string)
	}
	at, id := bin("no")
	declined := c.browser.Follow(c.browser.Post(c.browser.Open(at), "/f/north/acts/"+id+"/back", url.Values{"form": {c.browser.Open(at).Field("form")}}))
	if !strings.Contains(declined.Body, "was taken back by ann") || strings.Contains(declined.Body, "Confirm") {
		t.Errorf("AC4: after it was declined the page is\n%s", declined.Body)
	}
	if _, data := c.does("act", map[string]any{"factory": "north", "act": id}); data["state"] != "taken back" {
		t.Errorf("AC5: a proposal that was declined is told as %v", data)
	}

	at, id = bin("yes")
	if n := len(c.rows("acts")); n != 0 {
		t.Fatalf("AC4: %d acts are sent to a machine", n)
	}
	page := c.browser.Open(at)
	for _, want := range []string{"Made-up client for ann proposes this", "it is &lt;dry&gt;\nand old", "No page moves a story. Whoever may do it runs <code>satelle move sto_1 binned</code> at a terminal.", "Decline"} {
		if !strings.Contains(page.Body, want) {
			t.Errorf("AC4: the page does not hold %q:\n%s", want, page.Body)
		}
	}
	if strings.Contains(page.Body, "Confirm") {
		t.Errorf("AC4: the page offers to confirm a move:\n%s", page.Body)
	}
	confirms := url.Values{"form": {page.Field("form")}, "what": {"move"}, "about": {"sto_1"}, "to": {"binned"}, "for": {fmt.Sprint(move["for"])}}
	if got := c.browser.Post(page, "/f/north/acts/"+id, confirms); got.Status != http.StatusForbidden || !strings.Contains(got.Body, "No page moves, cancels or holds a story.") {
		t.Errorf("AC4: a confirmation of a move that is posted all the same answers %d:\n%s", got.Status, got.Body)
	}
	if rows := c.rows("acts"); len(rows) != 0 {
		t.Errorf("AC4: a move from a page is stored as %+v", rows)
	}
}

func (c *caller) question() any {
	c.t.Helper()
	f := c.factory
	f.answer(engine.Passed, "", machine)
	f.next()
	f.answer(engine.Passed, "", machine)
	f.answer(engine.Passed, "it scans", machine)
	f.next()
	f.send()
	_, story := c.does("story", map[string]any{"factory": "north", "story": "sto_1"})
	return story["asks"].([]any)[0].(map[string]any)["for"]
}

func TestAC4AnAnswerIsFilledInForThePerson(t *testing.T) {
	t.Parallel()
	c := newCaller(t)
	f := c.factory
	f.answer(engine.Passed, "", machine)
	f.next()
	f.answer(engine.Passed, "", machine)
	f.answer(engine.Passed, "it scans", machine)
	f.next()
	f.send()
	_, story := c.does("story", map[string]any{"factory": "north", "story": "sto_1"})
	ask := story["asks"].([]any)[0].(map[string]any)
	at, data := c.does("answer", map[string]any{"factory": "north", "key": "k", "story": "sto_1", "for": ask["for"], "answer": "no", "reason": "too dry"})
	if ask["only_the_person"] != true || data["state"] != "waits for the person" || len(c.rows("acts")) != 0 {
		t.Fatalf("AC4: %v is answered with %v", ask, data)
	}
	page := c.browser.Open(at)
	if !strings.Contains(page.Body, `<option value="no" selected>`) || !strings.Contains(page.Body, "too dry</textarea>") {
		t.Errorf("AC4: what the client proposed is not filled in:\n%s", page.Body)
	}
	c.browser.Submit(page, strings.TrimPrefix(at, c.server), url.Values{"answer": {"yes"}, "reason": {"I like it"}})
	if rows := c.rows("acts"); len(rows) != 1 || rows[0].By != "ann" || rows[0].Act.Answer != cloud.Yes || rows[0].Act.Reason != "I like it" || fmt.Sprint(rows[0].Act.For) != fmt.Sprint(ask["for"]) {
		t.Errorf("AC4: the answer of the person is %+v", rows)
	}
}

func TestAC6TheSameKeyIsOneAct(t *testing.T) {
	t.Parallel()
	c := newCaller(t)
	raise := map[string]any{"factory": "north", "key": "ode", "title": "Ode"}
	_, first := c.does("raise", raise)
	for tool, args := range map[string]map[string]any{"raise": raise, "do": viaDo("raise", raise)} {
		if _, again := c.does(tool, args); again["act"] != first["act"] {
			t.Errorf("AC6: the same act again by %s is %v, and not %v", tool, again["act"], first["act"])
		}
	}
	id := first["act"].(string)
	question := c.question()
	by := engine.Client("Made-up client for ann", "ann")
	by.Place, by.Act = cloud.Web, id
	c.factory.must(c.factory.book.Create("sto_2", engine.Created{Title: "Ode"}, by))
	c.factory.send()
	if _, done := c.does("raise", raise); done["act"] != id || done["state"] != "carried out" || done["story"] != "sto_2" {
		t.Errorf("AC6: after it is carried out the same act is %v", done)
	}
	if said := c.refused("raise", maps.Collect(both(raise, map[string]any{"title": "Another"}))); !strings.Contains(said, "This key was used for another act") {
		t.Errorf("AC6: another act with the same key is answered with %s", said)
	}

	no := map[string]any{"factory": "north", "key": "no", "story": "sto_1", "for": question, "answer": "no", "reason": "dry"}
	at, proposed := c.does("answer", no)
	c.browser.Submit(c.browser.Open(at), strings.TrimPrefix(at, c.server), url.Values{"answer": {"no"}, "reason": {"old"}})
	same := func(when string) {
		t.Helper()
		if _, again := c.does("answer", no); again["act"] != proposed["act"] || again["by"] != "ann" {
			t.Errorf("AC6: %s the same act is %v", when, again)
		}
	}
	same("after the person confirmed it with another reason")
	c.browser.Submit(opened(t, c.browser, c.server+"/clients", "client"), "/clients/change", url.Values{"decision": {"deny"}})
	same("after the access ended")
	c.does("raise", raise)
	var ids []string
	for _, r := range append(c.rows("acts"), c.rows("proposals")...) {
		ids = append(ids, r.ID)
	}
	if want := []string{id, proposed["act"].(string), proposed["act"].(string)}; !slices.Equal(ids, want) {
		t.Errorf("AC6: the rows are %v, and not %v", ids, want)
	}
}
