package pages

import (
	"cmp"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
)

const (
	atMachines    = "machines"
	atAgents      = "agents"
	atMembers     = "members"
	atStatus      = "status"
	atStories     = "stories"
	atEpics       = "epics"
	atPerformance = "performance"
	atActions     = engine.InActions

	inNext = "next"

	shown = 10
)

var byName = []string{engine.InBefore, engine.InStart, engine.InQueue}

type placed struct {
	it    *engine.Item
	queue string
	lines []line
	held  *engine.Held
	kind  string
	view  string
	holds int
}

func (e placed) key() string {
	if e.it == nil {
		return queueKey(e.queue)
	}
	return e.it.ID
}

func queueKey(name string) string { return "queue-" + name }

func (e placed) moves() bool {
	return e.it != nil && (e.held != nil || e.it.Paused != nil || slices.ContainsFunc(e.lines, func(l line) bool { return l.Aside }))
}

func (e placed) acts() bool {
	return e.moves() || e.action() || e.it != nil && (!e.it.Ended && !e.it.IsTask() || slices.ContainsFunc(e.lines, func(l line) bool { return l.Ask != 0 }))
}

func (k *kept) turn(e placed) string {
	switch {
	case e.kind == engine.InStopped:
		return engine.ForOrchestrator
	case e.kind != engine.InActions:
		return ""
	case e.it == nil:
		return engine.ForPerson
	}
	all := questions(e.it)
	left := slices.DeleteFunc(slices.Clone(all), func(question uint64) bool { _, answered := k.given[question]; return answered })
	switch {
	case len(all) != 0 && len(left) == 0:
		return ""
	case len(left) != 0 && !slices.ContainsFunc(left, func(question uint64) bool { return !unmarked(e.it, question) }):
		return engine.ForOrchestrator
	}
	return engine.ForPerson
}

func unmarked(it *engine.Item, question uint64) bool {
	if it.Call != nil && it.Call.ID == question {
		return it.Call.Unmarked()
	}
	return slices.ContainsFunc(slices.Collect(maps.Values(it.Open)), func(a engine.Attempt) bool {
		return a.Event() == question && a.Call != nil && a.Call.Unmarked()
	})
}

func (e placed) about() string {
	if e.it == nil {
		return e.queue
	}
	return e.it.ID
}

func (e placed) runs() []line {
	return slices.DeleteFunc(slices.Clone(e.lines), func(l line) bool { return l.Worker == "" })
}

func (e placed) carries() []engine.Carried {
	if e.it != nil {
		return e.it.Carries
	}
	return e.lines[0].Carries
}

func (e placed) dot() cell {
	c := cell{Class: "mark", Text: e.view, Tone: toneOff}
	switch {
	case e.kind == engine.InRunning:
		c.Tone = toneGood
	case e.kind == engine.InHold, e.kind == engine.InBefore:
		c.Tone = toneSome
	}
	return c
}

func (e placed) age() cell {
	c := cell{Class: "updated"}
	if e.action() {
		c.Ago = e.it.Call.At
		return c
	}
	lines := e.runs()
	if len(lines) == 0 {
		lines = e.lines
	}
	for _, l := range lines {
		if c.Ago.IsZero() || !l.Since.IsZero() && l.Since.Before(c.Ago) {
			c.Ago = l.Since
		}
	}
	if c.Ago.IsZero() && e.it != nil {
		if c.Ago = e.it.Entered; e.kind == inNext {
			c.Ago = e.it.Since
		}
	}
	if c.Ago.IsZero() {
		c.Text = none
	}
	return c
}

type folder struct {
	Label   string
	Empty   string
	kind    string
	at      string
	show    string
	room    *engine.Intake
	entries []placed
}

func (f folder) Size() string { return fmt.Sprint(f.number()) }

func (f folder) number() int {
	if f.room != nil {
		return f.room.Waiting
	}
	return len(f.entries)
}

type label struct {
	Name  string
	Href  string
	Count int
}

type labels struct {
	all   []label
	first int
}

func (l labels) First() []label { return l.all[:l.first] }

func (l labels) Others() []label { return l.all[l.first:] }

func filterAt(show, open string) string {
	q := url.Values{"show": {show}}
	if open != "" {
		q.Set("open", open)
	}
	return atStories + "?" + q.Encode()
}

func queueAt(name string) string {
	return filterAt(cloud.ViewAt(engine.InQueue, name), queueKey(name))
}

func (k *kept) to(path string) string { return Address(k.id) + path }

func (k *kept) leads(key string) string {
	for _, f := range k.views {
		if slices.ContainsFunc(f.entries, func(e placed) bool { return e.key() == key }) {
			if f.at == atActions {
				return f.at + "?" + url.Values{"open": {key}}.Encode()
			}
			return filterAt(f.show, key)
		}
	}
	return ""
}

func (k *kept) view(kind string) *folder {
	return &k.views[slices.IndexFunc(k.views, func(f folder) bool { return f.kind == kind })]
}

func (k *kept) sort(due []engine.Action) {
	held := map[string]*engine.Held{}
	for i, h := range k.status.Held {
		held[h.ID] = &k.status.Held[i]
	}
	offers := map[string][]line{engine.InActions: k.status.Person, engine.InStopped: k.status.Orchestrator}
	for kind, lines := range offers {
		offers[kind] = slices.DeleteFunc(slices.Clone(lines), func(l line) bool { return l.Item != "" })
	}
	back := engine.HoldsBack(k.applied, k.state)
	k.views, k.placed = nil, map[string]placed{}
	for _, v := range engine.Views(k.applied, k.state, due, time.Now(), k.gone) {
		if v.Kind == engine.InStopped {
			v.Label = k.view(engine.InActions).Label
		}
		f := folder{Label: v.Label, kind: v.Kind, show: cloud.ViewAt(v.Kind, v.Name), at: atActions, room: v.Room}
		switch v.Kind {
		case engine.InActions:
			f.Empty = "Nothing waits for an answer."
		case engine.InRunning:
			f.Empty = "Nothing runs."
		}
		if v.Kind != engine.InActions {
			f.at = filterAt(f.show, "")
		}
		for _, e := range v.Entries {
			if e.ID == "" {
				f.entries = append(f.entries, placed{queue: e.Queue, lines: offers[v.Kind][:1], kind: v.Kind, view: v.Label})
				offers[v.Kind] = offers[v.Kind][1:]
				continue
			}
			lines := k.now[e.ID]
			if held[e.ID] != nil {
				lines = slices.DeleteFunc(slices.Clone(lines), func(l line) bool { return l.Due })
			}
			f.entries = append(f.entries, placed{it: k.state.Items[e.ID], lines: lines, held: held[e.ID], kind: v.Kind, view: v.Label, holds: back[e.ID]})
		}
		k.views = append(k.views, f)
	}
	k.shift()
	stopped, actions, waiting := *k.view(engine.InStopped), k.view(engine.InActions), k.view(engine.InWaiting)
	for _, e := range stopped.entries {
		into := actions
		if e.it != nil && e.it.Trial != nil {
			into = waiting
		}
		e.view = into.Label
		into.entries = append(into.entries, e)
	}
	k.views = slices.DeleteFunc(k.views, func(f folder) bool { return f.kind == engine.InStopped })
	for _, f := range k.views {
		for _, e := range f.entries {
			k.placed[e.key()] = e
		}
	}
	k.next = k.coming(due)
	k.open = 0
	categories, tags, carried := map[string]int{}, map[string]int{}, map[string]int{}
	for _, it := range k.state.Items {
		if it.Ended {
			continue
		}
		story := 1
		if it.IsTask() {
			story = 0
		}
		k.open += story
		categories[it.Category]++
		for _, tag := range slices.Compact(slices.Sorted(slices.Values(k.tags(it)))) {
			tags[tag]++
			carried[tag] += story
		}
	}
	k.menu = k.labels(categories, tags, func(tag string) bool { return carried[tag] < 2 })
	k.epics = k.counted()
}

func (k *kept) coming(due []engine.Action) folder {
	f := folder{Label: "Next", Empty: "Nothing comes next.", kind: inNext}
	var idle []string
	for _, v := range k.views {
		if !slices.Contains([]string{engine.InBefore, engine.InStart, engine.InQueue, engine.InWaiting}, v.kind) {
			continue
		}
		for _, e := range v.entries {
			idle = append(idle, e.it.ID)
		}
	}
	for _, id := range engine.Coming(k.applied, k.state, due, time.Now(), idle) {
		e := k.placed[id]
		e.kind, e.view = f.kind, f.Label
		f.entries = append(f.entries, e)
	}
	return f
}

func (k *kept) forPerson() bool {
	return slices.ContainsFunc(k.view(engine.InActions).entries, func(e placed) bool { return k.turn(e) == engine.ForPerson })
}

func (k *kept) active() []count {
	actions := count{Label: "open actions", Size: k.view(engine.InActions).number()}
	if k.forPerson() {
		actions.Tone = toneSome
	}
	return []count{actions, {Label: "running", Size: k.view(engine.InRunning).number()}, {Label: "next", Size: k.next.number()}}
}

func (k *kept) shift() {
	if len(k.answered)+len(k.again) == 0 {
		return
	}
	var opened, answered []placed
	for i := range k.views {
		f := &k.views[i]
		f.entries = slices.DeleteFunc(f.entries, func(e placed) bool {
			if e.it == nil || e.it.Ended {
				return false
			}
			if call := k.again[e.it.ID]; call != nil {
				it := *e.it
				it.Call, e.it = call, &it
				opened = append(opened, e)
				return true
			}
			_, all := k.replying(e.it)
			if all = all && f.kind == engine.InActions; all {
				answered = append(answered, e)
			}
			return all
		})
	}
	move := func(f *folder, all []placed, place func(e placed) int) {
		if len(all) == 0 {
			return
		}
		for _, e := range all {
			e.kind, e.view = f.kind, f.Label
			f.entries = append(f.entries, e)
		}
		slices.SortStableFunc(f.entries, func(a, b placed) int { return place(a) - place(b) })
	}
	order := map[string]int{}
	for i, id := range k.state.Order {
		order[id] = i
	}
	needs := slices.IndexFunc(k.views, func(f folder) bool { return f.kind == engine.InActions })
	move(&k.views[needs], opened, func(e placed) int {
		switch {
		case e.it == nil:
			return 2 * len(order)
		case e.it.Call != nil && e.it.Call.Mark != "":
			return order[e.it.ID]
		}
		return len(order) + order[e.it.ID]
	})
	move(&k.views[len(k.views)-1], answered, func(e placed) int { return -e.holds })
}

func (k *kept) tags(it *engine.Item) []string {
	set := k.applied.Sets[k.applied.Current]
	if set == nil || set.Depends.Tag == "" {
		return it.Tags
	}
	return slices.DeleteFunc(slices.Clone(it.Tags), func(tag string) bool { return strings.HasPrefix(tag, set.Depends.Tag+":") })
}

func (k *kept) entry(key string) (placed, bool) {
	if e, ok := k.placed[key]; ok {
		return e, true
	}
	for _, l := range k.queues() {
		if queueKey(l.Queue) == key {
			return placed{queue: l.Queue, lines: []line{l}, view: l.Queue}, true
		}
	}
	return placed{}, false
}

func (k *kept) opens(r *http.Request) []string {
	key := strings.TrimPrefix(r.URL.Query().Get("open"), above)
	if _, id, ok := nested(key); ok {
		key = id
	}
	e, ok := k.entry(key)
	switch {
	case !ok:
		return nil
	case e.it == nil:
		return []string{e.about()}
	case !e.acts():
		return k.answer(e.it)
	}
	return append(k.answer(e.it), e.it.ID)
}

func (k *kept) labels(categories, tags map[string]int, rare func(tag string) bool) (l labels) {
	var seldom []label
	of := func(f facet, value string, n int) label { return label{f.chip(value).label(), k.search(f, value), n} }
	for value, n := range categories {
		if value != "" {
			l.all = append(l.all, of(ofCategory, value, n))
		}
	}
	for value, n := range tags {
		switch {
		case value == "":
		case rare(value):
			seldom = append(seldom, of(ofTag, value, n))
		default:
			l.all = append(l.all, of(ofTag, value, n))
		}
	}
	for _, some := range [][]label{l.all, seldom} {
		slices.SortFunc(some, func(a, b label) int { return cmp.Or(b.Count-a.Count, strings.Compare(a.Name, b.Name)) })
	}
	l.first = min(shown, len(l.all))
	l.all = append(l.all, seldom...)
	return l
}

type viewed struct {
	folder
	Param   string
	Href    string
	entries []placed
	names   []string
	part
}

func (k *kept) viewed(f folder, r *http.Request, param string) viewed {
	q := r.URL.Query()
	key := cmp.Or(q.Get("open"), q.Get("shut"))
	if i := slices.IndexFunc(f.entries, func(e placed) bool { return e.key() == key }); i >= 0 {
		q.Set(param, fmt.Sprint(i/some+1))
	}
	v := viewed{folder: f, Param: param}
	if f.at != "" {
		v.Href = k.to(f.at)
	}
	if slices.ContainsFunc(f.entries, func(e placed) bool { return e.key() == key }) {
		v.names = k.opens(r)
	}
	v.entries, v.part = cut(f.entries, some, q, param)
	return v
}

func (v viewed) here() string { return v.Href }

func (v viewed) about() []string { return v.names }

type current struct {
	base   string
	sent   []string
	Groups []viewed
}

func (c current) here() string { return c.base }

func (c current) about() (names []string) {
	for _, id := range c.sent {
		names = append(names, withBack(strings.TrimPrefix(id, unseen))...)
	}
	for _, v := range c.Groups {
		names = append(names, v.about()...)
	}
	return names
}

func now(k *kept, r *http.Request) (string, any, bool) {
	return "Active", current{base: k.to(""), sent: sentBy(r), Groups: []viewed{
		k.viewed(*k.view(engine.InActions), r, "actions"), k.viewed(*k.view(engine.InRunning), r, "running"), k.viewed(k.next, r, "coming"),
	}}, true
}

func actions(k *kept, r *http.Request) (string, any, bool) {
	v := k.viewed(*k.view(engine.InActions), r, "page")
	return v.Label, v, true
}

type plant struct {
	at      string
	Line    []string
	Remotes []engine.RemoteStanding
	Open    []*engine.RemoteRun
	Off     bool
	names   []string
}

func (p plant) here() string { return p.at }

func (p plant) about() []string { return p.names }

func plants(k *kept, r *http.Request) (string, any, bool) {
	p := plant{at: k.to(atMachines), names: k.opens(r), Remotes: k.applied.RemoteStandings(k.state), Open: k.state.OpenRemotes(), Off: k.state.Off}
	if full := k.status.Next.Full; full != nil {
		p.Line = full.Waits[:min(some, len(full.Waits))]
	}
	for _, r := range p.Remotes {
		p.names = append(p.names, r.Name)
	}
	for _, r := range p.Open {
		p.names = append(p.names, r.ID)
	}
	if len(p.Remotes)+len(p.Open) != 0 {
		p.names = append(p.names, cloud.Remotes)
	}
	for _, s := range k.schedules() {
		if !slices.Contains(p.names, s.Name) {
			p.names = append(p.names, s.Name)
		}
	}
	return "Machines", p, true
}

func crew(k *kept, _ *http.Request) (string, any, bool) {
	return "Agents", plant{at: k.to(atAgents)}, true
}

func health(k *kept, _ *http.Request) (string, any, bool) {
	return "Status", plant{at: k.to(atStatus)}, true
}

type place struct {
	Label  string
	Href   string
	Number string
	Tone   string
	Counts []count
	Active bool
}

func (p place) Says() string {
	var said []string
	for _, c := range p.Counts {
		said = append(said, fmt.Sprintf("%s: %d", c.Label, c.Size))
	}
	return strings.Join(said, ", ")
}

type section struct {
	Name   string
	Places []place
}

func (p page) Views() []section {
	here := ""
	if c, ok := p.Content.(interface{ here() string }); ok {
		here = c.here()
	}
	add := func(all []place, label, at, number string) []place {
		return append(all, place{Label: label, Href: p.Base + at, Number: number, Active: p.Base+at == here})
	}
	if !p.Sees() {
		var own []place
		if p.access.May(engine.RightFollow) {
			own = add(own, "Your requests", "", "")
		}
		return []section{{Places: add(own, "Members", atMembers, "")}}
	}
	work := add(nil, "Active", "", "")
	work[0].Counts = p.kept.active()
	f := p.kept.view(engine.InActions)
	work = add(work, f.Label, f.at, f.Size())
	if slices.ContainsFunc(f.entries, func(e placed) bool { return e.action() && e.it.Call.Mark != "" && p.kept.turn(e) == engine.ForPerson }) {
		work[len(work)-1].Tone = toneSome
	}
	if asked := engine.NewRequests(p.kept.applied, p.kept.state); asked != nil {
		work = add(work, asked.Label, atInbox, fmt.Sprintf("%d new", len(asked.Entries)))
	}
	if open := engine.AboutProcess(p.state); len(open) != 0 || p.applied.TakesProcess() {
		work = add(work, "Process", atProcess, fmt.Sprint(len(open)))
	}
	work = add(work, "Stories", atStories, fmt.Sprint(p.kept.open))
	var rest []place
	if p.kept.aim() != nil {
		rest = add(rest, "Epics", atEpics, fmt.Sprint(p.Aims()))
	}
	rest = add(rest, "Performance", atPerformance, fmt.Sprint(len(p.kept.homes())))
	if p.machines != 0 {
		rest = add(rest, "Machines", atMachines, fmt.Sprint(p.machines))
	}
	if p.agents != 0 {
		rest = add(rest, "Agents", atAgents, fmt.Sprint(p.agents))
	}
	if p.Manages() {
		rest = add(rest, "Members", atMembers, "")
	}
	return []section{{Places: work}, {Name: "Operations", Places: rest}}
}

func (p page) Labels() labels { return p.menu }

func (p page) Seen() int { return p.machines }

func (p page) Crew() int { return p.agents }

var entryHeads = []string{"", "ID", "Step", "Who", "Title", "Category", "Age"}

func (p page) Entries(v viewed) table {
	t := p.table(v.Param, v.Empty)
	t.Name, t.part = v.Label, v.part
	t.part.query = t.query
	return p.entries(t, "", v.entries)
}

func (p page) Calls(it *engine.Item) table {
	t := p.table("action", "")
	if e := p.kept.placed[it.ID]; e.action() {
		return p.entries(t, "", []placed{e})
	}
	return t
}

func (p page) entries(t table, prefix string, all []placed) table {
	t.lists(entryHeads)
	for _, e := range all {
		r := p.row(prefix+e.key(), "")
		if prefix == "" && e.it != nil {
			r.Key = "s-" + r.Key
		}
		r.Cells = p.closed(e)
		if slices.ContainsFunc(r.Cells, func(c cell) bool { return c.Only }) {
			t.Class = "placed labelled"
		}
		if r.Open {
			p.unfold(&r, e, t)
			if _, waits := p.pending(e); waits {
				if _, active := p.Content.(current); active {
					r.Do = nil
				}
				if r.Action != nil {
					r.Action.Form, r.Action.Buttons = nil, nil
				}
			}
		}
		t.Rows = append(t.Rows, r)
	}
	return t
}

func (p page) entry(key string) (placed, bool) { return p.kept.entry(key) }

func (p page) leads(e placed) string {
	if e.it == nil {
		return p.Base + queueAt(e.queue)
	}
	return p.Story(e.it.ID)
}

func (p page) called(f facet, value, text string) chip {
	c := p.label(&engine.Item{}, f, value)
	c.Look, c.Key, c.Text, c.Whole = "name", "", text, value
	return c
}

func (p page) category(it *engine.Item) []chip {
	if it.Category == "" {
		return nil
	}
	c := p.label(it, ofCategory, it.Category)
	c.Key = ""
	return []chip{c}
}

func (p page) workers(e placed) (all [][]chip) {
	for _, l := range e.runs() {
		who := chip{Look: "name", Text: l.Who}
		if l.Agent != "" {
			who = p.called(ofAssignee, l.Agent, l.Agent)
		}
		all = append(all, []chip{who, p.called(ofMachine, p.On(l.Worker), cloud.Short(l.Worker, p.Hosts))})
	}
	return all
}

func (p page) awaited(e placed) [][]chip {
	switch {
	case p.kept.turn(e) == engine.ForOrchestrator:
		return [][]chip{{{Look: "name", Text: engine.ForOrchestrator}}}
	case e.action():
		return p.asker(e.it)
	}
	return p.workers(e)
}

func (p page) reason(e placed) string {
	if e.kind == inNext && e.it.Task != "" {
		awaits, _ := engine.Ahead(p.applied, p.state, p.now, e.it.ID)
		return awaits
	}
	lines, between := e.runs(), ", "
	if len(lines) == 0 {
		lines, between = e.lines, "; "
	}
	var said []string
	for _, l := range lines {
		if e.kind == inNext {
			said = append(said, p.kept.waitsFor(l))
		} else {
			said = append(said, p.Says(l))
		}
	}
	return strings.Join(said, between)
}

func opening(text string) string {
	text, _, _ = strings.Cut(strings.TrimSpace(text), "\n")
	for i, r := range text {
		if strings.ContainsRune(".!?", r) && strings.HasPrefix(text[i+1:], " ") {
			return text[:i+1]
		}
	}
	return text
}

func (p page) asks(e placed) []cell {
	call := e.it.Call
	title := cell{Class: "says"}
	title.Turn, _ = shorten(call.Title, longest)
	title.Says, _ = shorten(opening(call.Reason), why)
	for _, o := range call.Options {
		if o.Recommended {
			title.Says, _ = shorten("recommended: "+o.Title, why)
		}
	}
	says, waits := p.awaits(e)
	if waits {
		title.Says = says
	} else if call.Unmarked() {
		title.Waits = "waits for the orchestrator"
	}
	kind := badge("", call.Kind)
	kind.Class, kind.Label, kind.Only = "stage", "action", call.Mark != ""
	return []cell{e.dot(), {Class: "id", Href: p.leads(e), Text: fmt.Sprint(call.ID)}, kind, {Class: "who", Names: p.awaited(e)}, title, {Class: "category"}, e.age()}
}

func (p page) closed(e placed) []cell {
	if e.action() {
		return p.asks(e)
	}
	id, step, category := cell{Class: "id", Href: p.leads(e), Text: "Queue"}, cell{Class: "stage"}, cell{Class: "category"}
	title := cell{Class: "says", Turn: e.queue, Carries: len(e.carries())}
	title.Says, _ = shorten(opening(p.reason(e)), why)
	if says, waits := p.awaits(e); waits {
		title.Says = says
	}
	if it := e.it; it != nil {
		c := p.label(it, ofStep, it.Step)
		if e.kind != engine.InStopped && e.kind != inNext {
			c.Class = p.stands(it)
		}
		id.Text, step.Badge, step.Label, category.Chips = it.ID, &c, ofStep.name(), p.category(it)
		title.Turn, _ = shorten(cmp.Or(it.Title, it.ID), longest)
	}
	return []cell{e.dot(), id, step, {Class: "who", Names: p.awaited(e)}, title, category, e.age()}
}

func (p page) stands(it *engine.Item) string { return p.kept.stands(it) }

func (p page) told(e placed, label, text string) field {
	f := field{Label: label, Class: "lines"}
	var more bool
	if f.Text, more = shorten(text, glimpse); more {
		f.More = p.leads(e)
	}
	return f
}

func (p page) unfold(r *row, e placed, t table) {
	add := func(f field) { r.Fields = append(r.Fields, f) }
	if e.action() {
		if mark := e.it.Call.Mark; mark != "" {
			add(field{Label: "Only you have", Class: "own", Text: mark})
		}
		add(field{Label: "ID", Class: "narrow", Text: fmt.Sprint(e.it.Call.ID)})
		add(field{Label: "Who", Class: "narrow", Names: p.awaited(e)})
		if p.kept.turn(e) == engine.ForOrchestrator {
			add(field{Label: "Asked by", Names: p.asker(e.it)})
		}
		r.Action = p.action(e.it)
		if _, here := p.Content.(told); here {
			return
		}
		r.Sent = p.Sent(e.it.ID)
		r.Leads = point{Href: p.leads(e), Text: "Open the story that waits: " + p.Title(e.it.ID)}
		return
	}
	var why []string
	for _, l := range e.lines {
		why = append(why, p.kept.tells(l))
	}
	if len(why) != 0 {
		add(p.told(e, "Why", strings.Join(why, "; ")))
	}
	it := e.it
	if it != nil {
		r.Stand = p.Stand(it)
		if checks := p.kept.checks(it); checks != "" {
			add(field{Label: "Checks", Text: checks})
		}
		_, waits := p.replying(e)
		if next := p.next(it); next.Text != "" && !waits {
			add(next)
		}
		if e.holds != 0 {
			add(field{Label: "Holds back", Text: fmt.Sprint(e.holds)})
		}
		add(field{Label: "Tags", Chips: p.Labelled(it, p.kept.tags(it))})
	}
	if carries := e.carries(); len(carries) != 0 {
		add(p.carried(carries, r, t))
	}
	if it == nil {
		r.Leads, r.Sent = point{Href: p.leads(e), Text: "Open the queue"}, p.Sent(e.queue)
		for _, l := range e.lines {
			r.Do = append(r.Do, p.Starts(l)...)
		}
		return
	}
	for _, l := range e.runs() {
		add(field{Label: "Machine", Text: p.On(l.Worker) + ", since ", At: l.Since})
	}
	if h := e.held; h != nil {
		add(field{Label: "Raised", Text: "by " + h.Raised.By + " through " + p.Means(h.Raised) + ", ", At: h.Raised.At})
		if h.Said != "" {
			add(p.told(e, "Judged", h.Said))
		}
		if h.Declined != "" {
			add(field{Label: "Last move", Text: "was declined: " + h.Declined})
		}
	}
	if it.Above != nil && strings.HasPrefix(r.Value, above) {
		add(field{Label: "Let in", Text: it.Above.Reason + ", ", At: it.Above.At})
	}
	if mark := p.kept.mark(it); mark != "" {
		add(field{Label: "Factory", Text: mark})
	}
	add(field{Label: "ID", Copy: it.ID})
	if who := p.awaited(e); len(who) != 0 {
		add(field{Label: "Who", Class: "narrow", Names: who})
	}
	r.Leads, r.Sent = point{Href: p.leads(e), Text: "Open the story"}, p.Sent(it.ID)
	if !e.acts() {
		return
	}
	for _, l := range e.lines {
		if l.Ask != 0 {
			r.Do = append(r.Do, p.Answers(l)...)
		}
	}
	if e.moves() {
		r.Do = append(r.Do, p.Moves(it.ID)...)
	}
	r.Do = append(r.Do, p.Holds(it.ID)...)
}

func (p page) next(it *engine.Item) field {
	f := field{Label: "Next"}
	var on []string
	f.Text, on = engine.Ahead(p.applied, p.state, p.now, it.ID)
	for _, id := range on {
		other := p.state.Items[id]
		if other == nil {
			f.List = append(f.List, point{Text: id, Note: "is not in the ledger"})
			continue
		}
		f.List = append(f.List, point{Href: p.Story(id), Text: p.Title(id), Chips: []chip{p.linked(other, ofStep, other.Step)}})
	}
	return f
}

func (p page) carried(all []engine.Carried, r *row, t table) field {
	f := field{Label: "Carries"}
	var shown []engine.Carried
	shown, f.part = cut(all, some, p.query, "carried")
	f.part.query = url.Values{}
	maps.Copy(f.part.query, t.query)
	f.part.query.Set("open", r.Value)
	f.at = "#" + url.PathEscape(r.Key)
	for _, c := range shown {
		f.List = append(f.List, point{Href: p.Story(c.Item), Text: p.Title(c.Item)})
	}
	return f
}
