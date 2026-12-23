package pages

import (
	"cmp"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
)

const (
	atActions  = "needs"
	atRunning  = "running"
	atStopped  = "stopped"
	atBefore   = "before/"
	atHold     = "hold"
	atStart    = "start/"
	atQueue    = "queues/"
	atWaiting  = "waiting"
	atMachines = "machines"
	atAgents   = "agents"
	atStories  = "stories"

	shown = 10
)

type placed struct {
	it    *engine.Item
	queue string
	lines []line
	held  *engine.Held
	at    string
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
	return e.moves() || e.it != nil && slices.ContainsFunc(e.lines, func(l line) bool { return l.Ask != 0 })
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
	case e.at == atRunning:
		c.Tone = toneGood
	case e.at == atStopped:
		c.Tone = toneBad
	case e.at == atHold, strings.HasPrefix(e.at, atBefore):
		c.Tone = toneSome
	}
	return c
}

func (e placed) age() cell {
	c := cell{Class: "updated"}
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
		c.Ago = e.it.Entered
	}
	if c.Ago.IsZero() {
		c.Text = none
	}
	return c
}

type folder struct {
	Label   string
	Empty   string
	at      string
	room    *engine.Intake
	entries []placed
}

func (f folder) Size() string {
	if f.room != nil {
		return fmt.Sprintf("%d / %d", f.room.Waiting, f.room.Limit)
	}
	return fmt.Sprint(len(f.entries))
}

type label struct {
	Name  string
	Href  string
	Count int
}

type labels struct {
	Name string
	all  []label
}

func (l labels) First() []label { return l.all[:min(shown, len(l.all))] }

func (l labels) Others() []label { return l.all[len(l.First()):] }

func (k *kept) to(path string) string { return Address(k.id) + path }

func (k *kept) leads(key string) string {
	for _, f := range k.views {
		if slices.ContainsFunc(f.entries, func(e placed) bool { return e.key() == key }) {
			return f.at + "?" + url.Values{"open": {key}}.Encode()
		}
	}
	return ""
}

func (k *kept) folders(used map[string][]string) []folder {
	all := []folder{{Label: "Actions", at: atActions, Empty: "Nothing needs a person."}, {Label: "Running", at: atRunning, Empty: "Nothing runs."},
		{Label: "Stopped", at: atStopped, Empty: "Nothing waits for the orchestrator."}}
	var before, start, queues []string
	if set := k.applied.Sets[k.applied.Current]; set != nil {
		queues = slices.Collect(maps.Keys(set.Queues))
		for _, name := range orderOf(set) {
			flow := set.Workflows[name]
			for _, step := range slices.Concat(steps(flow, flow.Start), slices.Sorted(maps.Keys(flow.Steps))) {
				if flow.Before(step) {
					before = append(before, step)
				}
			}
			start = append(start, flow.Place())
		}
	}
	add := func(kind string, names []string) {
		for i, name := range names {
			if name != "" && !slices.Contains(names[:i], name) {
				all = append(all, folder{Label: name, at: kind + url.PathEscape(name)})
			}
		}
	}
	add(atBefore, slices.Concat(before, slices.Sorted(slices.Values(used[atBefore]))))
	all = append(all, folder{Label: "On hold", at: atHold})
	add(atStart, slices.Concat(start, slices.Sorted(slices.Values(used[atStart]))))
	add(atQueue, slices.Sorted(slices.Values(slices.Concat(queues, used[atQueue]))))
	return append(all, folder{Label: "Waiting", at: atWaiting})
}

func orderOf(set *engine.Set) []string {
	names := slices.Sorted(maps.Keys(set.Workflows))
	rank := func(name string) int {
		switch {
		case name == set.Rules.Default:
			return 0
		case slices.ContainsFunc(slices.Collect(maps.Values(set.Queues)), func(q engine.Queue) bool { return q.Workflow == name }):
			return 2
		}
		return 1
	}
	slices.SortStableFunc(names, func(a, b string) int { return rank(a) - rank(b) })
	return names
}

func (k *kept) place(it *engine.Item, held *engine.Held) (at, name string) {
	flow, lines := k.workflow(it), k.now[it.ID]
	in := func(all []line) bool {
		return slices.ContainsFunc(all, func(l line) bool { return l.Item == it.ID })
	}
	queue := it.Queue
	if task := k.state.Items[it.Task]; queue == "" && task != nil {
		queue = task.Queue
	}
	queue = cmp.Or(queue, k.status.Queued[it.ID])
	switch {
	case slices.ContainsFunc(lines, func(l line) bool { return l.Worker != "" }):
		return atRunning, ""
	case in(k.status.Person), held != nil && held.Asks:
		return atActions, ""
	case in(k.status.Orchestrator):
		return atStopped, ""
	case it.Paused != nil:
		return atHold, ""
	case flow.Before(it.Step):
		return atBefore, it.Step
	case it.Step == flow.Place():
		return atStart, it.Step
	case queue != "":
		return atQueue, queue
	}
	return atWaiting, ""
}

func (k *kept) sort() {
	used, entries := map[string][]string{}, map[string][]placed{}
	held := map[string]*engine.Held{}
	for i, h := range k.status.Held {
		held[h.ID] = &k.status.Held[i]
	}
	categories, tags := map[string]int{}, map[string]int{}
	for _, id := range k.state.Order {
		it := k.state.Items[id]
		if it.Ended {
			continue
		}
		kind, name := k.place(it, held[id])
		used[kind] = append(used[kind], name)
		at := kind + url.PathEscape(name)
		lines := k.now[id]
		if held[id] != nil {
			lines = slices.DeleteFunc(slices.Clone(lines), func(l line) bool { return l.Due })
		}
		entries[at] = append(entries[at], placed{it: it, lines: lines, held: held[id]})
		categories[it.Category]++
		for _, tag := range slices.Compact(slices.Sorted(slices.Values(k.tags(it)))) {
			tags[tag]++
		}
	}
	for kind, lines := range map[string][]line{atActions: k.status.Person, atStopped: k.status.Orchestrator} {
		for _, l := range lines {
			if l.Item == "" {
				entries[kind] = append(entries[kind], placed{queue: l.Queue, lines: []line{l}})
			}
		}
	}
	back, limited := engine.HoldsBack(k.applied, k.state), false
	k.views, k.placed = k.folders(used), map[string]placed{}
	for i := range k.views {
		f := &k.views[i]
		f.entries = entries[f.at]
		for j := range f.entries {
			e := &f.entries[j]
			if e.at, e.view = f.at, f.Label; e.it != nil {
				e.holds = back[e.it.ID]
			}
			k.placed[e.key()] = *e
		}
		if !slices.Contains([]string{atActions, atRunning, atStopped, atHold}, f.at) {
			slices.SortStableFunc(f.entries, func(a, b placed) int { return b.holds - a.holds })
		}
		if strings.HasPrefix(f.at, atStart) && len(f.entries) != 0 && !limited {
			f.room, limited = k.status.Room, true
		}
	}
	k.groups = []labels{k.labels("Categories", ofCategory, categories), k.labels("Tags", ofTag, tags)}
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
	e, ok := k.entry(strings.TrimPrefix(r.URL.Query().Get("open"), above))
	if !ok || e.it != nil && !e.acts() {
		return nil
	}
	return []string{e.about()}
}

func (k *kept) labels(name string, by facet, counts map[string]int) labels {
	delete(counts, "")
	l := labels{Name: name}
	for value, n := range counts {
		l.all = append(l.all, label{value, k.search(by, value), n})
	}
	slices.SortFunc(l.all, func(a, b label) int { return cmp.Or(b.Count-a.Count, strings.Compare(a.Name, b.Name)) })
	return l
}

type viewed struct {
	folder
	Param   string
	Href    string
	Queue   *line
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
	v := viewed{folder: f, Param: param, Href: k.to(f.at)}
	if slices.ContainsFunc(f.entries, func(e placed) bool { return e.key() == key }) {
		v.names = k.opens(r)
	}
	v.entries, v.part = cut(f.entries, some, q, param)
	return v
}

func (v viewed) here() string { return v.Href }

func (v viewed) about() []string {
	if v.Queue != nil {
		return append(v.names, v.Queue.Queue)
	}
	return v.names
}

type current struct {
	base   string
	Groups []viewed
}

func (c current) here() string { return c.base }

func (c current) about() (names []string) {
	for _, v := range c.Groups {
		names = append(names, v.about()...)
	}
	return names
}

func now(k *kept, r *http.Request) (string, any, bool) {
	c := current{base: k.to("")}
	for _, of := range [][2]string{{atActions, "actions"}, {atStopped, "stopped"}, {atRunning, "running"}} {
		i := slices.IndexFunc(k.views, func(f folder) bool { return f.at == of[0] })
		c.Groups = append(c.Groups, k.viewed(k.views[i], r, of[1]))
	}
	return "Now", c, true
}

func view(kind string) build {
	return func(k *kept, r *http.Request) (string, any, bool) {
		at := kind + url.PathEscape(r.PathValue("name"))
		i := slices.IndexFunc(k.views, func(f folder) bool { return f.at == at })
		if i < 0 {
			return "", nil, false
		}
		v := k.viewed(k.views[i], r, "page")
		v.Empty = cmp.Or(v.Empty, "Nothing is here.")
		if kind == atQueue {
			queues := k.queues()
			if i := slices.IndexFunc(queues, func(l line) bool { return l.Queue == v.Label }); i >= 0 {
				v.Queue = &queues[i]
			}
		}
		return v.Label, v, true
	}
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
	return "Machines", p, true
}

func crew(k *kept, _ *http.Request) (string, any, bool) {
	return "Agents", plant{at: k.to(atAgents)}, true
}

type place struct {
	Label  string
	Href   string
	Number string
	Active bool
}

func (p page) Views() [][]place {
	here := ""
	if c, ok := p.Content.(interface{ here() string }); ok {
		here = c.here()
	}
	add := func(all []place, label, at, number string) []place {
		return append(all, place{label, p.Base + at, number, p.Base+at == here})
	}
	work, rest := add(nil, "Now", "", ""), []place(nil)
	for _, f := range p.views {
		if len(f.entries) != 0 || f.at == atRunning {
			work = add(work, f.Label, f.at, f.Size())
		}
	}
	if p.machines != 0 {
		rest = add(rest, "Machines", atMachines, fmt.Sprint(p.machines))
	}
	if p.agents != 0 {
		rest = add(rest, "Agents", atAgents, fmt.Sprint(p.agents))
	}
	return [][]place{work, rest}
}

func (p page) Labels() []labels { return p.groups }

func (p page) Seen() int { return p.machines }

func (p page) Crew() int { return p.agents }

var entryHeads = []string{"", "ID", "Step", "Who", "Title", "Category", "Age"}

func (p page) Entries(v viewed) table {
	t := p.table(v.Param, v.Empty)
	t.Name, t.part = v.Label, v.part
	t.part.query = t.query
	return p.entries(t, "", v.entries)
}

func (p page) entries(t table, prefix string, all []placed) table {
	t.lists(entryHeads)
	for _, e := range all {
		r := p.row(prefix+e.key(), "")
		if prefix == "" && e.it != nil {
			r.Key = "s-" + r.Key
		}
		r.Cells = p.closed(e)
		if r.Open {
			p.unfold(&r, e, t)
		}
		t.Rows = append(t.Rows, r)
	}
	return t
}

func (p page) entry(key string) (placed, bool) { return p.kept.entry(key) }

func (p page) leads(e placed) string {
	if e.it == nil {
		return p.Base + atQueue + url.PathEscape(e.queue)
	}
	return p.Story(e.it.ID)
}

func (p page) called(f facet, value, text string) chip {
	c := p.label(f, value)
	c.Look, c.Key, c.Text, c.Whole = "name", "", text, value
	return c
}

func (p page) category(it *engine.Item) []chip {
	if it.Category == "" {
		return nil
	}
	c := p.label(ofCategory, it.Category)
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

func (p page) reason(e placed) string {
	lines, between := e.runs(), ", "
	if len(lines) == 0 {
		lines, between = e.lines, "; "
	}
	var said []string
	for _, l := range lines {
		said = append(said, p.Says(l))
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

func (p page) closed(e placed) []cell {
	id, step, category := cell{Class: "id", Href: p.leads(e), Text: "Queue"}, cell{Class: "stage"}, cell{Class: "category"}
	title := cell{Class: "says", Turn: e.queue, Carries: len(e.carries())}
	title.Says, _ = shorten(opening(p.reason(e)), why)
	if it := e.it; it != nil {
		c := p.label(ofStep, it.Step)
		if c.Form == "" {
			c = chip{Text: it.Step}
		}
		c.Class = p.stands(it)
		id.Text, step.Badge, category.Chips = it.ID, &c, p.category(it)
		title.Turn, _ = shorten(cmp.Or(it.Title, it.ID), longest)
	}
	return []cell{e.dot(), id, step, {Class: "who", Names: p.workers(e)}, title, category, e.age()}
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
	var why []string
	for _, l := range e.lines {
		why = append(why, p.kept.tells(l))
	}
	if len(why) != 0 {
		add(p.told(e, "Why", strings.Join(why, "; ")))
	}
	it := e.it
	if it != nil {
		r.Steps = p.kept.progress(it)
		if next := p.next(it); next.Text != "" {
			add(next)
		}
		add(field{Label: "Repository", Text: cmp.Or(it.Repository, none)})
		if e.holds != 0 {
			add(field{Label: "Holds back", Text: fmt.Sprint(e.holds)})
		}
		var tags []chip
		for _, tag := range p.kept.tags(it) {
			tags = append(tags, p.label(ofTag, tag))
		}
		if len(tags) != 0 {
			add(field{Label: "Tags", Chips: tags})
		}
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
	if who := p.workers(e); len(who) != 0 {
		add(field{Label: "Who", Class: "narrow", Names: who})
	}
	if category := p.category(it); category != nil {
		add(field{Label: "Category", Class: "narrow", Chips: category})
	}
	r.Leads = point{Href: p.leads(e), Text: "Open the story"}
	if !e.acts() {
		return
	}
	r.Sent = p.Sent(it.ID)
	for _, l := range e.lines {
		if l.Ask != 0 {
			r.Do = append(r.Do, p.Answers(l)...)
		}
	}
	if e.moves() {
		r.Do = append(r.Do, p.Moves(it.ID)...)
	}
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
		f.List = append(f.List, point{Href: p.Story(id), Text: p.Title(id), Note: other.Step})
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
