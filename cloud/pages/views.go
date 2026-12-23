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
	names := ""
	if set := k.applied.Sets[k.applied.Current]; set != nil && set.Depends.Tag != "" {
		names = set.Depends.Tag + ":"
	}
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
		for _, tag := range slices.Compact(slices.Sorted(slices.Values(it.Tags))) {
			if names == "" || !strings.HasPrefix(tag, names) {
				tags[tag]++
			}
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
	k.views = k.folders(used)
	for i := range k.views {
		f := &k.views[i]
		f.entries = entries[f.at]
		if !slices.Contains([]string{atActions, atRunning, atStopped, atHold}, f.at) {
			slices.SortStableFunc(f.entries, func(a, b placed) int { return back[b.it.ID] - back[a.it.ID] })
		}
		if strings.HasPrefix(f.at, atStart) && len(f.entries) != 0 && !limited {
			f.room, limited = k.status.Room, true
		}
	}
	k.groups = []labels{k.labels("Categories", facets[1], categories), k.labels("Tags", facets[len(facets)-1], tags)}
}

func (k *kept) labels(name string, by facet, counts map[string]int) labels {
	delete(counts, "")
	l := labels{Name: name}
	for value, n := range counts {
		l.all = append(l.all, label{value, k.to(atStories + "?" + url.Values{by.name(): {value}}.Encode()), n})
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
	part
}

func (k *kept) viewed(f folder, r *http.Request, param string) viewed {
	q := r.URL.Query()
	key := cmp.Or(q.Get("open"), q.Get("shut"))
	if i := slices.IndexFunc(f.entries, func(e placed) bool { return e.key() == key }); i >= 0 {
		q.Set(param, fmt.Sprint(i/some+1))
	}
	v := viewed{folder: f, Param: param, Href: k.to(f.at)}
	v.entries, v.part = cut(f.entries, some, q, param)
	return v
}

func (v viewed) here() string { return v.Href }

func (v viewed) about() (names []string) {
	if v.Queue != nil {
		names = append(names, v.Queue.Queue)
	}
	for _, e := range v.entries {
		if e.acts() {
			names = append(names, e.it.ID)
		}
	}
	return names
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

func plants(k *kept, _ *http.Request) (string, any, bool) {
	p := plant{at: k.to(atMachines), Remotes: k.applied.RemoteStandings(k.state), Open: k.state.OpenRemotes(), Off: k.state.Off}
	if full := k.status.Next.Full; full != nil {
		p.Line = full.Waits[:min(some, len(full.Waits))]
	}
	for _, r := range p.Remotes {
		p.names = append(p.names, r.Name)
	}
	for _, r := range p.Open {
		p.names = append(p.names, r.ID)
	}
	if len(p.names) != 0 {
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

type beside struct {
	Page page
	Held *engine.Held
	Why  []string
	Sent []sent
	Do   []form
}

func (p page) beside(e placed) *beside {
	if !e.acts() {
		return nil
	}
	b := &beside{Page: p, Held: e.held, Sent: p.Sent(e.it.ID)}
	for _, l := range e.lines {
		if l.Why != "" {
			b.Why = append(b.Why, l.Why)
		}
		if l.Ask != 0 {
			b.Do = append(b.Do, p.Answers(l)...)
		}
	}
	if e.moves() {
		b.Do = append(b.Do, p.Moves(e.it.ID)...)
	}
	if b.Held == nil && len(b.Why)+len(b.Sent)+len(b.Do) == 0 {
		return nil
	}
	return b
}

func (p page) Entries(v viewed) table {
	t := p.table(v.Param, v.Empty, "Story or queue", "ID", "Step", "What", "Machine", "Since")
	t.Name, t.Class, t.part = v.Label, "placed", v.part
	t.part.query = t.query
	for _, e := range v.entries {
		t.Rows = append(t.Rows, p.entry(e))
	}
	return t
}

func (p page) entry(e placed) row {
	r := p.row(e.key(), e.queue)
	id, step := cell{Class: "id"}, cell{}
	if e.it != nil {
		r.Key = "s-" + e.it.ID
		r.Cells[0].Turn = cmp.Or(e.it.Title, e.it.ID)
		id.Href, id.Text, step = p.Story(e.it.ID), e.it.ID, badge("", e.it.Step)
	} else {
		id.Href, id.Text = p.Base+atQueue+url.PathEscape(e.queue), "Queue"
	}
	var what, on []string
	since := line{}
	for _, l := range e.lines {
		what = append(what, l.What)
		if worker := p.On(l.Worker); l.Worker != "" && !slices.Contains(on, worker) {
			on = append(on, worker)
		}
		if since.Since.IsZero() || !l.Since.IsZero() && l.Since.Before(since.Since) {
			since = l
		}
	}
	said, _ := shorten(strings.Join(what, "; "), glimpse)
	moved := cell{Class: "updated", Text: none}
	if !since.Since.IsZero() {
		moved.Text, moved.Ago = "", since.Since
	}
	r.Cells = append(r.Cells, id, step, cell{Text: said}, cell{Text: strings.Join(on, ", ")}, moved)
	r.Beside = p.beside(e)
	if !r.Open {
		return r
	}
	if e.it != nil {
		r.Fields = []field{{Label: "Workflow", Text: e.it.Workflow}}
	}
	for _, l := range e.lines {
		r.Fields = append(r.Fields, field{Label: "What", Text: l.What})
		began := "Since"
		if l.Worker != "" {
			began = "Started"
			r.Fields = append(r.Fields, field{Label: "Machine", Text: p.On(l.Worker)})
		}
		if !l.Since.IsZero() {
			r.Fields = append(r.Fields, field{Label: began, At: l.Since})
		}
	}
	return r
}
