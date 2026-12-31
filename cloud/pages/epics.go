package pages

import (
	"cmp"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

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
		return noEpic
	}
	return kindEpic + "-" + e.value
}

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

func (k *kept) counted(ended bool) (all []epic) {
	of := k.aim()
	if of == nil {
		return nil
	}
	found := map[string]*epic{}
	count := func(tags []string, part, n int, open ...placed) {
		values := map[string]bool{}
		for _, tag := range tags {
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
			e.counts[part] += n
			e.open = append(e.open, open...)
		}
	}
	if ended {
		done, err := k.stock.Epics(of.Tag)
		k.fails(err)
		for _, d := range done {
			count(d.Tags, partEnded, d.Count)
		}
	}
	for _, f := range k.views {
		for _, e := range f.entries {
			if e.it != nil && !e.it.Ended && !e.it.IsTask() && e.it.Trial == nil {
				count(e.it.Tags, k.stage(e), 1, e)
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

func aims(k *kept, _ *http.Request) (string, any, bool) {
	return "Epics", plant{at: k.to(atEpics)}, k.aim() != nil
}

func (k *kept) allEpics() []epic {
	if k.aimed == nil {
		k.aimed = append([]epic{}, k.counted(true)...)
	}
	return k.aimed
}

func (k *kept) epicOf(key string) *epic {
	all := k.allEpics()
	if i := slices.IndexFunc(all, func(e epic) bool { return e.key() == key }); i >= 0 {
		return &all[i]
	}
	return nil
}

func (p page) Aims() int { return p.kept.aims() }

func (k *kept) aims() (n int) {
	for _, e := range k.epics {
		if e.value != "" && len(e.open) != 0 {
			n++
		}
	}
	return n
}

func (p page) Legend() []string { return parts[:] }

func (p page) Epics() table {
	t := p.table("epics", "No story is counted yet.")
	t.Measure, t.Bare, t.Wide, t.query = "Progress", true, true, url.Values{}
	for _, e := range p.kept.allEpics() {
		r := p.row(cell{}, e.key(), viewAt(atEpics, e.key()), e.title)
		if deep := min(strings.Count(e.value, "/"), deepest); deep != 0 {
			r.Title.Class = fmt.Sprintf("deep-%d", deep)
		}
		r.Measure = []cell{{Class: "progress", Bar: e.bar()}, {Class: "share", Text: fmt.Sprintf("%d%%", e.share())}, {Class: "numbers", Text: e.numbers()}}
		var last time.Time
		for _, of := range e.open {
			if at := p.kept.lastOf(of); at.After(last) {
				last = at
			}
		}
		r.Updated = p.age(last)
		t.Rows = append(t.Rows, r)
	}
	return t
}

func (e epic) numbers() string {
	return fmt.Sprintf("%d done, %d open", e.counts[partEnded], len(e.open))
}

func (p page) showEpic(v *item, e epic) {
	if v.Title = e.title; e.value != "" {
		v.Fields = []field{{Label: "Tag", Text: p.kept.aim().Tag + ":" + e.value}}
	}
	v.Fields = append(v.Fields, field{Label: "Stories", Text: e.numbers()}, field{Label: "Progress", Text: fmt.Sprintf("%d%%", e.share()), Bar: e.bar()})
	t := p.table("page", "No story is open.")
	if i := pointed(p.query, e.open, placed.key); i >= 0 {
		t.query.Set("page", fmt.Sprint(i/some+1))
	}
	var shown []placed
	shown, t.part = cut(e.open, some, t.query, "page")
	t.Name, t.part.query = e.title, p.keptIn()
	t = p.entries(t, shown)
	v.Within = &t
}
