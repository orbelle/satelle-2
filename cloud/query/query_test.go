package query_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/offers/offertest"
	"github.com/orbelle/satelle/v2/cloud/query"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/ledger"
)

var noon = time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)

func story(id, step string, since time.Duration, tags ...string) *engine.Item {
	return &engine.Item{ID: id, Title: "Title of " + id, Workflow: "way", Version: "v", Step: step, Tags: tags, Entered: noon.Add(-since)}
}

func facts(items ...*engine.Item) *query.Facts {
	steps := map[string]engine.Step{"open": {}, "shut": {Park: true}}
	f := &query.Facts{Event: 40, Hash: "sha256:40", At: noon,
		Applied: engine.Applied{Current: "v", Sets: map[string]*engine.Set{"v": {Workflows: map[string]engine.Workflow{"way": {Steps: steps}}}}},
		State:   engine.State{Items: map[string]*engine.Item{}},
		Reads:   func(string) error { return nil },
		Worker:  func(string) string { return "desk" },
		Due:     func() ([]engine.Action, error) { return nil, nil },
	}
	for _, it := range items {
		f.State.Items[it.ID], f.State.Order = it, append(f.State.Order, it.ID)
	}
	var events []ledger.Event
	tags := map[int]string{2: `,"MachineTags":["machine:container","a"]`, 4: `,"MachineTags":["machine:container"]`}
	for i := range 6 {
		subject := []string{"sto_a", "sto_b"}[i%2]
		events = append(events, ledger.Event{Sequence: uint64(i + 1), At: noon.Add(time.Duration(i-6) * time.Hour).Format(time.RFC3339Nano), Operation: "engine.moved", Subject: subject, Evidence: fmt.Sprintf(`{"Reason":"reason %d"%s}`, i+1, tags[i])})
	}
	f.Events = func(span ledger.Span, each func(ledger.Event) bool) error {
		all := slices.Clone(events)
		if span.Newest {
			slices.Reverse(all)
		}
		for _, e := range all {
			if (span.Subject == "" || e.Subject == span.Subject) && span.From <= e.Sequence && e.Sequence <= span.To && !each(e) {
				break
			}
		}
		return nil
	}
	return f
}

func reads(t *testing.T, parts string) *query.Question {
	t.Helper()
	q, err := query.Read([]byte(`{"version":1,"parts":{` + parts + `}}`))
	if err != nil {
		t.Fatalf("%s: %v", parts, err)
	}
	return q
}

func wholly(tells *query.Telling, f *query.Facts) (line query.Line, err error) {
	var out bytes.Buffer
	if err := tells.Whole(f, false, &out); err != nil {
		return line, err
	}
	return line, json.Unmarshal(out.Bytes(), &line)
}

func TestAQuestionChoosesRowsFieldsOrderAndNumber(t *testing.T) {
	t.Parallel()
	held, ended := story("sto_d", "open", 4*time.Hour, "x"), story("sto_e", "shut", 5*time.Hour)
	held.Paused = &engine.Pause{Reason: "no money"}
	ended.Ended = true
	f := facts(story("sto_a", "open", time.Hour, "x", "y"), story("sto_b", "shut", 2*time.Hour, "y"), story("sto_c", "shut", 3*time.Hour), held, ended)
	said := offertest.Of(`{"tags":["machine:container","a"]}`)
	f.Hosts = []cloud.Host{{ID: 7, Machine: "desk", Serves: true, Offer: said}, {ID: 2, Machine: "attic", Serves: true, Offer: offertest.Of(`{"items":2}`)}, {ID: 5, Machine: "nut", Gone: true, Offer: said}}
	f.Applied.Running = f.Applied.Running.With([]engine.RunningChange{{Key: engine.RunningTags, Machine: "nut", To: "b,c"}}, "ann", noon, "")
	for _, c := range []struct{ part, asks, want string }{
		{"stories", `{"give":[]}`, `[{"id":"sto_a"},{"id":"sto_b"},{"id":"sto_c"},{"id":"sto_d"},{"id":"sto_e"}]`},
		{"stories", `{"where":{"parked":true},"give":["step","ended"]}`, `[{"id":"sto_b","step":"shut","ended":false},{"id":"sto_c","step":"shut","ended":false}]`},
		{"stories", `{"where":{"step":["open","none"],"tags":["y","z"]},"give":["tags"]}`, `[{"id":"sto_a","tags":["x","y"]}]`},
		{"stories", `{"where":{"on_hold":true},"give":["reason"]}`, `[{"id":"sto_d","reason":"no money"}]`},
		{"stories", `{"where":{"id":[]},"give":[]}`, `[]`},
		{"stories", `{"where":{"since":{"older":"3h"}},"give":[],"order":["-id"]}`, `[{"id":"sto_e"},{"id":"sto_d"},{"id":"sto_c"}]`},
		{"stories", `{"where":{"since":{"newer":"3h"}},"give":["since"]}`, `[{"id":"sto_a","since":"2026-12-24T11:00:00Z"},{"id":"sto_b","since":"2026-12-24T10:00:00Z"}]`},
		{"stories", `{"where":{"since":{"min":"2026-12-24T08:00:00Z","max":"2026-12-24T09:00:00Z"}},"give":[]}`, `[{"id":"sto_c"},{"id":"sto_d"}]`},
		{"stories", `{"give":[],"order":["step","-since"],"most":3}`, `[{"id":"sto_a"},{"id":"sto_d"},{"id":"sto_b"}]`},
		{"machines", `{"where":{"id":{"min":3}},"give":["name"],"order":["id"]}`, `[{"id":5,"name":"nut"},{"id":7,"name":"desk"}]`},
		{"machines", `{"give":["tags"],"order":["id"]}`, `[{"id":2,"tags":[]},{"id":5,"tags":["b","c"]},{"id":7,"tags":["machine:container","a"]}]`},
		{"machines", `{"where":{"tags":"machine:container"},"give":[]}`, `[{"id":7}]`},
		{"machines", `{"where":{"tags":["c","none"]},"give":[]}`, `[{"id":5}]`},
		{"events", `{"where":{"machine_tags":"machine:container"},"give":["machine_tags"]}`, `[{"id":3,"machine_tags":["machine:container","a"]},{"id":5,"machine_tags":["machine:container"]}]`},
		{"events", `{"where":{"id":[1]},"give":["machine_tags"]}`, `[{"id":1,"machine_tags":[]}]`},
		{"events", `{"give":["reason"],"order":["-id"],"most":2}`, `[{"id":6,"reason":"reason 6"},{"id":5,"reason":"reason 5"}]`},
		{"events", `{"where":{"item":"sto_b"},"give":["did"],"most":2}`, `[{"id":2,"did":"moved"},{"id":4,"did":"moved"}]`},
		{"events", `{"where":{"at":{"newer":"2h"}},"give":[]}`, `[{"id":6}]`},
	} {
		line, err := wholly(reads(t, fmt.Sprintf("%q:%s", c.part, c.asks)).Tell(), f)
		if err != nil {
			t.Fatalf("%s %s: %v", c.part, c.asks, err)
		}
		rows, err := json.Marshal(line.Parts[c.part].Rows)
		if err != nil || string(rows) != c.want || !line.Parts[c.part].Whole || line.Last.Event != 40 {
			t.Errorf("%s %s gets\n%s\nand not\n%s", c.part, c.asks, rows, c.want)
		}
	}
}

func TestWhatAParkedStepAsksOfThePersonIsAmongTheActionsWithItsAnswers(t *testing.T) {
	t.Parallel()
	asked := story("sto_b", "asked", 2*time.Hour)
	asked.EnteredBy, asked.Last = 12, engine.Action{Reason: "Shall it be printed?", By: "ann"}
	f := facts(story("sto_a", "shut", time.Hour), asked)
	f.Applied.Sets["v"].Workflows["way"].Steps["asked"] = engine.Step{Park: true, For: engine.ForPerson, Answers: []engine.StepAnswer{{Title: "Yes", Follows: "It is printed.", To: "open"}}}
	line, err := wholly(reads(t, `"actions":{"give":["item","title","step","kind","for","options"]}`).Tell(), f)
	if err != nil {
		t.Fatal(err)
	}
	const want = `[{"id":12,"item":"sto_b","title":"Shall it be printed?","step":"asked","kind":"decide","for":"person","options":[{"title":"Yes","follows":"It is printed.","recommended":false}]}]`
	if rows, err := json.Marshal(line.Parts["actions"].Rows); err != nil || string(rows) != want {
		t.Errorf("the actions are\n%s\nand not\n%s", rows, want)
	}
}

func TestARowIsToldAtTheMomentItBecomesOldEnoughAndNotTwice(t *testing.T) {
	t.Parallel()
	f := facts(story("sto_a", "shut", time.Hour), story("sto_b", "shut", 0), story("sto_c", "open", 90*time.Minute))
	tells := reads(t, `"stories":{"where":{"step":"shut","since":{"older":"2h","newer":"4h"}},"give":[]}`).Tell()
	line, err := wholly(tells, f)
	if err != nil || len(line.Parts["stories"].Rows) != 0 {
		t.Fatalf("a story of an hour is told as one of two: %+v, %v", line, err)
	}
	var said []string
	for turn := tells.Turn(); !turn.IsZero(); turn = tells.Turn() {
		f.At = turn
		line, changed, err := tells.Changes(f)
		if err != nil {
			t.Fatal(err)
		}
		if !changed || !line.Last.At.Equal(turn) {
			t.Fatalf("at %s nothing is told: %+v", turn, line)
		}
		for _, row := range line.Parts["stories"].Rows {
			said = append(said, fmt.Sprintf("%s %s", turn.Format("15:04"), row))
		}
		for _, id := range line.Parts["stories"].Gone {
			said = append(said, fmt.Sprintf("%s without %s", turn.Format("15:04"), id))
		}
		if _, again, err := tells.Changes(f); err != nil || again {
			t.Errorf("at %s the same is told twice: %v", turn, err)
		}
	}
	if want := []string{`13:00 {"id":"sto_a"}`, `14:00 {"id":"sto_b"}`, `15:00 without sto_a`, `16:00 without sto_b`}; !slices.Equal(said, want) {
		t.Errorf("it tells %q, and not %q", said, want)
	}
}

func TestAnUnknownPartOrFieldIsRefusedWithTheNamesThatThereAre(t *testing.T) {
	t.Parallel()
	text, err := query.Parts()
	if err != nil {
		t.Fatal(err)
	}
	var list query.PartList
	if err := json.Unmarshal(text, &list); err != nil || len(list.Parts) != 8 || list.Version != 1 {
		t.Fatalf("the parts are not eight of version 1: %v\n%s", err, text)
	}
	var parts []string
	for _, p := range list.Parts {
		parts = append(parts, p.Name)
		var fields []string
		for _, f := range p.Fields {
			fields = append(fields, f.Name)
			if f.Says == "" || f.Kind == "" {
				t.Errorf("nothing is said of %s of %s", f.Name, p.Name)
			}
		}
		given, _ := json.Marshal(fields)
		where := ""
		if p.Name == "work" {
			where = `"where":{"id":"sto_1"},`
		}
		reads(t, fmt.Sprintf(`%q:{%s"give":%s,"order":["-id"]}`, p.Name, where, given))
		for _, asks := range []string{`{"where":{"wrong":1}}`, `{"give":["id","wrong"]}`, `{"order":["-wrong"]}`} {
			_, err := query.Read([]byte(fmt.Sprintf(`{"version":1,"parts":{%q:%s}}`, p.Name, asks)))
			if err == nil || !strings.Contains(err.Error(), `"wrong"`) || !strings.Contains(err.Error(), p.Name) || !strings.HasSuffix(err.Error(), strings.Join(fields, ", ")) {
				t.Errorf("%s of %s is refused with %v, and the fields are %v", asks, p.Name, err, fields)
			}
		}
	}
	for _, c := range []struct{ asks, want string }{
		{`"wrong":{}`, `"wrong": there is ` + strings.Join(parts, ", ")},
		{`"issues":{}`, "is in the part actions, with the kind blocker or limit: there is " + strings.Join(parts, ", ")},
		{``, "the parts are " + strings.Join(parts, ", ")},
		{`"stories":{"which":{}}`, `"which": there is where, give, order, most`},
		{`"stories":{"where":{"parked":"yes"}}`, "parked is chosen by true or false"},
		{`"stories":{"where":{"title":{"min":"a"}}}`, "title is chosen by one value or a list of them, each text"},
		{`"stories":{"where":{"since":{"after":"2h"}}}`, `"after": there is min, max, older, newer`},
		{`"stories":{"where":{"since":{"older":"long"}}}`, "is not a length of time such as 90s"},
		{`"stories":{"where":{"since":{}}}`, "names none of min, max, older, newer"},
		{`"stories":{"order":["tags"]}`, "tags holds a list of texts"},
		{`"actions":{"where":{"options":"a"}}`, "options holds a list or an object"},
		{`"stories":{"most":0}`, "most of stories is not a number of 1 or more"},
		{`"events":{"where":{"at":{"older":"2h"}}}`, "at takes no older"},
		{`"work":{"where":{"text":"dry"}}`, "work needs where on id"},
	} {
		if _, err := query.Read([]byte(`{"version":1,"parts":{` + c.asks + `}}`)); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s is refused with %v, and not with %q", c.asks, err, c.want)
		}
	}
}

func TestGiveTakesSingleFieldsOfTheEvidence(t *testing.T) {
	t.Parallel()
	f := facts()
	f.Events = func(_ ledger.Span, each func(ledger.Event) bool) error {
		for i, evidence := range []string{`{"Gate":"dry","Count":12345678901234567890,"None":null,"Revision":{"ID":"a<b","Base":"c","Files":[{"To":"d"}]}}`, `{"Revision":"e"}`, ``} {
			each(ledger.Event{Sequence: uint64(i + 1), Evidence: evidence})
		}
		return nil
	}
	const whole = `[{"id":1,"evidence":{"Gate":"dry","Count":12345678901234567890,"None":null,"Revision":{"ID":"a<b","Base":"c","Files":[{"To":"d"}]}}},{"id":2,"evidence":{"Revision":"e"}},{"id":3,"evidence":null}]`
	for give, want := range map[string]string{
		`"evidence.Gate"`:     `[{"id":1,"evidence":{"Gate":"dry"}},{"id":2,"evidence":{}},{"id":3,"evidence":{}}]`,
		`"evidence.Revision"`: `[{"id":1,"evidence":{"Revision":{"ID":"a<b","Base":"c","Files":[{"To":"d"}]}}},{"id":2,"evidence":{"Revision":"e"}},{"id":3,"evidence":{}}]`,
		`"evidence.Revision.ID","evidence.Count","evidence.None","evidence.Revision.Base"`: `[{"id":1,"evidence":{"Count":12345678901234567890,"None":null,"Revision":{"Base":"c","ID":"a<b"}}},{"id":2,"evidence":{}},{"id":3,"evidence":{}}]`,
		`"evidence.Revision.ID","evidence.Revision"`:                                       `[{"id":1,"evidence":{"Revision":{"ID":"a<b","Base":"c","Files":[{"To":"d"}]}}},{"id":2,"evidence":{"Revision":"e"}},{"id":3,"evidence":{}}]`,
		`"evidence"`:                 whole,
		`"evidence.Gate","evidence"`: whole,
		`"evidence","evidence.Gate"`: whole,
	} {
		line, err := wholly(reads(t, `"events":{"give":[`+give+`]}`).Tell(), f)
		if err != nil {
			t.Fatalf("%s: %v", give, err)
		}
		var rows []string
		for _, row := range line.Parts["events"].Rows {
			rows = append(rows, string(row))
		}
		if got := "[" + strings.Join(rows, ",") + "]"; got != want {
			t.Errorf("%s gets\n%s\nand not\n%s", give, got, want)
		}
	}
}

func TestASingleFieldOfTheEvidenceIsOfferedAndTakenOnlyForTheLedgerOfThisMachine(t *testing.T) {
	t.Parallel()
	onServer := func(asks string) error {
		_, err := query.ReadAsked([]byte(`{"version":1,"parts":{"events":` + asks + `}}`))
		return err
	}
	ofClient := func(asks string) error {
		_, err := query.ReadShort(map[string]json.RawMessage{"events": json.RawMessage(asks)}, true)
		return err
	}
	here := func(asks string) error {
		_, err := query.Read([]byte(`{"version":1,"parts":{"events":` + asks + `}}`))
		return err
	}
	const asks = `{"give":["evidence","NAME"]}`
	for _, c := range []struct {
		who   string
		reads func(string) error
		names []string
	}{
		{"the server", onServer, []string{"evidence.Gate", "evidence.Revision.ID"}},
		{"an AI client", ofClient, []string{"evidence.Gate", "evidence.Revision.ID"}},
		{"this machine", here, []string{"evidence.", "evidence..ID", "reason.Gate", ".Gate"}},
	} {
		unknown := c.reads(strings.Replace(asks, "NAME", "wrong", 1))
		if unknown == nil {
			t.Fatalf("%s takes a field that is not there", c.who)
		}
		for _, name := range c.names {
			if err := c.reads(strings.Replace(asks, "NAME", name, 1)); err == nil || err.Error() != strings.Replace(unknown.Error(), "wrong", name, 1) {
				t.Errorf("%s refuses %s with %v, and a field that is not there with %v", c.who, name, err, unknown)
			}
		}
	}
	saysOf := func(list query.PartList) string {
		for _, p := range list.Parts {
			for _, f := range p.Fields {
				if p.Name == "events" && f.Name == "evidence" {
					return f.Says
				}
			}
		}
		return ""
	}
	text, err := query.Parts()
	if err != nil {
		t.Fatal(err)
	}
	var list query.PartList
	if err := json.Unmarshal(text, &list); err != nil {
		t.Fatal(err)
	}
	if says := saysOf(list); !strings.Contains(says, "single fields") || !strings.Contains(says, "evidence.Gate") {
		t.Errorf("the parts say of the evidence %q", says)
	}
	if says := saysOf(query.PartsOf("events")); says == "" || strings.Contains(says, "evidence.Gate") {
		t.Errorf("an AI client is told of the evidence %q", says)
	}
}

func TestAPartForMachinesIsReadForAMachineAloneAndOfferedToNobodyElse(t *testing.T) {
	t.Parallel()
	names := query.Names()
	if len(names) != 8 {
		t.Errorf("everybody is offered %v", names)
	}
	for part, asks := range map[string]string{"item": `{"where":{"id":"sto_1"}}`, "applied": `{}`, "workflows": `{"where":{"id":"v"}}`, "items": `{}`, "status": `{}`, "record": `{"where":{"id":3}}`} {
		question := []byte(fmt.Sprintf(`{"version":1,"parts":{%q:%s}}`, part, asks))
		if _, err := query.ReadAsked(question); err != nil {
			t.Errorf("a machine is refused %s: %v", part, err)
		}
		if _, err := query.Read(question); err == nil || !strings.Contains(err.Error(), fmt.Sprintf("%q: there is %s", part, strings.Join(names, ", "))) {
			t.Errorf("%s for another than a machine is refused with %v", part, err)
		}
		if slices.Contains(names, part) || len(query.PartsOf(part).Parts) != 0 {
			t.Errorf("%s is offered to everybody", part)
		}
	}
	for _, part := range []string{"item", "workflows", "record"} {
		if _, err := query.ReadAsked([]byte(fmt.Sprintf(`{"version":1,"parts":{%q:{}}}`, part))); err == nil || !strings.Contains(err.Error(), part+" needs where on id") {
			t.Errorf("%s without an ID is refused with %v", part, err)
		}
	}
}

func TestAFieldThatHoldsMoreThanOneValueOrIsMadeForTheAnswerChoosesAndOrdersNoRow(t *testing.T) {
	t.Parallel()
	asks := func(choice string) error {
		_, err := query.ReadAsked([]byte(`{"version":1,"parts":{"items":` + choice + `}}`))
		return err
	}
	for field, holds := range map[string]string{"branch": "a list or an object", "trial": "a list or an object", "stories": "a list or an object", "became": "a text made for the answer"} {
		if err := asks(fmt.Sprintf(`{"where":{%q:"a"}}`, field)); err == nil || !strings.Contains(err.Error(), field+" holds "+holds+", and no row is chosen by that") {
			t.Errorf("where on %s is refused with %v", field, err)
		}
		if err := asks(fmt.Sprintf(`{"order":["-%s"]}`, field)); err == nil || !strings.Contains(err.Error(), field+" holds "+holds+", and nothing is put in order by that") {
			t.Errorf("order of %s is refused with %v", field, err)
		}
	}
	if err := asks(`{"where":{"new_messages":{"min":1},"commit":"c0ffee"},"order":["-new_messages","commit"]}`); err != nil {
		t.Errorf("the number of new messages and the commit are refused: %v", err)
	}
}

func TestAQuestionOfAnotherVersionIsRefusedWithTheOneThatIsKnown(t *testing.T) {
	t.Parallel()
	for asks, want := range map[string]string{
		`{"version":2,"parts":{"stories":{}},"new":1}`: "answers questions of version 1, and this one has version 2",
		`{"parts":{"stories":{}}}`:                     "gives no version as a number: this program answers version 1",
		`{"version":"1","parts":{"stories":{}}}`:       "gives no version as a number: this program answers version 1",
		`stories`:                                      "is not one JSON object",
		`{"version":1,"parts":{"stories":{}}} {}`:      "something follows it",
	} {
		if _, err := query.Read([]byte(asks)); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s is refused with %v, and not with %q", asks, err, want)
		}
	}
}

func TestAShortAnswerIsCutAndSaysHowToGetTheRest(t *testing.T) {
	t.Parallel()
	var items []*engine.Item
	long := strings.Repeat("ä€ dry. ", 1000)
	for i := range 45 {
		it := story(fmt.Sprintf("sto_%02d", i), "open", time.Hour)
		it.Last = engine.Action{Reason: long}
		items = append(items, it)
	}
	f := facts(items...)
	shows := func(asks string, detailed bool) (query.Shown, int) {
		t.Helper()
		q, err := query.ReadShort(map[string]json.RawMessage{"stories": json.RawMessage(asks)}, detailed)
		if err != nil {
			t.Fatalf("%s: %v", asks, err)
		}
		look, err := q.Look(f, 0)
		if err != nil {
			t.Fatal(err)
		}
		given, err := look.Show([]string{"stories"}, query.Room(detailed))
		if err != nil {
			t.Fatal(err)
		}
		text, err := json.Marshal(given["stories"].Rows)
		if err != nil {
			t.Fatal(err)
		}
		return given["stories"], len(text)
	}
	type said struct {
		ID, Title, Step, Reason, Branch string
		Cut                             map[string]int
	}
	rowOf := func(row json.RawMessage) (s said) {
		t.Helper()
		if err := json.Unmarshal(row, &s); err != nil {
			t.Fatalf("%v: %s", err, row)
		}
		return s
	}
	for _, c := range []struct {
		detailed         bool
		text, room, most int
	}{{false, 300, 8 << 10, 20}, {true, 6000, 32 << 10, 50}} {
		var ids []string
		for skip, turns := 0, 0; ; turns++ {
			s, size := shows(fmt.Sprintf(`{"skip":%d}`, skip), c.detailed)
			if *s.Total != 45 || size > c.room+c.most+2 || len(s.Rows) > c.most || turns > 45 {
				t.Fatalf("detailed %t: from %d there are %d rows of %d bytes and %d in all", c.detailed, skip, len(s.Rows), size, *s.Total)
			}
			for _, row := range s.Rows {
				r := rowOf(row)
				if len(r.Reason) > c.text || len(r.Reason) < c.text-3 || r.Cut["reason"] != len(r.Reason) || r.Title == "" || strings.Contains(string(row), `"workflow"`) != c.detailed {
					t.Fatalf("detailed %t: a row is %s", c.detailed, row)
				}
				ids = append(ids, r.ID)
			}
			if skip = s.Next; skip == 0 {
				break
			}
		}
		if len(ids) != 45 || !slices.IsSorted(ids) || len(slices.Compact(slices.Clone(ids))) != 45 {
			t.Errorf("detailed %t: page after page gives %q", c.detailed, ids)
		}
	}
	var whole string
	for from, turns := 0, 0; turns < 100; turns++ {
		s, _ := shows(fmt.Sprintf(`{"where":{"id":"sto_07"},"give":["reason"],"from":%d}`, from), false)
		r := rowOf(s.Rows[0])
		whole += r.Reason
		if from = r.Cut["reason"]; from == 0 {
			break
		}
	}
	if whole != long {
		t.Errorf("piece after piece gives %d bytes of %d", len(whole), len(long))
	}
	if s, _ := shows(`{"most":2,"give":["id"]}`, false); len(s.Rows) != 2 || s.Next != 2 {
		t.Errorf("two rows are %s, and the next is %d", s.Rows, s.Next)
	}
	if _, err := query.ReadShort(map[string]json.RawMessage{"stories": json.RawMessage(`{"most":201}`)}, false); err == nil || !strings.Contains(err.Error(), "at most 200") {
		t.Errorf("201 rows are refused with %v", err)
	}
	deep := story("sto_deep", "open", time.Hour)
	deep.Text = strings.Repeat(long, 300)
	for i := range 9 {
		deep.Revision.Files = append(deep.Revision.Files, engine.FileChange{To: fmt.Sprintf("ode_%d", i), Patch: strings.Repeat("x", 600<<10)})
	}
	for i := range 700 {
		items = append(items, story(fmt.Sprintf("sto_more_%03d", i), "open", time.Hour))
	}
	of := facts(append(items, deep)...)
	of.Item = func(id string) (engine.Item, bool, error) { return *deep, id == deep.ID, nil }
	answers := func(asks string) map[string]query.Shown {
		t.Helper()
		q, err := query.ReadAsked([]byte(`{"version":1,"parts":{` + asks + `}}`))
		if err != nil {
			t.Fatal(err)
		}
		r, err := query.Begin("trial", nil, 3, "sha256:0f", nil)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := r.Answers(q, of, q.Room()); err != nil {
			t.Fatal(err)
		}
		given := map[string]query.Shown{}
		size := 0
		for part, text := range r.Parts {
			var s query.Shown
			if err := json.Unmarshal(text, &s); err != nil {
				t.Fatal(err)
			}
			given[part], size = s, size+len(text)
		}
		if size > 4<<20+1<<10 {
			t.Errorf("a machine gets %d bytes for %s", size, asks)
		}
		return given
	}
	if s := answers(`"stories":{"give":["id"]}`)["stories"]; len(s.Rows) != 500 || s.Next != 500 || *s.Total != 746 {
		t.Errorf("a machine gets %d of %d rows, and the next is %d", len(s.Rows), *s.Total, s.Next)
	}
	texts := map[string]string{}
	for _, name := range []string{"text", "files"} {
		for from, turns := 0, 0; turns < 40; turns++ {
			s := answers(fmt.Sprintf(`"work":{"where":{"id":"sto_deep"},"give":[%q],"from":%d}`, name, from))["work"]
			var r struct {
				Text, Files string
				Cut         map[string]int
			}
			if err := json.Unmarshal(s.Rows[0], &r); err != nil {
				t.Fatal(err)
			}
			texts[name] += r.Text + r.Files
			if from = r.Cut[name]; from == 0 {
				break
			}
		}
	}
	var files []engine.FileChange
	if err := json.Unmarshal([]byte(texts["files"]), &files); err != nil || !slices.Equal(files, deep.Revision.Files) || texts["text"] != deep.Text {
		t.Errorf("piece after piece gives a machine %d bytes of the text and %d files: %v", len(texts["text"]), len(files), err)
	}
	if s := answers(`"work":{"where":{"id":"sto_deep"}},"stories":{}`); len(s["work"].Rows) != 1 || !strings.Contains(string(s["work"].Rows[0]), `"cut":{"files":`) {
		t.Errorf("a long revision comes in %d rows, and does not say where it is cut", len(s["work"].Rows))
	}
	if _, err := query.ReadAsked([]byte(`{"version":1,"parts":{"stories":{"most":501}}}`)); err == nil || !strings.Contains(err.Error(), "at most 500") {
		t.Errorf("501 rows for a machine are refused with %v", err)
	}
	state, err := engine.WriteItem(*deep)
	if err != nil {
		t.Fatal(err)
	}
	of.Of = func(string, []any) ([]query.Values, error) {
		return []query.Values{{"id": deep.ID, "state": json.RawMessage(state)}}, nil
	}
	of.Find = func(asked query.Asked) (query.Found, error) {
		return query.Found{Total: 746, Rows: slices.Repeat([]any{query.Values{"id": "sto_07", "became": long}}, min(asked.Most, 746-asked.Skip))}, nil
	}
	joined := ""
	for from, turns := 0, 0; turns < 40; turns++ {
		s := answers(fmt.Sprintf(`"item":{"where":{"id":"sto_deep"},"from":%d}`, from))["item"]
		var r struct {
			State json.RawMessage
			Cut   map[string]int
		}
		if err := json.Unmarshal(s.Rows[0], &r); err != nil {
			t.Fatal(err)
		}
		var piece string
		if err := json.Unmarshal(r.State, &piece); err != nil {
			t.Fatalf("a piece of a long state is no text: %.80s", r.State)
		}
		joined += piece
		if from = r.Cut["state"]; from == 0 {
			break
		}
	}
	if got, err := engine.ReadItem([]byte(joined)); err != nil || got.Text != deep.Text || !slices.Equal(got.Revision.Files, deep.Revision.Files) {
		t.Errorf("piece after piece gives a machine %d bytes of a state of %d: %v", len(joined), len(state), err)
	}
	if s := answers(`"items":{"give":["id","became"]}`)["items"]; len(s.Rows) == 0 || len(s.Rows) >= 746 || s.Next != len(s.Rows) || *s.Total != 746 {
		t.Errorf("a machine gets %d of %d items, and the next is %d", len(s.Rows), *s.Total, s.Next)
	}
	line, err := wholly(reads(t, `"stories":{"where":{"id":"sto_07"}}`).Tell(), f)
	if err != nil || !strings.Contains(string(line.Parts["stories"].Rows[0]), long) {
		t.Errorf("the whole answer of the command line is cut: %v", err)
	}
}

func TestAQuestionNeedsTheStateUnlessItAsksOnlyForMachinesAndForEventsFromAnID(t *testing.T) {
	t.Parallel()
	for parts, want := range map[string]bool{
		`"events":{"where":{"id":{"min":3}},"give":["at","did"]}`:                              false,
		`"events":{"where":{"id":{"min":3,"max":5},"item":"sto_a"},"give":[],"order":["-id"]}`: false,
		`"events":{"where":{"id":3},"give":["evidence"]}`:                                      false,
		`"events":{"where":{"id":[5,3]},"give":[]}`:                                            false,
		`"machines":{}`: false,
		`"machines":{"where":{"id":{"max":3}}},"events":{"where":{"id":{"min":3}},"give":["at"]}`: false,
		`"events":{"give":["at"]}`:                                               true,
		`"events":{"where":{"item":"sto_a"},"give":["at"]}`:                      true,
		`"events":{"where":{"id":{"max":3}},"give":["at"]}`:                      true,
		`"events":{"where":{"id":[]},"give":["at"]}`:                             true,
		`"events":{"where":{"id":{"min":3}}}`:                                    true,
		`"events":{"where":{"id":{"min":3}},"give":["machine"]}`:                 true,
		`"events":{"where":{"id":{"min":3},"machine":"desk"},"give":["at"]}`:     true,
		`"events":{"where":{"id":{"min":3}},"give":["at"],"order":["-machine"]}`: true,
		`"events":{"where":{"id":{"min":3}},"give":["at"]},"stories":{}`:         true,
		`"machines":{},"runs":{}`:                                                true,
	} {
		if got := reads(t, parts).NeedsState(); got != want {
			t.Errorf("%s needs the state: %v", parts, got)
		}
	}
	later, err := query.Read([]byte(`{"version":1,"after":{"event":2},"parts":{"machines":{}}}`))
	if err != nil || !later.NeedsState() {
		t.Errorf("a question that goes on from an event needs no state, %v", err)
	}
}
