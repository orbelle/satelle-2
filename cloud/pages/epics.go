package pages

import (
	"cmp"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/orbelle/satelle/v2/engine"
)

const (
	among = "in-"
	least = 4.0
	gap   = 0.4

	deepest = 3
)

const (
	partEnded = iota
	partQueued
	partBegun
	partRest
)

type stretch struct {
	Part  string
	Count int
	At    string
	Width string
}

var parts = [...]string{partEnded: "ended", partQueued: "queued", partBegun: "begun", partRest: "rest"}

type epic struct {
	value  string
	title  string
	counts [len(parts)]int
	open   []placed
}

func (e epic) key() string {
	if e.value == "" {
		return "no-epic"
	}
	return "epic-" + e.value
}

func (e epic) prefix() string { return among + e.value + ":" }

func (e epic) share() int {
	return 100 * e.counts[partEnded] / (e.counts[partEnded] + len(e.open))
}

func (e epic) bar() (all []stretch) {
	total, widest := e.counts[partEnded]+len(e.open), 0
	var widths [len(parts)]float64
	for i, n := range e.counts {
		if n != 0 {
			widths[i] = max(least, 100*float64(n)/float64(total))
		}
		if n > e.counts[widest] {
			widest = i
		}
	}
	over := -100.0
	for _, w := range widths {
		over += w
	}
	widths[widest] -= over
	at := 0.0
	for i, n := range e.counts {
		if n == 0 {
			continue
		}
		all = append(all, stretch{parts[i], n, fmt.Sprintf("%.2f%%", at), fmt.Sprintf("%.2f%%", widths[i]-gap)})
		at += widths[i]
	}
	return all
}

func nested(key string) (value, id string, ok bool) {
	rest, ok := strings.CutPrefix(key, among)
	i := strings.LastIndex(rest, ":")
	if !ok || i < 0 {
		return "", "", false
	}
	return rest[:i], rest[i+1:], true
}

func (k *kept) aim() *engine.Epics {
	if set := k.applied.Sets[k.applied.Current]; set != nil {
		return set.Epics
	}
	return nil
}

func (k *kept) valueOf(tag string) string {
	of := k.aim()
	if of == nil {
		return ""
	}
	value, ok := strings.CutPrefix(tag, of.Tag+":")
	if !ok {
		return ""
	}
	return strings.Join(slices.DeleteFunc(strings.Split(value, "/"), func(part string) bool { return part == "" }), "/")
}

func (k *kept) stage(e placed) int {
	switch {
	case e.kind == engine.InQueue, e.kind == engine.InStart && (k.status.Queued[e.it.ID] != "" || e.it.Task != ""):
		return partQueued
	case e.it.Begun():
		return partBegun
	}
	return partRest
}

func (k *kept) counted() (all []epic) {
	of := k.aim()
	if of == nil {
		return nil
	}
	found := map[string]*epic{}
	count := func(it *engine.Item, part int, open ...placed) {
		values := map[string]bool{}
		for _, tag := range it.Tags {
			for value := k.valueOf(tag); value != ""; value = parent(value) {
				values[value] = true
			}
		}
		if len(values) == 0 {
			values[""] = true
		}
		for value := range values {
			e := found[value]
			if e == nil {
				e = &epic{value: value, title: cmp.Or(of.Titles[value], value, "No epic")}
				found[value] = e
			}
			e.counts[part]++
			e.open = append(e.open, open...)
		}
	}
	for _, it := range k.state.Items {
		if it.Finished() {
			count(it, partEnded)
		}
	}
	for _, f := range k.views {
		for _, e := range f.entries {
			if e.it != nil && !e.it.Ended && !e.it.IsTask() && e.it.Trial == nil {
				count(e.it, k.stage(e), e)
			}
		}
	}
	below := map[string][]epic{}
	for value, e := range found {
		if value != "" {
			below[parent(value)] = append(below[parent(value)], *e)
		}
	}
	var add func(value string)
	add = func(value string) {
		slices.SortFunc(below[value], func(a, b epic) int {
			return cmp.Or(min(len(b.open), 1)-min(len(a.open), 1), strings.Compare(a.title, b.title), strings.Compare(a.value, b.value))
		})
		for _, e := range below[value] {
			all = append(all, e)
			add(e.value)
		}
	}
	add("")
	if e := found[""]; e != nil {
		all = append(all, *e)
	}
	return all
}

func parent(value string) string { return value[:max(0, strings.LastIndex(value, "/"))] }

type aimed struct {
	at    string
	names []string
}

func (a aimed) here() string { return a.at }

func (a aimed) about() []string { return a.names }

func aims(k *kept, r *http.Request) (string, any, bool) {
	return "Epics", aimed{k.to(atEpics), k.opens(r)}, k.aim() != nil
}

func (p page) Aims() (n int) {
	for _, e := range p.kept.epics {
		if e.value != "" && len(e.open) != 0 {
			n++
		}
	}
	return n
}

func (p page) Legend() []string { return parts[:] }

func (p page) Epics() table {
	t := p.table("epics", "No story is counted yet.", "Epic", "Progress", "Share", "Stories")
	t.Class, t.query = "epics", url.Values{}
	for _, e := range p.kept.epics {
		r := p.row(e.key(), e.title)
		title := &r.Cells[0]
		if e.value != "" {
			title.Says = p.kept.aim().Tag + ":" + e.value
		}
		if deep := min(strings.Count(e.value, "/"), deepest); deep != 0 {
			title.Class += fmt.Sprintf(" deep-%d", deep)
		}
		r.Cells = append(r.Cells, cell{Class: "progress", Bar: e.bar()}, cell{Class: "share", Text: fmt.Sprintf("%d%%", e.share())},
			cell{Class: "numbers", Text: fmt.Sprintf("%d done, %d open", e.counts[partEnded], len(e.open))})
		value, _, ok := nested(p.pointed())
		if r.Open = r.Open || ok && value == e.value; r.Open {
			within := p.within(e)
			r.Within = &within
		}
		t.Rows = append(t.Rows, r)
	}
	return t
}

func (p page) pointed() string { return cmp.Or(p.query.Get("open"), p.query.Get("shut")) }

func (p page) within(e epic) table {
	t := p.table("page", "No story is open.")
	if i := slices.IndexFunc(e.open, func(s placed) bool { return e.prefix()+s.key() == p.pointed() }); i >= 0 {
		t.query.Set("page", fmt.Sprint(i/some+1))
	}
	var shown []placed
	shown, t.part = cut(e.open, some, t.query, "page")
	t.Name = e.title
	t.part.query, t.part.at = url.Values{"open": {e.key()}}, "#"+url.PathEscape(e.key())
	return p.entries(t, e.prefix(), shown)
}

func (p page) TagAt(tag string) string {
	value := p.kept.valueOf(tag)
	if i := slices.IndexFunc(p.kept.epics, func(e epic) bool { return e.value == value }); value != "" && i >= 0 {
		key := p.kept.epics[i].key()
		return p.Base + atEpics + "?" + url.Values{"open": {key}}.Encode() + "#" + url.PathEscape(key)
	}
	return p.search(ofTag, tag)
}
