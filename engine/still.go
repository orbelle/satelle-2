package engine

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/ledger"
)

const (
	ByRun    = "runs"
	ByPlace  = "place"
	ByTime   = "time"
	ByItem   = "item"
	ByPerson = ForPerson
	ByAgent  = "agent"
)

const (
	StopNothing = "nothing"
	StopItem    = "item"
	StopCircle  = "circle"
)

type MovedBy struct {
	By    string    `json:",omitempty"`
	Name  string    `json:",omitempty"`
	Items []string  `json:",omitempty"`
	Until time.Time `json:",omitzero"`
	Says  string
}

type NextMove struct {
	Command string `json:",omitempty"`
	By      string
}

type Still struct {
	ID    string
	Step  string
	Since time.Time
	MovedBy
	Nothing bool       `json:",omitempty"`
	Late    bool       `json:",omitempty"`
	Moves   []NextMove `json:",omitempty"`
}

type Stop struct {
	Kind   string
	ID     string
	Circle []string `json:",omitempty"`
	Items  []Still
}

type Progress struct {
	Open    int
	Longest *Still `json:",omitempty"`
	Nothing int
	Items   []Still `json:",omitempty"`
	Stops   []Stop  `json:",omitempty"`
}

func (s Still) same(o Still) bool {
	return s.ID == o.ID && s.Step == o.Step && s.Since.Equal(o.Since) && s.Nothing == o.Nothing && s.Late == o.Late &&
		s.By == o.By && s.Name == o.Name && slices.Equal(s.Items, o.Items) && s.Until.Equal(o.Until) && s.Says == o.Says && slices.Equal(s.Moves, o.Moves)
}

func (p Progress) Of(id string) *Still {
	for _, s := range p.Items {
		if s.ID == id {
			return &s
		}
	}
	return nil
}

func ProgressOf(applied Applied, state State, now time.Time) (p Progress) {
	d := deciding(applied, state, now)
	at, queues := map[string]int{}, map[string][]*Item{}
	for _, id := range state.Live {
		it := state.Items[id]
		v := d.view(it)
		v.awaited = true
		next := v.next()
		if queue := waitsIn(next); queue != "" {
			queues[queue] = append(queues[queue], it)
		}
		if it.Trial == nil {
			at[id] = len(p.Items)
			p.Items = append(p.Items, Still{ID: id, Step: it.Step, Since: it.Nearer, MovedBy: v.movedBy(next), Late: applied.late(it, now)})
		}
	}
	for name, waiting := range queues {
		slices.SortStableFunc(waiting, func(a, b *Item) int { return a.Since.Compare(b.Since) })
		several := ofSeveral(waiting)
		for _, group := range byPlace(waiting) {
			by := d.group(name, group, several).moved
			for _, it := range group {
				if i, is := at[it.ID]; is {
					p.Items[i].MovedBy = by
				}
			}
		}
	}
	p.stops(d, at)
	p.Open = len(p.Items)
	for i := range p.Items {
		s := p.Items[i]
		if p.Longest == nil || s.Since.Before(p.Longest.Since) {
			p.Longest = &s
		}
		if s.Nothing {
			p.Nothing++
		}
	}
	return p
}

func (p *Progress) stops(d decider, at map[string]int) {
	reached := map[string]map[string]bool{}
	for _, s := range p.Items {
		reached[s.ID] = p.reach(s.ID, at)
	}
	in := map[[2]string][]int{}
	var order [][2]string
	add := func(kind, id string, i int) {
		of := [2]string{kind, id}
		if len(in[of]) == 0 {
			order = append(order, of)
		}
		if !slices.Contains(in[of], i) {
			in[of] = append(in[of], i)
		}
		p.Items[i].Nothing = true
	}
	circle := func(id string) (all []string) {
		for _, s := range p.Items {
			if reached[id][s.ID] && reached[s.ID][id] {
				all = append(all, s.ID)
			}
		}
		return all
	}
	for i, s := range p.Items {
		if s.By == "" {
			add(StopNothing, s.ID, i)
		}
		for _, id := range s.Items {
			if all := circle(id); len(all) != 0 {
				add(StopCircle, all[0], i)
			} else if _, still := d.how(id); still {
				add(StopItem, id, i)
			}
		}
	}
	for i := range p.Items {
		if s := &p.Items[i]; s.Nothing || s.Late {
			of := p.holder(d, i, at)
			s.Moves = d.view(d.state.Items[of.ID]).nextMoves(of.MovedBy)
		}
	}
	for _, of := range order {
		stop := Stop{Kind: of[0], ID: of[1]}
		if stop.Kind == StopCircle {
			stop.Circle = circle(stop.ID)
		}
		for _, i := range in[of] {
			stop.Items = append(stop.Items, p.Items[i])
		}
		p.Stops = append(p.Stops, stop)
	}
}

func (p *Progress) holder(d decider, i int, at map[string]int) Still {
	for seen := map[string]bool{}; ; {
		s, next := p.Items[i], -1
		seen[s.ID] = true
		for _, id := range s.Items {
			j, open := at[id]
			if !open || seen[id] {
				continue
			}
			if _, still := d.how(id); still || p.Items[j].Nothing {
				next = j
				break
			}
			if next < 0 && !s.Nothing {
				next = j
			}
		}
		if next < 0 {
			return s
		}
		i = next
	}
}

func (v view) nextMoves(moved MovedBy) (all []NextMove) {
	lead := Client(Orchestrator, "")
	manages := "whoever has the right " + RightManage
	add := func(by, format string, args ...any) {
		command := "satelle " + fmt.Sprintf(format, args...)
		if !slices.ContainsFunc(all, func(m NextMove) bool { return m.Command == command }) {
			all = append(all, NextMove{command, by})
		}
	}
	switch {
	case v.it.Process:
		if v.applied.leads(lead) {
			manages = Orchestrator
		}
		add(manages, "process take %s", v.it.ID)
	case v.it.Paused != nil && v.unpausable(lead) != nil:
		add(Orchestrator, "exception end WHAT")
	case v.it.Paused != nil:
		if v.applied.MayLead(lead, v.it) == nil {
			manages = Orchestrator
		}
		add(manages, "unhold %s", v.it.ID)
	case v.nobodys():
		ends, steps := v.ways()
		for _, to := range ends {
			add("a person with the right "+RightAnswer, "move %s %s REASON", v.it.ID, to)
		}
		for _, step := range steps {
			add("a person with the right "+RightAnswer, "move %s %s --adopt REASON", v.it.ID, step)
		}
	case moved.By == ByAgent && v.step.Queue != "" && v.it.Call == nil:
		add(Orchestrator, "start %s", v.step.Queue)
	default:
		for _, ways := range [][]Route{v.onward(), v.routes()} {
			for _, r := range ways {
				if by := v.mayTake(r, lead); by != "" {
					add(by, "move %s %s", v.it.ID, v.leads(r))
				}
			}
			if slices.ContainsFunc(all, func(m NextMove) bool { return m.By == Orchestrator }) {
				break
			}
		}
	}
	if len(all) != 0 {
		return all
	}
	by := "whoever applies a commit with a route from " + v.it.Step
	switch moved.By {
	case ByRun, ByPlace, ByTime:
		by = "Satelle"
	case ByPerson:
		by = called(moved.Name)
	}
	return []NextMove{{By: by}}
}

func (v view) mayTake(r Route, lead Actor) (by string) {
	to := v.leads(r)
	if v.unsaid(to, "") != nil {
		return ""
	}
	if _, err := v.mayMove(to, "", lead); err == nil {
		return Orchestrator
	}
	names := slices.DeleteFunc(slices.Clone(r.By), func(name string) bool { return name == ledger.KindSatelle })
	if _, err := v.take(to, "", "", Actor{Kind: ledger.KindPerson, Roles: names}); err != nil {
		return ""
	}
	if len(names) == 0 || slices.Contains(names, Orchestrator) {
		return called(Operator)
	}
	return strings.Join(names, " or ")
}

func NextMoves(items []Still) string {
	var mine, whos []string
	others := map[string][]string{}
	for _, s := range items {
		for _, m := range s.Moves {
			if m.By == Orchestrator {
				mine = include(mine, m.Command)
				continue
			}
			whos = include(whos, m.By)
			if m.Command != "" {
				others[m.By] = include(others[m.By], m.Command)
			}
		}
	}
	if len(mine) != 0 {
		return "next: " + strings.Join(mine, ", or ")
	}
	if len(whos) == 0 {
		return ""
	}
	says := "the orchestrator has no move"
	for _, who := range whos {
		if says += "; " + who + " can"; len(others[who]) == 0 {
			says += " move it"
		} else {
			says += ": " + strings.Join(others[who], ", or ")
		}
	}
	return says
}

func (p *Progress) reach(from string, at map[string]int) map[string]bool {
	seen := map[string]bool{}
	for next := []string{from}; len(next) != 0; next = next[1:] {
		i, open := at[next[0]]
		if !open {
			continue
		}
		for _, id := range p.Items[i].Items {
			if !seen[id] {
				seen[id] = true
				next = append(next, id)
			}
		}
	}
	return seen
}

func (s *Set) forAll() Duration {
	if s.Items == nil {
		return 0
	}
	return s.Items.IssueAfter
}

func (a Applied) late(it *Item, now time.Time) bool {
	return ranOver(a.set(a.Current).issueAfter(it), it.Quiet, now)
}

func (s *Set) issueAfter(it *Item) Duration {
	step := s.Workflows[it.Workflow].Steps[it.Step]
	return cmp.Or(step.IssueAfter, s.Queues[step.Queue].IssueAfter, s.forAll())
}

func (d decider) how(id string) (says string, still bool) {
	it := d.state.Items[id]
	switch {
	case it == nil:
		return "is not in the ledger", true
	case it.Ended:
		return "ended at " + it.Step + " without what was awaited", true
	case d.view(it).rests():
		return "is on hold at " + it.Step, true
	case d.view(it).step.Park:
		return "is at " + it.Step + ", where it is parked", true
	}
	return "is at " + it.Step, false
}

func (v view) movedBy(next []Action) (by MovedBy) {
	rank := func(m MovedBy) int { return max(0, slices.Index([]string{"", ByRun, ByPlace}, m.By)) }
	for i, a := range next {
		m := a.moved
		switch {
		case a.Kind == KindWait:
		case a.Kind == KindPerson:
			m = forPerson(a.Person, v.piece(a.Gate))
		case a.Works():
			m = forPlace(cmp.Or(a.Gate, a.Step), v.piece(a.Gate)+" waits for a place")
		case a.Kind == KindCheck:
			m = v.runs(a.Gate)
		default:
			m = MovedBy{By: ByRun, Name: a.Step, Says: "Satelle takes it on"}
		}
		if i == 0 || rank(m) != 0 && (rank(by) == 0 || rank(m) < rank(by)) {
			by = m
		}
	}
	return by
}

func (v view) piece(gate string) string {
	if gate == "" {
		return "step " + v.it.Step
	}
	return WorkOf(gate)
}

func (v view) runs(gate string) MovedBy {
	return MovedBy{By: ByRun, Name: cmp.Or(gate, v.it.Step), Says: v.piece(gate) + " is under way"}
}

func (v view) underWay(gate string, open Attempt) MovedBy {
	switch {
	case open.Kind != KindPerson:
		return v.runs(gate)
	case open.Call != nil && open.Call.Unmarked():
		return forAgent(v.piece(gate))
	}
	return forPerson(open.Person, v.piece(gate))
}

func called(name string) string {
	if name == Operator {
		return "the " + name
	}
	return name
}

func forPerson(name, what string) MovedBy {
	return MovedBy{By: ByPerson, Name: name, Says: what + " waits for " + called(name)}
}

func forAgent(what string) MovedBy {
	return MovedBy{By: ByAgent, Name: Orchestrator, Says: what + " waits for the " + Orchestrator}
}

func forPlace(name, says string) MovedBy { return MovedBy{By: ByPlace, Name: name, Says: says} }

func untilTime(at time.Time) MovedBy {
	return MovedBy{By: ByTime, Until: at, Says: "it goes on at " + at.UTC().Format(time.RFC3339)}
}

func (v view) forRoom() MovedBy {
	return forPlace(v.flow.Place(), "it waits for room at step "+v.flow.Place())
}

func (d decider) forItems(ids ...string) MovedBy {
	var all []string
	for _, id := range ids {
		how, _ := d.how(id)
		all = append(all, id+", which "+how)
	}
	return MovedBy{By: ByItem, Items: ids, Says: "it waits for " + strings.Join(all, ", and for ")}
}

func (v view) forCall(c *OpenCall) MovedBy {
	what := fmt.Sprintf("action %d", c.ID)
	switch {
	case c.Waits != 0:
		return forPlace(what, what+" waits until another one is closed")
	case c.For == ForReview:
		return forPlace(ReviewGate, v.piece(ReviewGate)+" waits for a revision")
	case c.For == ForOrchestrator, c.Unmarked():
		return forAgent(what)
	}
	return forPerson(Operator, what)
}

func (v view) untilHoldEnds() MovedBy {
	switch p := v.it.Paused; {
	case p.After != "":
		return v.forItems(p.After)
	case !p.Until.IsZero():
		return untilTime(p.Until)
	}
	return MovedBy{Says: "nothing moves it: its hold has neither a time nor an item"}
}

func (v view) parked() MovedBy {
	switch {
	case v.step.For == ForHold:
		return MovedBy{Says: "nothing moves it: at " + v.it.Step + " it waits for nobody"}
	case v.step.For == ForOrchestrator && len(v.routes()) != 0:
		return forAgent("it")
	}
	return v.routed()
}

func (v view) routed() MovedBy {
	switch {
	case len(v.routes()) == 0:
		return MovedBy{Says: "nothing moves it: no route leads on from " + v.it.Step}
	case v.mover() == Orchestrator:
		return forAgent("it")
	}
	return forPerson(Operator, "it")
}

func (d decider) startedBy(a Action, q Queue) MovedBy {
	what, by := "queue "+a.Queue, Operator
	switch {
	case a.Kind == KindWait:
		return MovedBy{Says: fmt.Sprintf("nothing moves it: queue %s starts with %d", a.Queue, q.Min)}
	case MayStart(d.applied, a, Client(Orchestrator, "")):
		return forAgent(what)
	case a.Kind == KindEarly:
		by = strings.Join(q.By, " or ")
	}
	return forPerson(by, what)
}
