package engine

import (
	"cmp"
	"encoding/json"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/ledger"
)

const (
	OpOrchestratorBegan = "orchestrator.began"
	OpOrchestratorLeft  = "orchestrator.left"

	orchestratesField = "Orchestrates"
)

type StandIn struct {
	GoneAfter   Duration `json:",omitempty"`
	YieldsAfter Duration `json:",omitempty"`
}

type Presence struct {
	There  bool
	Gone   []string
	Listed func(Applied, State, []Action, time.Time, []string) []Trouble
	Lacks  []Matter
}

type StandsIn struct {
	Item    string
	Session string
	Presence
}

type Matter struct {
	What  string
	Item  string `json:",omitempty"`
	Title string `json:",omitempty"`
	Since time.Time

	queue, schedule   string
	message, incoming bool
	operators         bool
	machine           string
	failing           time.Time
}

type Begun struct {
	What    string
	Item    string    `json:",omitempty"`
	By      string    `json:",omitempty"`
	Task    string    `json:",omitempty"`
	Session string    `json:",omitempty"`
	Since   time.Time `json:",omitzero"`
}

type Offered struct {
	Matter
	Begun   *Begun `json:",omitempty"`
	Refused string `json:",omitempty"`
}

type orchestrating struct {
	Task  string  `json:",omitempty"`
	Step  string  `json:",omitempty"`
	Agent string  `json:",omitempty"`
	Begun []Begun `json:",omitempty"`
}

type beginning struct {
	Title  string `json:",omitempty"`
	matter Matter
}

type leaving struct{ Left []string }

func (s *Set) Orchestrates() bool {
	for _, flow := range s.Workflows {
		for _, step := range flow.Steps {
			if step.Orchestrates {
				return true
			}
		}
	}
	return false
}

func (c *checker) orchestrates(at string, s Step) {
	if !s.Orchestrates {
		return
	}
	if s.Agent == "" {
		c.faults.add("%s: it has orchestrates, and only an agent can act as the orchestrator", at)
	}
	if !s.Prime {
		c.faults.add("%s: it has orchestrates, and only the prime records what the orchestrator does, so it needs prime = true", at)
	}
	set := cmp.Or(c.set.StandIn, &StandIn{})
	if set.GoneAfter == 0 {
		c.faults.add("%s: it has orchestrates, and without session.gone_after nobody knows whether a session is there", at)
	}
	if set.YieldsAfter == 0 {
		c.faults.add("%s: it has orchestrates, and without session.yields_after nothing says how long what waits is left to a session", at)
	}
}

func (a Actor) session() bool {
	return a.Kind == ledger.KindAgent && a.For == "" && a.StandsIn == nil && slices.Contains(a.Roles, Orchestrator)
}

func (v view) orchestrates() bool {
	return v.step.Orchestrates && v.it.Trial == nil && v.it.Open[""].Kind == KindAgent
}

func (d decider) stands(id, session string) bool {
	it := d.state.Items[id]
	return it != nil && session != "" && it.Open[""].Session == session && d.view(it).orchestrates()
}

func (a Applied) StandsIn(state State, item, session string) (agent string, stands bool) {
	if stands = deciding(a, state, time.Time{}).stands(item, session); stands {
		agent = state.Items[item].Open[""].Agent
	}
	return agent, stands
}

func (v view) orchestrator() string {
	if !v.step.Orchestrates || v.it.Trial != nil || v.falls() {
		return ""
	}
	for _, id := range v.state.Live {
		if id != v.it.ID && v.view(v.state.Items[id]).orchestrates() {
			return id
		}
	}
	return ""
}

func (d decider) yields(task string) Duration {
	set := d.applied.set(d.applied.Current).StandIn
	if it := d.state.Items[task]; it != nil {
		set = cmp.Or(d.applied.set(it.Version).StandIn, set)
	}
	return cmp.Or(set, &StandIn{}).YieldsAfter
}

func (d decider) waited(m Matter, yields Duration) bool {
	return d.now.Sub(m.Since) > time.Duration(yields)
}

func (m Matter) found(found map[string]time.Time) bool {
	what, since := m.kept()
	at, is := found[what]
	return is && !since.After(at)
}

func (m Matter) kept() (what string, since time.Time) {
	if m.schedule != "" {
		return strings.TrimSpace("schedule " + m.schedule + " " + m.machine), m.failing
	}
	return m.What, m.Since
}

func (d decider) free(p Presence, waits []Matter, yields Duration) []Matter {
	if !p.There {
		return waits
	}
	return slices.DeleteFunc(slices.Clone(waits), func(m Matter) bool {
		return !d.waited(m, yields) || slices.ContainsFunc(d.state.Orchestrating, func(c Begun) bool {
			return c.Task == "" && c.about(m.What, m.Item) && d.keeps(c, p, waits, yields)
		})
	})
}

func (d decider) wakes(before map[string]time.Time, p Presence) (fresh []Waker, found []string) {
	waits := d.matters(p)
	free := d.free(p, waits, d.yields(""))
	busy := slices.ContainsFunc(d.state.Live, func(id string) bool { return d.view(d.state.Items[id]).orchestrates() })
	for _, m := range waits {
		had := m.found(before)
		if !had && !slices.Contains(free, m) {
			continue
		}
		what, _ := m.kept()
		found = include(found, what)
		if !had && !busy && !slices.ContainsFunc(fresh, func(w Waker) bool { return w.What == m.What }) {
			fresh = append(fresh, Waker{m.What, m.Title})
		}
	}
	return fresh, found
}

func (d decider) matters(p Presence) (all []Matter) {
	all = slices.Clone(p.Lacks)
	due := Decide(d.applied, d.state, d.now)
	for _, view := range Views(d.applied, d.state, due, d.now, p.Gone) {
		for _, e := range view.Entries {
			if e.Asks == Orchestrator {
				all = append(all, d.asked(e, due)...)
			}
		}
	}
	for _, w := range UnansweredWishes(d.state) {
		title, _, _ := strings.Cut(strings.TrimSpace(w.Text), "\n")
		all = append(all, Matter{What: strconv.FormatUint(w.ID, 10), Item: w.Item, Title: title, Since: w.At, message: true})
	}
	for _, id := range d.state.Order {
		it := d.state.Items[id]
		if fresh := it.NewMessages(); len(fresh) != 0 {
			m := it.message(fresh[0])
			all = append(all, Matter{What: strconv.FormatUint(m.ID, 10), Item: id, Title: "a message from " + m.From, Since: m.At, message: true, incoming: true})
		}
	}
	troubles := d.state.Troubles
	if p.Listed != nil {
		troubles = p.Listed(d.applied, d.state, due, d.now, p.Gone)
	}
	for _, t := range troubles {
		if t.Whose() == ForOrchestrator {
			all = append(all, Matter{What: strconv.FormatUint(t.ID, 10), Title: t.Heading(), Since: t.Came})
		}
	}
	for _, x := range d.state.Exceptions {
		if x.LacksWords(d.now) {
			all = append(all, Matter{What: x.ID, Item: x.Request, Title: "the exception for repository " + x.Repository + " ended by itself, and nobody has said what was changed", Since: x.Until})
		}
	}
	slices.SortStableFunc(all, func(a, b Matter) int { return a.Since.Compare(b.Since) })
	return all
}

func (d decider) asked(e Entry, due []Action) (all []Matter) {
	if e.Queue != "" {
		return []Matter{{What: e.Queue, Title: e.What, Since: d.offered(e.Queue, due), queue: e.Queue}}
	}
	it := d.state.Items[e.ID]
	if it.Ended {
		return []Matter{{What: it.ID, Item: it.ID, Title: e.What, Since: e.Since, schedule: it.Run.Schedule, machine: it.Run.Machine,
			failing: d.state.Schedules[it.Run.Schedule].of(it.Run.Machine).Fails}}
	}
	calls := it.questions()
	if it.Call != nil {
		calls = append(calls, it.Call)
	}
	for _, c := range calls {
		all = append(all, Matter{What: strconv.FormatUint(c.ID, 10), Item: it.ID, Title: c.Title, Since: c.At})
	}
	if len(all) == 0 {
		all = []Matter{{What: it.ID, Item: it.ID, Title: e.Line(), Since: it.Settled}}
	}
	return all
}

func (d decider) offered(queue string, due []Action) (since time.Time) {
	i := slices.IndexFunc(due, func(a Action) bool { return a.Kind == KindOffer && a.Queue == queue })
	if i < 0 || len(due[i].Carries) == 0 {
		return d.now
	}
	q, carries := d.applied.set(due[i].Version).Queues[queue], due[i].Carries
	since = d.state.Items[carries[min(max(q.Min, 1), len(carries))-1].Item].Since
	later := func(at time.Time) {
		if at.After(since) {
			since = at
		}
	}
	later(d.state.Moved[Spot{Queue: queue}])
	if q.AtOnce == 0 {
		return since
	}
	for _, e := range slices.Backward(d.state.Ends) {
		if it := d.state.Items[e.ID]; it.Queue == queue && it.Ended {
			later(it.Entered)
			break
		}
	}
	return since
}

func (d decider) keeps(c Begun, p Presence, waits []Matter, yields Duration) bool {
	if c.Task != "" {
		return d.stands(c.Task, c.Session)
	}
	return p.There && d.now.Sub(d.state.Orchestrated) <= time.Duration(yields) &&
		slices.ContainsFunc(waits, func(m Matter) bool { return m.What == c.What && !m.Since.After(c.Since) })
}

func (c Begun) about(what, item string) bool {
	return c.What == what || c.Item != "" && c.Item == item
}

func (d decider) touches(by Actor, n entry, waits []Matter, may func(Matter) bool) (on []Matter, other []Begun) {
	take := func(is func(Matter) bool) bool {
		found := slices.DeleteFunc(slices.Clone(waits), func(m Matter) bool { return !is(m) })
		on = append(on, found...)
		return len(found) != 0
	}
	numbered := func(id uint64, item string) {
		what := strconv.FormatUint(id, 10)
		if !take(func(m Matter) bool { return m.What == what }) {
			other = append(other, Begun{What: what, Item: item})
		}
	}
	if by.Wish != 0 {
		if it, _ := d.state.wish(by.Wish); it != nil {
			numbered(by.Wish, it.ID)
		}
	}
	action := uint64(0)
	switch v := n.payload.(type) {
	case beginning:
		if v.matter.Since.IsZero() {
			return nil, []Begun{{What: v.matter.What, Item: v.matter.Item}}
		}
		return []Matter{v.matter}, nil
	case recalled:
		if v.Ends {
			other = []Begun{{What: v.matter.Item, Item: v.matter.Item}}
		}
		return []Matter{v.matter}, other
	case wordsOfWish:
		if v.Message != 0 {
			numbered(v.Message, n.item)
			return on, other
		}
	case TroubleAct:
		numbered(v.ID, "")
		return on, other
	case exceptionEnded:
		if !take(func(m Matter) bool { return m.What == v.ID }) {
			other = append(other, Begun{What: v.ID, Item: n.item})
		}
		return on, other
	case Created:
		if n.op == OpCreated {
			take(func(m Matter) bool {
				return m.queue != "" && m.queue == v.Queue || m.schedule != "" && m.schedule == v.Schedule
			})
			return on, other
		}
	case reply:
		action = v.ID
	case ruling:
		action = v.ID
	case Result:
		if open := d.state.Items[n.item].Open[key(v.Gate, v.Part)]; open.Call != nil {
			action = open.Call.ID
		}
	}
	if n.op == OpTried {
		return on, other
	}
	if strings.HasPrefix(n.op, "schedule.") {
		take(func(m Matter) bool { return m.schedule == n.item })
		return on, other
	}
	if d.state.Items[n.item] == nil {
		return on, other
	}
	what := strconv.FormatUint(action, 10)
	switch {
	case action != 0 && take(func(m Matter) bool { return m.What == what }):
		return on, other
	case n.op == OpMessageWritten:
		if take(func(m Matter) bool { return m.Item == n.item && m.incoming }) {
			return on, other
		}
	case strings.HasPrefix(n.op, "engine.") && n.op != OpTagged:
		if take(func(m Matter) bool { return m.Item == n.item && !m.message }) {
			return on, other
		}
	default:
		if i := slices.IndexFunc(waits, func(m Matter) bool { return m.Item == n.item && may(m) }); i >= 0 {
			return append(on, waits[i]), other
		}
	}
	return on, append(other, Begun{What: n.item, Item: n.item})
}

func (d decider) orchestrated(by Actor, all []entry) (fields []*orchestrating, err error) {
	if by.StandsIn != nil {
		return d.byAgent(by, *by.StandsIn, all)
	}
	keyed := d.applied.set(d.applied.Current).Orchestrates()
	if !by.session() || !keyed && len(d.state.Orchestrating) == 0 {
		return nil, nil
	}
	p := Presence{There: true}
	waits, yields := d.matters(p), d.yields("")
	for _, n := range all {
		f := &orchestrating{}
		if keyed {
			fields = append(fields, f)
		}
		if isRaise(n.op) || n.op == OpOrchestratorLeft {
			continue
		}
		on, other := d.touches(by, n, waits, func(Matter) bool { return false })
		for _, m := range on {
			i := slices.IndexFunc(d.state.Orchestrating, func(c Begun) bool {
				return c.Task == "" && c.What == m.What && d.keeps(c, p, waits, yields)
			})
			if i < 0 {
				f.Begun = append(f.Begun, Begun{What: m.What, Item: m.Item})
			}
			other = append(other, Begun{What: m.What, Item: m.Item})
		}
		for _, o := range other {
			for _, c := range d.state.Orchestrating {
				if c.Task != "" && c.about(o.What, o.Item) && d.keeps(c, p, waits, yields) {
					return nil, d.inHands(c, yields)
				}
			}
		}
	}
	return fields, nil
}

func isRaise(op string) bool { return op == OpTroubleRaised || op == OpTroubleChanged }

func (d decider) byAgent(by Actor, as StandsIn, all []entry) (fields []*orchestrating, err error) {
	if !d.stands(as.Item, as.Session) {
		return nil, refuse("the work of %s on %s that let it act as the orchestrator is over", by.Name, as.Item)
	}
	waits, yields := d.matters(as.Presence), d.yields(as.Item)
	var mine, theirs []Begun
	for _, c := range d.state.Orchestrating {
		switch {
		case !d.keeps(c, as.Presence, waits, yields):
		case c.Task == "":
			theirs = append(theirs, c)
		default:
			mine = append(mine, c)
		}
	}
	has := func(what string) bool {
		return slices.ContainsFunc(mine, func(c Begun) bool { return c.What == what })
	}
	may := func(m Matter) bool { return !as.There || has(m.What) || d.waited(m, yields) }
	free := func(what, item string) error {
		if item == as.Item {
			return refuse("%s is the work of %s itself, and nobody acts on their own work: satelle raise says what is in its way", as.Item, by.Name)
		}
		if i := slices.IndexFunc(theirs, func(c Begun) bool { return c.about(what, item) }); i >= 0 {
			return d.inHands(theirs[i], yields)
		}
		return nil
	}
	for _, n := range all {
		f := &orchestrating{Task: as.Item, Step: d.state.Items[as.Item].Step, Agent: by.Name}
		fields = append(fields, f)
		if isRaise(n.op) || n.op == OpOrchestratorLeft {
			continue
		}
		begins := func(what, item string) {
			if !has(what) {
				c := Begun{What: what, Item: item}
				f.Begun, mine = append(f.Begun, c), append(mine, c)
			}
		}
		on, other := d.touches(by, n, waits, may)
		for _, m := range on {
			if err := free(m.What, m.Item); err != nil {
				return nil, err
			}
			if !may(m) {
				whom := Orchestrator
				if m.operators {
					whom = Operator
				}
				return nil, refuse("%s has waited for the %s since %s, and a session is there: an agent begins on it once it has waited for longer than %s", m.What, whom, m.Since.UTC().Format(time.RFC3339), yields)
			}
		}
		for _, o := range other {
			if err := free(o.What, o.Item); err != nil {
				return nil, err
			}
		}
		if as.There && len(mine)+len(on) == 0 {
			return nil, refuse("a session is there, and %s has begun on nothing that waited for the orchestrator: satelle begin lists what waits", by.Name)
		}
		for _, m := range on {
			begins(m.What, m.Item)
		}
		for _, o := range other {
			begins(o.What, o.Item)
		}
	}
	return fields, nil
}

func (d decider) inHands(c Begun, yields Duration) error {
	since := c.Since.UTC().Format(time.RFC3339)
	if c.Task == "" {
		return refuse("a session, %s, has begun on %s at %s: it is free once a session leaves it with satelle leave %s, or once no session has acted for longer than %s", c.By, c.What, since, c.What, yields)
	}
	return refuse("%s, the agent of %s, acts as the orchestrator and has begun on %s at %s: it is free once that agent leaves it or its work ends", c.By, c.Task, c.What, since)
}

func (b *Book) deciding() decider { return deciding(b.f.applied, b.f.state, b.now()) }

func (by Actor) sees() Presence {
	if by.StandsIn != nil {
		return by.StandsIn.Presence
	}
	return Presence{There: true}
}

func (by Actor) mine(c Begun) bool {
	if by.StandsIn != nil {
		return c.Task == by.StandsIn.Item && c.Session == by.StandsIn.Session
	}
	return c.Task == ""
}

func (b *Book) mayBegin(by Actor) error {
	if by.StandsIn == nil && !by.session() {
		return refuse("a session or an agent that acts as the orchestrator says what it has begun on, and %s is neither", by.Name)
	}
	return nil
}

func (b *Book) BeginOn(what string, by Actor, lacks ...Matter) error {
	return b.recordAll(by, RightChange, func() ([]entry, error) {
		if err := b.mayBegin(by); err != nil {
			return nil, err
		}
		if by.StandsIn == nil && !b.f.applied.set(b.f.applied.Current).Orchestrates() {
			return nil, refuse("no step of this factory lets an agent act as the orchestrator, so there is nobody to keep %s from", what)
		}
		d := b.deciding()
		p := by.sees()
		if by.StandsIn == nil {
			p.Lacks = lacks
		}
		waits := d.matters(p)
		i := slices.IndexFunc(waits, func(m Matter) bool { return m.What == what })
		if i < 0 {
			i = slices.IndexFunc(waits, func(m Matter) bool { return m.Item == what })
		}
		m := Matter{What: what, Item: what}
		if i >= 0 {
			m = waits[i]
		} else if it := b.f.state.Items[what]; it == nil || it.Ended || by.StandsIn == nil {
			return nil, refuse("%s does not wait for the orchestrator", what)
		}
		if slices.ContainsFunc(b.f.state.Orchestrating, func(c Begun) bool {
			return by.mine(c) && c.What == m.What && d.keeps(c, p, waits, d.yields(c.Task))
		}) {
			return nil, nil
		}
		return []entry{{op: OpOrchestratorBegan, item: m.What, payload: beginning{m.Title, m}}}, nil
	})
}

func (b *Book) Leave(what string, by Actor) error {
	return b.record(by, RightChange, func() (entry, error) {
		if err := b.mayBegin(by); err != nil {
			return entry{}, err
		}
		var left []string
		for _, c := range b.f.state.Orchestrating {
			if by.mine(c) && (c.What == what || c.Item == what) {
				left = append(left, c.What)
			}
		}
		if len(left) == 0 {
			return entry{}, refuse("%s has not begun on %s", by.Name, what)
		}
		return entry{op: OpOrchestratorLeft, item: what, payload: leaving{left}}, nil
	})
}

func (b *Book) Offers(by Actor, p Presence) (all []Offered, err error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := b.sync(); err != nil {
		return nil, err
	}
	d := b.deciding()
	waits := d.matters(p)
	for _, m := range waits {
		o := Offered{Matter: m}
		for _, c := range b.f.state.Orchestrating {
			if c.about(m.What, m.Item) && d.keeps(c, p, waits, d.yields(c.Task)) {
				o.Begun = &c
			}
		}
		if _, err := d.orchestrated(by, []entry{{op: OpOrchestratorBegan, item: m.What, payload: beginning{m.Title, m}}}); err != nil {
			o.Refused = err.Error()
		}
		all = append(all, o)
	}
	return all, nil
}

func (b *Book) endsIdle(a Action, p Presence, by Actor) (ended bool, err error) {
	err = b.recordAll(by, "", func() ([]entry, error) {
		ended = false
		v, err := b.view(a.Item)
		if err != nil || !p.There || !v.step.Orchestrates || v.it.Run == nil || v.it.Step != v.flow.Start || len(v.it.Open) != 0 {
			return nil, err
		}
		waits, yields := v.matters(p), v.yields(a.Item)
		if slices.ContainsFunc(v.free(p, waits, yields), func(m Matter) bool { return m.Item != a.Item }) {
			return nil, nil
		}
		ended = true
		n := v.end(CauseNothing, "a session is there, and nothing has waited for the orchestrator for longer than "+yields.String())[0]
		n.Revision.Paths = nil
		return []entry{{OpEnded, a.Item, a.Step, n}}, nil
	})
	return ended && err == nil, err
}

func (f *folder) orchestrates(e ledger.Event) error {
	leaves := e.Operation == OpOrchestratorLeft
	if e.ActorKind != ledger.KindAgent || !leaves && !strings.Contains(e.Evidence, `"`+orchestratesField+`"`) {
		return nil
	}
	var how *orchestrating
	var left []string
	if err := with(e, func(v struct {
		Orchestrates *orchestrating
		Left         json.RawMessage
	}) {
		if how = v.Orchestrates; leaves {
			json.Unmarshal(v.Left, &left)
		}
	}); err != nil {
		return err
	}
	if how == nil && !leaves {
		return nil
	}
	at, err := time.Parse(time.RFC3339Nano, e.At)
	if err != nil {
		return err
	}
	how = cmp.Or(how, &orchestrating{})
	session := ""
	if how.Task == "" {
		f.state.Orchestrated = at
	} else if it := f.item(how.Task); it != nil {
		session = it.Open[""].Session
		f.found(it.Run, at, e.Subject, strconv.FormatUint(e.Sequence, 10))
	}
	var on []string
	for _, c := range f.state.Orchestrating {
		on = append(on, c.Item, c.Task)
	}
	f.meets(on...)
	begun := slices.DeleteFunc(slices.Clone(f.state.Orchestrating), func(c Begun) bool {
		again := slices.ContainsFunc(how.Begun, func(o Begun) bool { return o.What == c.What })
		return c.Task == how.Task && (again || slices.Contains(left, c.What)) || !f.open(c)
	})
	for _, c := range how.Begun {
		c.By, c.Task, c.Session, c.Since = e.Actor, how.Task, session, at
		begun = append(begun, c)
	}
	f.state.Orchestrating = begun
	return nil
}

func (f *folder) open(c Begun) bool {
	if c.Task != "" {
		return deciding(f.applied, f.state, f.at).stands(c.Task, c.Session)
	}
	if x := ExceptionIn(f.state.Exceptions, c.What); x != nil {
		return x.Ended == nil
	}
	id, err := strconv.ParseUint(c.What, 10, 64)
	it := f.item(c.Item)
	switch {
	case it != nil && c.What == c.Item:
		return !it.Settled.After(c.Since)
	case it != nil:
		w := it.wish(id)
		return w != nil && w.State == WishOpen || it.Call != nil && it.Call.ID == id || slices.Contains(it.NewMessages(), id) ||
			slices.ContainsFunc(it.questions(), func(o *OpenCall) bool { return o.ID == id })
	case err != nil:
		return true
	}
	_, open := f.state.trouble(id)
	return open
}
