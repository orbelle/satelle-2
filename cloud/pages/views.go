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

	unmoved = "unmoved"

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

	last time.Time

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
	case e.it != nil && e.it.Paused != nil && e.it.Call != nil && !asksPerson(e.it):
		return e.stands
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

func (e placed) runs() (runs []line) {
	for i := range e.lines {
		if e.lines[i].Worker != "" {
			runs = append(runs, e.lines[i])
		}
	}
	return runs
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

func (k *kept) sort(views []engine.View) {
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
	var ids []string
	for _, v := range views {
		for _, e := range v.Entries {
			ids = append(ids, e.ID)
		}
	}
	k.items(ids...)
	for _, v := range views {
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
	k.next = k.coming(k.due)
	k.open, k.opened, k.awaits, k.awaited = 0, map[string]int{}, 0, map[string]int{}
	for id, it := range k.state.Items {
		switch {
		case it.Ended, it.IsTask():
		case engine.AwaitsStories(k.applied, k.state, id):
			k.awaits++
			k.awaited[k.home(it.Repository)]++
		default:
			k.open++
			k.opened[k.home(it.Repository)]++
		}
	}
	k.epics, k.aimed = k.counted(false), nil
}

func (k *kept) tagged() map[string]labels {
	type counts struct{ categories, tags, carried map[string]int }
	of := map[string]counts{"": {map[string]int{}, map[string]int{}, map[string]int{}}}
	for _, it := range k.state.Items {
		if it.Ended {
			continue
		}
		story := 1
		if it.IsTask() {
			story = 0
		}
		for _, home := range append([]string{""}, k.homesFor(it)...) {
			c, there := of[home]
			if !there {
				c = counts{map[string]int{}, map[string]int{}, map[string]int{}}
				of[home] = c
			}
			c.categories[it.Category]++
			for _, tag := range slices.Compact(slices.Sorted(slices.Values(k.tags(it)))) {
				c.tags[tag]++
				c.carried[tag] += story
			}
		}
	}
	all := map[string]labels{}
	for home, c := range of {
		all[home] = k.labels(c.categories, c.tags, func(tag string) bool { return c.carried[tag] < 2 })
	}
	return all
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

func (k *kept) unmoved() folder {
	f := folder{Label: "Nothing moves", kind: unmoved, show: unmoved, at: filterAt(unmoved)}
	for _, s := range engine.ProgressOf(k.applied, k.state, time.Now()).Items {
		if !s.Nothing {
			continue
		}
		e, there := k.placed[s.ID]
		if !there {
			e = placed{it: k.item(s.ID)}
		}
		f.entries = append(f.entries, e)
	}
	return f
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
	var opened, answered, held []placed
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
			switch all = all && f.kind == engine.InActions; {
			case all && e.it.Paused != nil:
				held = append(held, e)
			case all:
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
	move(k.view(engine.InHold), held, engine.StandsOnHold, func(e placed) int { return order[e.it.ID] })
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

func (k *kept) labels(categories, tags map[string]int, rare func(tag string) bool) (l labels) {
	var seldom []label
	of := func(f facet, value string, n int) label {
		return label{f.chip(value).label(), k.search(f, value), n}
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
	Title  string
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
	if p.head != nil {
		here = p.head.here
	}
	add := func(all []place, label, at, number string) []place {
		one := place{Label: label, Href: p.Base + at, Number: number, Active: p.Base+at == here}
		if at == atProcess {
			one.Title = headings["process"].title
		}
		return append(all, one)
	}
	if !p.Sees() {
		var own []place
		if p.access.May(engine.RightFollow) {
			own = add(own, "Your requests", "", "")
		}
		return []section{{Places: add(own, "Members", atMembers, "")}}
	}
	m, unmade := p.menu, p.unmade()
	of := func(all []place, label, at, number string) []place {
		if !unmade {
			return add(all, label, at, number)
		}
		all = add(all, label, at, "")
		all[len(all)-1].Awaits = true
		return all
	}
	work := of(nil, headings["now"].title, "", "")
	work = of(work, m.Lanes[0].Label, m.Lanes[0].At, "")
	if !unmade {
		counts := m.active()
		work[0].Counts, work[1].Counts = counts, counts[:1]
	}
	fresh := "0"
	if m.New != 0 {
		fresh = fmt.Sprintf("%d new", m.New)
	}
	work = of(work, m.Inbox, atInbox, fresh)
	if m.Takes {
		work = of(work, "Process", atProcess, fmt.Sprint(m.Process))
	}
	work = of(work, "Stories", atStories, fmt.Sprint(m.Open))
	if m.Aimed {
		work = of(work, "Epics", atEpics, fmt.Sprint(m.Aims))
	}
	var rest []place
	rest = of(rest, "Performance", atPerformance, fmt.Sprint(len(m.Repositories)))
	rest = of(rest, "Workflows", atWorkflows, fmt.Sprint(m.Workflows))
	rest = of(rest, "Tasks", atTasks, fmt.Sprint(m.Tasks))
	if m.Machines != 0 {
		rest = add(rest, "Machines", atMachines, fmt.Sprint(m.Machines))
	}
	if m.Agents != 0 {
		rest = add(rest, "Agents", atAgents, fmt.Sprint(m.Agents))
	}
	if p.Manages() {
		rest = add(rest, "Members", atMembers, "")
	}
	if m.Process != 0 && !m.Takes {
		rest = add(rest, "Process", atProcess, fmt.Sprint(m.Process))
	}
	all := []section{{Places: work}, {Name: "Operations", Places: rest}}
	if unmade && !m.Takes {
		return all
	}
	var repositories []place
	for _, r := range m.Repositories {
		repositories = of(repositories, r.Name, inRepository(r.Name), fmt.Sprint(r.Count))
		repositories[len(repositories)-1].Title = storiesOf(r.Name)
	}
	return append(all, section{Name: "Repos", Places: repositories})
}

func (p page) Labels() labels { return p.tags }

func (p page) Seen() int { return p.menu.Machines }

func (p page) Crew() int { return p.menu.Agents }

func (p page) Entries(v viewed) table {
	t := p.table(v.Param, v.Empty)
	t.Name, t.part = v.Label, v.part
	t.part.query = t.query
	if t = p.entries(t, v.entries); v.kind != engine.InActions {
		return t
	}
	for _, r := range t.Rows {
		r.calms()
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
	var named []uint64
	for _, e := range all {
		if e.answer == nil {
			continue
		}
		if q := p.kept.exchanged(e.answer.About, e.answer.For); q != nil && q.At != 0 {
			named = append(named, q.Asked, q.At)
		}
	}
	p.kept.fails(p.kept.asksFor(named))
	for _, e := range all {
		switch {
		case e.trouble != nil || e.silent != nil:
			t.Rows = append(t.Rows, p.held(e))
		case e.answer != nil:
			t.Rows = append(t.Rows, p.given(e))
		default:
			t.Rows = append(t.Rows, p.itemRow(e))
		}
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
	r := p.row(cell{ID: fmt.Sprint(s.For)}, e.key(), p.kept.viewAt(e), p.questioned(e.it, s.For, s.Asks)+": "+chose)
	r.Quiet, r.Stands, r.Updated = true, stands(plain(chip{Text: says}), [][]chip{{{Look: "name", Text: s.By}}}), p.age(s.Made)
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
		who.Works = true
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
		if who = append(who, named(operator)); p.numbered(e) != nil {
			return who
		}
		return append(who, runs...)
	case p.numbered(e) == nil && len(runs) != 0:
		return append(who, runs...)
	case len(who) != 0:
		return who
	case e.listed():
		return [][]chip{named(engine.StandsNext)}
	case e.it != nil && e.it.Ended || e.stands == "" || e.stands == none:
		return nil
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
	case aside && e.it.Paused == nil && e.it.Request == nil && p.kept.workflow(e.it).Steps[e.it.Step].Park:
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
	if asked && e.it != nil && e.it.Paused != nil {
		waits = append(waits, engine.OnHold(p.applied, p.state, e.it.ID))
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
	return nameOf(e.it)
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
	fields = append(fields, p.moved(it)...)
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
	f.List = p.others(on)
	return f
}

func (p page) others(ids []string) (all []point) {
	for _, id := range ids {
		other := p.kept.item(id)
		if other == nil {
			all = append(all, point{Text: id, Note: "is not in the ledger"})
			continue
		}
		all = append(all, point{Href: p.Story(id), Text: p.Title(id), Chips: []chip{p.stopped(other, p.linked(other, ofStep, other.Step))}})
	}
	return all
}

func (p page) moved(it *engine.Item) []field {
	s := engine.ProgressOf(p.applied, p.state, p.now).Of(it.ID)
	if s == nil {
		return nil
	}
	return []field{{Label: "Moves it next", Text: s.Says, List: p.others(s.Items)}, {Label: "No nearer to its end since", At: s.Since}}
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
