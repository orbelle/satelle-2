package pages

import (
	"bytes"
	"cmp"
	"encoding/json"
	"maps"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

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
	if p.name != "carried" {
		q.Del("open")
		q.Del("carried")
	}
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

func carried(lines []line, query url.Values) ([]line, part) {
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
	shown, p := cut(all, some, query, "carried")
	for _, h := range shown {
		lines[h.line].Carries = append(lines[h.line].Carries, h.Carried)
	}
	return lines, p
}

type glance struct {
	Runs     table
	Queues   table
	Waits    table
	Machines table
	Agents   table
}

func overview(v *view) (string, any, bool) {
	return "Overview", glance{v.work("run", "Nothing runs.", v.status.Runs), v.queues(), v.work("wait", "Nothing waits.", v.status.Waits), v.machines(), v.agents()}, true
}

type asks struct {
	listing
	Carried part
	names   []string
}

<<<<<<< HEAD
func needs(v *view) (string, any, bool) {
	a := asks{listing: portion(v.status.Person, v.query, "page")}
	a.Lines, a.Carried = carried(a.Lines, v.query)
	return "Needs You", a, true
=======
func needs(k *kept, r *http.Request) (string, any, bool) {
	q := r.URL.Query()
	a := asks{listing: portion(k.status.Person, q, "page")}
	a.Lines, a.Carried = carried(a.Lines, q)
	return "Needs You", a.on(k.status.Early), true
>>>>>>> main
}

func (a asks) on(early []line) asks {
	for _, l := range slices.Concat(a.Lines, early) {
		a.names = append(a.names, cmp.Or(l.Item, l.Queue))
	}
	return a
}

<<<<<<< HEAD
type list struct {
	Words   string
	Ended   bool
	Filters []selected
	Table   table
}

func options(used map[string]int, value string) []string {
	delete(used, "")
	delete(used, value)
	names := slices.SortedFunc(maps.Keys(used), func(a, b string) int { return cmp.Or(used[b]-used[a], strings.Compare(a, b)) })
	names = names[:min(rows, len(names))]
	if value != "" {
		names = append(names, value)
	}
	slices.Sort(names)
	return names
}

func stories(v *view) (string, any, bool) {
	k, q := v.kept, v.query
	l := list{Words: q.Get("q"), Ended: q.Get("ended") != ""}
	filters := []struct {
		label string
		of    func(*engine.Item) []string
	}{
		{"Workflow", func(it *engine.Item) []string { return []string{it.Workflow} }},
		{"Step", func(it *engine.Item) []string { return []string{it.Step} }},
		{"Category", func(it *engine.Item) []string { return []string{it.Category} }},
		{"Tag", func(it *engine.Item) []string { return it.Tags }},
	}
	var pool []*engine.Item
	for _, id := range slices.Backward(k.state.Order) {
		if it := k.state.Items[id]; l.Ended || !it.Ended {
			pool = append(pool, it)
		}
	}
	found := slices.DeleteFunc(slices.Clone(pool), func(it *engine.Item) bool {
		text := strings.ToLower(it.ID + "\n" + it.Title + "\n" + it.Text)
		return slices.ContainsFunc(strings.Fields(strings.ToLower(l.Words)), func(word string) bool { return !strings.Contains(text, word) })
	})
	for _, f := range filters {
		name := strings.ToLower(f.label)
		value := q.Get(name)
		used := map[string]int{}
		for _, it := range pool {
			for _, name := range f.of(it) {
				used[name]++
			}
		}
		l.Filters = append(l.Filters, selected{f.label, name, value, options(used, value)})
		if value != "" {
			found = slices.DeleteFunc(found, func(it *engine.Item) bool { return !slices.Contains(f.of(it), value) })
		}
	}
	shown, p := cut(found, rows, q, "page")
	l.Table = v.stories(shown)
	l.Table.part = p
	return "Stories", l, true
}
=======
func (a asks) about() []string { return a.names }

func (t told) about() []string { return []string{t.Item.ID} }
>>>>>>> main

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

func story(v *view) (string, any, bool) {
	k, q := v.kept, v.query
	it := k.state.Items[v.item]
	if it == nil {
		return "", nil, false
	}
	t := told{Item: it, Steps: steps(k.workflow(it), it.Step), Last: it.Last.Reason, typed: typed(r)}
	mine := func(l line) bool { return l.Item == it.ID }
	for _, l := range slices.Concat(k.status.Runs, k.status.Waits) {
		if mine(l) {
			l.Worker = v.on(l.Worker)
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
	for step := flow.Start; step != "" && !slices.Contains(out, step); step = flow.Steps[step].Pass {
		out = append(out, step)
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
	} else {
		out.Reason = clip(s.Reason, brief)
	}
	return out
}
