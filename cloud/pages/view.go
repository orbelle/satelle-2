package pages

import (
	"cmp"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/query"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/ledger"
)

const (
	atActs   = "acts"
	atQueues = engine.InQueue

	inList = "in"
	atItem = "at"

	kindMachine    = "machine"
	kindRemote     = "remote"
	kindSchedule   = "schedule"
	kindAgent      = "agent"
	kindMember     = "member"
	kindInvitation = "invitation"
	kindChannel    = "channel"
	kindEpic       = "epic"
	kindRepository = "repository"
	kindTrouble    = "trouble"

	noEpic = "no-epic"

	noLonger = "It is not asked any more."
)

var (
	kindQueue    = strings.TrimSuffix(queueKey(""), "-")
	kindWorkflow = strings.TrimSuffix(workflowKey(""), "-")
)

var kindsOf = map[string][]string{
	atMachines:    {kindMachine, kindRemote},
	atSchedules:   {kindSchedule},
	atAgents:      {kindAgent},
	atMembers:     {kindMember, kindInvitation},
	atSlack:       {kindChannel},
	atEpics:       {kindEpic},
	atPerformance: {kindRepository},
	atQueues:      {kindQueue},
	atWorkflows:   {kindWorkflow},
}

type address struct {
	path  string
	query url.Values
}

func (a address) with(key string) string {
	q := url.Values{}
	for name, values := range a.query {
		q[name] = values
	}
	if key != "" {
		q.Set(atItem, key)
	}
	if len(q) == 0 && a.path != "" {
		return a.path
	}
	return a.path + "?" + q.Encode()
}

func (a address) String() string { return a.with("") }

func addressed(path string, q url.Values) address {
	a := address{path, url.Values{}}
	if path == atNow {
		a.path = ""
	}
	for name, values := range q {
		if !slices.Contains([]string{inList, atItem, "open", "shut"}, name) {
			a.query[name] = values
		}
	}
	return a
}

func viewAt(at, key string) string { return at + "/" + url.PathEscape(key) }

func (k *kept) isList(path string) bool {
	if slices.Contains([]string{"", atActions, atInbox, atProcess, atStories, atMachines, atSchedules, atAgents, atStatus, atMembers, atSlack, atEpics, atPerformance, atWorkflows}, path) {
		return true
	}
	at, key, _ := strings.Cut(path, "/")
	key, err := url.PathUnescape(key)
	return err == nil && viewAt(at, key) == path && (at == atEpics && k.epicOf(key) != nil || at == atSchedules && k.hasSchedule(key))
}

func (k *kept) listIn(text string) (address, bool) {
	u, err := url.Parse(text)
	if err != nil || text == "" || len(text) > longIn || u.Scheme != "" || u.Host != "" || u.User != nil || u.Opaque != "" {
		return address{}, false
	}
	q, err := url.ParseQuery(u.RawQuery)
	a := addressed(u.EscapedPath(), q)
	return a, err == nil && k.isList(a.path)
}

func pathOf(r *http.Request) string {
	_, path, _ := strings.Cut(strings.TrimPrefix(r.URL.EscapedPath(), Root), "/")
	return path
}

func (p *page) comes(r *http.Request) {
	p.query = r.URL.Query()
	q := p.query
	if l, ok := p.Content.(*list); ok {
		if q = l.part.query; slices.Contains([]string{"", "1"}, q.Get("page")) {
			q.Del("page")
		}
	}
	if a := addressed(pathOf(r), q); p.kept.isList(a.path) {
		p.from = &a
	}
	if a, ok := p.kept.listIn(p.query.Get(inList)); ok {
		p.within = &a
	}
}

func listedIn(path, in string) string {
	if in == "" || path == "" || len(in) > longIn {
		return path
	}
	sign := "?"
	if strings.Contains(path, "?") {
		sign = "&"
	}
	return path + sign + url.Values{inList: {in}}.Encode()
}

func (p page) link(path string) string {
	if p.from == nil {
		return p.Base + path
	}
	return p.Base + listedIn(path, p.from.String())
}

func (p page) keeps(path string) string {
	if p.within == nil {
		return p.Base + path
	}
	return p.Base + listedIn(path, p.within.String())
}

func (p page) keptIn() url.Values {
	q := url.Values{}
	if p.within != nil {
		q.Set(inList, p.within.String())
	}
	return q
}

func (k *kept) viewAt(e placed) string {
	switch {
	case e.trouble != nil:
		return demandAt(e.trouble.ID)
	case e.silent != nil:
		return viewAt(atMachines, e.key())
	case e.answer != nil:
		return viewAt(atActs, e.answer.ID)
	case e.it == nil:
		return viewAt(atQueues, e.queue)
	case !e.listed():
		return cloud.StoryAt(e.it.ID)
	}
	path := viewAt(atActions, e.it.ID)
	if call := k.first(e.it); call != nil {
		path += "/" + strconv.FormatUint(call.ID, 10)
	}
	return path
}

func (k *kept) viewOf(key string) string {
	if e, ok := k.entry(key); ok {
		return k.viewAt(e)
	}
	if k.state.Items[key] != nil {
		return cloud.StoryAt(key)
	}
	return ""
}

func rowKey(e placed) string {
	if e.it != nil && e.answer == nil {
		return "s-" + e.it.ID
	}
	return e.key()
}

type spot struct{ value, path string }

func (k *kept) spots(all []placed) (spots []spot) {
	for _, e := range all {
		spots = append(spots, spot{e.key(), k.viewAt(e)})
	}
	return spots
}

func around(n, of int, at func(i int) string) (before, after string) {
	if n > 0 {
		before = at(n - 1)
	}
	if n >= 0 && n+1 < of {
		after = at(n + 1)
	}
	return before, after
}

func besides(all []spot, value string) (before, after string) {
	n := slices.IndexFunc(all, func(s spot) bool { return s.value == value })
	return around(n, len(all), func(i int) string { return all[i].path })
}

func (p page) as(list address, content any) page {
	p.from, p.within, p.query, p.Content = &list, nil, list.query, content
	return p
}

func (p page) spotsOf(list address) (all []spot) {
	r := &http.Request{URL: &url.URL{RawQuery: list.query.Encode()}}
	rows := func(tables ...table) (all []spot) {
		for _, t := range tables {
			for _, one := range t.Rows {
				all = append(all, spot{one.Value, one.path})
			}
		}
		return all
	}
	requests := func(open []*engine.Item) (all []spot) {
		for _, it := range open {
			all = append(all, spot{it.ID, cloud.StoryAt(it.ID)})
		}
		return all
	}
	k := p.kept
	switch list.path {
	case "":
		for _, f := range []folder{k.demanded(list.query, false), *k.view(engine.InRunning), k.next} {
			all = append(all, k.spots(f.all())...)
		}
		return all
	case atActions:
		return k.spots(k.demanded(list.query, true).all())
	case atInbox:
		_, content, _ := inbox(k, r)
		return requests(content.(wishes).whole)
	case atProcess:
		return requests(engine.AboutProcess(k.state))
	case atMachines:
		_, content, _ := plants(k, r)
		q := p.as(list, content)
		return rows(q.Machines(), q.Remotes())
	case atSchedules:
		return rows(p.as(list, nil).Timetable())
	case atStatus:
		q := p.as(list, nil)
		return rows(q.MachineStatus(), q.AgentStatus())
	case atAgents:
		return rows(p.as(list, nil).Agents())
	case atEpics:
		return rows(p.as(list, nil).Epics())
	case atPerformance:
		_, content, _ := performance(k, r)
		return rows(p.as(list, content).Performance())
	case atWorkflows:
		q := p.as(list, nil)
		return rows(q.Flows(), q.Tasks())
	}
	switch c := p.Content.(type) {
	case people:
		return rows(p.as(list, c).People())
	case slackPage:
		return rows(p.as(list, c).Channels())
	case thing:
		if c.list != nil {
			p.Content = c.list
			return p.spotsOf(list)
		}
	}
	at, key, _ := strings.Cut(list.path, "/")
	key, _ = url.PathUnescape(key)
	switch at {
	case atEpics:
		return k.spots(k.epicOf(key).open)
	case atSchedules:
		return requests(k.ranOf(strings.TrimPrefix(key, scheduleKey(""))))
	}
	return nil
}

func (p page) beside(in address, value string) (before, after string) {
	if in.path == atStories {
		r := &http.Request{URL: &url.URL{RawQuery: in.query.Encode()}}
		_, content, _ := stories(p.kept, r, p.person)
		all := content.(*list).whole
		n := slices.IndexFunc(all, func(h hit) bool { return h.key() == value })
		return around(n, len(all), func(i int) string { return p.kept.viewAt(all[i].placed) })
	}
	return besides(p.spotsOf(in), value)
}

type way struct{ Back, Before, After string }

func (p page) usual() (list, value, row string) {
	switch c := p.Content.(type) {
	case told:
		return p.kept.leads(c.Item.ID), c.Item.ID, "s-" + c.Item.ID
	case question:
		return p.kept.leads(c.id), c.id, "s-" + c.id
	case asked:
		return atActions, c.id, c.id
	case cloud.Issue:
		return atActions, "", ""
	case thing:
		if c.kind == kindQueue {
			return p.kept.leads(c.key), c.key, c.key
		}
		return c.at, c.key, c.key
	}
	return "?", "", ""
}

func (p page) Way() way {
	usual, value, row := p.usual()
	list := p.within
	if list == nil {
		a, _ := p.kept.listIn(usual)
		if a.path == atPerformance && p.query.Has("days") {
			a.query.Set("days", p.query.Get("days"))
		}
		list = &a
	}
	w := way{Back: p.Base + list.with(value) + "#" + url.PathEscape(row)}
	to := func(path string) string {
		if path == "" {
			return ""
		}
		return p.Base + path
	}
	before, after := p.beside(*list, value)
	w.Before, w.After = to(listedIn(before, list.String())), to(listedIn(after, list.String()))
	return w
}

type elsewhere string

func (to elsewhere) Error() string { return "the page is at " + string(to) }

func (p page) opened() error {
	asked := p.query["open"]
	if len(asked) == 0 {
		return nil
	}
	list := p.from
	if list == nil {
		c, ok := p.Content.(thing)
		if !ok || c.kind != kindQueue {
			return nil
		}
		a, _ := p.kept.listIn(filterAt(cloud.ViewAt(engine.InQueue, c.name)))
		list = &a
	}
	var all []spot
	if list.path != atStories {
		all = p.spotsOf(*list)
	}
	for _, key := range slices.Backward(asked) {
		if _, id, ok := nested(key); ok {
			key = id
		}
		if list.path == atMachines && strings.HasPrefix(key, scheduleKey("")) {
			return elsewhere(p.Base + viewAt(atSchedules, key))
		}
		path := ""
		if i := slices.IndexFunc(all, func(s spot) bool { return s.value == key }); i >= 0 {
			path = all[i].path
		} else {
			path = cmp.Or(p.kept.viewOf(key), p.kept.turnedInto(key, p.now))
		}
		if path != "" {
			return elsewhere(p.Base + listedIn(path, list.String()))
		}
	}
	return nil
}

func sameView(r *http.Request, path string) string {
	from, err := url.Parse(r.Referer())
	if err != nil || from.EscapedPath() != path {
		return path
	}
	return listedIn(path, from.Query().Get(inList))
}

type thing struct {
	kind  string
	name  string
	key   string
	at    string
	asks  []string
	list  any
	title string
}

func (t thing) about() []string { return t.asks }

type item struct {
	Title    string
	Gone     string
	Says     string
	Near     time.Time
	Over     string
	Stand    *stand
	Slots    []slot
	Fields   []field
	Within   *table
	Leads    point
	Actions  []*action
	Sent     []sent
	Do       []form
	Deeds    []deed
	Remove   *removal
	Member   *member
	Settings []settings
	Drawing  []drawn
}

func thingAt(at, key string, list any) (thing, bool) {
	if at == atEpics && key == noEpic {
		return thing{kind: kindEpic, key: key, at: at, list: list, title: "No epic"}, true
	}
	kind, name, _ := strings.Cut(key, "-")
	t := thing{kind: kind, name: name, key: key, at: at, list: list, title: capital(kind) + " " + name}
	return t, name != "" && slices.Contains(kindsOf[at], kind)
}

func (k *kept) thing(at, key string) (string, any, bool) {
	t, ok := thingAt(at, key, nil)
	if !ok {
		return "", nil, false
	}
	switch t.kind {
	case kindMachine:
		for _, h := range k.hosts {
			t.asks = append(t.asks, cloud.AboutMachine(h.Machine))
		}
	case kindRemote:
		t.asks = []string{cloud.AboutRemote(t.name)}
	case kindSchedule, kindQueue:
		t.asks = []string{t.name}
	}
	return t.title, t, true
}

func views(at string) build {
	return func(k *kept, r *http.Request) (string, any, bool) { return k.thing(at, r.PathValue("key")) }
}

func queueView(k *kept, r *http.Request) (string, any, bool) {
	return k.thing(atQueues, queueKey(r.PathValue("name")))
}

func (p page) shown(t thing) *item {
	v := &item{Title: t.title}
	found := false
	switch t.kind {
	case kindMachine:
		all := machines(p.Hosts, p.Status.Runs, p.state)
		if i := slices.IndexFunc(all, func(m machine) bool { return m.key() == t.key }); i >= 0 {
			found = true
			p.showMachine(v, all[i])
		}
	case kindRemote:
		all := p.applied.RemoteStandings(p.state)
		if i := slices.IndexFunc(all, func(s engine.RemoteStanding) bool { return s.Name == t.name }); i >= 0 {
			found = true
			v.Title, v.Fields = all[i].Name, []field{{Label: "Machines", Text: fmt.Sprint(all[i].Open)}}
			v.Settings = p.settingsOfRemote(t.key, all[i])
		}
	case kindSchedule:
		all := p.Schedules()
		if i := slices.IndexFunc(all, func(s timetable) bool { return s.Name == t.name }); i >= 0 {
			found = true
			p.showSchedule(v, all[i])
		}
	case kindAgent:
		all := query.Agents(p.Hosts, p.now)
		if i := slices.IndexFunc(all, func(a query.Agent) bool { return a.Name == t.name }); i >= 0 {
			found = true
			p.showAgent(v, all[i])
		}
	case kindMember, kindInvitation:
		found = p.showMember(v, t)
	case kindChannel:
		found = p.showChannel(v, t)
	case kindEpic:
		if e := p.kept.epicOf(t.key); e != nil {
			found = true
			p.showEpic(v, *e)
		}
	case kindRepository:
		if slices.Contains(p.kept.homes(), t.name) {
			found = true
			v.Title = t.name
			p.showRepository(v, t.name)
		}
	case kindWorkflow:
		if _, found = p.kept.rules().Workflows[t.name]; found {
			p.showWorkflow(v, t.name)
		}
	case kindTrouble:
		id, _ := strconv.ParseUint(t.name, 10, 64)
		if of := p.kept.troubles[id]; of != nil {
			found = true
			p.showTrouble(v, of)
		}
	case kindQueue:
		if e, ok := p.kept.entry(t.key); ok && e.it == nil {
			found = true
			p.showQueue(v, e)
		}
	}
	if !found {
		v.Gone = "There is no such " + t.kind + " here now."
	}
	return v
}

func (p page) showQueue(v *item, e placed) {
	v.Fields = p.parts(e)
	if e.listed() {
		v.Actions = []*action{p.demand(e)}
	}
	if carries := e.carries(); len(carries) != 0 {
		v.Fields = append(v.Fields, p.carried(carries))
	}
	v.Leads, v.Sent = point{Href: p.leads(e), Text: "Its stories"}, p.Sent(e.queue)
	if slices.ContainsFunc(v.Sent, func(s sent) bool { return s.What == cloud.ActStart && s.State == stateWaits }) {
		return
	}
	for _, l := range e.lines {
		v.Do = append(v.Do, p.Starts(l)...)
	}
}

type question struct {
	id     string
	number uint64
	answer []string
}

func (q question) about() []string { return append(q.answer, q.id) }

func (k *kept) holding(id string) placed {
	if e, ok := k.placed[id]; ok {
		return e
	}
	return placed{it: k.state.Items[id]}
}

func asks(k *kept, r *http.Request) (string, any, bool) {
	it := k.state.Items[r.PathValue("item")]
	if it == nil {
		return "", nil, false
	}
	q := question{id: it.ID, answer: k.answer(it)}
	if text := r.PathValue("number"); text != "" {
		number, err := strconv.ParseUint(text, 10, 64)
		if err != nil {
			return "", nil, false
		}
		q.number = number
		open := slices.ContainsFunc(k.calls(k.holding(it.ID).it), func(c *engine.OpenCall) bool { return c.ID == number })
		if _, asked := k.closedQuestion(it.ID, number); !open && !asked {
			return "", nil, false
		}
	}
	return cmp.Or(it.Title, it.ID), q, true
}

func (k *kept) closedQuestion(id string, number uint64) (a *action, found bool) {
	of := func(c engine.Call, over string) (*action, bool) {
		return &action{OpenCall: &engine.OpenCall{ID: number, Call: c}, Over: over}, true
	}
	switch r, at := k.replied(id, number); {
	case r.Call.Title != "" && at != 0:
		return of(r.Call, answeredAt(r.By, moment(k.event(id, at)), r.Says(), r.Note))
	case r.Call.Title != "":
		return of(r.Call, noLonger)
	}
	e := k.event(id, number)
	s := read(e)
	switch {
	case e.Operation == engine.OpStarted && s.Kind == engine.KindPerson && s.Gate != "":
		return k.judgedBy(id, e), true
	case s.To != "" && len(k.workflow(k.state.Items[id]).Steps[s.To].Answers) != 0:
		return of(engine.Call{Kind: engine.CallDecide, Title: cmp.Or(engine.Opening(s.Reason), "What follows step "+s.To)}, noLonger)
	}
	return nil, false
}

func (p page) inquires(c question) *inquiry {
	e := p.kept.holding(c.id)
	v := &inquiry{Title: p.name(e), Story: point{Href: p.keeps(cloud.StoryAt(c.id)), Text: "Open the story that waits: " + p.Title(c.id)}}
	open := p.kept.calls(e.it)
	first := slices.IndexFunc(open, func(o *engine.OpenCall) bool { return o.ID == c.number })
	if c.number == 0 && len(open) != 0 {
		first = 0
	}
	switch {
	case first >= 0:
		v.First = p.action(e.it, open[first])
	case c.number != 0:
		v.First, _ = p.kept.closedQuestion(c.id, c.number)
	case e.listed():
		v.First = p.demand(e)
	default:
		v.Over = "Nothing is asked in this way any more."
	}
	if v.First != nil {
		v.Title = v.First.Title
	}
	for i, o := range open {
		if i != first {
			v.More = append(v.More, p.action(e.it, o))
		}
	}
	switch {
	case first >= 0:
		v.Fields = p.parts(e)
	case c.number == 0 && v.First != nil:
		v.Fields = p.Standing(e.it)
	default:
		v.Story.Text = "Open the story: " + p.Title(c.id)
	}
	v.Fields = append(v.Fields, p.categorised(e.it)...)
	v.Sent = p.Sent(c.id)
	return v
}

type inquiry struct {
	Title  string
	Over   string
	First  *action
	More   []*action
	Fields []field
	Sent   []sent
	Story  point
}

func (k *kept) judgedBy(id string, e ledger.Event) *action {
	var of engine.Action
	json.Unmarshal([]byte(e.Evidence), &of)
	a := &action{OpenCall: &engine.OpenCall{ID: e.Sequence, Call: engine.Call{Kind: engine.CallDecide, Title: engine.WorkOf(of.Gate) + " asks " + of.Person, Reason: of.Reason}}, Over: noLonger}
	if of.Question != nil {
		a.Call = *of.Question
	}
	for _, later := range k.log[id] {
		s := read(later)
		if later.Sequence <= e.Sequence || later.Operation != engine.OpFinished || s.Gate != of.Gate || s.Part != of.Part {
			continue
		}
		answer := engine.ReplyNo
		if s.Verdict == string(engine.Passed) {
			answer = engine.ReplyYes
		}
		a.Over = answeredAt(later.Actor, moment(later), capital(answer), s.Reason)
		break
	}
	return a
}

func answeredAt(by string, at time.Time, says, note string) string {
	text := by + " answered it at " + utc(at) + ": " + says
	if note != "" {
		text += ", with the reason: " + note
	}
	return text
}
