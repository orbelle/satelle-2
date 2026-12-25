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

	shown = 10
)

var byName = []string{engine.InBefore, engine.InStart, engine.InQueue}

type placed struct {
	it     *engine.Item
	queue  string
	lines  []line
	held   *engine.Held
	kind   string
	stands string
	holds  int
	told   bool

	answer *cloud.Act
}

func (e placed) key() string {
	if e.answer != nil {
		return e.answer.ID
	}
	if e.it == nil {
		return queueKey(e.queue)
	}
	return e.it.ID
}

func queueKey(name string) string { return "queue-" + name }

func (k *kept) turn(e placed) string {
	switch {
	case e.told, e.kind == engine.InStopped:
		return engine.Orchestrator
	case e.kind != engine.InActions:
		return ""
	}
	left := k.left(e.it)
	switch {
	case e.it != nil && len(k.calls(e.it)) == 0:
		return engine.Mover(k.applied, k.state, e.it.ID)
	case e.it != nil && len(left) == 0:
		return ""
	case len(left) != 0 && !slices.ContainsFunc(left, func(c *engine.OpenCall) bool { return !c.Unmarked() }):
		return engine.Orchestrator
	}
	return engine.Operator
}

func (k *kept) persons(entries []placed) (n int) {
	for _, e := range entries {
		if k.turn(e) == engine.Operator {
			n++
		}
	}
	return n
}

func (k *kept) tone(entries []placed) string {
	if k.persons(entries) != 0 {
		return toneSome
	}
	return ""
}

func (k *kept) stood(e placed) time.Time {
	if e.listed() {
		if call := k.first(e.it); call != nil {
			return k.asked(e.it, call.ID)
		}
	}
	return e.age().Ago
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
		if c.Ago = e.it.Entered; e.kind == engine.InNext {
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

func inRepository(name string) string {
	return atStories + "?" + url.Values{ofRepository.name(): {name}}.Encode()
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
				f.entries = append(f.entries, placed{queue: e.Queue, lines: offers[v.Kind][:1], kind: v.Kind, stands: e.Stands})
				offers[v.Kind] = offers[v.Kind][1:]
				continue
			}
			lines := k.now[e.ID]
			if held[e.ID] != nil {
				lines = slices.DeleteFunc(slices.Clone(lines), func(l line) bool { return l.Due })
			}
			f.entries = append(f.entries, placed{it: k.state.Items[e.ID], lines: lines, held: held[e.ID], kind: v.Kind, stands: e.Stands, holds: back[e.ID]})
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
		into.entries = append(into.entries, e)
	}
	others := func(e placed) int {
		if k.turn(e) == engine.Operator {
			return 0
		}
		return 1
	}
	slices.SortStableFunc(actions.entries, func(a, b placed) int { return others(a) - others(b) })
	k.views = slices.DeleteFunc(k.views, func(f folder) bool { return f.kind == engine.InStopped })
	k.pull()
	for _, f := range k.views {
		for _, e := range f.entries {
			k.placed[e.key()] = e
		}
	}
	k.next = k.coming(due)
	k.open, k.opened = 0, map[string]int{}
	for _, it := range k.state.Items {
		if !it.Ended && !it.IsTask() {
			k.open++
			k.opened[k.home(it.Repository)]++
		}
	}
	k.menu = k.labelled("")
	k.epics = k.counted()
}

func (k *kept) labelled(repository string) labels {
	categories, tags, carried := map[string]int{}, map[string]int{}, map[string]int{}
	for _, it := range k.state.Items {
		if it.Ended || repository != "" && !k.belongs(it, repository) {
			continue
		}
		story := 1
		if it.IsTask() {
			story = 0
		}
		categories[it.Category]++
		for _, tag := range slices.Compact(slices.Sorted(slices.Values(k.tags(it)))) {
			tags[tag]++
			carried[tag] += story
		}
	}
	return k.labels(repository, categories, tags, func(tag string) bool { return carried[tag] < 2 })
}

func (k *kept) coming(due []engine.Action) folder {
	f := folder{Label: "Next", Empty: "Nothing comes next.", kind: engine.InNext}
	var idle []string
	for _, v := range k.views {
		if !engine.MayCome(v.kind) {
			continue
		}
		for _, e := range v.entries {
			idle = append(idle, e.it.ID)
		}
	}
	for _, id := range engine.Coming(k.applied, k.state, due, time.Now(), idle) {
		e := k.placed[id]
		e.kind = f.kind
		f.entries = append(f.entries, e)
	}
	return f
}

func (k *kept) backlog() folder {
	f := folder{Label: "Backlog", kind: engine.InStart, show: engine.InStart, at: filterAt(engine.InStart, "")}
	in, next := k.applied.Inbox(), map[string]bool{}
	for _, e := range k.next.entries {
		next[e.key()] = true
	}
	for _, v := range k.views {
		if v.kind != f.kind {
			continue
		}
		for _, e := range v.entries {
			if !next[e.key()] && !in.Holds(e.it) {
				f.entries = append(f.entries, e)
			}
		}
	}
	return f
}

func (k *kept) active() []count {
	actions := k.view(engine.InActions)
	return []count{{Label: "open actions", Size: actions.number(), Tone: k.tone(actions.entries)}, {Label: "running", Size: k.view(engine.InRunning).number()}, {Label: "next", Size: k.next.number()}}
}

func (k *kept) pull() {
	actions := k.view(engine.InActions)
	for _, w := range k.status.Wishes {
		is := func(e placed) bool { return e.it != nil && e.it.ID == w.Item }
		if slices.ContainsFunc(actions.entries, is) {
			continue
		}
		e := placed{it: k.state.Items[w.Item]}
		for i := range k.views {
			f := &k.views[i]
			if at := slices.IndexFunc(f.entries, is); at >= 0 {
				e = f.entries[at]
				f.entries = slices.Delete(f.entries, at, at+1)
			}
		}
		e.told = true
		actions.entries = append(actions.entries, e)
	}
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
	move := func(f *folder, all []placed, stands string, place func(e placed) int) {
		if len(all) == 0 {
			return
		}
		for _, e := range all {
			e.kind, e.stands = f.kind, stands
			f.entries = append(f.entries, e)
		}
		slices.SortStableFunc(f.entries, func(a, b placed) int { return place(a) - place(b) })
	}
	order := map[string]int{}
	for i, id := range k.state.Order {
		order[id] = i
	}
	needs := slices.IndexFunc(k.views, func(f folder) bool { return f.kind == engine.InActions })
	move(&k.views[needs], opened, engine.Operator, func(e placed) int {
		switch {
		case e.it == nil:
			return 2 * len(order)
		case e.it.Call != nil && e.it.Call.Mark != "":
			return order[e.it.ID]
		}
		return len(order) + order[e.it.ID]
	})
	move(&k.views[len(k.views)-1], answered, engine.StandsNext, func(e placed) int { return -e.holds })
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
			stands := engine.StandsNext
			if l.due.Kind == "" {
				stands = none
			}
			return placed{queue: l.Queue, lines: []line{l}, stands: stands}, true
		}
	}
	return placed{}, false
}

func pointed[T any](q url.Values, list []T, key func(T) string) int {
	for _, name := range []string{"open", "shut"} {
		for _, value := range slices.Backward(q[name]) {
			if i := slices.IndexFunc(list, func(e T) bool { return key(e) == value }); i >= 0 {
				return i
			}
		}
	}
	return -1
}

func (k *kept) opens(keys ...string) (names []string) {
	for _, key := range keys {
		names = append(names, k.about(key)...)
	}
	return names
}

func (k *kept) about(key string) []string {
	if _, id, ok := nested(key); ok {
		key = id
	}
	it := k.state.Items[key]
	if e, ok := k.entry(key); ok {
		if e.it == nil {
			return []string{e.about()}
		}
		it = e.it
	}
	if it == nil {
		return nil
	}
	return append(k.answer(it), it.ID)
}

func (k *kept) labels(repository string, categories, tags map[string]int, rare func(tag string) bool) (l labels) {
	var seldom []label
	of := func(f facet, value string, n int) label {
		href := k.search(f, value)
		if repository != "" {
			href += "&" + url.Values{ofRepository.name(): {repository}}.Encode()
		}
		return label{f.chip(value).label(), href, n}
	}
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
	answers int
	part
}

func (v viewed) Size() string { return fmt.Sprint(v.number() - v.answers) }

func (k *kept) viewed(f folder, r *http.Request, param string) viewed {
	q := r.URL.Query()
	if i := pointed(q, f.entries, placed.key); i >= 0 {
		q.Set(param, fmt.Sprint(i/some+1))
	}
	v := viewed{folder: f, Param: param}
	if f.at != "" {
		v.Href = k.to(f.at)
	}
	for _, key := range q["open"] {
		if slices.ContainsFunc(f.entries, func(e placed) bool { return e.key() == key }) {
			v.names = append(v.names, k.about(key)...)
		}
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
	f := *k.view(engine.InActions)
	f.entries = slices.Clone(f.entries)
	for i, a := range k.backs {
		f.entries = append(f.entries, placed{it: k.state.Items[a.About], answer: &k.backs[i]})
	}
	v := k.viewed(f, r, "page")
	v.answers = len(k.backs)
	return v.Label, v, true
}

type plant struct {
	at      string
	Remotes []engine.RemoteStanding
	names   []string
}

func (p plant) here() string { return p.at }

func (p plant) about() []string { return p.names }

func plants(k *kept, _ *http.Request) (string, any, bool) {
	p := plant{at: k.to(atMachines), Remotes: k.applied.RemoteStandings(k.state)}
	for _, s := range k.schedules() {
		if !slices.Contains(p.names, s.Name) {
			p.names = append(p.names, s.Name)
		}
	}
	p.names = append(p.names, cloud.AboutMachines)
	for _, h := range k.hosts {
		p.names = append(p.names, cloud.AboutMachine(h.Machine))
	}
	for _, r := range p.Remotes {
		p.names = append(p.names, cloud.AboutRemote(r.Name))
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
	work = add(work, f.Label, f.at, "")
	work[1].Counts = p.kept.active()[:1]
	if n := len(p.kept.backs); n != 0 {
		work[1].Counts = append(work[1].Counts, count{Label: "answers that can still be taken back", Size: n})
	}
	inbox, fresh := noInbox.Label(), "0"
	if asked := engine.NewRequests(p.kept.applied, p.kept.state); asked != nil {
		inbox = asked.Label
		if n := len(asked.Entries); n != 0 {
			fresh = fmt.Sprintf("%d new", n)
		}
	}
	work = add(work, inbox, atInbox, fresh)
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
	var repositories []place
	for _, name := range p.kept.homes() {
		repositories = add(repositories, name, inRepository(name), fmt.Sprint(p.kept.opened[name]))
	}
	return []section{{Places: work}, {Name: "Operations", Places: rest}, {Name: "Repos", Places: repositories}}
}

func (p page) Labels() labels {
	if l, ok := p.Content.(*list); ok && l.repository() != "" {
		return p.kept.labelled(l.repository())
	}
	return p.menu
}

func (p page) Seen() int { return p.machines }

func (p page) Crew() int { return p.agents }

var entryHeads = []string{"ID", "Step", "Who", "Title", "Category", "Age"}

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
		if e.answer != nil {
			t.Rows = append(t.Rows, p.given(e))
			continue
		}
		r := p.row(prefix+e.key(), "")
		if prefix == "" && e.it != nil {
			r.Key = "s-" + r.Key
		}
		r.Cells = p.closed(e)
		if r.Open {
			p.unfold(&r, e, t)
			if _, waits := p.pending(e); waits {
				if _, active := p.Content.(current); active {
					r.Do = nil
				}
				for _, a := range r.Actions {
					a.Form = nil
				}
			}
		}
		t.Rows = append(t.Rows, r)
	}
	return t
}

func (p page) given(e placed) row {
	const says = "answered"
	s := p.sent(*e.answer)
	if s.What == cloud.ActAnswer {
		s.Asks = p.asked(e.it, s.For)
		s.Chose = s.Asks + ": " + s.Answer
		if (p.mine(s.Act) || p.access.May(engine.RightChange)) && p.kept.mayTakeBack(s.Act, p.who) == nil {
			s.Takes = p.back(s.Act)
		}
	}
	chose := strings.TrimPrefix(strings.TrimPrefix(s.Chose, s.Asks), ": ")
	r, title := p.row(e.key(), ""), cell{Class: "says", Turn: p.questioned(e.it, s.For, s.Asks) + ": " + chose}
	r.Quiet = true
	r.Cells = []cell{{Class: "id", ID: fmt.Sprint(s.For)}, {Class: "stage", Badge: &chip{Text: says}, Label: "action"},
		{Class: "who", Names: [][]chip{{{Look: "name", Text: s.By}}}, Label: "by"}, title, {Class: "category", Chips: p.category(e.it)}, p.age(s.Made)}
	if r.Open {
		r.Sent, r.Leads = []sent{s}, point{Href: p.leads(e), Text: "Open the story: " + p.Title(e.it.ID)}
	}
	return r
}

func (p page) asked(it *engine.Item, question uint64) string {
	all := p.kept.calls(it)
	i := slices.IndexFunc(all, func(c *engine.OpenCall) bool { return c.ID == question })
	return all[i].Title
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

func named(who string) []chip {
	c := chip{Look: "name", Text: who}
	if who == operator {
		c.Class = toneSome
	}
	return []chip{c}
}

func (p page) awaited(e placed) [][]chip {
	var who [][]chip
	turn := p.kept.turn(e)
	if turn == engine.Orchestrator || unanswered(e.it) {
		who = [][]chip{named(engine.Orchestrator)}
	}
	switch runs := p.workers(e); {
	case turn == engine.Operator:
		return append(who, named(operator))
	case !e.listed() && len(runs) != 0:
		return append(who, runs...)
	case len(who) != 0:
		return who
	case e.listed():
		return [][]chip{named(engine.StandsNext)}
	case e.it != nil && e.it.Ended:
		return [][]chip{named(e.it.Step)}
	}
	return [][]chip{named(e.stands)}
}

func (p page) reason(e placed) string {
	if e.kind == engine.InNext && e.it.Task != "" {
		awaits, _ := engine.Ahead(p.applied, p.state, p.now, e.it.ID)
		return awaits
	}
	lines, between := e.runs(), ", "
	if len(lines) == 0 {
		lines, between = e.lines, "; "
	}
	var said []string
	for _, l := range lines {
		if e.kind == engine.InNext {
			said = append(said, p.kept.waitsFor(l))
		} else {
			said = append(said, p.Says(l))
		}
	}
	return strings.Join(said, between)
}

func (p page) asks(e placed) string {
	if call := p.kept.first(e.it); call != nil {
		return call.Title
	}
	return cmp.Or(engine.Opening(p.reason(e)), p.name(e))
}

func (p page) questioned(it *engine.Item, id uint64, question string) string {
	name := cmp.Or(it.Title, it.ID)
	for _, open := range it.Open {
		if open.Kind == engine.KindPerson && open.Call == nil && open.Event() == id {
			return name + ": " + open.Person + " is asked to pass it"
		}
	}
	switch {
	case question == "":
		return name
	case strings.Contains(question, name):
		return question
	}
	return question + " (" + name + ")"
}

func (p page) headline(e placed) string {
	call, says := p.kept.first(e.it), engine.Opening(p.reason(e))
	aside := slices.ContainsFunc(e.lines, func(l line) bool { return l.Aside })
	switch {
	case !e.listed() && e.told:
		says = messageOpen
	case !e.listed():
		return p.name(e)
	case e.it == nil:
		return p.asks(e)
	case call != nil:
		return p.questioned(e.it, call.ID, call.Title)
	case aside && e.it.Request == nil && p.kept.workflow(e.it).Steps[e.it.Step].Park:
		says = cmp.Or(engine.Opening(e.it.Last.Reason), "is set aside")
	}
	return strings.TrimSuffix(p.name(e)+": "+says, ": ")
}

func (p page) heads(e placed) (fields []field) {
	calls := p.kept.calls(e.it)
	switch {
	case p.opensCalls(e):
		for _, call := range calls {
			fields = append(fields, field{Label: "The question", Text: call.Title})
		}
	case e.listed():
		fields = append(fields, field{Label: "The question", Text: p.asks(e)})
	}
	return fields
}

func (p page) opensCalls(e placed) bool {
	return e.listed() && len(p.kept.calls(e.it)) != 0 || len(p.kept.left(e.it)) != 0
}

func (p page) parts(e placed) (fields []field) {
	add := func(label string, said ...string) {
		if text := strings.Join(said, "; "); text != "" {
			fields = append(fields, field{Label: label, Class: "words", Text: text})
		}
	}
	var runs, waits []string
	asked := p.opensCalls(e)
	for _, l := range e.lines {
		switch says := p.kept.tells(l); {
		case l.Worker != "":
			if short := p.Says(l); !strings.Contains(says, short) {
				says = short
			}
			runs = append(runs, says)
		case asked && (l.Ask != 0 || e.it.Call != nil && e.it.Call.For == engine.ForPerson):
		case e.kind == engine.InNext && e.it.Task != "":
		case e.kind == engine.InNext:
			waits = append(waits, p.kept.waitsFor(l))
		default:
			waits = append(waits, says)
		}
	}
	if e.kind == engine.InNext && e.it.Task != "" {
		waits = append(waits, p.reason(e))
	}
	add("Runs now", runs...)
	if why := strings.Join(waits, "; "); !e.listed() || asked || why != p.asks(e) {
		add("Why it waits", why)
	}
	if unanswered(e.it) {
		add("Message", messageOpen)
	}
	if says, waits := p.awaits(e); waits {
		add("Answer", says)
	} else if s, refused := p.refused(e); refused {
		add("Answer", "the answer of "+s.By+" was refused: "+s.Why)
	}
	return fields
}

func (p page) name(e placed) string {
	if e.it == nil {
		return e.queue
	}
	return cmp.Or(e.it.Title, e.it.ID)
}

func (p page) closed(e placed) []cell {
	id, step, category := cell{Class: "id", Href: p.leads(e), Text: "Queue"}, cell{Class: "stage"}, cell{Class: "category"}
	who, title, age := cell{Class: "who", Names: p.awaited(e), Label: "who", Cue: p.cue(e)}, cell{Class: "says", Turn: p.headline(e), Found: p.foundIn(e)}, e.age()
	if it := e.it; it != nil {
		c := p.stopped(it, p.label(it, ofStep, it.Step))
		id = cell{Class: "id", ID: it.ID}
		step.Badge, step.Label, category.Chips = &c, ofStep.name(), p.category(it)
	}
	if e.listed() {
		if at := p.kept.stood(e); !at.IsZero() {
			age = cell{Class: "updated", Ago: at}
		}
		if call := p.kept.first(e.it); call != nil && (call == e.it.Call || call.Gate != "" || call.Station != "" && !engine.Faulted(p.applied, p.state, e.it.ID)) {
			id.ID, step.Badge, step.Label = fmt.Sprint(call.ID), &chip{Text: call.Kind}, "action"
		}
	}
	return []cell{id, step, who, title, category, age}
}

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
	it := e.it
	if p.opensCalls(e) {
		r.Actions = p.Questions(it)
	}
	r.Fields = p.parts(e)
	if e.listed() && len(r.Actions) != 0 {
		if _, here := p.Content.(told); here {
			return
		}
		r.Sent, r.Messages = p.Sent(it.ID), p.Messages(it, false)
		r.Leads = point{Href: p.leads(e), Text: "Open the story that waits: " + p.Title(it.ID)}
		return
	}
	if e.listed() {
		r.Actions = []*action{p.demand(e)}
	}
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
	if mark := p.kept.mark(it); mark != "" {
		add(field{Label: "Factory", Text: mark})
	}
	add(field{Label: "ID", Copy: it.ID})
	if who := p.awaited(e); len(who) != 0 && !e.listed() {
		add(field{Label: "Who", Class: "narrow", Names: who})
	}
	r.Leads, r.Sent, r.Messages = point{Href: p.leads(e), Text: "Open the story"}, p.Sent(it.ID), p.Messages(it, false)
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
		f.List = append(f.List, point{Href: p.Story(id), Text: p.Title(id), Chips: []chip{p.stopped(other, p.linked(other, ofStep, other.Step))}})
	}
	return f
}

func (p page) carried(all []engine.Carried, r *row, t table) field {
	f := field{Label: "Carries", Text: fmt.Sprint(len(all))}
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
