package pages

import (
	"cmp"
	"fmt"
	"hash/fnv"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/store"
	"github.com/orbelle/satelle/v2/engine"
)

const (
	longest  = 200
	most     = 10
	why      = 160
	clipped  = 400
	shorter  = 300
	roomy    = 200
	markup   = 30
	hues     = 9
	firstHue = 170
	hueStep  = 10
	stepHues = 10

	finds = "finds"

	byFault = "stopped by a fault"

	kindStory = "story"
	kindTask  = "task"
)

type facet struct {
	label string
	of    func(*kept, *engine.Item) []string
	dress func(*chip)
}

var (
	ofStep       = facet{"Step", func(_ *kept, it *engine.Item) []string { return []string{it.Step} }, stepped}
	ofCategory   = facet{"Category", func(_ *kept, it *engine.Item) []string { return []string{it.Category} }, func(c *chip) { c.Class = "kv-category" }}
	ofWorkflow   = facet{"Workflow", func(_ *kept, it *engine.Item) []string { return []string{it.Workflow} }, hue}
	ofAssignee   = facet{"Assignee", assignees, func(c *chip) { c.Class = "kv-assignee" }}
	ofRepository = facet{"Repository", func(_ *kept, it *engine.Item) []string { return []string{it.Repository} }, func(*chip) {}}
	ofTag        = facet{"Tag", func(_ *kept, it *engine.Item) []string { return it.Tags }, split}
	ofMachine    = facet{"Machine", workers, func(*chip) {}}
	ofNext       = facet{"Next", func(k *kept, it *engine.Item) []string { return []string{k.where(it).next} }, stepped}
	ofQueue      = facet{label: "Queue"}
	ofKind       = facet{"Kind", func(_ *kept, it *engine.Item) []string { return []string{kindOf(it)} }, func(*chip) {}}

	facets = []facet{ofStep, ofCategory, ofWorkflow, ofAssignee, ofRepository, ofTag, ofMachine, ofNext}
)

type chip struct {
	ID    string
	Name  string
	Value string
	Key   string
	Text  string
	Class string
	Look  string
	Href  string
	Form  string
	Whole string
	Works bool
	Aged  *cell
}

func shade(name string, of uint32) uint32 {
	h := fnv.New32a()
	h.Write([]byte(name))
	return h.Sum32() % of
}

func hue(c *chip) { c.Class = fmt.Sprintf("hue-%d", firstHue+hueStep*shade(c.Value, hues)) }

func stepped(c *chip) { c.Class = fmt.Sprintf("at-step step-%d", shade(c.Value, stepHues)) }

func stepWord(name string) chip { return plain(ofStep.chip(name)).Chips[0] }

func (p page) StepWord(name string) chip { return stepWord(name) }

func split(c *chip) {
	if key, rest, ok := strings.Cut(c.Value, ":"); ok && key != "" {
		c.Key, c.Text = key, rest
	}
}

func assignees(_ *kept, it *engine.Item) []string {
	var who []string
	for _, a := range it.Open {
		who = append(who, cmp.Or(a.Agent, a.Person))
	}
	slices.Sort(who)
	return slices.Compact(who)
}

func (f facet) name() string { return strings.ToLower(f.label) }

func (f facet) chip(value string) chip {
	c := chip{Name: f.name(), Value: value, Key: f.name(), Text: value}
	f.dress(&c)
	return c
}

func (k *kept) search(f facet, value string) string {
	return k.to(atStories + "?" + url.Values{f.name(): {value}}.Encode())
}

func (c chip) label() string { return c.Key + ":" + c.Text }

func (p page) label(it *engine.Item, f facet, value string) chip {
	if _, ok := p.Content.(*list); !ok {
		return p.linked(it, f, value)
	}
	c := p.chip(f, value)
	c.Form = finds
	return c
}

func (p page) chip(f facet, value string) chip {
	if f.name() == ofRepository.name() {
		value = p.kept.home(value)
	}
	c := f.chip(value)
	if c.Name == ofTag.name() && p.kept.small(c.Text) != nil {
		c.ID = c.Text
	}
	return c
}

func (p page) linked(it *engine.Item, f facet, value string) chip {
	c := p.chip(f, value)
	if c.Href = p.search(f, c.Value); it.Ended {
		c.Href += "&ended=1"
	}
	return c
}

func (p page) stopped(it *engine.Item, c chip) chip {
	if engine.Faulted(p.applied, p.state, it.ID) {
		c.Class, c.Text, c.Whole = c.Class+" "+toneBad, "! "+c.Text, byFault
	}
	return c
}

func (p page) Labelled(it *engine.Item, tags []string) (all []chip) {
	add := func(f facet, values ...string) {
		for _, value := range values {
			if value != "" {
				all = append(all, p.label(it, f, value))
			}
		}
	}
	add(ofCategory, it.Category)
	add(ofRepository, it.Repository)
	add(ofWorkflow, it.Workflow)
	add(ofTag, tags...)
	return all
}

func (p page) search(f facet, value string) string { return p.kept.search(f, value) }

func (k *kept) chips(it *engine.Item) []chip {
	var out []chip
	for _, f := range facets {
		for _, value := range f.of(k, it) {
			if value != "" {
				out = append(out, f.chip(value))
			}
		}
	}
	return out
}

type where struct {
	at, of int
	next   string
}

func (k *kept) where(it *engine.Item) (w where) {
	chain := k.workflow(it).Chain()
	i := slices.Index(chain, it.Step)
	if i < 0 {
		return w
	}
	w.at, w.of = i+1, len(chain)
	if !it.Ended && w.at < w.of {
		w.next = chain[w.at]
	}
	return w
}

type stand struct {
	Step  chip
	Place string
	Next  *chip
}

func (p page) Stand(it *engine.Item) *stand {
	s, w := &stand{Step: p.stopped(it, p.label(it, ofStep, it.Step))}, p.kept.where(it)
	if w.of != 0 {
		s.Place = fmt.Sprintf("%d of %d", w.at, w.of)
	}
	if w.next != "" {
		next := p.label(it, ofNext, w.next)
		s.Next = &next
	}
	return s
}

type tab struct {
	Label  string
	Href   string
	Count  int
	Active bool
}

type picked struct {
	chip
	Href string
}

type found struct {
	tab
	holds []placed
}

type list struct {
	Tabs    []tab
	Show    string
	Words   string
	NoWords string
	Picked  []picked
	Ended   bool
	Mine    bool
	Hidden  int
	All     int
	Turn    string
	Own     string
	Clear   string
	Short   bool
	Awaits  int
	clip    int
	room    int
	Groups  []found
	Queues  []line
	part
	query url.Values
	at    string
	who   string
	live  *kept
}

func (l *list) here() string { return l.at }

func (l *list) repository() string {
	if names := l.query[ofRepository.name()]; len(names) == 1 {
		return names[0]
	}
	return ""
}

func (l *list) Heading() string {
	if name := l.repository(); name != "" {
		return storiesOf(name)
	}
	return "Stories"
}

func storiesOf(repository string) string { return "Stories of " + repository }

func (l *list) covers(k *kept, e placed) bool {
	return !slices.ContainsFunc(l.query[ofRepository.name()], func(name string) bool { return e.it == nil || !k.belongs(e.it, name) })
}

func (l *list) tab(label, show string) tab {
	return tab{Label: label, Active: show == l.Show, Href: l.changed(func(q url.Values) {
		if q.Del("show"); show != "" {
			q.Set("show", show)
		}
	})}
}

func emptied(show string) string {
	kind, name, _ := strings.Cut(show, "/")
	name, err := url.PathUnescape(name)
	if err != nil || name == "" || len(show) > longest || !slices.Contains(byName, kind) || cloud.ViewAt(kind, name) != show {
		return ""
	}
	return name
}

func within(s string, size int) string {
	if len(s) > size {
		s = s[:size]
	}
	return strings.ToValidUTF8(s, "")
}

func shorten(s string, size int) (string, bool) {
	if r := []rune(s); len(r) > size {
		return string(r[:size]) + "…", true
	}
	return s, false
}

func (l *list) read(k *kept, q url.Values, views []folder) {
	l.query = url.Values{}
	show := q.Get("show")
	if show == engine.InStopped {
		show = engine.InActions
	}
	if emptied(show) != "" || slices.ContainsFunc(views, func(f folder) bool { return f.show == show }) {
		l.Show = show
		l.query.Set("show", show)
	}
	if l.Words = strings.TrimSpace(within(q.Get("q"), longest)); l.Words != "" {
		l.query.Set("q", l.Words)
	}
	if l.Ended = q.Get("ended") != ""; l.Ended {
		l.query.Set("ended", "1")
	}
	if l.Mine = q.Get("mine") != ""; l.Mine {
		l.query.Set("mine", "1")
	}
	for _, f := range facets {
		name := f.name()
		for _, value := range q[name] {
			if value != "" && name == ofRepository.name() {
				value = k.home(value)
			}
			if value == "" || len(l.Picked) == most || slices.Contains(l.query[name], value) {
				continue
			}
			l.query.Add(name, value)
			l.Picked = append(l.Picked, picked{chip: f.chip(value)})
		}
	}
	if kind := q.Get(ofKind.name()); kind == kindStory || kind == kindTask {
		l.query.Set(ofKind.name(), kind)
		l.Picked = append(l.Picked, picked{chip: ofKind.chip(kind)})
	}
	for i, p := range l.Picked {
		l.Picked[i].Href = l.changed(func(q url.Values) {
			q[p.Name] = slices.DeleteFunc(slices.Clone(q[p.Name]), func(v string) bool { return v == p.Value })
		})
	}
	l.NoWords = l.changed(func(q url.Values) { q.Del("q") })
	l.Turn = l.changed(func(q url.Values) {
		if q.Del("ended"); !l.Ended {
			q.Set("ended", "1")
		}
	})
	l.Own = l.changed(func(q url.Values) {
		if q.Del("mine"); !l.Mine {
			q.Set("mine", "1")
		}
	})
	if l.Ended || l.Mine || l.Words != "" || len(l.Picked) != 0 {
		l.Clear = l.changed(func(q url.Values) { maps.DeleteFunc(q, func(name string, _ []string) bool { return name != "show" }) })
	}
}

func (l *list) changed(change func(url.Values)) string {
	q := maps.Clone(l.query)
	change(q)
	return "?" + q.Encode()
}

func (l *list) fits(p page, e placed) bool {
	k := p.kept
	if l.Mine && (e.it == nil || !e.it.Contributes(l.who)) {
		return false
	}
	if l.Words == "" && len(l.Picked) == 0 {
		return true
	}
	text, all, asked := l.reads(k, e)
	for _, one := range l.Picked {
		if one.Name != ofRepository.name() && !slices.Contains(all, one.chip) {
			return false
		}
	}
	if len(asked) == 0 {
		return true
	}
	for _, f := range append(p.heads(e), p.parts(e)...) {
		text += "\n" + strings.ToLower(f.Text)
	}
	text += "\n" + strings.ToLower(p.headline(e))
	return !slices.ContainsFunc(asked, func(word string) bool { return !strings.Contains(text, word) })
}

func (p page) foundIn(e placed) string {
	l, ok := p.Content.(*list)
	if !ok || l.Words == "" {
		return ""
	}
	_, _, asked := l.reads(p.kept, e)
	seen := strings.ToLower(p.headline(e))
	if e.it != nil {
		seen += "\n" + strings.ToLower(e.it.ID)
	}
	parts := append(p.heads(e), p.parts(e)...)
	var named []string
	for _, word := range asked {
		i := slices.IndexFunc(parts, func(f field) bool { return strings.Contains(strings.ToLower(f.Text), word) })
		if i >= 0 && !strings.Contains(seen, word) && !slices.Contains(named, parts[i].Label) {
			named = append(named, parts[i].Label)
		}
	}
	return strings.Join(named, ", ")
}

func (l *list) reads(k *kept, e placed) (text string, all []chip, asked []string) {
	var whole []string
	text = e.queue
	if it := e.it; it != nil {
		all, text = k.chips(it), it.ID+"\n"+it.Title+"\n"+it.Text
		for _, c := range all {
			if c.Name == ofNext.name() {
				whole = append(whole, c.label())
			} else {
				text += "\n" + c.label()
			}
		}
		if it.Repository != "" {
			text += "\n" + ofRepository.chip(k.home(it.Repository)).label()
		}
		if in := k.applied.Inbox(); in.Holds(it) {
			text += "\nsource:" + from(it)
			whole = append(whole, "status:"+in.Standing(it).Name)
		}
		if e.listed() {
			for _, call := range k.calls(it) {
				whole = append(whole, "action:"+call.Kind)
			}
		}
		kind := ofKind.chip(kindOf(it))
		all, whole = append(all, kind), append(whole, kind.label())
	} else {
		for _, said := range e.lines {
			text += "\n" + said.What + "\n" + said.Why
		}
	}
	left := spaced(l.Words)
	for _, label := range whole {
		for label = spaced(label); strings.Contains(left, label); {
			left = strings.Replace(left, label, " ", 1)
		}
	}
	return strings.ToLower(text), all, strings.Fields(left)
}

func spaced(text string) string {
	return " " + strings.Join(strings.Fields(strings.ToLower(text)), " ") + " "
}

func (h *Pages) stories(k *kept, r *http.Request) (string, any, bool) {
	return stories(k, r, h.who(r.Context(), k.id))
}

func stories(k *kept, r *http.Request, who string) (string, any, bool) {
	q := r.URL.Query()
	l := &list{at: k.to(atStories), who: who}
	if l.live = k.lives(r.Context()); l.live != nil {
		k = l.live
	}
	views, backlog := slices.Clone(k.views), k.backlog()
	p := k.sheet()
	l.read(k, q, append(views, backlog))
	l.Awaits = k.awaits
	if name := l.repository(); name != "" {
		l.at, l.Awaits = k.to(inRepository(name)), k.awaited[name]
	}
	whole := l.Show == backlog.show
	if whole {
		views = slices.Insert(views, slices.IndexFunc(views, func(f folder) bool {
			return slices.Contains([]string{engine.InStart, engine.InQueue, engine.InWaiting}, f.kind)
		}), backlog)
	}
	every := l.tab("All", "")
	l.Tabs = []tab{every}
	failed := map[string]bool{}
	var groups []found
	var all []hit
	var open []store.LiveEntry
	var fits map[int]store.LiveCount
	var active []int
	if l.live != nil {
		open, failed = l.entries(p, views)
		var err error
		fits, err = k.live.Counts(l.over(k, nil), open)
		k.fails(err)
	}
	listed := 0
	for i, f := range views {
		g := found{tab: l.tab(f.Label, f.show)}
		if l.live != nil {
			g.Count = fits[i].Fits
			if every.Active || g.Active {
				l.All, listed, active = l.All+fits[i].Covers, listed+g.Count, append(active, i)
			}
		}
		for _, e := range f.entries {
			if l.live != nil {
				break
			}
			if e.it != nil && e.it.Ended {
				if l.query.Has(ofKind.name()) {
					continue
				}
				failed[e.it.ID] = true
			}
			if !l.covers(k, e) {
				continue
			}
			listed := every.Active || g.Active
			if listed {
				l.All++
			}
			if !l.fits(p, e) {
				continue
			}
			g.Count++
			if listed {
				all = append(all, hit{e, len(groups)})
			}
		}
		if f.show != backlog.show {
			every.Count += g.Count
		}
		if g.Active || len(f.entries) != 0 && !(whole && f.kind == backlog.kind) {
			l.Tabs = append(l.Tabs, g.tab)
		}
		groups = append(groups, g)
	}
	if !slices.ContainsFunc(l.Tabs, func(t tab) bool { return t.Active }) {
		l.Tabs = append(l.Tabs, l.tab(emptied(l.Show), l.Show))
	}
	ended, over := found{tab: tab{Label: "Ended"}}, l.over(k, failed)
	covered, fitting := 0, 0
	if every.Active || l.Ended || l.Words != "" {
		covered, fitting = k.countsOver(l, over)
	}
	over.Only = true
	named := 0
	if l.Words != "" {
		_, named = k.countsOver(l, over)
	}
	if over.Only = !l.Ended; every.Active {
		l.All += covered
		l.Hidden = fitting - named
	}
	if ended.Count = fitting; !l.Ended {
		ended.Count = named
	}
	groups = append(groups, ended)
	every.Count += ended.Count
	l.Tabs[0] = every
	for _, held := range k.queues() {
		if cloud.ViewAt(engine.InQueue, held.Queue) == l.Show {
			l.Queues = []line{held}
		}
	}
	at := maps.Clone(l.query)
	at.Set("page", q.Get("page"))
	if l.live == nil {
		listed = len(all)
	}
	rest := 0
	if every.Active {
		rest = ended.Count
	}
	i := pointed(q, all, hit.key)
	if l.live != nil && q.Has(atItem) {
		var err error
		i, err = k.live.EntryAt(l.over(k, nil), open, active, q.Get(atItem))
		k.fails(err)
	}
	if i < 0 && rest != 0 && q.Has(atItem) {
		at, err := k.endedOnes().StoryAt(over, q.Get(atItem))
		k.fails(err)
		if at >= 0 {
			i = listed + at
		}
	}
	if i >= 0 {
		at.Set("page", fmt.Sprint(i/rows+1))
	}
	from, to, part := cutAt(listed+rest, rows, at, "page")
	l.part = part
	if l.live != nil {
		hits, err := k.live.Page(l.over(k, nil), over, open, active, rest != 0, from, rows)
		k.fails(err)
		all = l.shown(k, views, hits)
	} else {
		all = all[min(from, listed):min(to, listed)]
	}
	if to > listed && l.live == nil {
		ids, err := k.stock.Stories(over, max(from, listed)-listed, to-max(from, listed))
		k.fails(err)
		for _, it := range k.items(ids...) {
			all = append(all, hit{placed{it: it}, len(groups) - 1})
		}
	}
	last := -1
	for _, h := range all {
		if h.group != last {
			l.Groups, last = append(l.Groups, groups[h.group]), h.group
		}
		g := &l.Groups[len(l.Groups)-1]
		g.holds = append(g.holds, h.placed)
	}
	return l.Heading(), l, true
}

func (l *list) over(k *kept, not map[string]bool) store.Stories {
	says := func(kind string) string { return spaced(ofKind.name() + ":" + kind) }
	f := store.Stories{Kind: l.query.Get(ofKind.name()), OfTask: says(kindTask), OfOther: says(kindStory), Stands: l.query[ofStep.name()], Categories: l.query[ofCategory.name()], Flows: l.query[ofWorkflow.name()],
		Tags: l.query[ofTag.name()], Homes: l.query[ofRepository.name()], Own: k.own(), Ours: k.ours(), Status: map[string]string{}, Not: slices.Collect(maps.Keys(not)), Named: l.Words,
		Labels: store.StoryLabels{Stands: ofStep.name(), Category: ofCategory.name(), Flow: ofWorkflow.name(), Repository: ofRepository.name(), Tag: ofTag.name()},
		Agents: l.query[ofAssignee.name()], Machines: l.query[ofMachine.name()], Next: l.query[ofNext.name()], Nobody: l.Mine && l.who == ""}
	if l.Words != "" {
		f.Words = spaced(l.Words)
	}
	if l.Mine {
		f.Mine = l.who
	}
	if in := k.applied.Inbox(); in != nil {
		f.Inbox = in.Workflow
		for _, s := range slices.Backward(in.Status) {
			for _, step := range s.Steps {
				f.Status[step] = strings.TrimSpace(spaced(s.Name))
			}
		}
	}
	return f
}

func (k *kept) countsOver(l *list, f store.Stories) (covered, fitting int) {
	covered, fitting, err := k.endedOnes().CountStories(f)
	k.fails(err)
	for _, of := range []facet{ofAssignee, ofMachine, ofNext} {
		if l.query.Has(of.name()) {
			return covered, 0
		}
	}
	if l.Mine && l.who == "" {
		return covered, 0
	}
	return covered, fitting
}

func (k *kept) words(it *engine.Item) string {
	text := it.ID + "\n" + it.Title + "\n" + it.Text
	for _, c := range k.chips(it) {
		if c.Name != ofNext.name() {
			text += "\n" + c.label()
		}
	}
	return strings.ToLower(text)
}

type hit struct {
	placed
	group int
}

func kindOf(it *engine.Item) string {
	if it.IsTask() {
		return kindTask
	}
	return kindStory
}

func (l *list) items() (all []*engine.Item) {
	for _, g := range l.Groups {
		for _, e := range g.holds {
			all = append(all, e.it)
		}
	}
	return all
}

func (p page) Found(g found) table {
	l := p.Content.(*list)
	p = p.lives()
	t := table{Name: g.Label, query: l.query}
	if !l.Short {
		return p.entries(t, g.holds)
	}
	for _, e := range g.holds {
		if e.it == nil {
			t.Rows = append(t.Rows, p.entries(table{query: l.query}, []placed{e}).Rows...)
			continue
		}
		t.Rows = append(t.Rows, p.shortRow(l, e))
	}
	return t
}

func (l *list) shortened(draw func() ([]byte, error)) (body []byte, err error) {
	count, tagged := 0, false
	for _, g := range l.Groups {
		count += len(g.holds)
		tagged = tagged || slices.ContainsFunc(g.holds, func(e placed) bool { return e.it != nil && len(e.it.Tags) != 0 })
	}
	l.Short = true
	for _, l.clip = range []int{clipped, shorter} {
		if body, err = draw(); err != nil || !tagged {
			return body, err
		}
		if l.room = (limit-len(body))/count - markup; l.room >= roomy {
			break
		}
		if l.clip != shorter {
			l.room = 0
		}
	}
	if l.room <= 0 {
		return body, nil
	}
	return draw()
}

func (p page) shortly(it *engine.Item) cell {
	return plain(p.stopped(it, ofStep.chip(it.Step)))
}

func worded(who [][]chip) (all [][]chip) {
	for _, name := range who {
		words := chip{Look: "name", Class: name[0].Class, Text: name[0].Text, Works: name[0].Works}
		for _, part := range name[1:] {
			words.Class, words.Text = "", words.Text+"@"+part.Text
		}
		all = append(all, []chip{words})
	}
	return all
}

func (k *kept) queues() []line {
	held := map[string]line{}
	if set := k.applied.Sets[k.applied.Current]; set != nil {
		for name := range set.Queues {
			held[name] = line{Queue: name, What: "queue " + name + " holds nothing"}
		}
	}
	for _, l := range k.status.Queues {
		held[l.Queue] = l
	}
	var out []line
	for _, name := range slices.Sorted(maps.Keys(held)) {
		out = append(out, held[name])
	}
	return out
}

func busy(it *engine.Item) bool {
	return slices.ContainsFunc(slices.Collect(maps.Values(it.Open)), func(a engine.Attempt) bool { return a.Worker != "" })
}

func workers(k *kept, it *engine.Item) []string {
	var out []string
	for _, a := range it.Open {
		if a.Worker != "" {
			out = append(out, k.called(a.Where()))
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

func (k *kept) checks(it *engine.Item) string {
	if it.Ended {
		return ""
	}
	waits := map[string][]string{}
	skipped := map[string]bool{}
	for _, key := range slices.Sorted(maps.Keys(it.Open)) {
		if open := it.Open[key]; open.Gate != "" {
			if a, answered := k.given[open.Event()]; answered {
				waits[open.Gate] = append(waits[open.Gate], "a machine to take the answer of "+a.By)
			}
		}
	}
	for _, l := range k.now[it.ID] {
		if _, answered := k.given[l.Ask]; answered {
			continue
		}
		if l.due.Kind == engine.KindStand {
			continue
		}
		if l.due.Kind == engine.KindSkip {
			skipped[l.Gate] = true
		} else if who := awaited(it, l); l.Gate != "" && !slices.Contains(waits[l.Gate], who) {
			waits[l.Gate] = append(waits[l.Gate], who)
		}
	}
	all, passed := 0, 0
	var said []string
	for _, g := range k.book.Standing(it.ID) {
		if g.Verdict == engine.Skipped || skipped[g.Gate] {
			continue
		}
		all++
		switch {
		case g.Verdict == engine.Passed:
			passed++
		case g.Verdict == engine.Failed:
			said = append(said, g.Gate+" failed")
		case g.Verdict == engine.Cannot:
			said = append(said, g.Gate+" cannot judge")
		case len(waits[g.Gate]) != 0:
			said = append(said, g.Gate+" waits for "+strings.Join(waits[g.Gate], " and "))
		}
	}
	if all == 0 {
		return ""
	}
	return strings.Join(append([]string{fmt.Sprintf("%d of %d passed", passed, all)}, said...), ", ")
}

func awaited(it *engine.Item, l line) string {
	of := l.due
	for _, open := range it.Open {
		if open.Gate == l.Gate && open.Part == l.Part {
			of = open.Action
		}
	}
	if of.Kind == engine.KindAsk {
		return "an answer from outside"
	}
	return cmp.Or(of.Person, of.Agent, "the command "+of.Command)
}
