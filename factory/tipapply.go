package factory

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/orbelle/satelle/v2/kernel"
)

const OpApplyMoved = "policy.pending.moved"

type applyAdvance struct {
	it       *Item
	from, to string
}

func (s *State) applyStationNext(it *Item) (string, bool) {
	if it == nil || !active(it) || s.Policy == nil || it.Hold != nil {
		return "", false
	}
	flow, ok := s.Policy.Workflow(it.Workflow)
	if !ok {
		return "", false
	}
	st, ok := flow.Stations[it.Station]
	if !ok || st.Action != "apply" || st.Next == "" {
		return "", false
	}
	return st.Next, true
}

func (s *State) AtApply() []string {
	var out []string
	for _, id := range slices.Sorted(maps.Keys(s.Items)) {
		if _, ok := s.applyStationNext(s.Items[id]); ok && landedRevision(s, id) != "" {
			out = append(out, id)
		}
	}
	return out
}

func (s *State) atApply(ids []string) []applyAdvance {
	var out []applyAdvance
	for _, id := range ids {
		it := s.Items[id]
		if next, ok := s.applyStationNext(it); ok {
			out = append(out, applyAdvance{it, it.Station, next})
		}
	}
	return out
}

func (s *State) advanceApplied(actor, rev string, applying []applyAdvance) error {
	for _, a := range applying {
		it := a.it
		if it.Station != a.from {
			continue
		}
		flow, ok := s.Policy.Workflow(it.Workflow)
		nxt, declared := flow.Stations[a.to]
		if !ok || !declared {
			return fmt.Errorf("%s leaves %s for %q, which the applied policy does not declare", it.ID, a.from, a.to)
		}
		fenced := uint64(0)
		if it.Lease != nil {
			fenced = it.Lease.Epoch
		}
		it.Completed = append(it.Completed, it.Station)
		it.Station = a.to
		it.CheckWait = nil
		if nxt.Terminal {
			it.Done = true
			it.Route = Route(flow)
		}
		ev := map[string]any{"policy": rev}
		if fenced != 0 {
			ev["fenced_epoch"] = fenced
		}
		s.record(actor, "item.advance", it.ID, a.to, mustJSON(ev))
		s.storyDone(it)
		if it.Lease != nil {
			it.Lease = nil
			it.Epoch++
		}
	}
	return nil
}

func (f *Factory) RecordTipApply(items []string, load PolicySource) (ApplyReport, error) {
	return f.RecordTipApplyTree(items, "", load)
}

func (f *Factory) RecordTipApplyTree(items []string, tree string, load PolicySource) (ApplyReport, error) {
	var rep ApplyReport
	err := f.update(func(s *State) error {
		rep = ApplyReport{}
		if !s.Blank || s.Policy == nil {
			return errors.New("the apply of main's tip needs an applied policy in a ledger created by satelle init")
		}
		if len(items) == 0 {
			return errors.New("the apply of main's tip needs the stories at apply that it carries")
		}
		applying := s.atApply(items)
		if len(applying) != len(items) {
			return fmt.Errorf("the stories at apply changed: %s are not all active at an apply station", strings.Join(items, ", "))
		}
		for _, id := range items {
			if landedRevision(s, id) == "" {
				return fmt.Errorf("%s has no revision recorded by its land station", id)
			}
		}
		control := cmpOr(s.Policy.Branch, DefaultBranch)
		auth := s.Authority
		if auth == nil {
			auth = kernel.Authority{}
		}
		proc, rev, err := load(auth, control)
		if err != nil {
			return err
		}
		if !commitShape.MatchString(rev) {
			return fmt.Errorf("the apply of main's tip needs a resolved commit ID, got %q", rev)
		}
		if tree != "" {
			if err := checkPolicyTree(s, rev, tree, proc); err != nil {
				return err
			}
		}
		rep.Revision, rep.Previous, rep.Branch, rep.Items = rev, s.Policy.Revision, control, slices.Clone(items)
		if s.Policy.Revision == rev {
			return s.advanceApplied("satelle", rev, applying)
		}
		was := s.Pending
		if was.Carries(rev, items) {
			c := *was
			rep.Pending = &c
			return errUnchanged
		}
		if ds := CheckHookPromotion(s, proc); len(ds) != 0 {
			return ds
		}
		if _, err := declaredKinds(proc, s.Items); err != nil {
			return err
		}
		if _, err := planReapply(s.Policy, proc, s.Items, rev); err != nil {
			return err
		}
		touched := touchedBy(s.Policy, proc)
		waits := s.waitingOnTouched(rev, 0, &PendingApply{Scoped: true, Stations: touched.stations})
		p := &PendingApply{Revision: rev, Branch: control, Tree: tree, Digest: digest(proc), By: "satelle", Since: f.now().UnixMilli(),
			Waits: waits, Scoped: true, Stations: touched.stations, Gates: touched.gates, Items: slices.Clone(items)}
		ev := map[string]any{"branch": control, "waits": waits, "previous": s.Policy.Revision, "digest": p.Digest,
			"stations": touched.stations, "gates": touched.gates, "items": items}
		if tree != "" {
			ev["tree"] = tree
		}
		op := OpApplyPending
		if was != nil {
			op = OpApplyMoved
			ev["moved_from"] = map[string]any{"pending": was.Seq, "revision": was.Revision, "items": was.Items, "via": was.Via}
			p.Since, p.Overdue = was.Since, was.Overdue
		}
		s.record("satelle", op, rev, "", mustJSON(ev))
		p.Seq = s.Sequence
		s.Pending = p
		c := *p
		rep.Pending = &c
		return nil
	})
	if errors.Is(err, errUnchanged) {
		err = nil
	}
	return rep, err
}

func (p *PendingApply) Carries(rev string, items []string) bool {
	if p == nil || p.Revision != rev {
		return false
	}
	if len(p.Items) == 0 && p.Via != "" {
		return slices.Equal([]string{p.Via}, items)
	}
	return slices.Equal(p.Items, items)
}

func TipApplyCause(tip string, err error) string {
	return fmt.Sprintf("the apply of main's tip %s is not recorded: %s", short(tip), strings.TrimSpace(err.Error()))
}
