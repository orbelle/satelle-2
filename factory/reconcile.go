package factory

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/orbelle/satelle/v2/kernel"
)

// Post-apply reconciliation. A judge or approval station reviews a
// presentation made under the applied policy (ReviewPresentation). A policy
// applied after a story presented, once the check stations in between had
// taken the presentation, leaves the story at its judge station with a
// presentation of an earlier policy, which no review accepts. The driver
// settles such a story once (Driver.Sweep, ReconcilePresentation): it routes
// it back to the earliest station between the presenting station and the
// judge station that the new policy inserted or whose gates, gate
// definitions, mode or action it changed, so that station's work runs under
// the new policy; when none changed, it re-presents the story's recorded tip
// and base under the new policy. Neither spends a round. satelle validate
// --plan previews both (PreviewReconciles), and a person with role owner
// returns an item by hand with satelle return (Return).

// PolicyView is what reconciliation compares of a policy revision: its
// mode, workflows and gate definitions.
type PolicyView struct {
	Revision  string
	Mode      kernel.Mode
	Workflows map[string]kernel.Flow
	Gates     map[string]kernel.Gate
}

// View is the applied policy as reconciliation compares it.
func (p *AppliedPolicy) View() PolicyView {
	if p == nil {
		return PolicyView{}
	}
	return PolicyView{Revision: p.Revision, Mode: kernel.EffectiveMode(kernel.Mode(p.Mode)), Workflows: p.Workflows, Gates: p.Gates}
}

// ProcessView is a loaded policy revision as reconciliation compares it.
func ProcessView(rev string, proc kernel.Process) PolicyView {
	return PolicyView{Revision: rev, Mode: kernel.EffectiveMode(proc.Mode), Workflows: proc.Workflows, Gates: proc.Gates}
}

// Reconcile is the settlement of one item whose review presentation was
// made under an earlier policy: back to To, or, when To is empty,
// re-presented at Station under the new policy.
type Reconcile struct {
	Item, Workflow, Station string
	// At is the station the stale presentation was made at, Presented the
	// policy it was made under, Policy the policy it is reconciled to.
	At, Presented, Policy string
	To, Why               string
}

// PlanReconcile decides how it, at its judge station with presentation p
// made under old, is reconciled to now: back to the earliest station after
// the presenting station and before its own (on now's route) that now
// inserted or changed (stationChange), else re-presented. A nil old (the
// policy it was presented under cannot be read) routes it back to the first
// station after the presenting one, so every check between them runs again
// under now; with none between them it is re-presented.
func PlanReconcile(it *Item, p Presentation, old *PolicyView, now PolicyView) Reconcile {
	r := Reconcile{Item: it.ID, Workflow: it.Workflow, Station: it.Station, At: p.Station, Presented: p.Policy, Policy: now.Revision}
	flow := now.Workflows[it.Workflow]
	between := stationsBetween(flow, p.Station, it.Station)
	if old == nil {
		if len(between) == 0 {
			r.Why = fmt.Sprintf("presented at %s under policy %s, which cannot be read; no station lies between it and %s, so it is presented again under %s",
				p.Station, short(p.Policy), it.Station, candidateName(now.Revision))
			return r
		}
		r.To = between[0]
		r.Why = fmt.Sprintf("presented at %s under policy %s, which cannot be read; %s and the stations after it run again under %s",
			p.Station, short(p.Policy), r.To, candidateName(now.Revision))
		return r
	}
	for _, name := range between {
		if change := stationChange(*old, now, it.Workflow, name); change != "" {
			r.To = name
			r.Why = fmt.Sprintf("presented at %s under policy %s; %s %s", p.Station, short(p.Policy), candidateName(now.Revision), change)
			return r
		}
	}
	r.Why = fmt.Sprintf("presented at %s under policy %s; %s changed no station between %s and %s, so the same revision is presented again under it",
		p.Station, short(p.Policy), candidateName(now.Revision), p.Station, it.Station)
	return r
}

// stationsBetween lists the stations of flow's route after from and before
// at. When from is not before at on the route (renamed or moved), the
// stations after the last tree station before at stand in for them.
func stationsBetween(flow kernel.Flow, from, at string) []string {
	route := Route(flow)
	j := slices.Index(route, at)
	if j < 0 {
		return nil
	}
	i := slices.Index(route[:j], from)
	if i < 0 {
		for k := j - 1; k >= 0; k-- {
			if flow.Stations[route[k]].Worktree {
				i = k
				break
			}
		}
	}
	return slices.Clone(route[i+1 : j])
}

// stationChange says how now changed station name of workflow from old:
// inserted it, or changed its gates, a gate's definition, its effective
// mode, or its action or command. "" means unchanged.
func stationChange(old, now PolicyView, workflow, name string) string {
	was, ok := old.Workflows[workflow].Stations[name]
	if !ok {
		return "inserted station " + name
	}
	is := now.Workflows[workflow].Stations[name]
	if !slices.Equal(was.Gates, is.Gates) {
		return fmt.Sprintf("changed the gates of %s (%s -> %s)", name, gateList(was.Gates), gateList(is.Gates))
	}
	for _, g := range is.Gates {
		if digest(old.Gates[g]) != digest(now.Gates[g]) {
			return fmt.Sprintf("changed the definition of gate %s at %s", g, name)
		}
	}
	if m, n := kernel.EffectiveMode(old.Mode, old.Workflows[workflow].Mode, was.Mode), kernel.EffectiveMode(now.Mode, now.Workflows[workflow].Mode, is.Mode); m != n {
		return fmt.Sprintf("changed the mode of %s (%s -> %s)", name, m, n)
	}
	if was.Action != is.Action || was.Command != is.Command {
		return fmt.Sprintf("changed the action of %s (%s -> %s)", name, actionOf(was), actionOf(is))
	}
	return ""
}

func gateList(gates []string) string {
	if len(gates) == 0 {
		return "none"
	}
	return strings.Join(gates, ", ")
}

func actionOf(st kernel.Station) string {
	out := cmpOr(st.Action, "none")
	if st.Command != "" {
		out += " command " + st.Command
	}
	return out
}

// reviewed reports whether st is a station whose review takes a
// presentation it did not make: a judge or approval gate at a station no
// agent performs.
func (v PolicyView) reviewed(st kernel.Station) bool {
	if st.Performed() {
		return false
	}
	for _, g := range st.Gates {
		if k := v.Gates[g].Kind; k == "judge" || k == "approval" {
			return true
		}
	}
	return false
}

// ReconcilePresentation records the driver's once-only settlement of an
// item whose review presentation was made under an earlier policy
// (Driver.Sweep, never a client command), planned by PlanReconcile against
// the state the driver read (before). The item must be unchanged since,
// active, unleased, unheld and at the judge station r names, with a stale
// presentation of r.Presented. With r.To it returns to that earlier station
// of its route (item.return, cause policy, round 0): its CheckWait and any
// presentation it held are cleared. Without, its recorded tip and base are
// presented again at its station under the applied policy (a present event
// by satelle in its epoch), so its review proceeds. No round is spent and no
// person is involved; a second call finds the item settled and fails.
func (f *Factory) ReconcilePresentation(before *State, r Reconcile) error {
	return f.update(func(s *State) error {
		it := s.Items[r.Item]
		if it == nil || !active(it) || it.Hold != nil || it.Lease != nil || !s.Blank || it.Station != r.Station ||
			s.Policy == nil || before == nil || before.Policy == nil || s.Policy.Revision != before.Policy.Revision ||
			s.Policy.Revision != r.Policy || s.HubID != before.HubID || !SameItem(it, before.Items[r.Item]) {
			return errChanged
		}
		view := s.Policy.View()
		flow, ok := s.Policy.Workflow(it.Workflow)
		st, declared := flow.Stations[it.Station]
		if !ok || !declared || !view.reviewed(st) {
			return fmt.Errorf("%s is not at a judge or approval station", it.ID)
		}
		p, stale := s.StalePresentation(it.ID)
		if !stale || p.Policy != r.Presented {
			return errChanged
		}
		if strings.TrimSpace(r.Why) == "" {
			return errors.New("a reconciliation says why")
		}
		it.CheckWait = nil
		if r.To == "" {
			// Recorded at the station that presented (p.Station), not the
			// judge station: a later policy that changes a station between
			// them is still found between them (PlanReconcile).
			s.recordEpoch("satelle", OpPresent, it.ID, p.Station, it.Epoch, mustJSON(map[string]any{
				"epoch": it.Epoch, "revision": it.Git.Pushed, "base": it.Git.Base, "policy": s.Policy.Revision,
				"branch": it.Git.Branch, "reconcile": true, "presented_policy": p.Policy, "at": it.Station, "why": r.Why}))
			return nil
		}
		route := Route(flow)
		if i, j := slices.Index(route, r.To), slices.Index(route, it.Station); i < 0 || i >= j {
			return fmt.Errorf("%s is not a station before %s on the route of %s", r.To, it.Station, it.Workflow)
		}
		from := it.Station
		it.Station = r.To
		it.Revision, it.ApprovedBy = "", ""
		it.Git.Presented = nil
		s.record("satelle", OpReturn, it.ID, r.To, mustJSON(map[string]any{
			"from": from, "to": r.To, "cause": "policy", "why": r.Why, "round": 0,
			"policy": s.Policy.Revision, "presented_policy": p.Policy, "presented_at": p.Station}))
		return nil
	})
}

// representChecked re-presents an item whose last presentation predates
// the applied policy once a check station's gates, run under that policy,
// passed exactly its presented revision and base: the item carries a
// presentation of the applied policy onward, so a judge station downstream
// reviews it (ReviewPresentation) instead of stranding it. It is how a story
// routed back to a check station by reconciliation reaches its review. The
// presentation keeps the station that made it (p.Station), with the check
// station that passed it as checked_at: every station after the presenting
// one, the check station included, stays between it and the judge station,
// so a later policy that changes any of them routes the story back again
// (PlanReconcile) instead of re-presenting past the change.
func (s *State) representChecked(it *Item, revision, base, policy string) {
	p, stale := s.StalePresentation(it.ID)
	if !stale || policy != s.Policy.Revision || p.Revision != revision || p.Base != base {
		return
	}
	s.recordEpoch("satelle", OpPresent, it.ID, p.Station, it.Epoch, mustJSON(map[string]any{
		"epoch": it.Epoch, "revision": revision, "base": base, "policy": policy,
		"branch": it.Git.Branch, "checked": true, "checked_at": it.Station, "presented_policy": p.Policy}))
}

// PreviewReconciles reports, without writing, the reconciliations the
// driver would make once proc (revision rev, "" for a working tree) is
// applied: for every active item that, after the apply's migrations
// ([migrate.from.N] station moves, planReapply), stands at a station that
// is a judge or approval station in proc and whose last presentation would
// then predate the applied policy, the route-back or re-presentation
// PlanReconcile decides from the item's station after the move. A migrated
// item with a live lease is fenced by the apply (its epoch advances), so
// its presentation lapses and nothing is reconciled. A presentation made
// under the applied policy is compared with it; one already stale is
// compared with the policy it was presented under, read by load (nil, or an
// error, plans as the driver does when it cannot read it). An apply that
// would be refused previews nothing (PreviewMigrations reports why).
func PreviewReconciles(s *State, proc kernel.Process, rev string, load func(rev string) (PolicyView, error)) []Reconcile {
	if s == nil || s.Policy == nil || rev != "" && rev == s.Policy.Revision {
		return nil
	}
	now := ProcessView(rev, proc)
	applied := s.Policy.View()
	if rev == "" && digest(now.Workflows) == digest(applied.Workflows) && digest(now.Gates) == digest(applied.Gates) && now.Mode == applied.Mode {
		// A working tree that is the applied process is no new policy.
		return nil
	}
	moves, err := planReapply(s.Policy, proc, s.Items, rev)
	if err != nil {
		return nil
	}
	moved := make(map[string]string, len(moves))
	for _, m := range moves {
		moved[m.Item] = m.To
	}
	var out []Reconcile
	for _, id := range slices.Sorted(maps.Keys(s.Items)) {
		it := s.Items[id]
		if it.Kind == "" || !active(it) {
			continue
		}
		at := it.Station
		if to, ok := moved[id]; ok {
			if it.Lease != nil {
				continue
			}
			at = to
		}
		st, ok := proc.Workflows[it.Workflow].Stations[at]
		if !ok || !now.reviewed(st) {
			continue
		}
		p, ok := s.lastPresentation(it)
		if !ok || p.Policy == "" {
			continue
		}
		var old *PolicyView
		if p.Policy == applied.Revision {
			old = &applied
		} else if load != nil {
			if v, err := load(p.Policy); err == nil {
				old = &v
			}
		}
		after := *it
		after.Station = at
		out = append(out, PlanReconcile(&after, p, old, now))
	}
	return out
}

// Return is satelle return ITEM --to STATION --why REASON: a person with
// role owner moves an active item back to an earlier station of its
// workflow's route, with a reason, spending no rework round. The item must
// have no live lease (and no expired dispatched one the driver has not
// settled) and no hold; an expired interactive lease is fenced. Its
// CheckWait and any presentation it held are cleared, and the return is
// recorded as item.return attributed to the owner (from, to, why, round 0),
// its reason carried as a finding the next session at that station reads.
func (f *Factory) Return(actor, id, to, why string) error {
	why = strings.TrimSpace(why)
	if why == "" {
		return errors.New("a return says why (--why REASON)")
	}
	return f.update(func(s *State) error {
		now := f.now().UnixMilli()
		if !s.Blank {
			return errors.New("this ledger runs the v2 compiled substrate; satelle return needs a ledger created by satelle init")
		}
		if err := requirePerson(s.Authority, actor, "owner", "return"); err != nil {
			return err
		}
		it := s.Items[id]
		switch {
		case it == nil || it.Kind == "" || !active(it) || s.Policy == nil:
			return fmt.Errorf("%s is not an active item", id)
		case it.Hold != nil:
			return fmt.Errorf("%s is held at %s (%s); %s", id, it.Hold.Station, it.Hold.Obligation, cmpOr(it.Hold.Recovery, "release it first"))
		case it.Lease != nil && it.Lease.Until > now:
			return fmt.Errorf("%s is leased by %s (epoch %d) until its session ends; return it after", id, it.Lease.Owner, it.Lease.Epoch)
		case it.Lease != nil && it.Lease.Dispatched:
			return fmt.Errorf("%s's dispatched lease (epoch %d) expired unsettled; the driver records its lapse first, return it after", id, it.Lease.Epoch)
		}
		flow, ok := s.Policy.Workflow(it.Workflow)
		route := Route(flow)
		j := slices.Index(route, it.Station)
		if i := slices.Index(route, to); !ok || j < 0 || i < 0 || i >= j {
			earlier := "none"
			if j > 0 {
				earlier = strings.Join(route[:j], ", ")
			}
			return fmt.Errorf("%s is not a station before %s on the route of %s (earlier stations: %s)", to, it.Station, it.Workflow, earlier)
		}
		from := it.Station
		fenced := uint64(0)
		if it.Lease != nil {
			fenced = it.Lease.Epoch
			it.Lease = nil
			it.Epoch++
		}
		it.Station = to
		it.CheckWait = nil
		it.Revision, it.ApprovedBy = "", ""
		if it.Git != nil {
			it.Git.Presented = nil
		}
		findings := []Finding{{ID: "return:owner", Text: why}}
		ev := map[string]any{"from": from, "to": to, "why": why, "round": 0, "cause": "owner", "findings": findings,
			"failed": []map[string]any{{"gate": "return", "obligation": "return", "kind": "return", "action": "return", "findings": findings}}}
		if fenced != 0 {
			ev["fenced_epoch"] = fenced
		}
		s.record(actor, OpReturn, it.ID, to, mustJSON(ev))
		return nil
	})
}
