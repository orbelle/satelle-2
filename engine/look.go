package engine

import (
	"cmp"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
)

type Looking struct {
	Finished   []string `json:",omitempty"`
	Beside     []string `json:",omitempty"`
	Dependents []string `json:",omitempty"`
	To         map[string]string
}

func (w Workflow) looksBy(gate string) bool { return w.Look != nil && w.Look.Gate == gate }

func (w Workflow) asks(it *Item) bool {
	return it.Call == nil && (it.Request != nil || w.Look != nil && it.Waiting[key(w.Look.Gate, 0)])
}

func (a Applied) Turn(it *Item, gate string) uint64 {
	switch {
	case gate == ReviewGate && it.Call != nil:
		return it.Call.ID
	case it.Request != nil:
		return it.Request.seq
	case a.LooksBy(it, gate):
		return it.Fresh.Seq
	}
	return 0
}

func (a Applied) LooksBy(it *Item, gate string) bool {
	return a.set(it.Version).Workflows[it.Workflow].looksBy(gate)
}

func (v view) look() []Action {
	l := v.flow.Look
	if l == nil || v.awaited || !v.applied.stays(v.it) {
		return nil
	}
	if open, ok := v.it.Open[key(l.Gate, 0)]; ok {
		return []Action{v.pending(l.Gate, 0, v.set.Gates[l.Gate], open)}
	}
	if v.it.Leads != "" && v.unsaid(v.it.Leads, v.it.Look.Reason) == nil {
		next := v.goes(v.it.Leads, CauseLook, v.it.Look.Reason, "", nil)
		next[0].Because = v.it.Look.Because
		return next
	}
	if !v.stale() {
		return nil
	}
	if first := v.before(); first != "" {
		reason := "is due to be looked at again, and " + first + " is first"
		if v.it.Stay != "" {
			reason += "; waits here until it changes: " + v.it.Stay
		}
		return v.wait(v.forRoom(), "%s", reason)
	}
	a := v.ask(l.Gate, 0, v.set.Gates[l.Gate])
	if left, limit, set := v.patience(l.Gate, 0, true); set && left <= 0 {
		out := v.base(KindExpire, outwaited(a.Agent, limit))
		out.Gate, out.Attempt = l.Gate, a.Attempt
		return []Action{out}
	}
	a.Reason = "it waits since " + v.it.Fresh.At.UTC().Format("2006-01-02 15:04") + " UTC and is looked at again"
	a.Look = v.looking()
	return []Action{a}
}

func (v view) stale() bool {
	it, l := v.it, v.flow.Look
	if l == nil || !v.applied.stays(it) || len(it.Open) != 0 || it.Call != nil || it.Task != "" || it.Request != nil || it.Revision.ID == "" {
		return false
	}
	if !it.Began.IsZero() && (it.Paused != nil || it.Stay == "" && v.step.Pass != "") {
		return false
	}
	return v.unmet(v.set.Gates[l.Gate].When) == "" && (it.Leads != "" || v.over(l.After, it.Fresh.At) ||
		l.Finished != 0 && v.state.Finished[it.Repository]-it.Fresh.Finished >= l.Finished)
}

func (v view) before() string {
	if v.falls() {
		return ""
	}
	first := v.it
	at := slices.Index(v.state.Live, first.ID)
	for i, id := range v.state.Live {
		other := v.state.Items[id]
		for _, open := range other.Open {
			if open.Look != nil {
				return id
			}
		}
		by := cmp.Or(earlier(v.state.orders(other), v.state.orders(first)), other.Fresh.At.Compare(first.Fresh.At), cmp.Compare(i, at))
		if by < 0 && v.view(other).stale() {
			first, at = other, i
		}
	}
	if first == v.it {
		return ""
	}
	return first.ID
}

func (v view) looking() *Looking {
	l := &Looking{To: v.flow.Look.To, Dependents: v.dependents()}
	if v.falls() {
		return l
	}
	for _, other := range v.state.back(func(e End) bool { return e.seq > v.it.Fresh.Seq }, func(it *Item) bool { return it.Finished() && it.Repository == v.it.Repository }) {
		l.Finished = append(l.Finished, other.ID)
	}
	for _, id := range v.state.Live {
		if other := v.state.Items[id]; other != v.it && other.Repository == v.it.Repository && v.applied.waits(other) {
			l.Beside = append(l.Beside, id)
		}
	}
	return l
}

func (v view) dependents() []string { return slices.Clone(v.waiters()[v.it.ID]) }

func (v view) unsaid(to, reason string) error {
	if v.flow.Look == nil || !v.flow.Steps[to].End {
		return nil
	}
	ids := slices.DeleteFunc(v.dependents(), func(id string) bool {
		return names(reason, id) || slices.Contains(v.view(v.state.Items[id]).depending().MetBy, to)
	})
	if len(ids) == 0 {
		return nil
	}
	return refuse("%s cannot go to %s while the reason does not say what becomes of each story that waits for it: name %s", v.it.ID, to, strings.Join(ids, ", "))
}

func names(reason, id string) bool {
	return regexp.MustCompile(`(^|\W)` + regexp.QuoteMeta(id) + `($|\W)`).MatchString(reason)
}

func (v view) word(other *Item) string {
	if !other.Ended || v.view(other).flow.Look == nil || !names(other.Last.Reason, v.it.ID) {
		return ""
	}
	return ": " + other.Last.Reason
}

func (v view) answered(l *Looking, r Report) error {
	to, ok := l.To[r.Answer]
	if !ok {
		return fmt.Errorf("the answers are %s", strings.Join(slices.Sorted(maps.Keys(l.To)), ", "))
	}
	for _, id := range r.Because {
		if id == v.it.ID || v.state.Items[id] == nil {
			return fmt.Errorf("%q is not another story of the ledger", id)
		}
	}
	return v.unsaid(to, r.Reason)
}
