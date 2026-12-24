package engine

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"
)

type Held struct {
	ID       string
	Title    string
	Step     string
	Raised   Raised
	Said     string
	Awaits   string
	Declined string   `json:",omitempty"`
	To       []string `json:",omitempty"`
	Asks     bool     `json:",omitempty"`
}

type Aside struct {
	For    string
	Since  time.Time
	OnHold bool
}

func SetAside(applied Applied, state State, id string) (Aside, bool) {
	it := state.Items[id]
	if it == nil || it.Ended || it.Process {
		return Aside{}, false
	}
	aside, is := deciding(applied, state, time.Time{}).view(it).aside()
	if it.Trial != nil && aside.For == ForPerson {
		aside.For = ForOrchestrator
	}
	return aside, is
}

func (v view) aside() (Aside, bool) {
	it, step := v.it, v.step
	switch {
	case it.Paused != nil:
		return Aside{ForHold, it.Paused.At, true}, true
	case it.Call != nil:
		return Aside{For: it.Call.For, Since: it.Call.At}, it.Call.For != ForReview
	case step.For != "":
		return Aside{For: step.For, Since: it.Entered}, true
	}
	if it.Run != nil {
		return Aside{For: ForOrchestrator}, step.Park || it.Stay != ""
	}
	return Aside{For: ForPerson}, step.Park || it.Stay != ""
}

func Mover(applied Applied, state State, id string) string {
	it := state.Items[id]
	if it == nil {
		return ""
	}
	return deciding(applied, state, time.Time{}).view(it).mover()
}

func (v view) mover() string {
	by := Client(Orchestrator, "")
	switch {
	case v.it.Trial != nil:
		return Orchestrator
	case v.step.For == ForPerson:
		return Operator
	case v.it.Run != nil:
		return Orchestrator
	case v.applied.MayLead(by, v.it) != nil:
		return Operator
	case v.it.Stay != "":
		return Orchestrator
	}
	ways := v.onward()
	if len(ways) == 0 {
		ways = v.routes()
	}
	if slices.ContainsFunc(ways, func(r Route) bool { return len(r.By) == 0 || slices.ContainsFunc(r.By, by.is) }) {
		return Orchestrator
	}
	return Operator
}

func Faulted(applied Applied, state State, id string) bool {
	it := state.Items[id]
	return it != nil && deciding(applied, state, time.Time{}).view(it).faulted()
}

func (v view) faulted() bool {
	it := v.it
	switch {
	case it.Run.Failed():
		return true
	case it.Ended, it.Paused != nil, it.Call != nil, it.Request != nil, len(it.Open) != 0:
		return false
	}
	return it.Stay != "" || v.step.Park && slices.Contains([]string{CauseFail, CauseStuck, CauseHold}, it.Last.Cause)
}

func Awaits(applied Applied, state State, now time.Time, id string) string {
	it := state.Items[id]
	if it == nil {
		return ""
	}
	awaits, _ := deciding(applied, state, now).view(it).awaits()
	return strings.TrimSuffix(fmt.Sprintf("%s is at %s and %s", id, it.Step, awaits), " and ")
}

func Holding(applied Applied, state State, now time.Time) (all []Held) {
	d := deciding(applied, state, now)
	for _, id := range state.Order {
		v := d.view(state.Items[id])
		if !v.held() || v.it.Process || v.it.Paused != nil || v.step.For != "" || v.it.Call != nil && v.it.Call.For == ForOrchestrator {
			continue
		}
		h := Held{ID: id, Title: v.it.Title, Step: v.it.Step, Raised: v.it.Raised, Said: v.said(), Declined: v.it.Declined}
		h.Awaits, h.Asks = v.awaits()
		h.Asks = h.Asks && v.it.Trial == nil
		for _, r := range v.routes() {
			if to := v.leads(r); !slices.Contains(h.To, to) {
				h.To = append(h.To, to)
			}
		}
		all = append(all, h)
	}
	return all
}

func (v view) routes() []Route {
	return slices.DeleteFunc(slices.Clone(v.flow.Routes), func(r Route) bool {
		return !v.flow.covers(r, v.it.Step) || v.leads(r) == "" || v.unmet(r.When) != ""
	})
}

func (v view) onward() []Route {
	return slices.DeleteFunc(v.routes(), func(r Route) bool {
		to := v.flow.Steps[v.leads(r)]
		return to.End || to.Park
	})
}

func (v view) leads(r Route) string {
	if r.To == Prior {
		return v.it.Prior
	}
	return r.To
}

func (v view) awaits() (what string, asks bool) {
	switch reason := v.depends(); {
	case v.step.End || v.it.Ended:
		return "", false
	case v.it.Process:
		return forManage, false
	case v.it.Paused != nil:
		return "is " + v.onHold(), false
	case v.it.Call != nil:
		return v.it.Call.awaits(), v.it.Call.For == ForPerson
	case v.queues():
		return "waits for " + v.roomFor(), false
	case v.it.Request != nil:
		return "waits for the gates of its move to " + v.it.Request.To, false
	case v.it.Stay != "":
		return "waits for a change", true
	case reason != "":
		return reason, false
	case v.step.Stories != nil && len(v.open()) != 0:
		return v.awaitsStories(), false
	}
	var wants []string
	judged := func(groups [][]string) {
		for _, group := range groups {
			var open []string
			for _, name := range group {
				g := v.set.Gates[name]
				if verdict, _, _ := v.gate(name, v.it.EnteredBy, false); verdict != "" || v.unmet(g.When) != "" {
					continue
				}
				if g.Room != 0 {
					open = append(open, v.roomFor())
					continue
				}
				if g.Person != "" {
					name += ", which asks " + g.Person
				}
				open = append(open, "gate "+name)
			}
			if len(open) != 0 {
				wants = append(wants, strings.Join(open, " and "))
			}
		}
	}
	for _, name := range v.step.Needs {
		judged([][]string{{name}})
	}
	if v.step.works() && v.it.Work == nil {
		wants = append(wants, "the work of the step")
	}
	judged(v.step.Gates)
	if v.last() {
		return "waits for " + strings.Join(append(wants, "the end of its trial"), ", then for "), false
	}
	if v.step.Queue != "" {
		wants = append(wants, "queue "+v.step.Queue)
	}
	asks = len(wants) == 0 && v.step.Pass == ""
	onward, moves := []string{v.step.Pass}, []string{}
	if v.judgesRoom(v.step.Gates) != "" {
		onward = nil
	}
	if v.step.Pass == "" {
		onward = nil
		for _, r := range v.onward() {
			to := v.leads(r)
			if v.judgesRoom(r.Gates) == "" {
				onward = append(onward, to)
			}
			moves = append(moves, strings.TrimSuffix("a move to "+to+" by "+strings.Join(r.By, " or "), " by "))
		}
	}
	for _, to := range onward {
		if _, err := v.joins(v.flow, to, v.it.Category, v.it.Tags); err != nil {
			wants = append(wants, "a "+strings.TrimPrefix(err.Error(), "no "))
			break
		}
	}
	if len(moves) != 0 {
		wants = append(wants, strings.Join(moves, ", or "))
	}
	switch {
	case len(wants) != 0:
		return "waits for " + strings.Join(wants, ", then for "), asks
	case v.step.Pass != "":
		return "goes on to " + v.step.Pass, asks
	}
	return "waits for a move", asks
}

func (v view) said() string {
	step, since := v.step, v.it.EnteredBy
	if step.Park {
		step, since = v.flow.Steps[v.it.Prior], 0
	}
	var bad, rest []string
	add := func(what string, r Outcome) {
		line := strings.TrimSuffix(fmt.Sprintf("%s %s: %s", what, r.Verdict, cmp.Or(r.Reason, r.Rule)), ": ")
		if r.Verdict == Failed || r.Verdict == Cannot {
			bad = append(bad, line)
		} else {
			rest = append(rest, line)
		}
	}
	if v.it.Work != nil {
		add("the work of the step", *v.it.Work)
	}
	for _, name := range slices.Concat(append([][]string{step.Needs}, step.Gates...)...) {
		g := v.set.Gates[name]
		if rule := v.unmet(g.When); rule != "" {
			add(name, Outcome{Verdict: Skipped, Rule: rule})
			continue
		}
		for part := range max(1, len(g.Agents)) {
			_, open := v.it.Open[key(name, part)]
			r, ok := v.it.Results[key(name, part)]
			switch {
			case open:
				rest = append(rest, name+" is under way")
			case !ok || r.Revision.ID != v.it.Revision.ID || !v.stands(name, g, r, since, false):
				rest = append(rest, name+" has not judged it yet")
			default:
				add(name, r)
			}
		}
	}
	if len(bad) == 0 && v.it.Stay != "" {
		bad = append(bad, v.it.Stay)
	}
	return strings.Join(append(bad, rest...), "; ")
}
