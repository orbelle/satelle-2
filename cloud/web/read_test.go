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
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/ledger"
)

type object = map[string]any

type factoryRead struct {
	Factory, Page, Fault string
	Last                 json.RawMessage
	Anew                 bool
	Parts                map[string]struct {
		Rows        []object
		Total, Next int
		Page, Fault string
		Data        json.RawMessage
	}
	Unchanged []string
}

type readSaid struct {
	Notice string
	Data   struct {
		Factories []factoryRead
		Others    []string `json:"other_factories"`
		Help      struct {
			Parts, Acts map[string]struct {
				Says, Short string
				Fields      map[string]string
			}
		}
	}
}

func reads(t *testing.T, session *mcp.ClientSession, args object) (got readSaid) {
	t.Helper()
	text, fault := called(t, session, "read", args)
	if err := json.Unmarshal([]byte(text), &got); err != nil || fault {
		t.Fatalf("read %v answers %s", args, text)
	}
	return got
}

var partOf = map[string]string{"stories": "find", "releases": "queues", "machines": "load"}

func lacking(args object, names ...string) object {
	args = maps.Clone(args)
	maps.DeleteFunc(args, func(name string, _ any) bool { return slices.Contains(names, name) })
	return args
}

func viaRead(tool string, args object) object {
	part := partOf[tool]
	if part == "" {
		part = tool
	}
	return object{"factories": []any{args["factory"]}, "parts": object{part: lacking(args, "factory")}, "detailed": true}
}

func viaDo(tool string, args object) object {
	do := object{"factory": args["factory"], "act": tool, "fields": lacking(args, "factory", "key")}
	if key, ok := args["key"]; ok {
		do["key"] = key
	}
	return do
}

func TestOneCallAnswersSeveralPartsOfSeveralFactories(t *testing.T) {
	t.Parallel()
	c := newCounter(t).caller()
	south := joined(t, c.factory.at, "south")
	for i := range 3 {
		south.story(fmt.Sprintf("sto_%d", i+1), fmt.Sprintf("Ode %d", i+1))
	}
	due, err := south.book.Due()
	south.must(err)
	south.must(south.book.Do(due[slices.IndexFunc(due, func(a engine.Action) bool { return a.Item == "sto_2" })], machine, "nut"))
	south.send()
	got := reads(t, c.session, object{"factories": []string{"north", "south", "west"}, "parts": object{
		"stories": object{"where": object{"id": []string{"sto_1", "sto_3", "sto_2"}}, "give": []string{"title"}, "order": []string{"-id"}, "most": 2},
		"runs":    object{},
		"story":   object{"story": "sto_1"},
	}})
	if len(got.Data.Factories) != 3 {
		t.Fatalf("the answer holds %+v", got)
	}
	north, other, none := got.Data.Factories[0], got.Data.Factories[1], got.Data.Factories[2]
	if want := []object{{"id": "sto_3", "title": "Ode 3"}, {"id": "sto_2", "title": "Ode 2"}}; !reflect.DeepEqual(other.Parts["stories"].Rows, want) || other.Parts["stories"].Total != 3 || other.Parts["stories"].Next != 2 {
		t.Errorf("the stories of south are %+v", other.Parts["stories"])
	}
	if runs := other.Parts["runs"].Rows; len(runs) != 1 || runs[0]["item"] != "sto_2" || runs[0]["title"] != nil {
		t.Errorf("what runs in south is %v", runs)
	}
	if rows := north.Parts["stories"].Rows; len(rows) != 1 || rows[0]["title"] != "Ode to rain" || len(north.Parts["runs"].Rows) != 0 {
		t.Errorf("north has %+v", north.Parts)
	}
	if !strings.Contains(string(north.Parts["story"].Data), "Ode to rain") || !strings.Contains(string(other.Parts["story"].Data), "Ode 1") || !strings.HasPrefix(north.Parts["story"].Page, c.server+"/f/north/stories/sto_1") {
		t.Errorf("the story of north is %s of %s", north.Parts["story"].Data, north.Parts["story"].Page)
	}
	if none.Fault != "There is no such factory." || len(none.Parts) != 0 {
		t.Errorf("a factory that is not there is %+v", none)
	}
	if alone := c.refused("read", object{"factories": []string{"west"}, "parts": object{"runs": object{}}}); alone != none.Fault {
		t.Errorf("a factory that is not there is alone %q", alone)
	}
	if all := reads(t, c.session, object{"parts": object{"runs": object{}}}).Data.Factories; len(all) != 2 || all[0].Factory != "north" || all[1].Factory != "south" {
		t.Errorf("without names the answer is of %+v", all)
	}
}

func TestReadGivesWhatEachReadingToolGives(t *testing.T) {
	t.Parallel()
	c := newCaller(t)
	_, sent := c.does("start", object{"factory": "north", "key": "k", "queue": "monday"})
	calls := maps.Clone(callsOf)
	calls["act"] = object{"factory": "north", "act": sent["act"]}
	for tool, args := range calls {
		text, _ := called(t, c.session, tool, args)
		var old struct {
			Page string
			Data json.RawMessage
		}
		if err := json.Unmarshal([]byte(text), &old); err != nil {
			t.Fatalf("%s: %s", tool, text)
		}
		if tool == "factories" {
			text, _ := called(t, c.session, "read", nil)
			if !strings.HasSuffix(text, `"page":"`+old.Page+`","data":`+string(old.Data)+"}\n") {
				t.Errorf("read alone answers %s, and the tool factories %s", text, old.Data)
			}
			continue
		}
		for name, part := range reads(t, c.session, viaRead(tool, args)).Data.Factories[0].Parts {
			if string(part.Data) != string(old.Data) || part.Page != old.Page {
				t.Errorf("the part %s is of %s\n%s\nand the tool %s of %s\n%s", name, part.Page, part.Data, tool, old.Page, old.Data)
			}
		}
	}
}

func TestAnAIClientReadsHowTheServicesDoAsTheCallSaysIt(t *testing.T) {
	t.Parallel()
	c := newClub(t, cloudtest.New(t))
	c.hubTells()
	asks := object{"factories": []string{"north"}, "parts": object{"services": object{}}}
	server := c.StartServer(cloudtest.Ann, aHub(t, func(w http.ResponseWriter, _ *http.Request) { saysHealth(w, cloud.HubName) })).URL
	part := reads(t, connected(t, c.Stage, server, c.SignIn(server, cloudtest.Ann)), asks).Data.Factories[0].Parts["services"]
	var got cloud.Services
	if err := json.Unmarshal(part.Data, &got); err != nil {
		t.Fatalf("%v: %+v", err, part)
	}
	_, want := asksServices(t, server, "north", c.at.Token)
	if got.Hub.MS == nil || want.Hub.MS == nil {
		t.Fatalf("the hub is given as %+v and by the call as %+v", got.Hub, want.Hub)
	}
	if got.Hub.MS = want.Hub.MS; !reflect.DeepEqual(got, want) || len(got.Copies) != 1 || part.Page != "" {
		t.Errorf("read gives\n%+v of the page %q\nand the call\n%+v", got, part.Page, want)
	}
	text, fault := called(t, connected(t, c.Stage, c.server, c.member("bob", "follower")), "read", asks)
	if !fault || text != "There is no such factory." {
		t.Errorf("who only follows is answered %s", text)
	}
}

func TestWhoeverOnlyFollowsReadsTheirOwnStoriesAndNoOtherPart(t *testing.T) {
	t.Parallel()
	c := newClub(t, cloudtest.New(t))
	var role string
	for name := range ranks {
		if has(name, "follow") && !has(name, "see") {
			role = name
		}
	}
	bob := c.member("bob", role)
	set, err := engine.Load("../pages/testdata/factory")
	c.north.must(err)
	ranked(set)
	set.People["bob"] = []string{"asker"}
	_, err = c.north.book.Apply(set, patron)
	c.north.must(err)
	delete(set.People, "bob")
	c.north.must(c.north.book.Create("sto_2", engine.Created{Title: "A wish of bob", Revision: engine.Revision{ID: "rev"}}, engine.Actor{Name: "bob", Kind: ledger.KindPerson, Roles: []string{"asker"}}))
	_, err = c.north.book.Apply(set, patron)
	c.north.must(err)
	c.north.send()
	session := connected(t, c.Stage, c.server, bob)
	got := reads(t, session, object{"parts": object{"stories": object{}, "events": object{}, "runs": object{}}}).Data.Factories[0]
	if rows := got.Parts["stories"].Rows; len(rows) != 1 || rows[0]["id"] != "sto_2" || rows[0]["title"] != "A wish of bob" || rows[0]["raised"] == nil || rows[0]["reason"] != nil {
		t.Errorf("bob reads the stories %v", rows)
	}
	for _, part := range []string{"events", "runs"} {
		if p := got.Parts[part]; p.Rows != nil || !strings.Contains(p.Fault, "This needs the right see") {
			t.Errorf("bob reads the part %s: %+v", part, p)
		}
	}
	if strings.Contains(string(got.Last), `"hash"`) || !strings.Contains(string(got.Last), `"event":0`) {
		t.Errorf("bob is told how far the ledger goes: %s", got.Last)
	}
	for _, asks := range []object{{"give": []string{"branch"}}, {"where": object{"step": "idea", "tags": "x"}}, {"order": []string{"reason"}}} {
		if text, fault := called(t, session, "read", object{"parts": object{"stories": asks}}); !fault || !strings.Contains(text, "there is id, title, step, raised, since, ended, process") {
			t.Errorf("bob asks for %v and is told %s", asks, text)
		}
	}
	again := reads(t, session, object{"parts": object{"stories": object{}}, "after": object{"north": got.Last}}).Data.Factories[0]
	if len(again.Parts) != 0 || !slices.Equal(again.Unchanged, []string{"stories"}) {
		t.Errorf("with no change bob is told %+v", again)
	}
}

type ended struct {
	text  string
	fault bool
}

func (e ended) one(t *testing.T) factoryRead {
	t.Helper()
	var got readSaid
	if err := json.Unmarshal([]byte(e.text), &got); err != nil || e.fault || len(got.Data.Factories) != 1 {
		t.Fatalf("the wait ends with %s", e.text)
	}
	return got.Data.Factories[0]
}

func (c *caller) waits(args object) <-chan ended {
	c.t.Helper()
	done := make(chan ended, 1)
	go func() {
		r, err := c.session.CallTool(c.t.Context(), &mcp.CallToolParams{Name: "read", Arguments: args})
		if err != nil {
			done <- ended{err.Error(), true}
			return
		}
		done <- ended{r.Content[0].(*mcp.TextContent).Text, r.IsError}
	}()
	return done
}

func (c *caller) early(waits <-chan ended) ended {
	c.t.Helper()
	select {
	case e := <-waits:
		return e
	case <-time.After(40 * time.Second):
		c.t.Fatal("the wait goes on until its time is up")
		return ended{}
	}
}

func (c *caller) one(args object) factoryRead {
	c.t.Helper()
	return reads(c.t, c.session, args).Data.Factories[0]
}

func (c *caller) begins(item string) {
	c.t.Helper()
	due, err := c.factory.book.Due()
	c.factory.must(err)
	c.factory.must(c.factory.book.Do(due[slices.IndexFunc(due, func(a engine.Action) bool { return a.Item == item && a.Kind != engine.KindWait })], machine, "nut"))
	c.factory.send()
}

func TestAWaitEndsWhenWhatWasAskedForChangesAndNotForAnotherChange(t *testing.T) {
	t.Parallel()
	c := newCounter(t).caller()
	c.factory.story("sto_2", "Sonnet")
	c.factory.send()
	parts := object{"stories": object{"where": object{"id": "sto_1"}, "give": []string{"title"}}, "runs": object{"where": object{"item": "sto_1"}}}
	first := c.one(object{"factories": []string{"north"}, "parts": parts})
	waits := c.waits(object{"factories": []string{"north"}, "parts": parts, "after": object{"north": first.Last}, "wait": "50s"})
	c.begins("sto_2")
	seen := first.Last
	for end := time.Now().Add(30 * time.Second); string(seen) == string(first.Last) && time.Now().Before(end); time.Sleep(100 * time.Millisecond) {
		seen = c.one(object{"factories": []string{"north"}, "parts": object{"events": object{"most": 1}}}).Last
	}
	select {
	case a := <-waits:
		t.Fatalf("a change of another story ends the wait: %s", a.text)
	case <-time.After(8 * time.Second):
	}
	if still := c.one(object{"factories": []string{"north"}, "parts": parts}); len(still.Parts["runs"].Rows) != 0 {
		t.Fatalf("before the change the answer holds %+v", still)
	}
	c.begins("sto_1")
	if now := c.one(object{"factories": []string{"north"}, "parts": parts}); len(now.Parts["runs"].Rows) != 1 {
		t.Errorf("right after the change the answer holds %+v", now)
	}
	a := c.early(waits)
	got := a.one(t)
	if rows := got.Parts["runs"].Rows; len(rows) != 1 || rows[0]["item"] != "sto_1" || !slices.Equal(got.Unchanged, []string{"stories"}) {
		t.Errorf("the wait ends with %+v", got)
	}
}

func TestAWaitWithNoChangeEndsInTimeAndTheNextOneMissesNothing(t *testing.T) {
	t.Parallel()
	c := newCounter(t).caller()
	parts := object{"stories": object{}, "events": object{}, "story": object{"story": "sto_1"}}
	waits := c.waits(object{"parts": parts, "wait": "5s"})
	select {
	case a := <-waits:
		t.Fatalf("a wait of 5s ends at once with %s", a.text)
	case <-time.After(time.Second):
	}
	a := c.early(waits)
	got := a.one(t)
	c.factory.story("sto_2", "Sonnet")
	c.factory.send()
	next := c.early(c.waits(object{"parts": parts, "after": object{"north": got.Last}, "wait": "50s"}))
	now := next.one(t)
	if rows := now.Parts["stories"].Rows; len(rows) != 2 || len(now.Parts["events"].Rows) != 1 || now.Parts["events"].Rows[0]["item"] != "sto_2" || !slices.Equal(now.Unchanged, []string{"story"}) {
		t.Errorf("the next wait ends with %+v", now)
	}
	var last struct{ Event uint64 }
	if err := json.Unmarshal(got.Last, &last); err != nil {
		t.Fatal(err)
	}
	bare := c.one(object{"parts": parts, "after": object{"north": object{"event": last.Event}}})
	if len(bare.Parts) != 3 || len(bare.Parts["events"].Rows) != 1 {
		t.Errorf("after the number of an event alone the answer is %+v", bare)
	}
	if anew := c.one(object{"parts": parts, "after": object{"north": object{"event": last.Event, "hash": "000000000000"}}}); !anew.Anew || len(anew.Parts) != 3 || len(anew.Parts["events"].Rows) < 3 {
		t.Errorf("after an event of another ledger the answer is %+v", anew)
	}
	if text := c.refused("read", object{"parts": parts, "after": object{"north": object{"event": 1000}}}); !strings.Contains(text, "the last event of north is") {
		t.Errorf("after an event that is not there the answer is %s", text)
	}
	if text := c.refused("read", object{"parts": parts, "wait": "51s"}); !strings.Contains(text, "at most 50s") {
		t.Errorf("a wait that is too long is answered with %s", text)
	}
}

func TestAWaitTellsWhatBecameOfAnAct(t *testing.T) {
	t.Parallel()
	c := newCaller(t)
	move := c.moves()
	at, data := c.does("do", viaDo("move", object{"factory": "north", "key": "k", "story": "sto_1", "for": move["for"], "to": "binned"}))
	parts := object{"act": object{"act": data["act"]}}
	first := c.one(object{"parts": parts})
	if !strings.Contains(string(first.Parts["act"].Data), "waits for the person") {
		t.Fatalf("the act is %s", first.Parts["act"].Data)
	}
	waits := c.waits(object{"parts": parts, "after": object{"north": first.Last}, "wait": "50s"})
	page := c.browser.Open(at)
	c.browser.Post(page, "/f/north/acts/"+data["act"].(string)+"/back", url.Values{"form": {page.Field("form")}})
	a := c.early(waits)
	if got := a.one(t); !strings.Contains(string(got.Parts["act"].Data), "taken back") {
		t.Errorf("the wait ends with %+v", got)
	}
}

func TestAWaitEndsWhenTheServerStopsOrTheClientIsEnded(t *testing.T) {
	t.Parallel()
	for name, end := range map[string]func(t *testing.T, c *caller){
		"the server stops": func(_ *testing.T, c *caller) { c.Stop() },
		"the client is ended": func(t *testing.T, c *caller) {
			list := opened(t, c.browser, c.server+"/clients", "client")
			number := regexp.MustCompile(`name="client" value="(\d+)"`).FindStringSubmatch(list.Body)
			c.browser.Submit(list, "/clients", url.Values{"client": {number[1]}})
			c.factory.story("sto_2", "Sonnet")
			c.factory.send()
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			c := newCounter(t).caller()
			first := c.one(object{"parts": object{"stories": object{}}})
			done := c.waits(object{"parts": object{"stories": object{}}, "after": object{"north": first.Last}, "wait": "50s"})
			select {
			case got := <-done:
				t.Fatalf("the wait ends at once with %s", got.text)
			case <-time.After(2 * time.Second):
			}
			end(t, c)
			got := c.early(done)
			want := map[string]string{"the server stops": `"unchanged":["stories"]`, "the client is ended": "not signed in any more"}[name]
			if !strings.Contains(got.text, want) || strings.Contains(got.text, "Sonnet") {
				t.Errorf("the wait ends with %s", got.text)
			}
		})
	}
}

func TestWhatAPartOrAnActTakesIsAskedForAndAWrongQuestionIsToldIt(t *testing.T) {
	t.Parallel()
	c := newCaller(t)
	list := reads(t, c.session, object{"help": []string{}}).Data.Help
	parts, acts := slices.Sorted(maps.Keys(list.Parts)), slices.Sorted(maps.Keys(list.Acts))
	if len(parts) != 17 || !slices.Equal(acts, slices.Sorted(maps.Keys(changesOf))) {
		t.Fatalf("help names the parts %q and the acts %q", parts, acts)
	}
	for name, says := range list.Parts {
		if says.Says == "" || len(says.Fields) != 0 {
			t.Errorf("the list says of %s %+v", name, says)
		}
	}
	sample := func(name, says string) any {
		switch {
		case name == "story":
			return "sto_1"
		case strings.HasPrefix(says, "a number"):
			return 1
		case strings.HasPrefix(says, "true or false"):
			return false
		case strings.HasPrefix(says, "a list of texts"):
			return []string{}
		}
		return "title"
	}
	help := reads(t, c.session, object{"help": slices.Concat(parts, acts)}).Data.Help
	for name, says := range help.Parts {
		asks := object{}
		for field, kind := range says.Fields {
			if kind == "" || says.Short == "" {
				asks[field] = sample(field, kind)
			}
		}
		if says.Short != "" {
			asks = object{"give": slices.Collect(maps.Keys(says.Fields)), "order": []string{"-id"}, "most": 1}
			if name == "work" {
				asks["where"] = object{"id": "sto_1"}
			}
			for _, field := range strings.Fields(says.Short) {
				if says.Fields[field] == "" {
					t.Errorf("%s gives %s in short, and does not say what it is", name, field)
				}
			}
		}
		text, _ := called(t, c.session, "read", object{"parts": object{name: asks}})
		if strings.Contains(text, "It takes") || strings.Contains(text, "has no \"") {
			t.Errorf("the part %s that was asked for as help says is answered with %s", name, text)
		}
	}
	for name, says := range help.Acts {
		fields := object{}
		for field, kind := range says.Fields {
			fields[field] = sample(field, kind)
		}
		text, _ := called(t, c.session, "do", object{"factory": "north", "act": name, "key": "help " + name, "fields": fields})
		if len(fields) == 0 || strings.Contains(text, "It takes") {
			t.Errorf("the act %s that was sent as help says is answered with %s", name, text)
		}
	}
	for _, wrong := range []struct {
		tool string
		args object
		want []string
	}{
		{"read", object{"part": object{}}, []string{`"part"`, "factories", "parts", "after", "wait", "help"}},
		{"read", object{"parts": object{"storys": object{}}}, append([]string{`"storys"`}, parts...)},
		{"read", object{"parts": object{"issues": object{}}}, append([]string{"in the part actions, with the kind blocker or limit"}, parts...)},
		{"read", object{"parts": object{"stories": object{"give": []string{"titel"}}}}, []string{`"titel"`, "title", "raised_by"}},
		{"read", object{"parts": object{"stories": object{"limit": 3}}}, []string{`"limit"`, "where, give, order, most, skip, from"}},
		{"read", object{"parts": object{"story": object{"id": "sto_1"}}}, []string{`"id"`, "story (text, needed: the ID of the story)"}},
		{"read", object{"parts": object{"story": object{}}}, []string{"needs story"}},
		{"read", object{"parts": object{"runs": object{}}, "after": object{"event": 3}}, []string{`"event"`, `"north":{"event":12}`}},
		{"read", object{"parts": object{"runs": object{}}, "version": 2}, []string{"version 1"}},
		{"read", object{"wait": "5s"}, []string{"need parts", "overview"}},
		{"read", object{"help": []string{"rise"}}, append([]string{`"rise"`, "overview"}, acts...)},
		{"do", object{"factory": "north", "act": "rise"}, append([]string{`"rise"`}, acts...)},
		{"do", object{"act": "raise"}, []string{"needs factory", "the name of the factory"}},
		{"do", object{"factory": "north", "act": "start", "key": "k", "fields": object{"name": "monday"}}, []string{`"name"`, "queue (text, needed: the name of the queue"}},
		{"do", object{"factory": "north", "act": "answer", "key": "k", "fields": object{"story": "sto_1", "for": "3", "answer": "yes"}}, []string{`for of the act answer holds a number, and not "3"`, "reason (text)"}},
		{"do", object{"factory": "north", "act": "start", "fields": object{"queue": "monday"}}, []string{"key"}},
	} {
		text := c.refused(wrong.tool, wrong.args)
		for _, want := range wrong.want {
			if !strings.Contains(text, want) {
				t.Errorf("%s %v is told %s, which does not hold %s", wrong.tool, wrong.args, text, want)
			}
		}
	}
}

func TestAnAIClientReadsBlockersAndLimitsInThePartActions(t *testing.T) {
	t.Parallel()
	c := newCounter(t).caller()
	limit := missing("brush", engine.KindLimit)
	limit.For, limit.Follows, limit.Items = engine.ForNobody, "The work goes on at home", nil
	c.factory.finds(missing("quill", engine.KindBlocker), limit)
	numbers := map[string]uint64{}
	c.factory.book.View(func(_ engine.Applied, state engine.State) {
		for _, trouble := range state.Troubles {
			numbers[trouble.Kind] = trouble.ID
		}
	})
	blocks := object{"id": float64(numbers["blocker"]), "kind": "blocker", "for": "orchestrator", "title": "tool quill: missing", "follows": "No machine can do the work that needs it", "stops": []any{"sto_1"}}
	limits := object{"id": float64(numbers["limit"]), "kind": "limit", "for": "nobody", "title": "tool brush: missing", "follows": "The work goes on at home"}
	reading := func(when, kind string, want ...object) {
		t.Helper()
		asks := object{"parts": object{"actions": object{"give": []string{"id", "kind", "for", "title", "follows", "stops"}, "where": object{"kind": kind}}}}
		rows := reads(t, c.session, asks).Data.Factories[0].Parts["actions"].Rows
		if len(rows) != len(want) || len(want) == 1 && !reflect.DeepEqual(rows[0], want[0]) {
			t.Errorf("%s the actions of the kind %s are %v, and not %v", when, kind, rows, want)
		}
	}
	reading("while both are open", "blocker", blocks)
	reading("while both are open", "limit", limits)
	c.factory.finds(limit)
	reading("once the blocker ended", "blocker")
	reading("once the blocker ended", "limit", limits)
	c.factory.finds()
	reading("once both ended", "limit")
}

func TestOnlyTheTwoToolsAreListedAndTheOldOnesStillAnswerWithTheDateOfTheirEnd(t *testing.T) {
	t.Parallel()
	c := newCaller(t)
	tools, err := c.session.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	only := map[string]bool{}
	for _, tool := range tools.Tools {
		only[tool.Name] = tool.Annotations.ReadOnlyHint
	}
	if want := map[string]bool{"read": true, "do": false}; !maps.Equal(only, want) {
		t.Errorf("the tools that only read or not are %v, and not %v", only, want)
	}
	_, sent := c.does("start", object{"factory": "north", "key": "act", "queue": "monday"})
	calls := maps.Clone(callsOf)
	calls["act"] = object{"factory": "north", "act": sent["act"]}
	for tool, args := range changesOf {
		calls[tool] = maps.Collect(both(args, object{"factory": "north", "key": tool}))
	}
	calls["take_back"] = calls["act"]
	calls["request"]["text"] = "A new ode, please."
	calls["change"]["for"] = c.storyData()["change_for"]
	calls["move"]["for"] = c.storyData()["change_for"]
	for tool, args := range calls {
		text, fault := called(t, c.session, tool, args)
		if fault {
			if tool == "hand_in" || tool == "schedule" {
				continue
			}
			t.Errorf("the old tool %s answers %s", tool, text)
			continue
		}
		var got struct{ Notice string }
		instead := map[bool]string{true: "read", false: "do with the act " + tool}[changesOf[tool] == nil]
		if err := json.Unmarshal([]byte(text), &got); err != nil || !strings.Contains(got.Notice, "The tool "+tool+" goes on until 31 March 2027, and "+instead) {
			t.Errorf("the old tool %s says %q", tool, got.Notice)
		}
	}
}

func (c *caller) storyData() object {
	c.t.Helper()
	_, data := c.does("story", object{"factory": "north", "story": "sto_1"})
	return data
}
