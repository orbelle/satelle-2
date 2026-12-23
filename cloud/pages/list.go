package pages

import (
	"cmp"
	"fmt"
	"hash/fnv"
	"html/template"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/orbelle/satelle/v2/engine"
)

const (
	longest  = 200
	most     = 10
	crowded  = 600
	perChip  = 40
	why      = 160
	clipped  = 100
	passage  = 2000
	hues     = 9
	firstHue = 170
	hueStep  = 10

	viewAll     = ""
	viewStories = "stories"
	viewTasks   = "tasks"
	viewQueues  = "queues"
)

type facet struct {
	label string
	of    func(*engine.Item) []string
	dress func(*chip)
}

var facets = []facet{
	{"Step", func(it *engine.Item) []string { return []string{it.Step} }, func(c *chip) { c.Key = "status" }},
	{"Category", func(it *engine.Item) []string { return []string{it.Category} }, func(c *chip) { c.Class = "kv-category" }},
	{"Workflow", func(it *engine.Item) []string { return []string{it.Workflow} }, hue},
	{"Assignee", assignees, func(c *chip) { c.Class = "kv-assignee" }},
	{"Repository", func(it *engine.Item) []string { return []string{it.Repository} }, func(*chip) {}},
	{"Tag", func(it *engine.Item) []string { return it.Tags }, split},
}

type chip struct {
	Name  string
	Value string
	Key   string
	Text  string
	Class string
}

func hue(c *chip) {
	h := fnv.New32a()
	h.Write([]byte(c.Value))
	c.Class = fmt.Sprintf("hue-%d", firstHue+hueStep*(h.Sum32()%hues))
}

func split(c *chip) {
	if key, rest, ok := strings.Cut(c.Value, ":"); ok && key != "" {
		c.Key, c.Text = key, rest
	}
}

func assignees(it *engine.Item) []string {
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

func chips(it *engine.Item) []chip {
	var out []chip
	for _, f := range facets {
		for _, value := range f.of(it) {
			if value != "" {
				out = append(out, f.chip(value))
			}
		}
	}
	return out
}

type sign struct {
	Class string
	Sign  string
	Word  string
	Text  string
}

type reached struct {
	Step  string
	Class string
	Here  bool
	Signs []sign
}

type detail struct {
	ID      string
	Now     []line
	Chips   []chip
	Text    string
	Cut     bool
	Carries []engine.Carried
	More    int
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
	Label string
	Href  string
	Count int
	Table table
}

type list struct {
	Tabs    []tab
	Show    string
	Words   string
	NoWords string
	Picked  []picked
	Ended   bool
	Hidden  int
	All     int
	Turn    string
	Clear   string
	Short   bool
	Groups  []found
	Queues  []line
	part
	query url.Values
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

func (l *list) read(q url.Values) {
	l.query = url.Values{}
	if show := q.Get("show"); slices.Contains([]string{viewStories, viewTasks, viewQueues}, show) {
		l.Show = show
		l.query.Set("show", show)
	}
	if l.Show == viewQueues {
		return
	}
	if l.Words = strings.TrimSpace(within(q.Get("q"), longest)); l.Words != "" {
		l.query.Set("q", l.Words)
	}
	if l.Ended = q.Get("ended") != ""; l.Ended {
		l.query.Set("ended", "1")
	}
	for _, f := range facets {
		name := f.name()
		for _, value := range q[name] {
			if value == "" || len(l.Picked) == most || slices.Contains(l.query[name], value) {
				continue
			}
			l.query.Add(name, value)
			l.Picked = append(l.Picked, picked{chip: f.chip(value)})
		}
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
	if l.Ended || l.Words != "" || len(l.Picked) != 0 {
		l.Clear = l.changed(func(q url.Values) { maps.DeleteFunc(q, func(name string, _ []string) bool { return name != "show" }) })
	}
}

func (l *list) changed(change func(url.Values)) string {
	q := maps.Clone(l.query)
	change(q)
	return "?" + q.Encode()
}

func (l *list) fits(it *engine.Item) bool {
	if l.Words == "" && len(l.Picked) == 0 {
		return true
	}
	all := chips(it)
	for _, p := range l.Picked {
		if !slices.Contains(all, p.chip) {
			return false
		}
	}
	text := it.ID + "\n" + it.Title + "\n" + it.Text
	for _, c := range all {
		text += "\n" + c.Key + ":" + c.Text
	}
	text = strings.ToLower(text)
	return !slices.ContainsFunc(strings.Fields(strings.ToLower(l.Words)), func(word string) bool { return !strings.Contains(text, word) })
}

func stories(k *kept, r *http.Request) (string, any, bool) {
	q := r.URL.Query()
	l := &list{}
	l.read(q)
	queues := k.queues()
	tabs := map[string]*tab{
		viewAll:     {Label: "All", Href: "?"},
		viewStories: {Label: "Stories", Href: "?show=" + viewStories},
		viewTasks:   {Label: "Tasks", Href: "?show=" + viewTasks},
		viewQueues:  {Label: "Queues", Href: "?show=" + viewQueues, Count: len(queues)},
	}
	for _, it := range k.state.Items {
		kind := kindOf(it)
		if !it.Ended {
			tabs[viewAll].Count++
			tabs[kind].Count++
		}
		if l.Show == viewAll || l.Show == kind {
			l.All++
		}
	}
	tabs[l.Show].Active = true
	for _, view := range []string{viewAll, viewStories, viewTasks, viewQueues} {
		l.Tabs = append(l.Tabs, *tabs[view])
	}
	at := maps.Clone(l.query)
	if l.Show == viewQueues {
		l.Queues = queues
		return "Stories", l, true
	}
	var all []hit
	var groups []found
	add := func(g found, items []*engine.Item) {
		for _, it := range items {
			if (l.Show == viewAll || l.Show == kindOf(it)) && l.fits(it) {
				all = append(all, hit{it, len(groups)})
				g.Count++
			}
		}
		groups = append(groups, g)
	}
	for _, f := range k.views {
		var items []*engine.Item
		for _, e := range f.entries {
			if e.it != nil {
				items = append(items, e.it)
			}
		}
		add(found{Label: f.Label, Href: k.to(f.at)}, items)
	}
	open := len(all)
	var ended []*engine.Item
	for _, id := range slices.Backward(k.state.Order) {
		if it := k.state.Items[id]; it.Ended {
			ended = append(ended, it)
		}
	}
	add(found{Label: "Ended"}, ended)
	if l.Hidden = len(all) - open; !l.Ended {
		all = all[:open]
	}
	at.Set("page", q.Get("page"))
	opened := q.Get("open")
	if i := slices.IndexFunc(all, func(h hit) bool { return h.it.ID == cmp.Or(opened, q.Get("shut")) }); i >= 0 {
		at.Set("page", fmt.Sprint(i/rows+1))
	}
	all, l.part = cut(all, rows, at, "page")
	last := -1
	for _, h := range all {
		if h.group != last {
			g := groups[h.group]
			g.Table = table{Name: g.Label, Class: "stories", Heads: []string{"ID", "Title", "Status", "Progress", "Updated"}}
			l.Groups, last = append(l.Groups, g), h.group
		}
		t := &l.Groups[len(l.Groups)-1].Table
		t.Rows = append(t.Rows, k.row(h.it, h.it.ID == opened))
	}
	return "Stories", l, true
}

type hit struct {
	it    *engine.Item
	group int
}

func kindOf(it *engine.Item) string {
	if it.Queue != "" {
		return viewTasks
	}
	return viewStories
}

func (l *list) rows() (all []row) {
	for _, g := range l.Groups {
		all = append(all, g.Table.Rows...)
	}
	return all
}

func (l *list) shorten() {
	l.Short = true
	for _, g := range l.Groups {
		for i, r := range g.Table.Rows {
			g.Table.Rows[i] = row{Cells: r.short}
		}
	}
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

func (k *kept) row(it *engine.Item, open bool) row {
	all := chips(it)
	step := all[0]
	step.Class = k.stands(it)
	all = all[1:]
	title := cell{Turn: cmp.Or(it.Title, it.ID), Note: k.mark(it)}
	size := 0
	for i, c := range all {
		if size += perChip + len(template.HTMLEscapeString(c.Value)); size > crowded {
			title.More = len(all) - i
			break
		}
		title.Chips = append(title.Chips, c)
	}
	progress := cell{Boxes: k.progress(it)}
	for _, l := range k.now[it.ID] {
		text, _ := shorten(strings.TrimSuffix(l.Says()+": "+l.Why, ": "), why)
		progress.Now = append(progress.Now, line{What: text, Worker: l.Worker})
	}
	moved := cell{Class: "updated", Ago: it.Entered}
	out := row{Key: "s-" + it.ID, Value: it.ID, Open: open, Cells: []cell{{Class: "id", Copy: it.ID}, title, {Badge: &step}, progress, moved}}
	short, _ := shorten(title.Turn, clipped)
	out.short = []cell{{Class: "id", Text: it.ID}, {Class: "brief", Href: page{Base: Address(k.id)}.Story(it.ID), Text: short, Note: title.Note}, {Text: step.Text}, {}, moved}
	if open {
		d := &detail{ID: it.ID, Now: k.now[it.ID], Chips: all, Carries: it.Carries[:min(some, len(it.Carries))]}
		d.Text, d.Cut = shorten(it.Text, passage)
		d.More = len(it.Carries) - len(d.Carries)
		out.Story = d
	}
	return out
}

func (k *kept) stands(it *engine.Item) string {
	flow := k.workflow(it)
	switch {
	case it.Ended:
		return "st-terminal"
	case flow.Steps[it.Step].Park, it.Paused != nil:
		return "st-park"
	case it.Step == flow.Start:
		return "st-start"
	}
	return "st-active"
}

func workers(it *engine.Item) []string {
	var out []string
	for _, a := range it.Open {
		if a.Worker != "" {
			out = append(out, a.Worker)
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

func (k *kept) progress(it *engine.Item) []reached {
	trail := slices.Clone(k.trails[it.ID])
	flow := k.workflow(it)
	chain := steps(flow, flow.Start)
	place := func(b *box) int {
		if i := slices.Index(chain, b.Step); i >= 0 {
			return i
		}
		return len(chain)
	}
	slices.SortStableFunc(trail, func(a, b *box) int { return place(a) - place(b) })
	var out []reached
	for _, b := range trail {
		s := reached{Step: b.Step, Here: b.Step == it.Step && !it.Ended}
		gates := b.gates
		if s.Here {
			gates = k.book.Standing(it.ID)
			s.Class = "here"
			if len(workers(it)) != 0 {
				s.Class = "here busy"
			}
		}
		s.Signs = b.signs(it, gates, s.Here)
		out = append(out, s)
	}
	return out
}

func (b *box) signs(it *engine.Item, gates []engine.Standing, here bool) []sign {
	var out []sign
	passed := 0
	for _, g := range gates {
		switch {
		case here && g.Running && slices.ContainsFunc(slices.Collect(maps.Values(it.Open)), func(a engine.Attempt) bool { return a.Gate == g.Gate && a.Worker != "" }):
			out = append(out, sign{"run", "▶", "running", g.Gate})
		case here && g.Running:
			out = append(out, sign{"warn", "?", "asked", g.Gate})
		case g.Verdict == engine.Passed:
			passed++
		case g.Verdict == engine.Failed:
			out = append(out, sign{"fail", "✗", "failed", g.Gate})
		case g.Verdict == engine.Cannot:
			out = append(out, sign{"warn", "!", "cannot judge", g.Gate})
		}
	}
	if passed != 0 {
		out = slices.Insert(out, 0, sign{"ok", "✓", "passed", fmt.Sprint(passed)})
	}
	if b.Skipped && !here {
		out = append(out, sign{"", "", "", "skipped"})
	}
	if b.Back != 0 {
		out = append(out, sign{"fail", "↩", "sent back", fmt.Sprint(b.Back)})
	}
	if b.Aside != 0 {
		out = append(out, sign{"warn", "‖", "set aside", fmt.Sprint(b.Aside)})
	}
	return out
}
