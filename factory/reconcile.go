package factory

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"

	"github.com/orbelle/satelle/v2/kernel"
)

// Post-apply reconciliation. A judge or approval station reviews the last
// presentation only while it is bound to the applied policy
// (ReviewPresentation). An item whose presentation was taken by a check
// station before a later policy was applied would otherwise wait at the
// judge station forever, so the driver reconciles it once: it routes the
// item back to the earliest station on the way the new policy inserted or
// changed, or, when nothing on the way changed, it re-presents the item's
// confirmed tip under the applied policy. validate --plan previews the same
// plan, and satelle return lets an owner move an item back by hand.

// PolicyDefs is what reconciliation compares of a policy revision: its
// mode, workflows and gate definitions.
type PolicyDefs struct {
	Revision, Mode string
	Workflows      map[string]kernel.Flow
	Gates          map[string]kernel.Gate
}

// Defs is the applied policy's PolicyDefs.
func (p *AppliedPolicy) Defs() PolicyDefs {
	if p == nil {
		return PolicyDefs{}
	}
	return PolicyDefs{Revision: p.Revision, Mode: p.Mode, Workflows: p.Workflows, Gates: p.Gates}
}

// DefsOf is the PolicyDefs of a process read at rev ("" for a working tree).
func DefsOf(rev string, proc kernel.Process) PolicyDefs {
	return PolicyDefs{Revision: rev, Mode: string(kernel.EffectiveMode(proc.Mode)), Workflows: proc.Workflows, Gates: proc.Gates}
}

// DefsLookup reads the PolicyDefs of an earlier policy revision (the
// driver and validate read it from Git; the ledger stays Git-free).
type DefsLookup func(rev string) (PolicyDefs, error)

// Reconcile is one planned post-apply reconciliation of an item standing
// at a judge or approval station whose last presentation was made under
// an earlier policy. To is the station it is routed back to; "" means the
// item's tip is re-presented under Policy at its station.
type Reconcile struct {
	Item, Workflow, Station string
	To                      string `json:"-"`
	Reason                  string
	Prior                   *PolicyDefs `json:",omitempty"`
	// Policy is the policy the item is reconciled to; Previous the one
	// its stale presentation (sequence Presented) was made under.
	Policy, Previous string
	Presented        uint64
	// Revision and Base are the confirmed tip and base re-presented.
	Revision, Base string
}

// LastPresentation is the item's last present event, whatever its policy,
// epoch or station: the presentation a judge station would review. Its
// Station is the station whose work it presents: the event's station, or,
// for a reconciliation's re-presentation, the presenting station it
// carries (represent), so a re-presentation made at a check station never
// hides that check station, or one before it, from a later policy's
// reconciliation (changedOnTheWay).
func (s *State) LastPresentation(id string) (Presentation, bool) {
	events := s.ItemEvents(id)
	for i := len(events) - 1; i >= 0; i-- {
		e := events[i]
		if e.Subject != id || e.Operation != OpPresent {
			continue
		}
		var p Presentation
		var ev struct {
			Presenting string `json:"presenting"`
		}
		if json.Unmarshal([]byte(e.Evidence), &p) != nil || json.Unmarshal([]byte(e.Evidence), &ev) != nil {
			return Presentation{}, false
		}
		p.Station, p.By, p.Seq, p.Epoch = cmpOr(ev.Presenting, e.Station), e.Actor, e.Sequence, e.Epoch
		return p, true
	}
	return Presentation{}, false
}

func (s *State) EpochPresentation(id string, epoch uint64) (Presentation, bool) {
	for _, e := range s.ItemEvents(id) {
		if e.Subject != id || e.Operation != OpPresent || e.Epoch != epoch {
			continue
		}
		var p Presentation
		if json.Unmarshal([]byte(e.Evidence), &p) != nil {
			return Presentation{}, false
		}
		p.Station, p.By, p.Seq, p.Epoch = e.Station, e.Actor, e.Sequence, e.Epoch
		return p, true
	}
	return Presentation{}, false
}

// StalePresentation reports the item's last presentation when it was made
// under a policy other than the applied one but is otherwise current: a
// judge station will not review it (ReviewPresentation) until it is
// reconciled.
func (s *State) StalePresentation(id string) (Presentation, bool) {
	if s.Policy == nil {
		return Presentation{}, false
	}
	p, ok := s.LastPresentation(id)
	if !ok || p.Policy == s.Policy.Revision || !currentButPolicy(s.Items[id], p) {
		return Presentation{}, false
	}
	return p, true
}

// currentButPolicy reports whether presentation p would pass
// ReviewPresentation but for its policy: made at the item's epoch, of its
// confirmed tip and base, with no push pending. Only such a presentation
// is reconciled; one fenced by a later epoch, or older than the item's
// confirmed tip, never makes an unpresented revision reviewable.
func currentButPolicy(it *Item, p Presentation) bool {
	return it != nil && it.Git != nil && it.Git.Pending == "" && it.Git.Pushed != "" &&
		p.Epoch == it.Epoch && p.Revision == it.Git.Pushed && p.Base == it.Git.Base
}

// JudgeStation reports whether any of a station's gates is a judge or an
// approval under gates.
func JudgeStation(gates map[string]kernel.Gate, st kernel.Station) bool {
	for _, g := range st.Gates {
		if k := gates[g].Kind; k == "judge" || k == "approval" {
			return true
		}
	}
	return false
}

func CommandAfterJudge(gates map[string]kernel.Gate, flow kernel.Flow, station string) bool {
	st, ok := flow.Stations[station]
	if !ok || st.Command == "" || st.Performed() {
		return false
	}
	route := Route(flow)
	at := slices.Index(route, station)
	if at < 0 {
		return false
	}
	return slices.ContainsFunc(route[:at], func(name string) bool { return JudgeStation(gates, flow.Stations[name]) })
}

// PlanReconcile plans the reconciliation of item id against now, the
// policy it is reconciled to: ok is false when the item needs none (not
// an active kernel item at a judge or approval station of now, no
// presentation, or one made under now already, or one that is not of the
// item's confirmed tip and base at its epoch: currentButPolicy). prior
// reads the policy the stale presentation was made under. A route-back already recorded for the same presentation under
// now is never planned again: the item is re-presented instead.
func PlanReconcile(s *State, id string, now PolicyDefs, prior DefsLookup) (Reconcile, bool, error) {
	it := s.Items[id]
	if it == nil || it.Kind == "" || !active(it) || it.Git == nil || it.Git.Pushed == "" || it.Git.Base == "" || it.Git.Pending != "" {
		return Reconcile{}, false, nil
	}
	flow, ok := now.Workflows[it.Workflow]
	st, declared := flow.Stations[it.Station]
	here := it.Git.Presented != nil && it.Git.Presented.Station == it.Station
	if !ok || !declared || !JudgeStation(now.Gates, st) && !here && !CommandAfterJudge(now.Gates, flow, it.Station) {
		return Reconcile{}, false, nil
	}
	p, ok := s.LastPresentation(id)
	if !ok || now.Revision != "" && p.Policy == now.Revision || !currentButPolicy(it, p) {
		return Reconcile{}, false, nil
	}
	r := Reconcile{Item: id, Workflow: it.Workflow, Station: it.Station, Policy: now.Revision, Previous: p.Policy,
		Presented: p.Seq, Revision: it.Git.Pushed, Base: it.Git.Base}
	if here && p.Station == it.Station {
		r.Reason = fmt.Sprintf("presented at %s under policy %s before its gates ran there; re-presented under %s for them", it.Station, short(p.Policy), candidateName(now.Revision))
		return r, true, nil
	}
	if s.reconciled(id, p.Seq, now.Revision) {
		r.Reason = fmt.Sprintf("routed back once already for presentation %d; re-presented under %s", p.Seq, candidateName(now.Revision))
		return r, true, nil
	}
	was, err := prior(p.Policy)
	if err != nil {
		return Reconcile{}, false, fmt.Errorf("%s: the policy %s its presentation was made under cannot be read: %w", id, short(p.Policy), err)
	}
	r.Prior = &was
	if to, why := changedOnTheWay(was, now, it.Workflow, p.Station, it.Station); to != "" {
		r.To, r.Reason = to, why
		return r, true, nil
	}
	r.Reason = fmt.Sprintf("no station between %s and %s changed; re-presented under %s", p.Station, it.Station, candidateName(now.Revision))
	return r, true, nil
}

// PreviewReconcile is the plan the driver would carry out after applying
// now: one Reconcile per active item at a judge or approval station of now
// whose last presentation was made under another policy, items in ID order.
// moves are the apply's migrations, taken first (an item's station after
// the apply).
func PreviewReconcile(s *State, now PolicyDefs, moves []Migration, prior DefsLookup) ([]Reconcile, error) {
	if s == nil {
		return nil, nil
	}
	moved := map[string]string{}
	for _, m := range moves {
		moved[m.Item] = m.To
	}
	var out []Reconcile
	for _, id := range slices.Sorted(maps.Keys(s.Items)) {
		it := s.Items[id]
		if to, ok := moved[id]; ok {
			c := *it
			c.Station = to
			it = &c
		}
		view := &State{Items: map[string]*Item{id: it}, Events: s.Events, Policy: s.Policy, reduced: s.reduced}
		r, ok, err := PlanReconcile(view, id, now, prior)
		if err != nil {
			return nil, err
		}
		if ok {
			out = append(out, r)
		}
	}
	return out, nil
}

// reconciled reports whether the ledger records a reconciliation
// route-back of the presentation seq under policy.
func (s *State) reconciled(id string, seq uint64, policy string) bool {
	events := s.ItemEvents(id)
	for i := len(events) - 1; i >= 0; i-- {
		e := events[i]
		if e.Subject != id || e.Operation != OpReturn {
			continue
		}
		var ev struct {
			Cause     string `json:"cause"`
			Policy    string `json:"policy"`
			Presented uint64 `json:"presented"`
		}
		if json.Unmarshal([]byte(e.Evidence), &ev) == nil && ev.Cause == CausePolicy && ev.Presented == seq && ev.Policy == policy {
			return true
		}
	}
	return false
}

// CausePolicy is the cause of a reconciliation's item.return.
const CausePolicy = "policy"

// changedOnTheWay is the earliest station of workflow, along its route in
// now after the presenting station and before the current one, that the
// item did not pass on that way under was (now inserted it, or moved it
// onto the way from elsewhere on the route) or whose gates, gate
// definitions, effective mode or action changed from was, and why; ""
// when none did. A presenting station that is not on that part of the
// route (a station the new policy removed or moved) starts the way after
// the last agent station before the current one: the work an agent
// presented is never redone by reconciliation.
func changedOnTheWay(was, now PolicyDefs, workflow, presenting, current string) (string, string) {
	flow := now.Workflows[workflow]
	route := Route(flow)
	cur := slices.Index(route, current)
	if cur < 0 {
		return "", ""
	}
	from := wayStart(flow, route, presenting, cur)
	old, hadFlow := was.Workflows[workflow]
	// passed is the way the item took under was: the stations of was's
	// route after the presenting station and before the current one.
	var passed []string
	if hadFlow {
		oldRoute := Route(old)
		if oldCur := slices.Index(oldRoute, current); oldCur >= 0 {
			passed = oldRoute[wayStart(old, oldRoute, presenting, oldCur):oldCur]
		}
	}
	name := candidateName(now.Revision)
	for _, station := range route[from:cur] {
		st := flow.Stations[station]
		prev, had := old.Stations[station]
		switch {
		case !hadFlow || !had:
			return station, fmt.Sprintf("policy %s inserted station %s", name, station)
		case !slices.Contains(passed, station):
			return station, fmt.Sprintf("policy %s moved station %s onto the way from %s to %s", name, station, presenting, current)
		case st.Action != prev.Action:
			return station, fmt.Sprintf("policy %s changed the action of %s (%q -> %q)", name, station, prev.Action, st.Action)
		case !slices.Equal(st.Gates, prev.Gates):
			return station, fmt.Sprintf("policy %s changed the gates of %s ([%s] -> [%s])", name, station, strings.Join(prev.Gates, ", "), strings.Join(st.Gates, ", "))
		case kernel.EffectiveMode(kernel.Mode(was.Mode), old.Mode, prev.Mode) != kernel.EffectiveMode(kernel.Mode(now.Mode), flow.Mode, st.Mode):
			return station, fmt.Sprintf("policy %s changed the mode of %s", name, station)
		}
		for _, g := range st.Gates {
			if !reflect.DeepEqual(was.Gates[g], now.Gates[g]) {
				return station, fmt.Sprintf("policy %s changed the definition of gate %s at %s", name, g, station)
			}
		}
	}
	return "", ""
}

// wayStart is the index on route (flow's) where the way from the
// presenting station to the station at index cur begins: just after the
// presenting station when it precedes cur, otherwise just after the last
// agent station before cur.
func wayStart(flow kernel.Flow, route []string, presenting string, cur int) int {
	if from := slices.Index(route[:cur], presenting) + 1; from > 0 {
		return from
	}
	for i := cur - 1; i >= 0; i-- {
		if flow.Stations[route[i]].Performed() {
			return i + 1
		}
	}
	return 0
}

// RecordReconcile carries out a planned reconciliation (Driver.Sweep,
// never a client command), once: the item must be unchanged since the
// driver read before, unleased and unheld, at the planned station under
// the planned policy, and its last presentation still the stale one. A
// route-back moves it to r.To, clears its wait and presentation and
// records an item.return by satelle with cause policy and round 0 (no
// rework round is spent). A re-presentation records a present event by
// satelle at the item's epoch binding its confirmed tip and base to the
// applied policy, so ReviewPresentation accepts it.
func (f *Factory) RecordReconcile(before *State, r Reconcile) error {
	return f.RecordReconcileAt(PreconditionOf(before, r.Item), r)
}

func (f *Factory) RecordReconcileAt(pre Precondition, given Reconcile) error {
	return f.update(func(s *State) error {
		it := s.Items[given.Item]
		if it == nil || !active(it) || it.Hold != nil || it.Lease != nil || it.Station != given.Station || !s.Blank ||
			s.Policy == nil || s.Policy.Revision != given.Policy {
			return errChanged
		}
		if err := pre.Check(s, given.Item); err != nil {
			return err
		}
		r, ok, err := PlanReconcile(s, given.Item, s.Policy.Defs(), s.recordedDefs(given.Prior))
		if err != nil {
			return err
		}
		if !ok || r.Presented != given.Presented || r.Previous != given.Previous || r.Revision != given.Revision || r.Base != given.Base {
			return errChanged
		}
		p, _ := s.LastPresentation(r.Item)
		flow, _ := s.Policy.Workflow(it.Workflow)
		if r.To != "" {
			from := it.Station
			it.Station, it.CheckWait = r.To, nil
			it.Git.Presented = nil
			it.Revision, it.ApprovedBy = "", ""
			s.record("satelle", OpReturn, it.ID, r.To, mustJSON(map[string]any{
				"from": from, "to": r.To, "return": r.To, "cause": CausePolicy, "why": r.Reason, "round": 0,
				"policy": s.Policy.Revision, "previous": p.Policy, "presented": p.Seq,
				"revision": r.Revision, "base": r.Base}))
			return nil
		}
		it.CheckWait = nil
		here := it.Git.Presented != nil && it.Git.Presented.Station == it.Station
		np := s.represent(it, p)
		if flow.Stations[it.Station].Worktree || here {
			it.Git.Presented = &np
		}
		return nil
	})
}

var ErrPriorPolicy = errors.New("the earlier policy is not the one applied")

func (s *State) recordedDefs(given *PolicyDefs) DefsLookup {
	return func(rev string) (PolicyDefs, error) {
		if given == nil || given.Revision != rev {
			return PolicyDefs{}, fmt.Errorf("%w: the reconciliation carries no policy %s", ErrPriorPolicy, short(rev))
		}
		for _, e := range s.Events {
			if e.Operation != "policy.apply" || e.Subject != rev {
				continue
			}
			var applied struct{ Defs string }
			if json.Unmarshal([]byte(e.Evidence), &applied) == nil && applied.Defs != "" && applied.Defs != digestJSON(given) {
				return PolicyDefs{}, fmt.Errorf("%w: policy %s was applied with other workflows or gates", ErrPriorPolicy, short(rev))
			}
		}
		return *given, nil
	}
}

// represent records a presentation by satelle of the item's confirmed tip
// and base under the applied policy, at its current station and epoch,
// replacing stale (made under an earlier policy); no round is counted. The
// event carries stale's presenting station (presenting): the work is still
// that station's, so a later policy that changes a station after it (the
// check station re-presenting, or one before it) still routes the item
// back there (LastPresentation, changedOnTheWay).
func (s *State) represent(it *Item, stale Presentation) Presentation {
	s.keepOrigin(it)
	np := Presentation{Station: it.Station, Revision: it.Git.Pushed, Base: it.Git.Base, Policy: s.Policy.Revision, By: "satelle", Epoch: it.Epoch}
	ev := map[string]any{
		"epoch": it.Epoch, "revision": np.Revision, "base": np.Base, "policy": np.Policy, "branch": it.Git.Branch,
		"reconcile": true, "previous": stale.Policy, "presented": stale.Seq}
	if stale.Station != "" {
		ev["presenting"] = stale.Station
	}
	s.recordEpoch("satelle", OpPresent, it.ID, it.Station, it.Epoch, mustJSON(ev))
	np.Seq = s.Sequence
	return np
}

func (s *State) ReconciledPolicies(id, policy string) map[string]bool {
	policies := map[string]bool{policy: true}
	events := s.ItemEvents(id)
	for i := len(events) - 1; i >= 0; i-- {
		e := events[i]
		if e.Subject != id {
			continue
		}
		var p presentEvidence
		var back struct{ Cause, Policy, Previous string }
		switch e.Operation {
		case OpPresent:
			if json.Unmarshal([]byte(e.Evidence), &p) == nil && p.Reconcile && policies[p.Policy] && p.Previous != "" {
				policies[p.Previous] = true
			}
		case OpReturn:
			if json.Unmarshal([]byte(e.Evidence), &back) == nil && back.Cause == CausePolicy && policies[back.Policy] && back.Previous != "" {
				policies[back.Previous] = true
			}
		}
	}
	return policies
}

// ErrReturn refuses satelle return.
var ErrReturn = errors.New("return is refused")

func (f *Factory) Return(actor, id, why string) error {
	why = strings.TrimSpace(why)
	return f.update(func(s *State) error {
		if err := s.orchestrates(actor, "return", "", false); err != nil {
			return fmt.Errorf("%w: %w", ErrReturn, err)
		}
		if why == "" {
			return fmt.Errorf("%w: a return names why (--why REASON)", ErrReturn)
		}
		it := s.Items[id]
		if it == nil || it.Kind == "" || !active(it) || s.Policy == nil {
			return fmt.Errorf("%w: %s is not an active kernel item", ErrReturn, id)
		}
		if it.Hold != nil {
			return fmt.Errorf("%w: %s is held at %s for %s; %s", ErrReturn, id, it.Hold.Station, it.Hold.Obligation,
				cmpOr(HoldRecovery(it), "its own recovery releases it"))
		}
		if it.Lease != nil && it.Lease.Until > f.now().UnixMilli() {
			return fmt.Errorf("%w: %s holds a live lease (epoch %d, %s); return it once the lease ends", ErrReturn, id, it.Lease.Epoch, it.Lease.Owner)
		}
		flow, ok := s.Policy.Workflow(it.Workflow)
		st, declared := flow.Stations[it.Station]
		if !ok || !declared || st.Failure == "" {
			return fmt.Errorf("%w: station %s of %s declares no return", ErrReturn, it.Station, it.Workflow)
		}
		to, err := kernel.NextStation(it.Workflow, flow, it.Station, kernel.RouteFailure)
		if err != nil {
			return fmt.Errorf("%w: %w", ErrReturn, err)
		}
		route := Route(flow)
		if at, back := slices.Index(route, it.Station), slices.Index(route, to); at < 0 || back < 0 || back >= at {
			return fmt.Errorf("%w: station %s returns to %s, which is not a station before it on %s's route", ErrReturn, it.Station, to, it.Workflow)
		}
		from := it.Station
		ev := map[string]any{"from": from, "to": to, "return": to, "why": why, "round": 0, "cause": "owner", "policy": s.Policy.Revision}
		if it.Lease != nil {
			ev["fenced_epoch"] = it.Lease.Epoch
			it.Lease = nil
			it.Epoch++
		}
		it.Station, it.CheckWait = to, nil
		if it.Git != nil {
			it.Git.Presented = nil
		}
		it.Revision, it.ApprovedBy = "", ""
		s.record(actor, OpReturn, it.ID, to, mustJSON(ev))
		return nil
	})
}
