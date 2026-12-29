package pages

import (
	"cmp"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/query"
	"github.com/orbelle/satelle/v2/engine"
)

const (
	atMachines    = "machines"
	atSchedules   = "schedules"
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

	answer  *cloud.Act
	trouble *trouble
	silent  *query.Issue
}

func (e placed) key() string {
	switch {
	case e.trouble != nil:
		return troubleKey(e.trouble.ID)
	case e.silent != nil:
		return fmt.Sprintf("%s-%d", kindMachine, e.silent.On[0].ID)
	case e.answer != nil:
		return e.answer.ID
	case e.it == nil:
		return queueKey(e.queue)
	}
	return e.it.ID
}

func queueKey(name string) string { return "queue-" + name }

func (k *kept) turn(e placed) string {
	switch {
	case e.trouble != nil:
		return mender(e.trouble.Whose())
	case e.silent != nil:
		return mender(e.silent.For)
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

func (k *kept) stood(e placed) time.Time {
	if e.listed() {
		if call := k.first(e.it); call != nil {
			return k.asked(e.it, call.ID)
		}
	}
	return k.entered(e)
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

func (k *kept) entered(e placed) (at time.Time) {
	first := func(t time.Time) {
		if at.IsZero() || !t.IsZero() && t.Before(at) {
			at = t
		}
	}
	if e.it == nil {
		for _, c := range e.carries() {
			first(k.small(c.Item).Since)
		}
		return at
	}
	lines := e.runs()
	if len(lines) == 0 {
		lines = e.lines
	}
	for _, l := range lines {
		first(l.Since)
	}
	switch {
	case !at.IsZero():
		return at
	case e.kind == engine.InNext:
		return e.it.Since
	}
	return e.it.Entered
}

type folder struct {
	Label   string
	Empty   string
	kind    string
	at      string
	show    string
	room    *engine.Intake
	entries []placed
	quiet   []placed
	cleared []placed
}

func (f folder) all() []placed { return slices.Concat(f.entries, f.quiet) }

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

func filterAt(show string) string { return atStories + "?" + url.Values{"show": {show}}.Encode() }

func inRepository(name string) string {
	return atStories + "?" + url.Values{ofRepository.name(): {name}}.Encode()
}

func (k *kept) to(path string) string { return Address(k.id) + path }

func (k *kept) leads(key string) string {
	for _, f := range k.views {
		if slices.ContainsFunc(f.entries, func(e placed) bool { return e.key() == key }) {
			return f.at
		}
	}
	if name, ok := strings.CutPrefix(key, queueKey("")); ok {
		return filterAt(cloud.ViewAt(engine.InQueue, name))
	}
	return atStories + "?ended=1"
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
	for _, v := range engine.Views(k.applied, k.state, due, time.Now(), k.away()) {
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
			f.at = filterAt(f.show)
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
			f.entries = append(f.entries, placed{it: k.item(e.ID), lines: lines, held: held[e.ID], kind: v.Kind, stands: e.Stands, holds: back[e.ID]})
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
	k.epics, k.aimed = k.counted(false), nil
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
	f := folder{Label: "Backlog", kind: engine.InStart, show: engine.InStart, at: filterAt(engine.InStart)}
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
	needs := count{Label: "for the operator", Size: k.persons(k.demands().entries)}
	if needs.Size != 0 {
		needs.Tone = toneSome
	}
	return []count{needs, {Label: "running", Size: k.view(engine.InRunning).number()}, {Label: "next", Size: k.next.number()}}
}

func (k *kept) pull() {
	actions := k.view(engine.InActions)
	for _, w := range k.status.Wishes {
		is := func(e placed) bool { return e.it != nil && e.it.ID == w.Item }
		if slices.ContainsFunc(actions.entries, is) {
			continue
		}
		e := placed{it: k.item(w.Item)}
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
	if !q.Has(atItem) {
		return -1
	}
	return slices.IndexFunc(list, func(e T) bool { return key(e) == q.Get(atItem) })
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
	Turn    string
	Shown   bool
	entries []placed
	part
}

func (v viewed) Cleared() int { return len(v.cleared) }

func (k *kept) viewed(f folder, r *http.Request, param string) viewed {
	q, turn := r.URL.Query(), r.URL.Query()
	if i := pointed(q, f.all(), placed.key); i >= 0 {
		q.Set(param, fmt.Sprint(i/some+1))
	}
	v := viewed{folder: f, Param: param, Shown: q.Get("cleared") != ""}
	if f.at != "" {
		v.Href = k.to(f.at)
	}
	turn.Del(atItem)
	if turn.Del("cleared"); !v.Shown {
		turn.Set("cleared", "1")
	}
	v.Turn = "?" + turn.Encode()
	v.entries, v.part = cut(f.all(), some, q, param)
	return v
}

func (v viewed) here() string { return v.Href }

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
	return names
}

func now(k *kept, r *http.Request) (string, any, bool) {
	return "Active", current{base: k.to(""), sent: sentBy(r), Groups: []viewed{
		k.viewed(k.demanded(r.URL.Query(), false), r, "actions"), k.viewed(*k.view(engine.InRunning), r, "running"), k.viewed(k.next, r, "coming"),
	}}, true
}

func actions(k *kept, r *http.Request) (string, any, bool) {
	v := k.viewed(k.demanded(r.URL.Query(), true), r, "page")
	return v.Label, v, true
}

type plant struct{ at string }

func (p plant) here() string { return p.at }

func plants(k *kept, _ *http.Request) (string, any, bool) {
	return "Machines", plant{at: k.to(atMachines)}, true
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
	Awaits bool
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
	unmade := p.unmade()
	of := func(all []place, label, at, number string) []place {
		if !unmade {
			return add(all, label, at, number)
		}
		all = add(all, label, at, "")
		all[len(all)-1].Awaits = true
		return all
	}
	work := of(nil, headings["now"].title, "", "")
	work = of(work, headings["view"].title, atActions, "")
	if !unmade {
		counts := p.kept.active()
		work[0].Counts, work[1].Counts = counts, counts[:1]
		work[1].Label = p.kept.view(engine.InActions).Label
	}
	fresh := "0"
	if asked := engine.NewRequests(p.kept.applied, p.kept.state); asked != nil && len(asked.Entries) != 0 {
		fresh = fmt.Sprintf("%d new", len(asked.Entries))
	}
	work = of(work, p.kept.inbox().Label(), atInbox, fresh)
	open, takes := len(engine.AboutProcess(p.state)), p.applied.TakesProcess()
	if takes {
		work = of(work, "Process", atProcess, fmt.Sprint(open))
	}
	work = of(work, "Stories", atStories, fmt.Sprint(p.kept.open))
	if p.kept.aim() != nil {
		work = of(work, "Epics", atEpics, fmt.Sprint(p.Aims()))
	}
	var rest []place
	rest = of(rest, "Performance", atPerformance, fmt.Sprint(len(p.kept.homes())))
	rest = of(rest, "Workflows", atWorkflows, fmt.Sprint(len(p.kept.flows(false))))
	rest = of(rest, "Tasks", atTasks, fmt.Sprint(len(p.kept.flows(true))))
	if p.machines != 0 {
		rest = add(rest, "Machines", atMachines, fmt.Sprint(p.machines))
	}
	if p.agents != 0 {
		rest = add(rest, "Agents", atAgents, fmt.Sprint(p.agents))
	}
	if p.Manages() {
		rest = add(rest, "Members", atMembers, "")
	}
	if open != 0 && !takes {
		rest = add(rest, "Process", atProcess, fmt.Sprint(open))
	}
	all := []section{{Places: work}, {Name: "Operations", Places: rest}}
	if unmade && !takes {
		return all
	}
	var repositories []place
	for _, name := range p.kept.homes() {
		repositories = of(repositories, name, inRepository(name), fmt.Sprint(p.kept.opened[name]))
	}
	return append(all, section{Name: "Repos", Places: repositories})
}

func (p page) Labels() labels {
	if l, ok := p.Content.(*list); ok && l.repository() != "" {
		return p.kept.labelled(l.repository())
	}
	return p.menu
}

func (p page) Seen() int { return p.machines }

func (p page) Crew() int { return p.agents }

func (p page) Entries(v viewed) table {
	t := p.table(v.Param, v.Empty)
	t.Name, t.part = v.Label, v.part
	t.part.query = t.query
	if t = p.entries(t, v.entries); v.kind != engine.InActions {
		return t
	}
	for _, r := range t.Rows {
		for i, c := range r.Cells[1].Chips {
			r.Cells[1].Chips[i].Class = strings.TrimSuffix(c.Class, " "+toneBad)
		}
	}
	return t
}

func (p page) Called(it *engine.Item) *action {
	if e := p.kept.placed[it.ID]; e.action() {
		return p.action(e.it, e.it.Call)
	}
	return nil
}

func (p page) entries(t table, all []placed) table {
	t.lists()
	var named []uint64
	for _, e := range all {
		if e.answer == nil {
			continue
		}
		if q := p.kept.side(e.answer.About).facts.questions[e.answer.For]; q != nil && q.at != 0 {
			named = append(named, q.asked, q.at)
		}
	}
	p.kept.fetch(named)
	for _, e := range all {
		if e.trouble != nil || e.silent != nil {
			t.Rows = append(t.Rows, p.held(e))
			continue
		}
		if e.answer != nil {
			t.Rows = append(t.Rows, p.given(e))
			continue
		}
		r := p.row(e.key(), p.kept.viewAt(e), p.headline(e))
		r.Key = rowKey(e)
		r.Cells = p.closed(e, r.Cells[0])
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
	}
	chose := strings.TrimPrefix(strings.TrimPrefix(s.Chose, s.Asks), ": ")
	r := p.row(e.key(), p.kept.viewAt(e), p.questioned(e.it, s.For, s.Asks)+": "+chose)
	r.Quiet = true
	r.Cells = inPlaces(cell{ID: fmt.Sprint(s.For)}, plain(chip{Text: says}), cell{Names: [][]chip{{{Look: "name", Text: s.By}}}}, r.Cells[0], p.age(s.Made))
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
		return p.Base + filterAt(cloud.ViewAt(engine.InQueue, e.queue))
	}
	return p.Story(e.it.ID)
}

func (p page) called(f facet, value, text string) chip {
	c := p.label(&engine.Item{}, f, value)
	c.Look, c.Key, c.Text, c.Whole = "name", "", text, value
	return c
}

func (p page) categorised(it *engine.Item) []field {
	if it.Category == "" {
		return nil
	}
	c := p.label(it, ofCategory, it.Category)
	c.Key = ""
	return []field{{Label: ofCategory.label, Chips: []chip{c}}}
}

func (p page) workers(e placed) (all [][]chip) {
	for _, l := range e.runs() {
		who := chip{Look: "name", Text: l.Who}
		if l.Agent != "" {
			who = p.called(ofAssignee, l.Agent, l.Agent)
		}
		all = append(all, []chip{who, p.called(ofMachine, p.On(l.Where), p.kept.short(l.Where))})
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

func (p page) closed(e placed, title cell) []cell {
	var id, state cell
	title.Found = p.foundIn(e)
	if it := e.it; it != nil {
		id, state = cell{ID: it.ID}, plain(p.stopped(it, p.label(it, ofStep, it.Step)))
	} else {
		id, state = cell{Href: p.link(p.kept.viewAt(e)), Text: "Queue"}, queued(e.carries())
	}
	if e.listed() {
		if call := p.kept.first(e.it); call != nil && (call == e.it.Call || call.Judges() || call.Station != "" && !engine.Faulted(p.applied, p.state, e.it.ID)) {
			id.ID, state = fmt.Sprint(call.ID), plain(chip{Text: call.Kind})
		}
	}
	return inPlaces(id, state, cell{Names: p.awaited(e), Cue: p.cue(e)}, title, p.age(p.kept.stood(e)))
}

func (p page) Standing(it *engine.Item) (fields []field) {
	add := func(f field) { fields = append(fields, f) }
	e, open := p.kept.placed[it.ID]
	if !open {
		e = placed{it: it}
	}
	if i := slices.IndexFunc(p.kept.next.entries, func(n placed) bool { return n.it != nil && n.it.ID == it.ID }); i >= 0 {
		e = p.kept.next.entries[i]
	}
	fields = p.parts(e)
	if checks := p.kept.checks(it); checks != "" {
		add(field{Label: "Checks", Text: checks})
	}
	if _, waits := p.replying(e); !waits {
		add(p.next(it))
	}
	if e.holds != 0 {
		add(field{Label: "Holds back", Text: fmt.Sprint(e.holds)})
	}
	if open && !it.Ended {
		add(field{Label: "Who", Names: p.awaited(e)})
	}
	for _, l := range e.runs() {
		add(field{Label: "Machine", Text: p.On(l.Where) + ", since ", At: l.Since})
	}
	if h := e.held; h != nil {
		add(field{Label: "Raised", Text: "by " + h.Raised.By + " through " + p.Means(h.Raised) + ", ", At: h.Raised.At})
		add(field{Label: "Judged", Class: "words text", Text: h.Said})
		if h.Declined != "" {
			add(field{Label: "Last move", Text: "was declined: " + h.Declined})
		}
	}
	return filledIn(fields...)
}

func (p page) next(it *engine.Item) field {
	f := field{Label: "Next"}
	var on []string
	f.Text, on = engine.Ahead(p.applied, p.state, p.now, it.ID)
	for _, id := range on {
		other := p.kept.item(id)
		if other == nil {
			f.List = append(f.List, point{Text: id, Note: "is not in the ledger"})
			continue
		}
		f.List = append(f.List, point{Href: p.Story(id), Text: p.Title(id), Chips: []chip{p.stopped(other, p.linked(other, ofStep, other.Step))}})
	}
	return f
}

func (p page) carried(all []engine.Carried) field {
	f := field{Label: "Carries", Text: fmt.Sprint(len(all))}
	var shown []engine.Carried
	shown, f.part = cut(all, some, p.query, "carried")
	f.part.query, f.at = p.keptIn(), "#carried"
	for _, c := range shown {
		f.List = append(f.List, point{Href: p.Story(c.Item), Text: p.Title(c.Item)})
	}
	return f
}
