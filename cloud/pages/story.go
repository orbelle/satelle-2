package pages

import (
	"bytes"
	"cmp"
	"encoding/json"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/ledger"
)

type part struct {
	Count, Number, Newer, Older int
	name, at                    string
	query                       url.Values
}

func (p part) To(page int) string {
	q := maps.Clone(p.query)
	q.Set(p.name, strconv.Itoa(page))
	return "?" + q.Encode() + p.at
}

func cut[T any](list []T, size int, query url.Values, name string) ([]T, part) {
	page, _ := strconv.Atoi(query.Get(name))
	page = min(max(page, 1), max(1, (len(list)+size-1)/size))
	p := part{Count: len(list), Number: page, Newer: page - 1, name: name, query: query}
	if page*size < len(list) {
		p.Older = page + 1
	}
	return list[(page-1)*size : min(page*size, len(list))], p
}

type listing struct {
	Lines []line
	part
}

func portion(lines []line, query url.Values, name string) (l listing) {
	l.Lines, l.part = cut(lines, some, query, name)
	return l
}

func carried(lines []line, query url.Values, name string) ([]line, part) {
	type held struct {
		line int
		engine.Carried
	}
	var all []held
	lines = slices.Clone(lines)
	for i := range lines {
		for _, c := range lines[i].Carries {
			all = append(all, held{i, c})
		}
		lines[i].Carries = nil
	}
	shown, p := cut(all, some, query, name)
	for _, h := range shown {
		lines[h.line].Carries = append(lines[h.line].Carries, h.Carried)
	}
	return lines, p
}

type glance struct {
	Runs         listing
	Waits        listing
	Person       listing
	Orchestrator listing
	OnHold       listing
	Queues       []line
	Carried      part
	Remotes      []engine.RemoteStanding
	Off          bool
	names        []string
}

func (g glance) about() []string { return g.names }

func overview(k *kept, r *http.Request) (string, any, bool) {
	q := r.URL.Query()
	g := glance{Runs: portion(k.status.Runs, q, "runs"), Waits: portion(k.status.Waits, q, "waits"), Person: portion(k.status.needs(), q, "person"),
		Orchestrator: portion(k.status.Orchestrator, q, "orchestrator"), OnHold: portion(k.status.OnHold, q, "hold")}
	g.Queues, g.Carried = carried(k.status.Queues, q, "carried")
	g.Remotes, g.Off = k.applied.RemoteStandings(k.state), k.state.Off
	for _, r := range g.Remotes {
		g.names = append(g.names, r.Name)
	}
	for _, r := range k.state.OpenRemotes() {
		g.names = append(g.names, r.ID)
	}
	if len(g.names) != 0 {
		g.names = append(g.names, cloud.Remotes)
	}
	return "Overview", g, true
}

type asks struct {
	listing
	Carried      part
	Held         []engine.Held
	Holds        part
	Orchestrator listing
	Taken        part
	OnHold       listing
	names        []string
}

func needs(k *kept, r *http.Request) (string, any, bool) {
	q := r.URL.Query()
	a := asks{listing: portion(k.status.Person, q, "page"), Orchestrator: portion(k.status.Orchestrator, q, "orchestrator"), OnHold: portion(k.status.OnHold, q, "hold")}
	a.Lines, a.Carried = carried(a.Lines, q, "carried")
	a.Orchestrator.Lines, a.Taken = carried(a.Orchestrator.Lines, q, "taken")
	a.Held, a.Holds = cut(k.status.Held, some, q, "held")
	for _, h := range a.Held {
		a.names = append(a.names, h.ID)
	}
	return "Needs You", a.on(k.status.Early), true
}

func (a asks) on(early []line) asks {
	for _, l := range slices.Concat(a.Lines, a.Orchestrator.Lines, a.OnHold.Lines, early) {
		a.names = append(a.names, cmp.Or(l.Item, l.Queue))
	}
	return a
}

func (a asks) about() []string { return a.names }

func (t told) about() []string { return []string{t.Item.ID} }

type told struct {
	Item   *engine.Item
	Steps  []string
	Last   string
	Now    []line
	Person []line
	Gates  []gate
	Ledger []entry
	part
	Carries []engine.Carried
	Carried part
	typed   *draft
}

type gate struct {
	Name    string
	Who     string
	Verdict string
	Reason  string
	At      time.Time
}

type entry struct {
	ledger.Event
	At     time.Time
	Did    string
	Reason string
	Detail string
}

func story(k *kept, r *http.Request) (string, any, bool) {
	it := k.state.Items[r.PathValue("item")]
	if it == nil {
		return "", nil, false
	}
	t := told{Item: it, Steps: steps(k.workflow(it), it.Step), Last: it.Last.Reason, typed: typed(r)}
	mine := func(l line) bool { return l.Item == it.ID }
	for _, l := range slices.Concat(k.status.Runs, k.status.Waits, k.status.Orchestrator, k.status.OnHold, k.status.waiting()) {
		if mine(l) {
			t.Now = append(t.Now, l)
		}
	}
	for _, l := range k.status.Person {
		if mine(l) {
			t.Person = append(t.Person, l)
		}
	}
	names := slices.Collect(maps.Keys(it.Results))
	for key := range it.Open {
		if key != "" {
			names = append(names, key)
		}
	}
	slices.Sort(names)
	for _, key := range slices.Compact(names) {
		j := k.judges[it.ID][key]
		o := it.Results[key]
		g := gate{strings.TrimSuffix(key, "#0"), j.Who, string(o.Verdict), o.Reason + o.Rule, j.At}
		if open, ok := it.Open[key]; ok {
			g = gate{g.Name, cmp.Or(open.Person, open.Agent, open.Command), "under way", "", open.Started}
		}
		t.Gates = append(t.Gates, g)
	}
	events := slices.Clone(k.log[it.ID])
	slices.Reverse(events)
	q := r.URL.Query()
	t.Carries, t.Carried = cut(it.Carries, some, q, "carried")
	open, _ := strconv.ParseUint(q.Get("event"), 10, 64)
	q.Del("event")
	if i := slices.IndexFunc(events, func(e ledger.Event) bool { return e.Sequence == open }); i >= 0 {
		q.Set("page", strconv.Itoa(i/rows+1))
	}
	events, t.part = cut(events, rows, q, "page")
	t.at = "#ledger"
	for _, e := range events {
		t.Ledger = append(t.Ledger, entryOf(e, e.Sequence == open))
	}
	return cmp.Or(it.Title, it.ID), t, true
}

func steps(flow engine.Workflow, at string) []string {
	var out []string
	for step := flow.Start; step != "" && !slices.Contains(out, step); {
		out = append(out, step)
		next := flow.Steps[step].Pass
		if next == "" && flow.Before(step) {
			next = flow.Place()
		}
		step = next
	}
	if !slices.Contains(out, at) {
		out = append(out, at)
	}
	return out
}

func entryOf(e ledger.Event, open bool) entry {
	s := read(e)
	did := []string{strings.TrimPrefix(e.Operation, "engine.")}
	for _, v := range []string{s.Gate, s.Command, s.Agent, s.Verdict} {
		if v != "" {
			did = append(did, v)
		}
	}
	if s.To != "" {
		did = append(did, "to", s.To)
	}
	out := entry{Event: e, At: moment(e), Did: strings.Join(did, " "), Reason: s.Reason}
	if open {
		var b bytes.Buffer
		if json.Indent(&b, []byte(e.Evidence), "", "  ") != nil {
			b.Reset()
			b.WriteString(e.Evidence)
		}
		out.Detail = b.String()
	} else if short := []rune(s.Reason); len(short) > brief {
		out.Reason = string(short[:brief]) + "…"
	}
	return out
}
