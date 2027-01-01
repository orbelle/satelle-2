package query

import (
	"encoding/json"
	"strings"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/ledger"
)

type Column struct {
	Expr string
	Kind string
	Read func(text []byte) (any, error)
}

const (
	OfWords  = "text"
	OfTruth  = "truth"
	OfNumber = "number"
	OfMoment = "moment"
	OfList   = "list"
	OfAt     = "at"
	OfNested = "nested"
)

func Key(path ...string) string {
	expr := "i.state"
	for _, name := range path[:len(path)-1] {
		expr += "->'" + name + "'"
	}
	return "coalesce(" + expr + "->>'" + path[len(path)-1] + "', '')"
}

func listed(name, each string) string {
	return "ARRAY(SELECT " + each + " FROM " + rowsOf(name) + " e (v, n) ORDER BY n)"
}

func cameFrom() (source, name string) {
	source, name = "CASE", "CASE"
	onPage := "SELECT i.state->'Raised'->>'Host' = '" + cloud.Web + "'"
	for _, way := range []struct {
		when, name string
		like       engine.Item
	}{
		{Key("Queue") + " <> ''", Key("Queue"), engine.Item{Queue: "one"}},
		{"jsonb_typeof(i.state->'Run') = 'object'", Key("Run", "Schedule"), engine.Item{Run: &engine.Run{}}},
		{Key("Raised", "Item") + " <> '' AND " + Key("Raised", "Kind") + " = '" + ledger.KindSatelle + "'", Key("Raised", "Item"), engine.Item{Raised: engine.Raised{Item: "one", Kind: ledger.KindSatelle}}},
		{Key("Raised", "Kind") + " = '" + ledger.KindAgent + "'", Key("Raised", "By"), engine.Item{Raised: engine.Raised{Kind: ledger.KindAgent}}},
		{"(" + onPage + ")", Key("Raised", "By"), engine.Item{Raised: engine.Raised{Host: cloud.Web}}},
		{Key("Raised", "Kind") + " = '" + ledger.KindSatelle + "'", Key("Raised", "By"), engine.Item{Raised: engine.Raised{Kind: ledger.KindSatelle}}},
		{"true", Key("Raised", "By"), engine.Item{}},
	} {
		source += " WHEN " + way.when + " THEN '" + way.like.Source(cloud.Means).Source + "'"
		name += " WHEN " + way.when + " THEN " + way.name
	}
	given := "CASE WHEN " + Key("Origin", "Source") + " <> '' OR " + Key("Origin", "Name") + " <> '' THEN "
	return given + Key("Origin", "Source") + " ELSE " + source + " END END", given + Key("Origin", "Name") + " ELSE " + name + " END END"
}

func columns(declared map[string][]string) map[string]Column {
	all := map[string]Column{}
	for kind, some := range declared {
		for _, one := range some {
			name, expr, _ := strings.Cut(one, ": ")
			all[name] = Column{Expr: expr, Kind: kind}
		}
	}
	return all
}

var ItemColumns = func() map[string]Column {
	source, name := cameFrom()
	paused, stays := Key("Paused", "Reason"), Key("Stay")
	return columns(map[string][]string{
		OfWords: {"id: i.id", "title: i.title", "workflow: i.flow", "step: i.stands", "category: i.category", "repository: i.repository", "branch: " + Key("Branch", "Name"), "raised_by: " + Key("Raised", "By"),
			"reason: CASE WHEN NOT i.ended AND " + paused + " <> '' THEN " + paused + " WHEN NOT i.ended AND " + stays + " <> '' THEN " + stays + " ELSE " + Key("Last", "Reason") + " END",
			"source: " + source, "source_name: " + name, "source_link: " + Key("Origin", "Link"), "release: CASE WHEN i.ended THEN '' ELSE i.carrier END", "trial: " + Key("Trial", "Commit"), "queue: " + Key("Queue"), "cause: " + Key("Last", "Cause")},
		OfTruth:  {"ended: i.ended", "on_hold: (NOT i.ended AND coalesce(jsonb_typeof(i.state->'Paused') = 'object', false))", "process: (" + Key("Process") + " = 'true')"},
		OfMoment: {"since: i.entered", "raised: i.raised"},
		OfList:   {"tags: i.tags", "from: " + listed("From", "e.v#>>'{}'"), "stories: " + listed("Stories", "e.v#>>'{}'"), "carries: " + listed("Carries", "e.v->>'Item'")},
	})
}()

var ItemState = func() string {
	var all []string
	for _, name := range strings.Fields("Queue Run Raised Origin Paused Stay Branch Trial From Stories Carries Process Entered") {
		all = append(all, "'"+name+"', i.state->'"+name+"'")
	}
	return "jsonb_strip_nulls(jsonb_build_object(" + strings.Join(all, ", ") + ", 'Last', jsonb_build_object('Reason', i.state->'Last'->'Reason', 'Cause', i.state->'Last'->'Cause')))"
}()

func rowsOf(name string) string {
	return "jsonb_array_elements(CASE jsonb_typeof(i.state->'" + name + "') WHEN 'array' THEN i.state->'" + name + "' ELSE '[]' END) WITH ORDINALITY"
}

func readAs[T any](text []byte) (any, error) {
	if len(text) == 0 {
		return nil, nil
	}
	var v *T
	if err := json.Unmarshal(text, &v); err != nil || v == nil {
		return nil, err
	}
	return v, nil
}

type becomes struct {
	Item  *engine.Item
	Story *engine.Item
}

func becameOf(text []byte) (any, error) {
	of, err := readAs[becomes](text)
	if of == nil || err != nil {
		return "", err
	}
	it, state := of.(*becomes).Item, engine.State{}
	if story := of.(*becomes).Story; story != nil {
		it.Stories, state.Items = []string{story.ID}, map[string]*engine.Item{story.ID: story}
	}
	return engine.Became(state, it), nil
}

var ListColumns = func() map[string]Column {
	newest := "coalesce((SELECT max(o.n) FROM " + rowsOf("Messages") + " o (v, n) WHERE o.v->>'Direction' = '" + engine.MessageOut + "'), 0)"
	all := columns(map[string][]string{
		OfWords:  {"commit: coalesce((SELECT s.source FROM cloud.live_sets s WHERE s.factory = i.factory AND s.version = i.version), '')"},
		OfNumber: {"new_messages: (SELECT count(*) FROM " + rowsOf("Messages") + " e (v, n) WHERE e.n > " + newest + " AND (e.v->>'ID')::bigint > coalesce((i.state->>'EnteredBy')::bigint, 0))"},
	})
	for _, name := range strings.Fields("id title workflow step ended category tags repository queue carries source source_name source_link from process") {
		all[name] = ItemColumns[name]
	}
	all["branch"] = Column{Expr: "(i.state->'Branch')", Kind: OfNested, Read: readAs[engine.Chosen]}
	all["trial"] = Column{Expr: "(i.state->'Trial')", Kind: OfNested, Read: readAs[engine.Trial]}
	all["stories"] = Column{Expr: "(SELECT jsonb_agg(jsonb_build_object('ID', s.id, 'Step', s.stands) ORDER BY e.n) FROM " + rowsOf("Stories") + " e (v, n) JOIN cloud.live_items s ON s.factory = i.factory AND s.id = e.v#>>'{}')", Kind: OfNested, Read: readAs[[]engine.Linked]}
	all["became"] = Column{Expr: "CASE WHEN " + ItemColumns["process"].Expr + " THEN jsonb_build_object('Item', jsonb_build_object('Process', true, 'Ended', i.ended, 'Last', jsonb_build_object('Reason', " + Key("Last", "Reason") + ")), " +
		"'Story', (SELECT jsonb_build_object('ID', s.id, 'Step', s.stands, 'Ended', s.ended, 'Last', jsonb_build_object('Reason', coalesce(s.state->'Last'->>'Reason', ''))) FROM cloud.live_items s WHERE s.factory = i.factory AND s.id = i.state->'Stories'->>0)) END", Kind: OfNested, Read: becameOf}
	return all
}()

var EventColumns = columns(map[string][]string{
	OfNumber: {"id: l.sequence"},
	OfAt:     {`at: rtrim(x."At", 'Z')`},
	OfWords: {`actor: coalesce(x."Actor", '')`, `actor_kind: coalesce(x."ActorKind", '')`, `item: coalesce(x."Subject", '')`, `step: coalesce(x."Station", '')`, `reason: cloud.said(x."Evidence")`,
		`did: CASE WHEN starts_with(x."Operation", 'engine.') THEN substr(x."Operation", 8) ELSE coalesce(x."Operation", '') END`},
})

var RowsOf = map[string]string{"stories": "NOT i.task", "releases": "i.task AND " + Key("Queue") + " <> ''", "items": "NOT i.nothing"}
