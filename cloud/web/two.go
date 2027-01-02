package web

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/pages"
	"github.com/orbelle/satelle/v2/cloud/query"
	"github.com/orbelle/satelle/v2/engine"
)

const (
	toolRead = "read"
	toolDo   = "do"
	oldUntil = "31 March 2027"

	mostWait      = 50 * time.Second
	mostFactories = 10

	readDoes = `Reads one or more factories in one call, or waits for a change in them. All keys are optional; with none it lists the factories and how much needs a person in each.
Parts with rows, each asked for as {"where":{FIELD:VALUE or [VALUES] or {"min","max","older":"2h","newer"}},"give":[FIELDS],"order":["-FIELD"],"most":N,"skip":N}, all optional. {} gives short rows. Their fields, the short ones first:
- stories: id title step since reason; parked ended on_hold category tags repository raised raised_by release
- actions, the questions to the operator (for=person) or the orchestrator (for=orchestrator), without stories that stand still: id item title kind for since; step gate reason options steps. With kind blocker or limit it is what holds the factory back, also for=nobody, and is answered only in a terminal, while for=person; follows until machines stops question answered resolved
- runs, the work under way: id item step gate agent machine since; title attempt
- events, the ledger, newest first: id at actor did item reason; step machine evidence
- work, only with where on id: id text revision; base change files
- messages, releases, machines
Parts that are one view: overview {} with all that needs a person, also stories that stand still, and what runs and waits, story {"story":ID} with its text, gates, moves and asks, act {"act":ID}, form {}, find {"words":TEXT}, queues {}, load {}, services {} with how the server and the hub do, text {"story":ID,"of":NAME,"from":BYTE} for the rest of a text that is named under more.
Ask help for all that a part or an act takes.`
	doDoes = `Sends one act that changes a factory. Only on the word of the person. Its fields, ? marks one that may be left out:
- raise: title text? category? tags? repository?
- request: text title? source? link? process?, a wish of the person in their own words
- answer: story for answer(yes or no) reason?
- move: story for to at? reason?
- change: story for title text category tags repository
- hand_in, start, schedule, take_back
The number under for comes from read, part story, under asks, moves or change_for. Ask read with help for all that an act takes. The answer says whether the act waits for a machine or for the person, and names the page where they confirm it.`
)

var views = []struct{ part, old string }{
	{"overview", "overview"}, {"story", "story"}, {"text", "text"}, {"form", "form"}, {"act", "act"}, {"find", "stories"}, {"queues", "releases"}, {"load", "machines"}, {"services", "services"},
}

var keysOfPart = map[string]string{
	"where": `an object of conditions on fields, and a row must meet all: a value, a list of values, or for a number or a time {"min":X,"max":X}, and for a time also {"older":"2h"} or {"newer":"2h"}`,
	"give":  "a list of fields. The first field always comes, and a field that holds nothing is left out",
	"order": "a list of fields to sort by, with - before one for the other way round",
	"most":  "how many rows, 200 at most",
	"skip":  "how many rows to leave out, as an answer gives it under next",
	"from":  "the byte at which the texts of a row go on, as a row gives it under cut",
}

type old struct {
	name, does string
	reads      bool
	schema     *jsonschema.Schema
	call       func(context.Context, json.RawMessage) (pages.Answer, error)
}

func (o *old) ends() string {
	instead := "do with the act " + o.name
	if o.reads {
		instead = toolRead
		for _, v := range views {
			if v.old == o.name {
				instead += " with the part " + v.part
			}
		}
	}
	return fmt.Sprintf(" The tool %s goes on until %s, and %s takes its place.", o.name, oldUntil, instead)
}

func partNames() []string {
	names := query.Names()
	for _, v := range views {
		names = append(names, v.part)
	}
	return names
}

func (t *toolbox) viewOf(part string) *old {
	for _, v := range views {
		if v.part == part {
			return t.olds[v.old]
		}
	}
	return nil
}

func (t *toolbox) actNames() (names []string) {
	for name, o := range t.olds {
		if !o.reads {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	return names
}

func property(kind, says string) *jsonschema.Schema {
	return &jsonschema.Schema{Type: kind, Description: says}
}

func (t *toolbox) two() {
	names := property("array", "the names of the factories. Without it, all that the person may see")
	names.Items = property("string", "")
	help := property("array", `names of parts and acts, to learn all that they take, or [] for a list of them`)
	help.Items = property("string", "")
	parts := property("object", `what to read, such as {"stories":{"where":{"ended":false}},"runs":{}}`)
	reads := &jsonschema.Schema{Type: "object", Properties: map[string]*jsonschema.Schema{
		"factories": names,
		"parts":     parts,
		"after":     property("object", `for each factory the last of an earlier answer, such as {"north":{"event":12}}: only what changed since then is given`),
		"wait":      property("string", `a length of time such as "50s", which is the most: the answer comes when something asked for changes, or when the time is up. Give after with it, and go on with the new last`),
		"detailed":  property("boolean", "true for every field and longer texts"),
		"help":      help,
		"page":      property("integer", "the page of the list of factories"),
		"version":   property("integer", "the version of the question, 1"),
	}, PropertyOrder: []string{"factories", "parts", "after", "wait", "detailed", "help", "page", "version"}}
	does := &jsonschema.Schema{Type: "object", Required: []string{"factory", "act"}, Properties: map[string]*jsonschema.Schema{
		"factory": property("string", "the name of the factory"),
		"act":     property("string", "the name of the act"),
		"key":     property("string", "a word of your own, new for each act. When no answer came, send the same act with the same key, and it is done once"),
		"fields":  property("object", "the fields of the act"),
	}, PropertyOrder: []string{"factory", "act", "key", "fields"}}
	t.adds(toolRead, readDoes, &mcp.ToolAnnotations{Title: "Read factories", ReadOnlyHint: true}, reads, t.read)
	t.adds(toolDo, doDoes, &mcp.ToolAnnotations{Title: "Change a factory", IdempotentHint: true}, does, t.do)
}

func (t *toolbox) adds(name, does string, hints *mcp.ToolAnnotations, schema *jsonschema.Schema, do func(context.Context, json.RawMessage) (answer, error)) {
	t.names[name] = true
	t.server.AddTool(&mcp.Tool{Name: name, Title: hints.Title, Description: does, Annotations: hints, InputSchema: schema}, func(ctx context.Context, r *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		args := r.Params.Arguments
		if len(args) == 0 || string(args) == "null" {
			args = json.RawMessage(`{}`)
		}
		if err := fits(name, schema, args); err != nil {
			return refusal(err), nil
		}
		a, err := do(ctx, args)
		if err != nil {
			return refusal(t.told(ctx, name, err)), nil
		}
		return t.says(ctx, name, a), nil
	})
}

func wrong(format string, args ...any) error {
	return cloud.Refuse(http.StatusBadRequest, format, args...)
}

func fits(what string, schema *jsonschema.Schema, args json.RawMessage, own ...string) error {
	var given map[string]json.RawMessage
	if err := json.Unmarshal(args, &given); err != nil || given == nil {
		return wrong("What is given to %s is not one JSON object. It takes %s.", what, takes(schema, own...))
	}
	for _, name := range slices.Sorted(maps.Keys(given)) {
		p := schema.Properties[name]
		if p == nil || slices.Contains(own, name) {
			return wrong("%s has no %q. It takes %s.", what, name, takes(schema, own...))
		}
		if !holds(p, given[name]) {
			return wrong("%s of %s holds %s, and not %.200s. It takes %s.", name, what, kindOf(p), given[name], takes(schema, own...))
		}
	}
	for _, name := range schema.Required {
		if _, there := given[name]; !there && !slices.Contains(own, name) {
			return wrong("%s needs %s. It takes %s.", what, name, takes(schema, own...))
		}
	}
	return nil
}

func typeOf(p *jsonschema.Schema) string {
	for _, one := range p.Types {
		if one != "null" {
			return one
		}
	}
	return p.Type
}

func kindOf(p *jsonschema.Schema) string {
	return map[string]string{"string": "text", "integer": "a number", "boolean": "true or false", "array": "a list of texts", "object": "an object"}[typeOf(p)]
}

func holds(p *jsonschema.Schema, value json.RawMessage) bool {
	var into any
	switch typeOf(p) {
	case "string":
		into = new(string)
	case "integer":
		into = new(int64)
	case "boolean":
		into = new(bool)
	case "array":
		into = new([]string)
	default:
		into = new(map[string]json.RawMessage)
	}
	return string(bytes.TrimSpace(value)) != "null" && json.Unmarshal(value, into) == nil
}

func said(schema *jsonschema.Schema, own ...string) (names []string, says map[string]string) {
	says = map[string]string{}
	for _, name := range schema.PropertyOrder {
		if slices.Contains(own, name) {
			continue
		}
		p := schema.Properties[name]
		text := kindOf(p)
		if slices.Contains(schema.Required, name) {
			text += ", needed"
		}
		if p.Description != "" {
			text += ": " + p.Description
		}
		names, says[name] = append(names, name), text
	}
	return names, says
}

func takes(schema *jsonschema.Schema, own ...string) string {
	names, says := said(schema, own...)
	if len(names) == 0 {
		return "nothing, so give {}"
	}
	var all []string
	for _, name := range names {
		all = append(all, fmt.Sprintf("%s (%s)", name, says[name]))
	}
	return strings.Join(all, "; ")
}

type helped struct {
	Says   string            `json:"says"`
	Short  string            `json:"short,omitempty"`
	Fields map[string]string `json:"fields,omitempty"`
}

type helpAnswer struct {
	Keys  map[string]string `json:"keys_of_a_part_with_rows,omitempty"`
	Parts map[string]helped `json:"parts,omitempty"`
	Acts  map[string]helped `json:"acts,omitempty"`
	Then  string            `json:"then,omitempty"`
}

func opening(text string) string {
	if first, _, more := strings.Cut(text, ". "); more {
		return first + "."
	}
	return text
}

func (t *toolbox) help(names []string) (*helpAnswer, error) {
	a := &helpAnswer{Parts: map[string]helped{}, Acts: map[string]helped{}}
	all := append(partNames(), t.actNames()...)
	brief := len(names) == 0
	if brief {
		names, a.Then = all, "Ask help with the names of those that you need."
	}
	for _, name := range names {
		if !slices.Contains(all, name) {
			return nil, wrong("There is no part or act %q. The parts are %s. The acts are %s.", name, strings.Join(partNames(), ", "), strings.Join(t.actNames(), ", "))
		}
		o, own, into := t.viewOf(name), []string{"factory"}, a.Parts
		if o == nil {
			for _, p := range query.PartsOf(name).Parts {
				h := helped{Says: p.Says}
				if !brief {
					a.Keys = keysOfPart
					h.Short, h.Fields = p.Short, map[string]string{}
					for _, f := range p.Fields {
						h.Fields[f.Name] = f.Kind + ": " + f.Says
					}
				}
				a.Parts[name] = h
			}
			if o = t.olds[name]; o == nil || o.reads {
				continue
			}
			own, into = []string{"factory", "key"}, a.Acts
		}
		if brief {
			into[name] = helped{Says: opening(o.does)}
			continue
		}
		_, says := said(o.schema, own...)
		into[name] = helped{Says: o.does, Fields: says}
	}
	return a, nil
}

type asked struct {
	Version   *int
	Factories []string
	Parts     map[string]json.RawMessage
	After     map[string]json.RawMessage
	Wait      string
	Detailed  bool
	Help      *[]string
	Page      int
}

type readAnswer struct {
	Help      *helpAnswer        `json:"help,omitempty"`
	Factories []pages.ReadAnswer `json:"factories,omitempty"`
	Others    []string           `json:"other_factories,omitempty"`
}

func (t *toolbox) read(ctx context.Context, args json.RawMessage) (answer, error) {
	var q asked
	if err := json.Unmarshal(args, &q); err != nil {
		return answer{}, wrong("The question cannot be read: %v.", err)
	}
	if q.Version != nil && *q.Version != query.Version {
		return answer{}, wrong("This server answers questions of version %d, and this one has version %d.", query.Version, *q.Version)
	}
	wait, err := waitOf(q.Wait)
	if err != nil {
		return answer{}, err
	}
	var given readAnswer
	if q.Help != nil {
		if given.Help, err = t.help(*q.Help); err != nil {
			return answer{}, err
		}
		if len(q.Parts) == 0 {
			return answer{Data: given}, nil
		}
	}
	if len(q.Parts) == 0 {
		if len(q.Factories) == 0 {
			if wait != 0 || len(q.After) != 0 {
				return answer{}, wrong("wait and after need parts: name what to look for. The parts are %s.", strings.Join(partNames(), ", "))
			}
			a, err := t.pages.Factories(ctx, q.Page)
			return answer{noticed(a), a.Page, a.Data}, err
		}
		q.Parts = map[string]json.RawMessage{"overview": json.RawMessage(`{}`)}
	}
	names := q.Factories
	if len(names) == 0 {
		if names, given.Others, err = t.shown(ctx, q.Page); err != nil {
			return answer{}, err
		}
	}
	if len(names) == 0 {
		return answer{}, wrong("There is no factory to read on page %d, of %d in all.", max(q.Page, 1), len(given.Others))
	}
	if len(names) > mostFactories {
		return answer{}, wrong("At most %d factories are read at once, and %d are named.", mostFactories, len(names))
	}
	readings, err := t.readings(names, q)
	if err != nil {
		return answer{}, err
	}
	if given.Factories, err = t.answers(ctx, readings, q, wait); err != nil {
		return answer{}, err
	}
	if len(given.Factories) == 1 && given.Factories[0].Err != nil {
		return answer{}, given.Factories[0].Err
	}
	return answer{Notice: notice, Data: given}, nil
}

func waitOf(text string) (time.Duration, error) {
	if text == "" {
		return 0, nil
	}
	var length engine.Duration
	if err := length.UnmarshalText([]byte(text)); err != nil {
		return 0, wrong("wait %v.", err)
	}
	if wait := time.Duration(length); wait >= 0 && wait <= mostWait {
		return wait, nil
	}
	return 0, wrong("wait is at most %s. When that time is up, ask again with after, and nothing is missed.", mostWait)
}

func (t *toolbox) shown(ctx context.Context, page int) (names, others []string, err error) {
	all, err := t.pages.Names(ctx)
	if err != nil {
		return nil, nil, err
	}
	from := min(max(page-1, 0)*mostFactories, len(all))
	to := min(from+mostFactories, len(all))
	return all[from:to], slices.Concat(all[:from], all[to:]), nil
}

func (t *toolbox) readings(names []string, q asked) (all []pages.Reading, err error) {
	known := partNames()
	rows := map[string]json.RawMessage{}
	for _, part := range slices.Sorted(maps.Keys(q.Parts)) {
		if !slices.Contains(known, part) {
			return nil, wrong("%v.", query.NoPart(part, known))
		}
		o := t.viewOf(part)
		if o == nil {
			rows[part] = q.Parts[part]
			continue
		}
		if err := fits(part, o.schema, q.Parts[part], "factory"); err != nil {
			return nil, err
		}
	}
	question, err := query.ReadShort(rows, q.Detailed)
	if err != nil {
		return nil, wrong("%v. Ask help with the name of the part for all that it takes.", err)
	}
	if len(rows) == 0 {
		question = nil
	}
	for name := range q.After {
		if !slices.Contains(names, name) {
			return nil, wrong(`after names %q, which is not a factory of this question. It holds, for each factory, the last of an earlier answer, such as {%q:{"event":12}}.`, name, append(names, "north")[0])
		}
	}
	for _, name := range names {
		r := pages.Reading{Factory: name, Question: question}
		if after, ok := q.After[name]; ok {
			if r.After, err = query.ReadMark(after); err != nil {
				return nil, wrong(`%v. after holds, for each factory, that last, such as {%q:{"event":12}}.`, err, name)
			}
		}
		for _, part := range slices.Sorted(maps.Keys(q.Parts)) {
			if o := t.viewOf(part); o != nil {
				r.Views = append(r.Views, t.view(o, part, name, q))
			}
		}
		all = append(all, r)
	}
	return all, nil
}

func (t *toolbox) view(o *old, part, factory string, q asked) pages.View {
	given := map[string]json.RawMessage{}
	json.Unmarshal(q.Parts[part], &given)
	_, gates := given["gates_page"]
	_, events := given["ledger_page"]
	given["factory"], _ = json.Marshal(factory)
	args, _ := json.Marshal(given)
	return pages.View{Name: part, Whole: q.Detailed, Lists: gates || events, Ask: func(ctx context.Context) (pages.Answer, error) { return o.call(ctx, args) }}
}

func (t *toolbox) answers(ctx context.Context, readings []pages.Reading, q asked, wait time.Duration) ([]pages.ReadAnswer, error) {
	_, services := q.Parts["services"]
	read := func(ctx context.Context) (all []pages.ReadAnswer, err error) {
		if services && slices.ContainsFunc(readings, func(r pages.Reading) bool { return sessionOf(ctx).In(r.Factory).May(engine.RightSee) }) {
			if ctx, err = t.withHub(ctx); err != nil {
				return nil, err
			}
		}
		return t.pages.Read(ctx, readings, q.Detailed, func(part string, err error) error { return t.told(ctx, part, err) }), nil
	}
	if wait == 0 {
		return read(ctx)
	}
	client := sessionOf(ctx)
	if err := t.holding.begin(client.client.ID); err != nil {
		return nil, err
	}
	defer t.holding.end(client.client.ID)
	if held, ok := ctx.Value(heldKey{}).(*bool); ok {
		*held = true
	}
	waiting, cancel := context.WithTimeout(ctx, wait)
	defer cancel()
	defer context.AfterFunc(t.over, cancel)()
	var names []string
	for _, r := range readings {
		names = append(names, r.Factory)
	}
	_, acts := q.Parts["act"]
	mine, _ := ctx.Value(turnKey{}).(*place)
	for {
		seen, _ := t.pages.Looks(ctx, names)
		now, account, err := t.store.Client(ctx, client.secret)
		if errors.Is(err, cloud.ErrNotFound) {
			return nil, cloud.Refuse(http.StatusUnauthorized, "This client is not signed in any more.")
		}
		if err != nil {
			return nil, err
		}
		ctx = context.WithValue(ctx, sessionKey{}, &session{Account: account, client: now, secret: client.secret})
		all, err := read(ctx)
		if err != nil {
			return nil, err
		}
		changed, turn := false, time.Time{}
		for i, a := range all {
			if a.Err != nil || readings[i].After != nil && a.Changed {
				changed = true
			}
			if readings[i].After == nil {
				readings[i].After = a.Last
			}
			if !a.Turn.IsZero() && (turn.IsZero() || a.Turn.Before(turn)) {
				turn = a.Turn
			}
		}
		if changed {
			return all, nil
		}
		if waiting.Err() != nil {
			return all, nil
		}
		if mine != nil {
			mine.leave(false)
		}
		t.pages.Await(waiting, names, seen, turn, acts)
		if mine != nil && !mine.take(ctx) {
			return nil, cloud.Refuse(http.StatusServiceUnavailable, "The server is busy. Ask again in a few seconds with the same after, and nothing is missed.")
		}
	}
}

func (t *toolbox) do(ctx context.Context, args json.RawMessage) (answer, error) {
	var in struct {
		Factory, Act string
		Key          *string
		Fields       json.RawMessage
	}
	if err := json.Unmarshal(args, &in); err != nil {
		return answer{}, wrong("The act cannot be read: %v.", err)
	}
	o := t.olds[in.Act]
	if o == nil || o.reads {
		return answer{}, wrong("There is no act %q: there is %s.", in.Act, strings.Join(t.actNames(), ", "))
	}
	if in.Fields == nil {
		in.Fields = json.RawMessage(`{}`)
	}
	if err := fits("the act "+in.Act, o.schema, in.Fields, "factory", "key"); err != nil {
		return answer{}, err
	}
	fields := map[string]json.RawMessage{}
	json.Unmarshal(in.Fields, &fields)
	fields["factory"], _ = json.Marshal(in.Factory)
	if o.schema.Properties["key"] != nil && in.Key != nil {
		fields["key"], _ = json.Marshal(*in.Key)
	}
	whole, _ := json.Marshal(fields)
	a, err := o.call(ctx, whole)
	return answer{noticed(a), a.Page, a.Data}, err
}
