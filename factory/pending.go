package factory

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/policy"
)

const (
	OpApplyPending = "policy.pending"
	OpApplyCancel  = "policy.pending.cancel"
	OpApplyOverdue = "andon.apply_overdue"
)

var ErrNoPendingApply = errors.New("no policy apply is pending")

var ErrApplyPending = errors.New("a policy apply is pending")

var ErrPendingRefused = errors.New("the pending policy apply is refused")

type pendingRefusedError struct{ err error }

func (e pendingRefusedError) Error() string { return e.err.Error() }

func (e pendingRefusedError) Unwrap() error { return e.err }

func (pendingRefusedError) Is(target error) bool { return target == ErrPendingRefused }

func RefusedPending(err error) error { return pendingRefusedError{err} }

type PendingApply struct {
	Revision string
	Branch   string
	Via      string   `json:",omitempty"`
	Items    []string `json:",omitempty"`
	Tree     string   `json:",omitempty"`
	Digest   string   `json:",omitempty"`
	By       string
	Since    int64
	Seq      uint64
	Waits    []string
	Overdue  bool     `json:",omitempty"`
	Scoped   bool     `json:",omitempty"`
	Stations []string `json:",omitempty"`
	Gates    []string `json:",omitempty"`
}

func (p *PendingApply) Touches(workflow, station string) bool {
	if p == nil {
		return false
	}
	return !p.Scoped || slices.Contains(p.Stations, stationKey(workflow, station))
}

func stationKey(workflow, station string) string {
	return workflow + "/" + station
}

func (p *AppliedPolicy) carries(rev, workflow, station string) bool {
	return p != nil && rev != "" && rev == p.Previous && slices.Contains(p.Kept, stationKey(workflow, station))
}

func (p *AppliedPolicy) admits(rev, workflow, station string) bool {
	return p != nil && (rev == p.Revision || p.carries(rev, workflow, station))
}

type touchedRuns struct {
	stations, kept, gates []string
}

func touchedBy(was *AppliedPolicy, proc kernel.Process) touchedRuns {
	var out touchedRuns
	if was == nil {
		return out
	}
	changed := map[string]bool{}
	gateChanged := func(g string) bool {
		if c, ok := changed[g]; ok {
			return c
		}
		old, now := was.Gates[g], proc.Gates[g]
		c := readsUnrecordedPolicy(old) || readsUnrecordedPolicy(now) || !sameJSON(old, now) ||
			runsPolicyScripts(was.Commands, old) || runsPolicyScripts(memberCommands(proc.Members), now) ||
			(now.Builtin == "fields" || now.Shape) && !sameJSON(was.Shapes, proc.Shapes) ||
			commandChanged(was.Commands, proc.Members, now.Command) || commandChanged(was.Commands, proc.Members, now.Rerun)
		changed[g] = c
		return c
	}
	for _, name := range slices.Sorted(maps.Keys(was.Workflows)) {
		old := was.Workflows[name]
		flow, hasFlow := proc.Workflows[name]
		scopes := !sameJSON(old.Stations, flow.Stations)
		scoped := func(g string) bool {
			return scopes && (was.Gates[g].Builtin == "scope" || proc.Gates[g].Builtin == "scope")
		}
		for _, station := range slices.Sorted(maps.Keys(old.Stations)) {
			prev := old.Stations[station]
			st, had := flow.Stations[station]
			touched := !hasFlow || !had || !sameJSON(prev, st) ||
				kernel.EffectiveMode(kernel.Mode(was.Mode), old.Mode, prev.Mode) != kernel.EffectiveMode(kernel.EffectiveMode(proc.Mode), flow.Mode, st.Mode) ||
				slices.ContainsFunc(prev.Gates, gateChanged) || slices.ContainsFunc(st.Gates, gateChanged) ||
				slices.ContainsFunc(prev.Gates, scoped) || slices.ContainsFunc(st.Gates, scoped)
			if touched {
				out.stations = append(out.stations, stationKey(name, station))
			} else {
				out.kept = append(out.kept, stationKey(name, station))
			}
		}
	}
	for _, g := range slices.Sorted(maps.Keys(changed)) {
		if changed[g] {
			out.gates = append(out.gates, g)
		}
	}
	return out
}

func readsUnrecordedPolicy(g kernel.Gate) bool {
	switch g.Builtin {
	case "weakening", "policy-validate", "migration-preview":
		return true
	}
	switch g.Kind {
	case "judge", "approval", kernel.AssessKind:
		return true
	}
	return false
}

func runsPolicyScripts(commands map[string]map[string]string, g kernel.Gate) bool {
	if policy.UsesScripts(g.Command) || policy.UsesScripts(g.Rerun) {
		return true
	}
	for _, cmds := range commands {
		for _, name := range []string{g.Command, g.Rerun} {
			if name != "" && policy.UsesScripts(cmds[name]) {
				return true
			}
		}
	}
	return false
}

func sameJSON(a, b any) bool {
	x, err := json.Marshal(a)
	if err != nil {
		return false
	}
	y, err := json.Marshal(b)
	return err == nil && string(x) == string(y)
}

func commandChanged(was map[string]map[string]string, members map[string]kernel.Member, name string) bool {
	if name == "" {
		return false
	}
	for m, member := range members {
		if was[m][name] != member.Commands[name] {
			return true
		}
	}
	for m, cmds := range was {
		if cmds[name] != members[m].Commands[name] {
			return true
		}
	}
	return false
}

func memberCommands(members map[string]kernel.Member) map[string]map[string]string {
	var out map[string]map[string]string
	for name, m := range members {
		if len(m.Commands) == 0 {
			continue
		}
		if out == nil {
			out = map[string]map[string]string{}
		}
		out[name] = maps.Clone(m.Commands)
	}
	return out
}

type ApplyRequest struct {
	Via       string
	Epoch     uint64
	Branch    string
	Tree      string
	WhenClear bool
}

func (p *PendingApply) Waited(now time.Time) time.Duration {
	if p == nil {
		return 0
	}
	return max(now.Sub(time.UnixMilli(p.Since)), 0).Truncate(time.Second)
}

func (s *State) inTheWay(rev string) []string {
	var out []string
	for _, id := range slices.Sorted(maps.Keys(s.Items)) {
		p, ok := s.PresentedRevision(id)
		if !ok || p.Policy == rev || s.Items[id].Hold != nil {
			continue
		}
		out = append(out, id)
	}
	return out
}

func (s *State) waitingOnTouched(rev string, before uint64, p *PendingApply) []string {
	var out []string
	for _, id := range slices.Sorted(maps.Keys(s.Items)) {
		it := s.Items[id]
		if p.Touches(it.Workflow, it.Station) && (it.CheckWait == nil || it.CheckWait.Gate != "" && it.CheckWait.Gate != "andon") && s.waitsOnGate(it, rev, before) && (before == 0 || s.arrived(it) <= before) {
			out = append(out, id)
		}
	}
	return out
}

func (s *State) arrived(it *Item) uint64 {
	events := s.ItemEvents(it.ID)
	at := uint64(0)
	for i := len(events) - 1; i >= 0; i-- {
		switch events[i].Station {
		case "":
		case it.Station:
			at = events[i].Sequence
		default:
			return at
		}
	}
	return at
}

func (s *State) waitsOnGate(it *Item, rev string, before uint64) bool {
	if it.Kind == "" || !active(it) || it.Hold != nil || it.Git == nil || s.Policy == nil {
		return false
	}
	p := it.Git.Presented
	origin := it.Git.Origin
	if origin == 0 && p != nil {
		origin = p.Seq
	}
	if before != 0 && origin > before {
		return false
	}
	if p != nil && p.Station == it.Station {
		return p.Policy != rev
	}
	if it.Git.Pushed == "" {
		return false
	}
	flow, ok := s.Policy.Workflow(it.Workflow)
	if !ok {
		return false
	}
	st, ok := flow.Stations[it.Station]
	return ok && s.driverChecks(st)
}

func (s *State) keepOrigin(it *Item) {
	if it.Git == nil || it.Git.Origin != 0 {
		return
	}
	if last, ok := s.LastPresentation(it.ID); ok {
		it.Git.Origin = last.Seq
	}
}

func (s *State) driverChecks(st kernel.Station) bool {
	if st.Terminal || st.Performed() || st.Wait != "" || st.Command != "" || len(st.Outputs) != 0 {
		return false
	}
	if st.Action != "" {
		return st.Action == "rebase"
	}
	if len(st.Gates) == 0 {
		return false
	}
	for _, g := range st.Gates {
		if k := s.Policy.Gates[g].Kind; k == "judge" || k == "approval" {
			return false
		}
	}
	return true
}

func (s *State) ApplyBlockers() []string {
	if s.Pending == nil {
		return nil
	}
	return s.waitingOnTouched(s.Pending.Revision, s.Pending.Seq, s.Pending)
}

func (s *State) ApplyWaits(now time.Time) []string {
	out := slices.Concat(s.ApplyBlockers(), s.HostRunsInFlight(now.UnixMilli()))
	slices.Sort(out)
	return slices.Compact(out)
}

func (s *State) GateRunAllowed(id string) bool {
	it := s.Items[id]
	return it == nil || !s.PendingTouches(it)
}

func (s *State) PendingTouches(it *Item) bool {
	if s.Pending == nil {
		return false
	}
	if it.AwaitsAssessment() {
		start := ""
		if s.Policy != nil {
			start = s.Policy.Workflows[it.Assessing.Workflow].Start
		}
		return s.Pending.Touches(it.Assessing.Workflow, start)
	}
	return s.Pending.Touches(it.Workflow, it.Station)
}

func (s *State) describeWaiting(ids []string) string {
	var waiting []string
	for _, id := range ids {
		it := s.Items[id]
		var p Presentation
		ok := it.Git != nil && it.Git.Presented != nil
		if ok {
			p = *it.Git.Presented
		} else {
			p, ok = s.LastPresentation(id)
		}
		if !ok {
			waiting = append(waiting, fmt.Sprintf("%s at %s", id, it.Station))
			continue
		}
		at := ""
		if p.Station != it.Station {
			at = " at " + it.Station
		}
		waiting = append(waiting, fmt.Sprintf("%s%s (presented %s at %s under policy %s)", id, at, short(p.Revision), p.Station, short(p.Policy)))
	}
	return strings.Join(waiting, ", ")
}

func (f *Factory) ApplyPolicyWhen(actor string, req ApplyRequest, load PolicySource) (ApplyReport, error) {
	return f.applyPolicy(actor, req, load, false)
}

func (f *Factory) ApplyPending(load PolicySource) (ApplyReport, error) {
	return f.ApplyPendingTree("", load)
}

func (f *Factory) ApplyPendingTree(tree string, load PolicySource) (ApplyReport, error) {
	return f.applyPolicy("satelle", ApplyRequest{Tree: tree}, load, true)
}

func (p *PendingApply) bind(tree string) (string, error) {
	if tree != "" && p.Tree != "" && tree != p.Tree {
		return "", fmt.Errorf("the pending policy apply of %s is bound to the policy tree %s, not %s", short(p.Revision), p.Tree, tree)
	}
	return cmpOr(p.Tree, tree), nil
}

func (p *PendingApply) holds(proc kernel.Process) error {
	if p.Digest != "" && digest(proc) != p.Digest {
		return fmt.Errorf("the pending policy apply of %s is bound to the policy it was requested with; its source loaded another", short(p.Revision))
	}
	return nil
}

func (s *State) recordPending(actor, rev, control, via, tree string, proc kernel.Process, waits []string, touched touchedRuns, now time.Time) *PendingApply {
	p := &PendingApply{Revision: rev, Branch: control, Via: via, Tree: tree, Digest: digest(proc), By: actor, Since: now.UnixMilli(), Waits: waits,
		Scoped: true, Stations: touched.stations, Gates: touched.gates}
	ev := map[string]any{"branch": control, "waits": waits, "previous": s.Policy.Revision, "digest": p.Digest, "stations": touched.stations, "gates": touched.gates}
	if tree != "" {
		ev["tree"] = tree
	}
	if via != "" {
		ev["via"] = via
	}
	s.record(actor, OpApplyPending, rev, "", mustJSON(ev))
	p.Seq = s.Sequence
	s.Pending = p
	return p
}

func pendingRefusal(p *PendingApply, blockers []string, now time.Time) error {
	return fmt.Errorf("%w: %s since %s (waits for %s); the driver applies it once they clear, or an owner cancels it with satelle policy apply --cancel",
		ErrApplyPending, short(p.Revision), p.Waited(now), cmpOr(strings.Join(blockers, ", "), "the next sweep"))
}

func (f *Factory) CancelPendingApply(actor, why string) (PendingApply, error) {
	var out PendingApply
	err := f.update(func(s *State) error {
		out = PendingApply{}
		if err := requirePerson(s.Authority, actor, "owner", "policy apply --cancel"); err != nil {
			return err
		}
		if s.Pending == nil {
			return ErrNoPendingApply
		}
		out = *s.Pending
		s.dropPending(actor, why, f.now())
		return nil
	})
	return out, err
}

func (f *Factory) DropPendingApply(seq uint64, why string) error {
	return f.update(func(s *State) error {
		if s.Pending == nil || s.Pending.Seq != seq {
			return errChanged
		}
		s.dropPending("satelle", why, f.now())
		return nil
	})
}

func (s *State) dropPending(actor, why string, now time.Time) {
	p := s.Pending
	ev := map[string]any{"pending": p.Seq, "waited_ms": p.Waited(now).Milliseconds(), "waits": s.ApplyWaits(now)}
	if why != "" {
		ev["why"] = why
	}
	s.record(actor, OpApplyCancel, p.Revision, "", mustJSON(ev))
	s.Pending = nil
}

func (f *Factory) RecordApplyOverdue(seq uint64, limit time.Duration, stalled string) (bool, error) {
	wrote := false
	err := f.update(func(s *State) error {
		wrote = false
		p := s.Pending
		now := f.now()
		if p == nil || p.Seq != seq || p.Overdue || now.Sub(time.UnixMilli(p.Since)) < limit {
			return errUnchanged
		}
		blockers := s.ApplyWaits(now)
		s.record("satelle", OpApplyOverdue, p.Revision, "", mustJSON(map[string]any{
			"pending": p.Seq, "waits": blockers, "waited_ms": p.Waited(now).Milliseconds(), "limit_ms": limit.Milliseconds(),
			"why": fmt.Sprintf("policy apply of %s has waited %s, past its limit of %s, for %s", short(p.Revision), p.Waited(now), limit,
				cmpOr(s.describeWaiting(blockers), cmpOr(stalled, "the driver to sweep"))),
		}))
		p.Overdue = true
		wrote = true
		return nil
	})
	if errors.Is(err, errUnchanged) {
		err = nil
	}
	return wrote, err
}
