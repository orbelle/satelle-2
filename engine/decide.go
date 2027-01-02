package engine

import (
	"cmp"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"
	"time"
)

type Kind string

const (
	KindCommand Kind = "command"
	KindAgent   Kind = "agent"
	KindCold    Kind = "cold"
	KindPerson  Kind = "person"
	KindAsk     Kind = "ask"
	KindCheck   Kind = "check"
	KindTask    Kind = "task"
	KindOffer   Kind = "offer"
	KindEarly   Kind = "early"
	KindMove    Kind = "move"
	KindSkip    Kind = "skip"
	KindStand   Kind = "stand"
	KindStay    Kind = "stay"
	KindExpire  Kind = "expire"
	KindDecline Kind = "decline"
	KindGoOn    Kind = "go-on"
	KindWait    Kind = "wait"
	KindEnd     Kind = "end"
	KindAdopt   Kind = "adopt"
)

type Action struct {
	Kind        Kind       `json:",omitempty"`
	Item        string     `json:"-"`
	Workflow    string     `json:",omitempty"`
	Version     string     `json:",omitempty"`
	Source      string     `json:",omitempty"`
	Commit      string     `json:",omitempty"`
	Step        string     `json:",omitempty"`
	Visit       int        `json:",omitempty"`
	Revision    Revision   `json:",omitzero"`
	Reason      string     `json:",omitempty"`
	Gate        string     `json:",omitempty"`
	Part        int        `json:",omitempty"`
	Attempt     int        `json:",omitempty"`
	Command     string     `json:",omitempty"`
	Agent       string     `json:",omitempty"`
	Prime       bool       `json:",omitempty"`
	NoPlace     bool       `json:",omitempty"`
	Apart       bool       `json:",omitempty"`
	Heavy       bool       `json:",omitempty"`
	Model       string     `json:",omitempty"`
	Effort      string     `json:",omitempty"`
	For         string     `json:",omitempty"`
	Skill       string     `json:",omitempty"`
	Person      string     `json:",omitempty"`
	Worker      string     `json:",omitempty"`
	Machine     string     `json:",omitempty"`
	MachineTags []string   `json:",omitempty"`
	Overdue     bool       `json:",omitempty"`
	Tells       bool       `json:",omitempty"`
	Session     string     `json:",omitempty"`
	Family      string     `json:",omitempty"`
	Writes      []string   `json:",omitempty"`
	Commands    []string   `json:",omitempty"`
	Branches    []string   `json:",omitempty"`
	Secrets     []string   `json:",omitempty"`
	OtherFamily bool       `json:",omitempty"`
	Sessions    []string   `json:",omitempty"`
	Families    []string   `json:",omitempty"`
	Evidence    []string   `json:",omitempty"`
	Sees        []string   `json:",omitzero"`
	Carries     []Carried  `json:",omitempty"`
	To          string     `json:",omitempty"`
	Onto        string     `json:",omitempty"`
	At          string     `json:",omitempty"`
	Cause       string     `json:",omitempty"`
	Rule        string     `json:",omitempty"`
	Queue       string     `json:",omitempty"`
	By          string     `json:",omitempty"`
	Role        string     `json:",omitempty"`
	ForMessage  uint64     `json:",omitempty"`
	Gates       [][]string `json:",omitempty"`
	Code        string     `json:",omitempty"`
	Because     []string   `json:",omitempty"`
	Look        *Looking   `json:",omitempty"`
	Backlog     *Backlog   `json:",omitempty"`
	Schedule    string     `json:",omitempty"`
	Words       []string   `json:",omitempty"`
	Criteria    []string   `json:",omitempty"`
	Raises      *Raises    `json:",omitempty"`
	Passes      []string   `json:",omitempty"`
	After       string     `json:",omitempty"`
	Until       time.Time  `json:",omitzero"`
	From        *time.Time `json:",omitempty"`
	Request     *Action    `json:"-"`
	Every       Duration   `json:"-"`
	PrimeOffers []string   `json:"-"`
	Question    *Call      `json:",omitempty"`
	First       bool       `json:",omitempty"`
	Answered    *Answered  `json:",omitempty"`
	Stood       *Stood     `json:",omitempty"`
	Unlike      string     `json:",omitempty"`
	Lacks       string     `json:",omitempty"`
	Unstuck     bool       `json:",omitempty"`
	Overrun     *Overrun   `json:",omitempty"`
	Second      *Spoiled   `json:",omitempty"`
	Last        *LastYes   `json:"-"`
	seq         uint64
	crowded     string
	moved       MovedBy
	over        bool

	orchestrates bool
}

type Overrun struct {
	Limit Duration
	At    []string
}

func overrun(limit Duration, open ...Attempt) *Overrun {
	var at []string
	for _, o := range open {
		if !o.Asked && !o.NoPlace && o.Worker != "" {
			at = include(at, o.Worker)
		}
	}
	if len(at) == 0 {
		return nil
	}
	slices.Sort(at)
	return &Overrun{limit, at}
}

func (a Action) Event() uint64 { return a.seq }

func (a Action) Where() string { return cmp.Or(a.Machine, a.Worker) }

func (a Action) Who() string { return cmp.Or(a.Agent, a.Gate, a.Command) }

func (a Action) begins() bool {
	return slices.Contains([]Kind{KindCommand, KindAgent, KindCold, KindPerson, KindAsk}, a.Kind)
}

func (a Action) Allows(branch string) bool {
	return branchName(branch) && touches(a.Branches, []string{branch})
}

func WorkOf(gate string) string {
	switch gate {
	case "":
		return "the work of the step"
	case ReviewGate:
		return "reviewing the action"
	}
	return "gate " + gate
}

func (a Action) Comes(instead, left string) string {
	if instead != "" && a.Kind != KindPerson {
		return instead + left
	}
	work := a.Reason
	if a.Works() || a.Kind == KindPerson {
		work = "step " + a.Step
		if a.Gate != "" {
			work = WorkOf(a.Gate)
		}
	}
	return "waits for a machine: " + work + left
}

func (a Action) Works() bool { return a.begins() && a.Kind != KindPerson }

func Decide(applied Applied, state State, now time.Time) []Action {
	items, queues := deciding(applied, state, now).due()
	return append(items, queues...)
}

type decider struct {
	applied Applied
	state   State
	now     time.Time
	known   *known
	heard   map[uint64]Script
	around  time.Duration
	host    string
	met     map[string]firstSeen
}

func deciding(applied Applied, state State, now time.Time) decider {
	return decider{applied: applied, state: state, now: now, known: &known{}}
}

type view struct {
	decider
	it   *Item
	set  *Set
	flow Workflow
	step Step

	counts  time.Time
	awaited bool
}

func (d decider) view(it *Item) view {
	it = d.here(it)
	set := d.applied.set(it.Version)
	flow := set.Workflows[it.Workflow]
	counts := d.now
	if it.Rests && it.Away.Before(counts) {
		counts = it.Away
	}
	return view{d, it, set, flow, flow.Steps[it.Step], counts, false}
}

func (v view) left() bool {
	if v.flow.Place() == v.flow.Start {
		return v.it.Step != v.flow.Start || v.it.Last.Step != "" && !v.it.Again
	}
	return v.it.Past
}

func (v view) held() bool {
	return !v.it.Ended && !v.it.IsTask() && (v.early(v.it.Step) || v.step.Park && v.early(v.it.Prior))
}

func (v view) early(step string) bool {
	at := [2]string{v.it.Version, v.it.Workflow}
	early, known := v.known.early[at]
	if !known {
		if v.known.early == nil {
			v.known.early = map[[2]string]map[string]bool{}
		}
		early = v.flow.before()
		v.known.early[at] = early
	}
	return early[step]
}

func (v view) letIn() bool {
	return v.flow.Place() != v.flow.Start && !v.it.IsTask() && !v.left() && !v.held()
}

func (v view) rank() int {
	switch {
	case len(v.it.Carries) != 0:
		return 0
	case v.left():
		return 1
	}
	return 2
}

func (d decider) item(it *Item) []Action {
	v := d.view(it)
	next, onto := v.next(), v.onto()
	if it.bound || onto == it.Version || !d.applied.set(onto).Workflows[it.Workflow].has(it.Step) ||
		!slices.ContainsFunc(next, func(a Action) bool { return v.flow.begins(it, a) }) {
		return next
	}
	a := v.base(KindAdopt, "its first work begins on the version in force")
	a.To = it.Step
	v.changes(&a, onto)
	return []Action{a}
}

func (v view) next() []Action {
	it := v.it
	switch {
	case v.step.End || it.Ended:
		return nil
	case v.unwanted() != "":
		return v.end(CauseOver, v.unwanted())
	case v.mixed() != "":
		return v.end(CauseOver, v.mixed())
	case it.Process:
		return v.wait(forPerson(Operator, "it"), "%s", forManage)
	case v.rests():
		return v.paused()
	case it.Call != nil:
		return v.called()
	case it.Request != nil:
		return v.request()
	case v.step.Park:
		return v.wait(v.parked(), "set aside from %s: %s", it.Prior, it.Last.Reason)
	case it.Code != nil && !it.Code.Read && it.Step == v.flow.Start:
		return v.wait(MovedBy{By: ByRun, Name: it.Step, Says: "Satelle reads what was handed in"}, "waits until %s is read", it.Code.Code)
	}
	if next := v.look(); next != nil {
		return next
	}
	if it.Stay != "" {
		return v.wait(v.routed(), "waits here until it changes: %s", it.Stay)
	}
	if reason := v.depends(); reason != "" {
		return v.wait(v.forItems(v.dependsOn()...), "%s", reason)
	}
	if rule := v.unmet(v.step.When); rule != "" && it.Began.IsZero() && it.Task == "" {
		why := "the step is skipped, " + rule
		if v.last() {
			return []Action{v.base(KindEnd, why)}
		}
		return v.move(v.step.Pass, CauseSkip, why, rule, nil)
	}
	if it.Task != "" {
		return v.wait(v.forItems(it.Task), "carried by %s", it.Task)
	}
	if it.Work != nil && it.Work.Answer == FoundNothing {
		return v.end(CauseNothing, it.Work.Reason)
	}
	began := it.began(v.counts)
	if began.IsZero() && !v.step.works() && len(v.step.Gates) == 0 {
		began = it.Entered.Add(it.Rested)
	}
	if v.step.Queue == "" && !began.IsZero() && len(it.Waiting) == 0 && v.stayIsOver(began) {
		if due := v.goesOn(); it.InTime && len(it.Open) == 0 && len(due) != 0 && !slices.ContainsFunc(due, func(a Action) bool { return !a.settles() }) {
			return due
		}
		return v.ranOut()
	}
	return v.goesOn()
}

func (a Action) settles() bool {
	return slices.Contains([]Kind{KindMove, KindEnd, KindStay, KindSkip, KindStand}, a.Kind)
}

func (v view) goesOn() []Action {
	it := v.it
	if v.step.Stories != nil {
		return v.gathers()
	}
	returned := it.Queued != nil && it.Queued.Revision.ID == it.Revision.ID
	if returned && it.Queued.Verdict != Passed {
		return v.settle(it.Queued.Verdict, []string{it.Queued.Reason}, nil)
	}
	if open, ok := it.Open[""]; ok {
		if v.isUnbegun(open, v.stay(open)) {
			return []Action{v.unbegun(open)}
		}
		return v.wait(v.underWay("", open), "the step's work is under way, attempt %d", open.Attempt)
	}
	if it.Work != nil && it.Work.Verdict != Passed {
		due := v.settle(it.Work.Verdict, []string{it.Work.Reason}, nil)
		if it.Work.Missed && due[0].Kind == KindMove {
			due[0].Evidence = it.Last.Evidence
		}
		return due
	}
	needs := [][]string{}
	for _, g := range v.step.Needs {
		needs = append(needs, []string{g})
	}
	if verdict, reasons, due := v.judge(needs, it.EnteredBy, false); verdict != Passed {
		for i := range due {
			due[i].PrimeOffers = v.step.PrimeOffers
		}
		return v.settle(verdict, reasons, due)
	}
	if v.step.works() && it.Work == nil {
		if left, limit, set := v.patience("", 0, false); v.step.Agent != "" && set && left <= 0 {
			return v.settle(Cannot, []string{outwaited(v.step.Agent, limit)}, nil)
		}
		if id := v.orchestrator(); id != "" {
			return v.wait(v.forItems(id), "waits until %s has ended, whose agent acts as the orchestrator", id)
		}
		return []Action{v.do()}
	}
	verdict, reasons, due := v.judge(v.step.Gates, it.EnteredBy, false)
	switch {
	case verdict != Passed || v.step.Queue == "" || v.last():
		return v.settle(verdict, reasons, due)
	case returned:
		return v.settle(Passed, []string{it.Queued.Reason}, nil)
	case v.spent(v.step.Limit, it.Since):
		return v.ranOut()
	}
	due = v.wait(MovedBy{}, "waits in queue %s", v.step.Queue)
	due[0].Queue = v.step.Queue
	return due
}

func (v view) mixed() string {
	if v.it.Queue == "" || v.it.bound && v.it.Revision.ID != "" {
		return ""
	}
	var of []string
	for _, c := range v.it.Carries {
		if story := v.state.Items[c.Item]; story != nil {
			of = include(of, cmp.Or(story.Repository, "no repository"))
		}
	}
	if len(of) < 2 {
		return ""
	}
	return fmt.Sprintf("it carries stories of %d repositories (%s), and a task works in one", len(of), strings.Join(of, ", "))
}

func (v view) called() []Action {
	open := v.it.Call
	if open.For != ForReview || v.it.Revision.ID == "" {
		return v.wait(v.forCall(open), "%s", open.awaits())
	}
	if under, ok := v.it.Open[key(ReviewGate, 0)]; ok {
		return []Action{v.pending(ReviewGate, 0, Gate{}, under)}
	}
	by := v.set.Actions.Of(open.Kind)
	a := v.ask(ReviewGate, 0, Gate{Review: by.Skill, Agents: []string{by.Agent}, Evidence: []string{}})
	if left, limit, set := v.patience(ReviewGate, 0, false); set && left <= 0 {
		out := v.base(KindExpire, outwaited(by.Agent, limit))
		out.Gate, out.Attempt = ReviewGate, a.Attempt
		return []Action{out}
	}
	a.Reason = fmt.Sprintf("action %d is reviewed before the operator sees it", open.ID)
	return []Action{a}
}

func (v view) rests() bool {
	return v.it.Paused != nil && (v.it.Request == nil || !v.it.Paused.Leaving)
}

func (v view) paused() []Action {
	p := v.it.Paused
	if other := v.state.Items[p.After]; other != nil && other.Ended {
		return []Action{v.base(KindGoOn, fmt.Sprintf("%s ended at %s", other.ID, other.Step))}
	}
	if !p.Until.IsZero() && !v.now.Before(p.Until) {
		return []Action{v.base(KindGoOn, "the time it was on hold for has come")}
	}
	next := slices.DeleteFunc(v.look(), func(a Action) bool { return a.Kind == KindWait })
	return append(next, v.wait(v.untilHoldEnds(), "%s", v.onHold())...)
}

func OnHold(applied Applied, state State, id string) string {
	it := state.Items[id]
	if it == nil || it.Paused == nil {
		return ""
	}
	return deciding(applied, state, time.Time{}).view(it).onHold()
}

func (v view) onHold() string {
	p, until := v.it.Paused, "it is taken off"
	if other := v.state.Items[p.After]; other != nil {
		until = fmt.Sprintf("%s ends, which is at %s", other.ID, other.Step)
	} else if !p.Until.IsZero() {
		until = p.Until.UTC().Format(time.RFC3339)
	}
	says := fmt.Sprintf("on hold until %s: %s", until, p.Reason)
	if v.it.Declined != "" {
		says += "; its last move was declined: " + v.it.Declined
	}
	return says
}

func (v view) patience(gate string, part int, asked bool) (left time.Duration, limit Duration, set bool) {
	it, k := v.it, key(gate, part)
	spent := it.Spent
	if asked {
		spent = it.Asked
	}
	live := v.flow.asks(it) == asked
	waits := live && it.Waiting[k]
	if _, awaited := spent[k]; !awaited && !waits {
		return 0, 0, false
	}
	running := max(0, v.counts.Sub(it.Tallied))
	if v.step.AgentWait != 0 && !asked {
		left, limit, set = time.Duration(v.step.AgentWait)-it.Idle, v.step.AgentWait, true
		if live && len(it.Waiting) != 0 {
			left -= running
		}
	}
	if own := v.set.Gates[gate].AgentWait; own != 0 {
		rest := time.Duration(own) - spent[k]
		if waits {
			rest -= running
		}
		if !set || rest < left {
			left, limit, set = rest, own, true
		}
	}
	return left, limit, set
}

func outwaited(agent string, limit Duration) string {
	return fmt.Sprintf("agent %s was at its limit for longer than the %s that agent_wait allows", agent, limit)
}

func (v view) timed() bool {
	if v.it.Ended || v.it.Process || v.it.Paused != nil && len(v.it.Open) == 0 && len(v.it.Waiting) == 0 {
		return false
	}
	if v.it.Call != nil {
		return v.step.AgentWait != 0 && len(v.it.Waiting) != 0
	}
	timed := v.step.Limit != 0 || v.step.Queue != "" || v.step.NoPlace
	for _, open := range v.it.Open {
		g := v.set.Gates[open.Gate]
		timed = timed || g.light() || g.most(open.Asked) != 0
	}
	if len(v.it.Waiting) == 0 {
		return timed
	}
	timed = timed || v.step.AgentWait != 0
	for name, g := range v.set.Gates {
		for part := range g.Agents {
			timed = timed || g.AgentWait != 0 && v.it.Waiting[key(name, part)]
		}
	}
	return timed
}

func (v view) ranOut() []Action {
	due := v.settle(Cannot, []string{fmt.Sprintf("the limit of %s at this step ran out", v.step.Limit)}, nil)
	if due[0].Kind != KindWait {
		due[0].Overrun = overrun(v.step.Limit, slices.Collect(maps.Values(v.it.Open))...)
	}
	due[0].over = true
	return due
}

func (v view) unmet(w When) string {
	return w.unmet(v.it.Category, v.it.Tags, v.it.Repository, v.it.Revision.Paths)
}

func ranOver(limit Duration, since, at time.Time) bool {
	return limit != 0 && !at.Before(since.Add(time.Duration(limit)))
}

func (d decider) over(limit Duration, since time.Time) bool { return ranOver(limit, since, d.now) }

func (v view) spent(limit Duration, since time.Time) bool { return ranOver(limit, since, v.counts) }

func (v view) base(kind Kind, reason string) Action {
	revision := v.it.Revision
	revision.Files = nil
	return Action{Kind: kind, Item: v.it.ID, Workflow: v.it.Workflow, Version: v.it.Version, Source: v.set.Source,
		Step: v.it.Step, Visit: v.it.Visit, Revision: revision, Reason: reason}
}

func (v view) wait(by MovedBy, format string, args ...any) []Action {
	a := v.base(KindWait, fmt.Sprintf(format, args...))
	a.moved = by
	return []Action{a}
}

func (v view) move(to, cause, reason, rule string, evidence []string) []Action {
	if cause == CausePass && v.judgesRoom(v.step.Gates) != "" {
		return v.goes(to, cause, reason, rule, evidence)
	}
	note, err := v.joins(v.flow, to, v.it.Category, v.it.Tags)
	if err != nil {
		due := v.wait(forPlace(to, "it waits for a place at step "+to), "%s", err)
		due[0].crowded = to
		return due
	}
	return v.goes(to, cause, noted(reason, note), rule, evidence)
}

func (v view) goes(to, cause, reason, rule string, evidence []string) []Action {
	a := v.base(KindMove, reason)
	a.To = to
	a.Onto = v.it.Version
	a.Cause = cause
	a.Rule = rule
	a.Evidence = evidence
	return []Action{a}
}

func (v view) do() Action {
	s := v.step
	a := v.ask("", 0, Gate{Command: s.Command, Person: s.Person, Secrets: s.Secrets, Criteria: s.Criteria})
	if s.Agent != "" {
		a.Kind = KindAgent
	}
	a.Reason = "the step names it"
	a.Agent = s.Agent
	a.Prime = s.Prime
	a.PrimeOffers = s.PrimeOffers
	a.NoPlace = s.NoPlace
	a.Skill = s.Skill
	a.Writes = s.Writes
	a.Commands = s.Commands
	a.Branches = s.Branches
	a.Raises = s.Raises
	a.orchestrates = s.Orchestrates
	if v.it.Run != nil {
		a.Schedule = v.it.Run.Schedule
		if v.it.Step == v.flow.Start {
			a.Words = []string{FoundWork, FoundNothing}
		}
	}
	return a
}

func (v view) settle(verdict Verdict, reasons []string, due []Action) []Action {
	reason := strings.Join(reasons, "; ")
	to, cause := v.step.Fail, CauseFail
	switch verdict {
	case "":
		return due
	case Passed:
		if v.last() {
			return []Action{v.base(KindEnd, cmp.Or(reason, "the step passed"))}
		}
		if v.step.Pass == "" && v.it.Run != nil {
			return v.end(CausePass, cmp.Or(reason, "the step passed"))
		}
		if v.step.Pass == "" {
			return v.wait(v.routed(), "the step passed and names no pass")
		}
		return v.move(v.step.Pass, CausePass, cmp.Or(reason, "the step passed"), "", nil)
	case Cannot:
		to, cause = cmp.Or(v.step.Stuck, v.flow.Stuck), CauseStuck
	case Failed:
		if v.it.Work != nil && v.it.Work.Again {
			to = v.it.Step
		}
		n := v.it.Failures[v.it.Step]
		if !v.it.Counted {
			n++
		}
		if h := v.step.Hold; h != nil && n >= h.Rounds {
			to, cause, reason = h.To, CauseHold, fmt.Sprintf("failure %d of the %d that hold allows: %s", n, h.Rounds, reason)
		}
	}
	if to == "" && v.it.Run != nil {
		return v.end(CauseFail, reason)
	}
	if to == "" {
		a := v.base(KindStay, reason)
		a.Cause = cause
		return []Action{a}
	}
	return v.move(to, cause, reason, "", reasons)
}

func (v view) judge(groups [][]string, since uint64, fresh bool) (Verdict, []string, []Action) {
	reasons := []string{}
	for _, group := range groups {
		var due []Action
		var failed, cannot []string
		for _, name := range group {
			verdict, reason, next := v.gate(name, since, fresh)
			due = append(due, next...)
			line := strings.TrimSuffix(fmt.Sprintf("%s %s: %s", name, verdict, reason), ": ")
			switch verdict {
			case Passed, Skipped:
				reasons = append(reasons, line)
			case Failed:
				failed = append(failed, line)
			case Cannot:
				cannot = append(cannot, line)
			}
		}
		switch {
		case len(due) != 0:
			return "", nil, due
		case len(failed) != 0:
			return Failed, append(failed, cannot...), nil
		case len(cannot) != 0:
			return Cannot, cannot, nil
		}
	}
	return Passed, reasons, nil
}

func (v view) gate(name string, since uint64, fresh bool) (Verdict, string, []Action) {
	g := v.set.Gates[name]
	if rule := v.unmet(g.When); rule != "" {
		if r, ok := v.it.Results[key(name, 0)]; ok && r.Verdict == Skipped && r.Rule == rule && r.Revision.ID == v.it.Revision.ID {
			return Skipped, rule, nil
		}
		a := v.base(KindSkip, "the gate is skipped, "+rule)
		a.Gate, a.Rule = name, rule
		return "", "", []Action{a}
	}
	if v.it.Revision.ID == "" {
		return "", "", v.wait(forPlace(name, "gate "+name+" waits for a revision to judge"), "gate %s has no revision to judge", name)
	}
	if g.Room != 0 {
		return v.roomed(name, g, since, fresh)
	}
	parts := max(1, len(g.Agents))
	var due []Action
	var reasons []string
	count := map[Verdict]int{}
	for part := range parts {
		k := key(name, part)
		if open, ok := v.it.Open[k]; ok {
			due = append(due, v.pending(name, part, g, open))
			continue
		}
		r, ok := v.it.Results[k]
		if !ok || !v.stands(name, g, r, since, fresh) {
			if yes := v.it.Yes[k]; v.yesStands(name, g, yes, since, fresh) {
				due = append(due, v.stand(name, yes))
				continue
			}
			if left, limit, set := v.patience(name, part, fresh); len(g.Agents) != 0 && set && left <= 0 {
				count[Cannot]++
				reasons = append(reasons, outwaited(g.Agents[part], limit))
				continue
			}
			due = append(due, v.ask(name, part, g))
			continue
		}
		count[r.Verdict]++
		if r.Verdict != Passed {
			reasons = append(reasons, r.Reason)
		}
	}
	if len(due) != 0 {
		return "", "", due
	}
	need := parts
	switch g.Combine {
	case "any":
		need = 1
	case "majority":
		need = parts/2 + 1
	}
	switch reason := strings.Join(reasons, "; "); {
	case count[Passed] >= need:
		return Passed, "", nil
	case count[Passed]+count[Cannot] >= need:
		return Cannot, reason, nil
	default:
		return Failed, reason, nil
	}
}

func (v view) stands(name string, g Gate, r Outcome, since uint64, fresh bool) bool {
	if r.Verdict == Skipped || (fresh || g.Room != 0) && r.Seq <= since {
		return false
	}
	if r.Verdict != Passed {
		return r.Seq > since && r.Revision.ID == v.it.Revision.ID
	}
	if !reflect.DeepEqual(v.applied.set(r.Version).Gates[name], g) {
		return false
	}
	return r.Revision.ID == v.it.Revision.ID || !g.CarryPaths && g.Carry && r.Revision.Change != "" && r.Revision.Change == v.it.Revision.Change
}

func (v view) yesStands(name string, g Gate, yes Yes, since uint64, fresh bool) bool {
	return g.CarryPaths && yes.Event != 0 && !yes.Over && (!fresh || yes.Seq > since) &&
		reflect.DeepEqual(v.applied.set(yes.Version).Gates[name], g) && g.alike(yes.Revision, v.it.Revision)
}

func (v view) stand(name string, yes Yes) Action {
	stood := Stood{yes.Event, yes.Revision.ID, yes.By, yes.At}
	a := v.base(KindStand, fmt.Sprintf("the yes of %s stands: answer %d for revision %s at %s; the files that when.paths matches are changed in the same way",
		stood.By, stood.Event, stood.Revision, stood.At.UTC().Format(time.RFC3339)))
	a.Gate, a.Stood = name, &stood
	return a
}

func (v view) ask(name string, part int, g Gate) Action {
	a := v.base(KindCommand, "gate "+name+" has no result that stands for this revision")
	a.Gate, a.Part, a.Secrets, a.Apart, a.Heavy, a.NoPlace = name, part, g.Secrets, g.Apart, g.Heavy, g.NoPlace
	switch {
	case g.Review != "":
		a.Kind = KindCold
		a.Agent = g.Agents[part]
		a.Skill = g.Review
		a.Sees = g.Evidence
		a.OtherFamily = g.OtherFamily
		a.Sessions = v.it.Sessions
		a.Families = v.it.Families
	case g.Person != "":
		a.Kind, a.Person = KindPerson, g.Person
		if g.CarryPaths {
			a.Last = g.last(v.it.Yes[key(name, part)], v.it.Revision)
		}
	case g.Ask != "":
		a.Kind, a.Command, a.NoPlace, a.Apart = KindAsk, g.Ask, true, false
	default:
		a.Command = g.Command
	}
	a.Attempt = v.it.Tries[key(name, part)] + 1
	a.Second = v.it.spoiledAt(key(name, part))
	if g.Criteria {
		a.Criteria = v.set.Criteria.names(v.it.Text)
	}
	a.Carries = v.it.Carries
	if a.Sees == nil {
		a.Evidence = v.it.Last.Evidence
	}
	a.Request = v.requested()
	return a
}

func (v view) pending(name string, part int, g Gate, open Attempt) Action {
	a := v.base(KindWait, fmt.Sprintf("%s is under way, attempt %d", WorkOf(name), open.Attempt))
	a.moved = v.underWay(name, open)
	if most := g.most(open.Asked); v.isOver(most, open) {
		a = v.base(KindExpire, fmt.Sprintf("the limit of %s ran out", most))
		a.Overrun = overrun(most, open)
	} else if v.isUnbegun(open, cmp.Or(most, v.stay(open))) {
		a = v.unbegun(open)
	} else if open.Asked {
		a = v.base(KindCheck, "gate "+name+" has been asked and not answered")
		a.seq = open.seq
		a.Command = g.Answer
		a.Every = g.Every
		a.Secrets = g.Secrets
		if r := v.it.Request; r != nil && open.seq > r.seq {
			a.Request = v.requested()
		}
	}
	a.Gate, a.Part, a.Attempt, a.Person = name, part, open.Attempt, g.Person
	return a
}

func (v view) requested() *Action {
	if v.it.Request == nil || v.it.Call != nil {
		return nil
	}
	r := *v.it.Request
	if to, _, err := v.target(r.To, r.At); err == nil {
		r.To = to
	}
	return &r
}

func (v view) request() []Action {
	r := v.it.Request
	verdict, reasons, due := v.judge(r.Gates, r.seq, true)
	if verdict == "" {
		return due
	}
	why := strings.Join(reasons, "; ")
	if verdict == Passed {
		to, onto, err := v.target(r.To, r.At)
		if err == nil {
			err = v.unsaid(to, r.Reason)
		}
		var note string
		if err == nil && v.judgesRoom(r.Gates) == "" {
			note, err = v.joins(v.applied.set(onto).Workflows[v.it.Workflow], to, v.it.Category, v.it.Tags)
		}
		if err == nil {
			due = v.goes(to, CauseRequest, noted(r.Reason, note), "", reasons)
			v.changes(&due[0], onto)
			due[0].By = r.By
			due[0].Role = r.Role
			due[0].Unstuck = r.Unstuck
			due[0].ForMessage = r.ForMessage
			return due
		}
		why = err.Error()
	}
	return v.decline(why)
}

func (v view) decline(why string) []Action {
	a := v.base(KindDecline, why)
	a.To = v.it.Request.To
	return []Action{a}
}

func (v view) target(to, step string) (string, string, error) {
	if to == Prior {
		to = v.it.Prior
	} else if s := v.flow.Steps[to]; !v.step.Park && !v.step.End || s.End || s.Park {
		return to, v.it.Version, nil
	}
	return v.resume(to, step)
}

func (v view) resume(to, step string) (string, string, error) {
	flow, ok := v.applied.set(v.onto()).Workflows[v.it.Workflow]
	if !ok {
		return "", "", refuse("the applied workflows no longer hold %s", v.it.Workflow)
	}
	switch {
	case flow.has(to) && step != "" && step != to:
		return "", "", refuse("it goes on at %s, which the applied workflow still has", to)
	case !flow.has(to) && step == "":
		return "", "", refuse("the applied workflow has no step %s to go on at, so name the step to use", to)
	case !flow.has(to) && !flow.has(step):
		return "", "", refuse("the applied workflow has no step %s to work at", step)
	}
	return cmp.Or(step, to), v.onto(), nil
}

func (v view) depending() Depends {
	if v.it.bound {
		return v.set.Depends
	}
	return v.applied.set(v.onto()).Depends
}

func (v view) depends() string {
	if v.it.Step != v.flow.Place() || !v.it.Began.IsZero() {
		return ""
	}
	on := v.dependsOn()
	if len(on) == 0 {
		return ""
	}
	other := v.state.Items[on[0]]
	if other == nil {
		return fmt.Sprintf("waits for %s, which is not in the ledger", on[0])
	}
	return fmt.Sprintf("waits for %s, which is at %s", other.ID, other.Step) + v.word(other)
}

func (v view) dependsOn() (on []string) {
	d := v.depending()
	if d.Tag == "" {
		return nil
	}
	for _, tag := range v.it.Tags {
		if id, ok := strings.CutPrefix(tag, d.Tag+":"); ok && !v.met(id) && !slices.Contains(on, id) {
			on = append(on, id)
		}
	}
	return on
}

func (v view) met(id string) bool {
	other := v.state.Items[id]
	return other != nil && other.Ended && slices.Contains(v.depending().MetBy, other.Step)
}

type row struct {
	it     *Item
	order  int
	urgent bool
	rank   int
	over   bool
	holds  int
	next   []Action
}

func (d decider) rows() (rows []row) {
	for _, id := range d.state.Live {
		it := d.state.Items[id]
		next := d.item(it)
		if len(next) == 0 {
			continue
		}
		r := row{it: it, order: d.state.orders(it), rank: d.view(it).rank(), next: next}
		if next[0].Look != nil {
			r.rank = 3
		} else if slices.ContainsFunc(next, Action.Works) {
			r.urgent = d.isUrgent(it)
			if most := d.passes(); most != nil {
				r.over, r.holds = it.PassedOver >= *most, d.holds(it)
			}
		}
		rows = append(rows, r)
	}
	return rows
}

func (a row) before(b row) int {
	yes := func(a, b bool) int {
		switch {
		case a == b:
			return 0
		case a:
			return -1
		}
		return 1
	}
	order := cmp.Or(earlier(a.order, b.order), yes(a.urgent, b.urgent), cmp.Compare(a.rank, b.rank), yes(a.over, b.over))
	if order == 0 && !a.over {
		order = cmp.Compare(b.holds, a.holds)
	}
	return cmp.Or(order, a.it.waited().Compare(b.it.waited()))
}

func waitsIn(next []Action) (queue string) {
	if len(next) == 1 {
		queue = next[0].Queue
	}
	return queue
}

func (d decider) due() (items, queues []Action) {
	rows := d.rows()
	waiting := map[string][]*Item{}
	for _, r := range rows {
		if queue := waitsIn(r.next); queue != "" {
			waiting[queue] = append(waiting[queue], r.it)
		}
	}
	slices.SortStableFunc(rows, row.before)
	for _, r := range rows {
		items = append(items, r.next...)
	}
	for _, name := range slices.Sorted(maps.Keys(waiting)) {
		slices.SortStableFunc(waiting[name], func(a, b *Item) int { return a.Since.Compare(b.Since) })
		queues = append(queues, d.queue(name, waiting[name]))
	}
	return items, queues
}

func (d decider) queue(name string, waiting []*Item) (first Action) {
	several := ofSeveral(waiting)
	for i, group := range byPlace(waiting) {
		a := d.group(name, group, several)
		if others := len(waiting) - len(group); others != 0 {
			a.Reason += fmt.Sprintf("; %d more of another repository or branch wait for a task of their own", others)
		}
		if a.Kind == KindTask || a.Kind == KindOffer {
			return a
		}
		if i == 0 {
			first = a
		}
	}
	return first
}

func ofSeveral(waiting []*Item) bool {
	return slices.ContainsFunc(waiting, func(it *Item) bool { return it.Repository != waiting[0].Repository })
}

func byPlace(waiting []*Item) (groups [][]*Item) {
	at := map[[2]string]int{}
	for _, it := range waiting {
		place := [2]string{it.Repository}
		if it.Branch != nil {
			place[1] = it.Branch.Name
		}
		i, ok := at[place]
		if !ok {
			i = len(groups)
			at[place], groups = i, append(groups, nil)
		}
		groups[i] = append(groups[i], it)
	}
	return groups
}

func (d decider) group(name string, waiting []*Item, several bool) Action {
	version := d.applied.Current
	if _, ok := d.applied.set(version).Queues[name]; !ok {
		version = waiting[0].Version
	}
	set := d.applied.set(version)
	q := set.Queues[name]
	a := Action{Kind: KindWait, Queue: name, Workflow: q.Workflow, Version: version, Source: set.Source, Step: set.Workflows[q.Workflow].Start}
	running := 0
	for _, id := range d.state.Live {
		if d.state.Items[id].Queue == name {
			running++
		}
	}
	full := q.Max != 0 && len(waiting) >= q.Max
	var of []string
	switch repository := waiting[0].Repository; {
	case several && repository == "":
		of = append(of, "no repository")
	case several:
		of = append(of, "repository "+repository)
	}
	if b := waiting[0].Branch; b != nil {
		of = append(of, "branch "+b.Name)
	}
	holds := fmt.Sprintf("queue %s holds %d", name, len(waiting))
	if len(of) != 0 {
		holds += " of " + strings.Join(of, " and ")
	}
	switch holds += " and "; {
	case q.AtOnce != 0 && running >= q.AtOnce:
		a.Reason = holds + fmt.Sprintf("has %d of %d tasks open", running, q.AtOnce)
		a.moved = forPlace(name, "queue "+name+" waits until a task of it ends")
	case len(waiting) < q.Min:
		if q.Start == "auto" {
			a.Kind = KindEarly
		}
		a.Reason = holds + fmt.Sprintf("starts with %d", q.Min)
		a.moved = d.startedBy(a, q)
	case q.Start != "auto":
		a.Kind = KindOffer
		a.Person = q.Start
		a.Reason = holds + "waits to be started by " + q.Start
		a.moved = d.startedBy(a, q)
	case !full && !d.over(q.Wait, waiting[0].Since) && q.Wait != 0:
		a.Kind = KindEarly
		a.Reason = holds + fmt.Sprintf("waits up to %s for more", q.Wait)
		a.moved = untilTime(waiting[0].Since.Add(time.Duration(q.Wait)))
	default:
		a.Kind = KindTask
		a.Reason = holds + "is ready"
		a.moved = MovedBy{By: ByRun, Name: name, Says: "queue " + name + " starts its task"}
	}
	if full {
		waiting = waiting[:q.Max]
	}
	for _, it := range waiting {
		a.Carries = append(a.Carries, it.carried())
	}
	return a
}
