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

	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/ledger"
)

func overview(*kept, *http.Request) (string, any, bool) { return "Overview", nil, true }

func needs(*kept, *http.Request) (string, any, bool) { return "Needs You", nil, true }

type part struct{ Number, Newer, Older int }

func cut[T any](list []T, page int) ([]T, part) {
	page = min(max(page, 1), max(1, (len(list)+rows-1)/rows))
	p := part{Number: page, Newer: page - 1}
	if page*rows < len(list) {
		p.Older = page + 1
	}
	return list[(page-1)*rows : min(page*rows, len(list))], p
}

type selected struct {
	Label   string
	Name    string
	Value   string
	Options []string
}

type list struct {
	Words   string
	Ended   bool
	Filters []selected
	Count   int
	Items   []*engine.Item
	part
	query url.Values
}

func (l list) Page(n int) string {
	q := maps.Clone(l.query)
	q.Set("page", strconv.Itoa(n))
	return "?" + q.Encode()
}

func stories(k *kept, r *http.Request) (string, any, bool) {
	q := r.URL.Query()
	l := list{Words: q.Get("q"), Ended: q.Get("ended") != "", query: q}
	filters := []struct {
		label, name string
		of          func(*engine.Item) []string
	}{
		{"Workflow", "workflow", func(it *engine.Item) []string { return []string{it.Workflow} }},
		{"Step", "step", func(it *engine.Item) []string { return []string{it.Step} }},
		{"Category", "category", func(it *engine.Item) []string { return []string{it.Category} }},
		{"Tag", "tag", func(it *engine.Item) []string { return it.Tags }},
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
		value := q.Get(f.name)
		options := map[string]bool{value: true}
		for _, it := range pool {
			for _, v := range f.of(it) {
				options[v] = true
			}
		}
		delete(options, "")
		l.Filters = append(l.Filters, selected{f.label, f.name, value, slices.Sorted(maps.Keys(options))})
		if value != "" {
			found = slices.DeleteFunc(found, func(it *engine.Item) bool { return !slices.Contains(f.of(it), value) })
		}
	}
	page, _ := strconv.Atoi(q.Get("page"))
	l.Count = len(found)
	l.Items, l.part = cut(found, page)
	return "Stories", l, true
}

type told struct {
	Item   *engine.Item
	Steps  []string
	Last   string
	Now    []line
	Person []line
	Gates  []gate
	Ledger []entry
	Count  int
	part
}

func (told) Page(n int) string { return "?page=" + strconv.Itoa(n) + "#ledger" }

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
	t := told{Item: it, Steps: steps(k.workflow(it), it.Step), Last: it.Last.Reason}
	mine := func(l line) bool { return l.Item == it.ID }
	for _, l := range slices.Concat(k.status.Runs, k.status.Waits) {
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
	page, _ := strconv.Atoi(r.URL.Query().Get("page"))
	open, _ := strconv.ParseUint(r.URL.Query().Get("event"), 10, 64)
	if i := slices.IndexFunc(events, func(e ledger.Event) bool { return e.Sequence == open }); i >= 0 {
		page = i/rows + 1
	}
	t.Count = len(events)
	events, t.part = cut(events, page)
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
	}
	return out
}
