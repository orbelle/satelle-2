package factory

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"

	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/ledger"
)

// ErrPolicyWriter refuses satelle policy apply once the applied policy has a
// substrate workflow: from then on only that workflow changes process (SPEC 4.4, 13).
var ErrPolicyWriter = errors.New("policy apply is refused")

// ErrPolicyUnchanged reports that the revision is already the applied policy.
var ErrPolicyUnchanged = errors.New("policy already applied")

// PolicySource validates the policy to apply against the hub's authority,
// which is never nil (an empty hub checks grants and finds none), and returns
// the process with the resolved commit it was read from. branch is the
// control branch the commit must have landed on: decided by the ledger (the
// branch recorded at first apply) or by the owner at first apply, never by
// the candidate revision itself.
type PolicySource func(auth kernel.Authority, branch string) (kernel.Process, string, error)

// DefaultBranch is the control branch of a first apply when the owner names none.
const DefaultBranch = "main"

// Placement is an item placed at a workflow's start station.
type Placement struct{ Item, Workflow, Station string }

// Unplaced is an item an apply could not place, and why.
type Unplaced struct{ Item, Reason string }

// ApplyReport is what satelle policy apply changed.
type ApplyReport struct {
	Revision, Previous, Branch string
	// Via is the item whose apply station ran this apply. Empty when a
	// person applied, which is refused once a workflow has an apply station.
	Via      string
	Items    []string `json:",omitempty"`
	Placed   []Placement
	Unplaced []Unplaced
	// Migrated items moved station because the candidate's [migrate] map
	// said where a removed station's in-flight work goes.
	Migrated []Migration
	Pending  *PendingApply `json:",omitempty"`
	WaitedMS int64         `json:",omitempty"`
}

// Migration is one item moved by a policy apply's migration map.
type Migration struct{ Item, Workflow, From, To string }

func short(rev string) string {
	if len(rev) > 12 {
		return rev[:12]
	}
	return rev
}

// Workflow returns an applied workflow; a nil policy has none.
func (p *AppliedPolicy) Workflow(name string) (kernel.Flow, bool) {
	if p == nil {
		return kernel.Flow{}, false
	}
	f, ok := p.Workflows[name]
	return f, ok
}

// Prefix is the ID prefix of kind: the applied policy's declaration, else
// the built-in map (ledger.Prefixes), else "".
func (s *State) Prefix(kind string) string {
	if s.Policy != nil {
		if p, ok := s.Policy.Kinds[kind]; ok {
			return p
		}
	}
	return ledger.Prefixes[kind]
}

// SubstrateWorkflow names a workflow with an apply station (the kaikaku
// pack's), or "" for none. Once the applied policy has one, it is the only
// writer of process changes.
func SubstrateWorkflow(flows map[string]kernel.Flow) string {
	for _, name := range slices.Sorted(maps.Keys(flows)) {
		for _, st := range flows[name].Stations {
			if st.Action == "apply" {
				return name
			}
		}
	}
	return ""
}

// workflowFor chooses the workflow an item of kind raised for member goes
// on: the one it names, else the workflow the member routes its category to
// (when that workflow carries the kind), else the member's default workflow
// of that kind, else the only workflow of that kind. "" means the policy (or
// no policy) has no workflow for the kind, and the item stays unplaced.
func (p *AppliedPolicy) workflowFor(kind, member, category, named string) (string, error) {
	if p == nil {
		return "", nil
	}
	if named != "" {
		f, ok := p.Workflows[named]
		switch {
		case !ok:
			return "", fmt.Errorf("workflow %q is not declared in the applied policy %s", named, short(p.Revision))
		case f.Kind != kind:
			return "", fmt.Errorf("workflow %q carries kind %q, not %q", named, f.Kind, kind)
		case f.Recovery:
			return "", fmt.Errorf("workflow %q is a recovery workflow: only satelle serve --recovery runs a story through it", named)
		}
		return named, p.runnable(member, named)
	}
	if r := p.Routes[member][category]; category != "" && r != "" {
		if f, ok := p.Workflows[r]; ok && f.Kind == kind && !f.Recovery {
			return r, p.runnable(member, r)
		}
	}
	if d := p.Members[member]; d != "" && p.Workflows[d].Kind == kind && !p.Workflows[d].Recovery {
		return d, p.runnable(member, d)
	}
	var of []string
	for _, name := range slices.Sorted(maps.Keys(p.Workflows)) {
		if p.Workflows[name].Kind == kind && !p.Workflows[name].Recovery {
			of = append(of, name)
		}
	}
	switch len(of) {
	case 0:
		return "", nil
	case 1:
		return of[0], p.runnable(member, of[0])
	}
	return "", fmt.Errorf("several workflows carry kind %q (%s); name one with workflow = \"...\", route its category in members.%s.workflows or set members.%s.default_workflow",
		kind, strings.Join(of, ", "), member, member)
}

// Route lists a workflow's stations from its start along next.
func Route(flow kernel.Flow) []string {
	out := []string{}
	for at, seen := flow.Start, map[string]bool{}; at != "" && !seen[at]; at = flow.Stations[at].Next {
		seen[at] = true
		out = append(out, at)
	}
	return out
}

// runnable refuses a workflow whose named commands member does not declare
// (kernel.Process.MissingCommands, kept in the applied policy).
func (p *AppliedPolicy) runnable(member, workflow string) error {
	if missing := p.Missing[member][workflow]; len(missing) != 0 {
		return fmt.Errorf("member %q cannot run workflow %q: it declares no command %s (members.%s.commands)",
			member, workflow, strings.Join(missing, ", "), member)
	}
	return nil
}

// place puts an item on the start station of workflow in the applied policy.
// An item placed for the first time has its acceptance criteria numbered
// from its kind's shape (AC1, AC2, ...); the event names each with a digest
// of its text, so a finding or a test can cite the exact criterion.
func (s *State) place(actor string, it *Item, workflow string) {
	named := it.Criteria == nil
	if named {
		it.Criteria = Criteria(s.Policy.Shapes[it.Kind], it.Fields)
	}
	s.placeNaming(actor, it, workflow, named)
}

func (s *State) placeNaming(actor string, it *Item, workflow string, name bool) {
	flow := s.Policy.Workflows[workflow]
	it.Workflow, it.Station = workflow, flow.Start
	placed := map[string]any{"workflow": workflow, "version": flow.Version, "policy": s.Policy.Revision}
	if name {
		var named []map[string]string
		for _, c := range it.Criteria {
			named = append(named, map[string]string{"id": c.ID, "sha256": digest(c.Text)})
		}
		if named != nil {
			placed["criteria"] = named
		}
	}
	s.record(actor, "item.place", it.ID, flow.Start, mustJSON(placed))
}

// Criteria numbers the acceptance criteria in fields from the section the
// shape names (kernel.ParseCriteria); none when the shape names no section.
func Criteria(shape kernel.Shape, fields map[string]string) []Criterion {
	if shape.Criteria == "" {
		return nil
	}
	var out []Criterion
	for i, text := range kernel.ParseCriteria(fields[kernel.SectionField(shape.Criteria)]) {
		out = append(out, Criterion{ID: kernel.CriterionID(i + 1), Text: text})
	}
	return out
}

// FieldValues are the values field predicates read: the item's fields, its
// tags (one per line) and category, and each criterion under its ID.
func (it *Item) FieldValues() map[string]string {
	out := make(map[string]string, len(it.Fields)+len(it.Criteria)+2)
	maps.Copy(out, it.Fields)
	if tags := slices.DeleteFunc(slices.Clone(it.Tags), IsFollowUpTag); len(tags) > 0 {
		out["tags"] = strings.Join(tags, "\n")
	}
	if it.Category != "" {
		out["category"] = it.Category
	}
	for _, c := range it.Criteria {
		out[c.ID] = c.Text
	}
	return out
}

// HasCriterion reports whether the item has the criterion id (AC1 ...).
func (it *Item) HasCriterion(id string) bool {
	return slices.ContainsFunc(it.Criteria, func(c Criterion) bool { return c.ID == id })
}

// declaredKinds returns the effective ID prefix of every kind (the policy's
// declarations plus the kernel's intake kinds, kernel.Process.Kinds) and
// checks them against the items the ledger holds: an item keeps the prefix
// its ID has, so a kind cannot change prefix under its items, and no other
// kind may take a prefix items already carry. Both are migrations (SPEC 13).
func declaredKinds(proc kernel.Process, items map[string]*Item) (map[string]string, error) {
	kinds, ds := proc.Kinds()
	if ds.HasErrors() {
		return nil, ds.Errors()
	}
	owner := map[string]string{}
	for kind, prefix := range kinds {
		owner[prefix] = kind
	}
	for _, id := range slices.Sorted(maps.Keys(items)) {
		it := items[id]
		prefix, _ := ledger.ParseID(id)
		if it.Kind == "" {
			continue
		}
		if want, ok := kinds[it.Kind]; ok && want != prefix {
			return nil, fmt.Errorf("item %s: kind %s would take prefix %s_; changing the prefix of a kind with items needs a migration", id, it.Kind, want)
		}
		if other, ok := owner[prefix]; ok && other != it.Kind {
			return nil, fmt.Errorf("kind %q would take prefix %s_, which %s (kind %s) carries; choose another prefix", other, prefix, id, it.Kind)
		}
	}
	return kinds, nil
}

// active reports whether an item is in flight: placed on a station and not done.
func active(it *Item) bool { return it.Station != "" && !it.Done && !it.Cancelled }

// planReapply refuses a new policy that would drop a member, a workflow or a
// command under work in flight, or change a workflow without a higher
// version. A station that was renamed or removed is not refused when the
// candidate maps it ([migrate.from.<old version>] stations = {old = "new"}).
// Without a map the apply is refused and nothing is written. The returned
// moves are applied in the same transaction as the policy.
func planReapply(old *AppliedPolicy, proc kernel.Process, items map[string]*Item, rev string) ([]Migration, error) {
	var moves []Migration
	for _, id := range slices.Sorted(maps.Keys(items)) {
		it := items[id]
		if !active(it) {
			continue
		}
		if _, ok := proc.Members[it.Member]; !ok {
			return nil, fmt.Errorf("%s (member %q) is in flight, and %s no longer declares the member; finish or migrate it first", id, it.Member, candidateName(rev))
		}
		flow, ok := proc.Workflows[it.Workflow]
		if !ok || flow.Kind != it.Kind {
			return nil, fmt.Errorf("%s is at %s/%s, which %s does not declare; moving items needs a migration (SPEC 13)", id, it.Workflow, it.Station, candidateName(rev))
		}
		if missing := proc.MissingCommands(it.Member, flow); len(missing) != 0 {
			return nil, fmt.Errorf("%s (member %q) is in flight on %s, and %s drops the command %s it needs", id, it.Member, it.Workflow, candidateName(rev), strings.Join(missing, ", "))
		}
		if _, declared := flow.Stations[it.Station]; declared {
			continue
		}
		fromVersion := 0
		if old != nil {
			fromVersion = old.Workflows[it.Workflow].Version
		}
		mapped := flow.Migrate.From[fmt.Sprint(fromVersion)].Stations[it.Station]
		suggest := fmt.Sprintf("add [migrate.from.%d] stations = { %s = \"<station>\" }", fromVersion, it.Station)
		if mapped == "" {
			return nil, fmt.Errorf("%s is at %s/%s, which %s removed; %s (without a migration map, apply stays refused)", id, it.Workflow, it.Station, candidateName(rev), suggest)
		}
		if _, ok := flow.Stations[mapped]; !ok {
			return nil, fmt.Errorf("%s is at %s/%s; migration maps it to %q, which %s does not declare (%s)", id, it.Workflow, it.Station, mapped, candidateName(rev), suggest)
		}
		moves = append(moves, Migration{Item: id, Workflow: it.Workflow, From: it.Station, To: mapped})
	}
	if old == nil {
		return moves, nil
	}
	for _, name := range slices.Sorted(maps.Keys(old.Workflows)) {
		was, now := old.Workflows[name], proc.Workflows[name]
		if _, ok := proc.Workflows[name]; !ok || digest(was) == digest(now) {
			continue
		}
		if now.Version <= was.Version {
			return nil, fmt.Errorf("workflow %s changed without a version increase (version %d); a changed workflow takes a higher version", name, now.Version)
		}
	}
	return moves, nil
}

// candidateName names a candidate policy revision in a message: its short
// commit ID, or the working tree when it has none (validate --plan).
func candidateName(rev string) string {
	if rev == "" {
		return "the working tree"
	}
	return short(rev)
}

// PreviewMigrations reports, without writing, what policy apply of proc
// would do to the items s holds: the station moves its migration maps
// make, or the error that refuses the apply (an item on a station proc
// removes without a map, a changed workflow without a higher version, a
// kind whose prefix would change). It runs the same checks as apply
// (declaredKinds, planReapply) against a read-only snapshot; rev names the
// candidate in messages ("" for a working tree).
func PreviewMigrations(s *State, proc kernel.Process, rev string) ([]Migration, error) {
	if s == nil {
		return nil, nil
	}
	if _, err := declaredKinds(proc, s.Items); err != nil {
		return nil, err
	}
	return planReapply(s.Policy, proc, s.Items, rev)
}

// ApplyPolicy records a policy revision as the applied policy (SPEC 13) and
// places every unplaced item it has a workflow for at that workflow's start
// station, in one transaction. Only a person with role owner applies, and
// only until the applied policy has a substrate workflow (ErrPolicyWriter).
// load runs inside the transaction against the ledger's authority, never a
// nil map, so an empty hub cannot pass as a file-only preview; it must also
// refuse a revision that has not landed (the CLI requires the main tip).
//
// branch is the owner's control branch for a first apply ("" for
// DefaultBranch). Later applies use the branch recorded at the first; a
// different branch is refused.
func (f *Factory) ApplyPolicy(actor, branch string, load PolicySource) (ApplyReport, error) {
	return f.applyPolicy(actor, ApplyRequest{Branch: branch}, load, false)
}

func (f *Factory) ApplyFromStation(actor, item string, epoch uint64, branch string, load PolicySource) (ApplyReport, error) {
	if item == "" {
		return ApplyReport{}, errors.New("policy apply from a station needs the item")
	}
	return f.applyPolicy(actor, ApplyRequest{Via: item, Epoch: epoch, Branch: branch}, load, false)
}

func (f *Factory) RecordLanding(actor, id string, epoch uint64, rev string) error {
	if !commitShape.MatchString(rev) {
		return fmt.Errorf("a landing records a commit ID, got %q", rev)
	}
	return f.update(func(s *State) error {
		if !s.Blank {
			return errors.New("this ledger runs the v2 compiled substrate; landing needs a ledger created by satelle init")
		}
		var it *Item
		if s.ownerPerson(actor) || epoch == 0 && s.flowRole(actor) {
			if err := s.orchestrates(actor, "landing", id, false); err != nil {
				return err
			}
			it = s.Items[id]
			if it == nil || it.Kind == "" {
				return fmt.Errorf("no kernel item %s", id)
			}
		} else {
			var err error
			it, err = s.held(actor, id, epoch, f.now().UnixMilli())
			if err != nil {
				return err
			}
		}
		if !active(it) || s.Policy == nil {
			return fmt.Errorf("%s is not at a land station", id)
		}
		flow, ok := s.Policy.Workflow(it.Workflow)
		st, declared := flow.Stations[it.Station]
		next, nextOK := flow.Stations[st.Next]
		if !ok || !declared || st.Command == "" || !nextOK || next.Action != "apply" {
			return fmt.Errorf("%s is not at a land station whose next action is apply", id)
		}
		if epoch == 0 {
			if err := s.MayLand(actor, id); err != nil {
				return err
			}
		}
		landedAt := it.Station
		s.record(actor, "item.land", it.ID, landedAt, mustJSON(map[string]any{"revision": rev}))
		it.Completed = append(it.Completed, landedAt)
		it.Station = st.Next
		s.record(actor, "item.advance", it.ID, st.Next, mustJSON(map[string]any{"revision": rev}))
		return s.raiseFollowUps(it, rev)
	})
}

func (f *Factory) applyPolicy(actor string, req ApplyRequest, load PolicySource, fromPending bool) (ApplyReport, error) {
	var rep ApplyReport
	waits := false
	apply := func(s *State) error {
		rep = ApplyReport{}
		if !s.Blank {
			return errors.New("this ledger runs the v2 compiled substrate; policy apply needs a ledger created by satelle init")
		}
		via, epoch, branch, tree := req.Via, req.Epoch, req.Branch, req.Tree
		pending := s.Pending
		if fromPending {
			if pending == nil {
				return ErrNoPendingApply
			}
			bound, err := pending.bind(req.Tree)
			if err != nil {
				waits = true
				return err
			}
			via, epoch, branch, tree = pending.Via, 0, pending.Branch, bound
		}
		var applying []applyAdvance
		var landed string
		if via != "" {
			it := s.Items[via]
			var flow kernel.Flow
			var st kernel.Station
			ok := false
			if it != nil && s.Policy != nil {
				flow, ok = s.Policy.Workflow(it.Workflow)
				if ok {
					st = flow.Stations[it.Station]
				}
			}
			if it == nil || !active(it) || !ok || st.Action != "apply" {
				return fmt.Errorf("%s is not an active item at a station whose action is apply; policy apply without one needs a person with role %s", via, OwnerRole)
			}
			if !fromPending {
				if s.ownerPerson(actor) || epoch == 0 && s.flowRole(actor) {
					if err := s.MayApply(actor, via); err != nil {
						return err
					}
				} else if _, err := s.held(actor, via, epoch, f.now().UnixMilli()); err != nil {
					return err
				}
			}
			landed = landedRevision(s, via)
			if landed == "" {
				return fmt.Errorf("%s has no revision recorded by its land station", via)
			}
			if st.Next == "" {
				return fmt.Errorf("%s is at an apply station with no next station", via)
			}
			applying = []applyAdvance{{it, it.Station, st.Next}}
			rep.Via = via
			rep.Previous = s.Policy.Revision
		} else if fromPending && len(pending.Items) != 0 {
			applying = s.atApply(pending.Items)
			rep.Items = slices.Clone(pending.Items)
			rep.Previous = s.Policy.Revision
		} else {
			if err := requirePerson(s.Authority, actor, "owner", "policy apply"); err != nil && !fromPending {
				return err
			}
			if s.Policy != nil {
				rep.Previous = s.Policy.Revision
				if name := SubstrateWorkflow(s.Policy.Workflows); name != "" {
					return fmt.Errorf("%w: the applied policy %s has workflow %q with an apply station, so process changes are its items now (SPEC 13); raise one instead",
						ErrPolicyWriter, short(s.Policy.Revision), name)
				}
			}
		}
		control := branch
		if s.Policy != nil {
			recorded := s.Policy.Branch
			if recorded == "" {
				recorded = DefaultBranch
			}
			if branch != "" && branch != recorded {
				return fmt.Errorf("the control branch is %s, recorded at the first apply; a candidate revision or a later apply cannot change it", recorded)
			}
			control = recorded
		}
		if control == "" {
			control = DefaultBranch
		}
		if !branchShape.MatchString(control) {
			return fmt.Errorf("control branch %q is not a plain branch name", control)
		}
		rep.Branch = control
		auth := s.Authority
		if auth == nil {
			auth = kernel.Authority{}
		}
		proc, rev, err := load(auth, control)
		if err != nil {
			waits = true
			return err
		}
		if !commitShape.MatchString(rev) {
			return fmt.Errorf("policy apply needs a resolved commit ID, got %q", rev)
		}
		if via != "" && rev != landed {
			return fmt.Errorf("%s landed %s; %s is not that revision", via, short(landed), short(rev))
		}
		if fromPending && rev != pending.Revision {
			return fmt.Errorf("the pending policy apply names %s, but its source resolved %s", short(pending.Revision), short(rev))
		}
		if fromPending {
			if err := pending.holds(proc); err != nil {
				waits = true
				return err
			}
		}
		rep.Revision = rev
		if tree != "" {
			if err := checkPolicyTree(s, rev, tree, proc); err != nil {
				return err
			}
		}
		if s.Policy != nil && s.Policy.Revision == rev {
			return ErrPolicyUnchanged
		}
		if pending != nil && !fromPending {
			if (req.WhenClear || via != "") && pending.Revision == rev && pending.Via == via {
				c := *pending
				c.Waits = s.ApplyWaits(f.now())
				rep.Pending = &c
				return errUnchanged
			}
			return pendingRefusal(pending, s.ApplyWaits(f.now()), f.now())
		}
		if ds := CheckHookPromotion(s, proc); len(ds) != 0 {
			return ds
		}
		kinds, err := declaredKinds(proc, s.Items)
		if err != nil {
			return err
		}
		moves, err := planReapply(s.Policy, proc, s.Items, rev)
		if err != nil {
			return err
		}
		touched := touchedBy(s.Policy, proc)
		if fromPending {
			if running := s.HostRunsInFlight(f.now().UnixMilli()); len(running) != 0 {
				waits = true
				return fmt.Errorf("the gate runs in flight on gate hosts of %s use what it changes, so the pending policy apply of %s waits for them", strings.Join(running, ", "), short(rev))
			}
		} else if !req.WhenClear && via == "" {
			if blockers := s.inTheWay(rev); len(blockers) != 0 {
				return checkPresentations(s, rev, blockers)
			}
		} else if !fromPending {
			if waits := s.waitingOnTouched(rev, 0, &PendingApply{Scoped: true, Stations: touched.stations}); len(waits) != 0 {
				c := *s.recordPending(actor, rev, control, via, tree, proc, waits, touched, f.now())
				rep.Pending = &c
				return nil
			}
		}
		members := map[string]string{}
		var origins map[string]string
		var routes map[string]map[string]string
		var needs, services map[string][]string
		for name, m := range proc.Members {
			members[name] = m.DefaultWorkflow
			if len(m.Services) != 0 {
				if services == nil {
					services = map[string][]string{}
				}
				services[name] = slices.Clone(m.Services)
			}
			if len(m.Needs) != 0 {
				if needs == nil {
					needs = map[string][]string{}
				}
				needs[name] = slices.Clone(m.Needs)
			}
			if o := StripUserinfo(m.Origin); o != "" {
				if origins == nil {
					origins = map[string]string{}
				}
				origins[name] = o
			}
			if len(m.Workflows) != 0 {
				if routes == nil {
					routes = map[string]map[string]string{}
				}
				routes[name] = maps.Clone(m.Workflows)
			}
		}
		missing := map[string]map[string][]string{}
		for member := range proc.Members {
			for name, flow := range proc.Workflows {
				if cmds := proc.MissingCommands(member, flow); len(cmds) != 0 {
					if missing[member] == nil {
						missing[member] = map[string][]string{}
					}
					missing[member][name] = cmds
				}
			}
		}
		s.Policy = &AppliedPolicy{Revision: rev, Branch: control, Name: proc.Name, Mode: string(kernel.EffectiveMode(proc.Mode)),
			Kinds: kinds, Members: members, Origins: origins, Needs: needs, Services: services, Routes: routes, Missing: missing, Workflows: proc.Workflows, Shapes: proc.Shapes,
			Gates: proc.Gates, Requests: proc.RequestDeclarations, Hooks: appliedHookModes(proc), Families: agentFamilies(proc),
			Commands: memberCommands(proc.Members), Previous: rep.Previous, Kept: touched.kept, Schedules: proc.Schedules,
			GateHosts: proc.Driver.GateHosts}
		s.Policy.Jidoka.Repeat = proc.Jidoka.Repeat
		s.Policy.Jidoka.Window = proc.Jidoka.Window
		s.Policy.Jidoka.Correction = proc.Jidoka.Correction
		s.Policy.OpenLimit = proc.OpenLimit()
		s.Policy.FlowWindow, s.Policy.StaleAge, s.Policy.StaleAfter = proc.FlowWindow(), proc.StaleAge(), proc.StaleAfter()
		s.Policy.FlowLimits = proc.FlowLimits()
		if k := proc.KaizenSettings(); k.Skill != "" {
			s.Policy.Kaizen = &k
		}
		s.Policy.DropStoryFiles = !proc.KeepStoryFiles()
		versions := map[string]int{}
		for name, flow := range proc.Workflows {
			versions[name] = flow.Version
		}
		evidence := map[string]any{
			"previous": rep.Previous, "branch": control, "workflows": versions, "kinds": kinds, "digest": digest(proc),
			"defs": digestJSON(DefsOf(rev, proc))}
		if via != "" {
			evidence["via"] = via
		}
		if tree != "" {
			evidence["tree"] = tree
		}
		if len(moves) != 0 {
			evidence["migrated"] = moves
		}
		if fromPending {
			rep.WaitedMS = pending.Waited(f.now()).Milliseconds()
			evidence["pending"], evidence["waited_ms"], evidence["requested_by"] = pending.Seq, rep.WaitedMS, pending.By
			s.Pending = nil
		}
		s.record(actor, "policy.apply", rev, "", mustJSON(evidence))
		migrateItems(s, actor, rev, moves)
		if err := s.advanceApplied(actor, rev, applying); err != nil {
			return err
		}
		rep.Migrated = append([]Migration(nil), moves...)
		for _, id := range slices.Sorted(maps.Keys(s.Items)) {
			it := s.Items[id]
			if it.Kind == "" || it.Kind == "request" || it.Station != "" || it.Done || it.Cancelled || it.ParkedInInbox() || it.HeldInInbox() || it.Returned != nil && it.Assessing == nil {
				continue
			}
			if _, ok := members[it.Member]; !ok {
				rep.Unplaced = append(rep.Unplaced, Unplaced{id, fmt.Sprintf("member %q is not declared", it.Member)})
				continue
			}
			if it.Unconfirmed.PersonOnly() {
				rep.Unplaced = append(rep.Unplaced, Unplaced{id, "waits in the inbox unconfirmed for a person, raised over the limit on unstarted work: satelle story confirm " + id + " (a person)"})
				continue
			}
			if it.Unconfirmed != nil {
				rep.Unplaced = append(rep.Unplaced, Unplaced{id, "waits in the inbox unconfirmed: satelle story confirm " + id + " (role orchestrator, operator or owner)"})
				continue
			}
			workflow, err := s.Policy.workflowFor(it.Kind, it.Member, it.Category, it.Workflow)
			switch {
			case err != nil:
				rep.Unplaced = append(rep.Unplaced, Unplaced{id, err.Error()})
			case workflow == "":
				rep.Unplaced = append(rep.Unplaced, Unplaced{id, fmt.Sprintf("no workflow carries kind %q", it.Kind)})
			case !s.submitInbox(actor, it, workflow) && it.Assessing != nil:
				rep.Unplaced = append(rep.Unplaced, Unplaced{id, "waits in the inbox for its risk assessment"})
			case it.Station == "":
				rep.Unplaced = append(rep.Unplaced, Unplaced{id, "returned to the inbox: its start gates failed"})
			default:
				rep.Placed = append(rep.Placed, Placement{id, workflow, it.Station})
			}
		}
		return nil
	}
	err := f.update(func(s *State) error {
		waits = false
		err := apply(s)
		if err != nil && fromPending && !waits && !errors.Is(err, ErrNoPendingApply) {
			return pendingRefusedError{err}
		}
		return err
	})
	if errors.Is(err, errUnchanged) {
		err = nil
	}
	return rep, err
}

var branchShape = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/-]*$`)

var commitShape = regexp.MustCompile(`^[0-9a-f]{40,64}$`)

// landedRevision is the sha the item's land station last recorded.
func (s *State) LandedRevision(id string) string {
	return landedRevision(s, id)
}

func landedRevision(s *State, id string) string {
	var rev string
	for _, e := range s.ItemEvents(id) {
		if e.Operation != "item.land" {
			continue
		}
		var ev struct {
			Revision string `json:"revision"`
		}
		if json.Unmarshal([]byte(e.Evidence), &ev) == nil && ev.Revision != "" {
			rev = ev.Revision
		}
	}
	return rev
}

var principalShape = regexp.MustCompile(`^(agent:)?[A-Za-z0-9][A-Za-z0-9._-]*$`)

// adminEvidence marks the principal.add a server's super-admin settings
// record (sto_59ef3821 AC3).
const adminEvidence = "super_admin"

// superAdmin reports whether the server's super-admin settings registered
// name on this ledger: kept in the principal record, so no event is read.
func (s *State) superAdmin(name string) bool { return s.Authority[name].SuperAdmin }

// SuperAdmin reports whether the server's super-admin settings registered
// name on this factory's ledger (EnsureOwner): the factory lists it, and
// only there is the admin's account bound to it at sign-in.
func (f *Factory) SuperAdmin(name string) (bool, error) {
	s, err := f.Snapshot()
	if err != nil {
		return false, err
	}
	return s.superAdmin(name), nil
}

// ErrAnotherPrincipal refuses to raise a principal of the same name as a
// super admin that is not the admin's: trust never passes by name.
var ErrAnotherPrincipal = errors.New("a principal of that name is another's on this factory")

// EnsureOwner records name as a person holding the owner roles, as a
// server's super-admin settings name it at start (sto_59ef3821 AC3): by the
// reserved actor satelle, on a blank or commissioned ledger alike, and only
// once. It raises only a principal that is new to the ledger, one these
// settings registered before, or one claimed (bound in this factory to the
// admin's own account); any other of that name is another's, and
// ErrAnotherPrincipal refuses it. It reports whether it recorded the grant.
func (f *Factory) EnsureOwner(name string, claimed bool) (bool, error) {
	valid := principalShape.MatchString(name) && !strings.HasPrefix(name, "agent:") && !slices.Contains(ReservedActors, name)
	done := func(s *State) bool {
		p, ok := s.Authority[name]
		return ok && p.Person && slices.Contains(p.Roles, "owner") && s.superAdmin(name)
	}
	if s, err := f.Snapshot(); valid && err == nil && done(s) {
		return false, nil
	}
	added := false
	err := f.update(func(s *State) error {
		added = false
		if !valid {
			return fmt.Errorf("super admin principal %q must be a plain name and not one of %s", name, strings.Join(ReservedActors, ", "))
		}
		if done(s) {
			return nil
		}
		prior, replaced := s.Authority[name]
		if replaced && !claimed && !s.superAdmin(name) {
			return fmt.Errorf("%w: principal %q", ErrAnotherPrincipal, name)
		}
		roles := slices.Clone(prior.Roles)
		for _, r := range OwnerRoles {
			if !slices.Contains(roles, r) {
				roles = append(roles, r)
			}
		}
		if s.Authority == nil {
			s.Authority = kernel.Authority{}
		}
		s.Authority[name] = kernel.Principal{Person: true, Roles: roles, OSUser: prior.OSUser, SuperAdmin: true}
		s.recordAs("satelle", ledger.KindSatelle, "principal.add", name, "", mustJSON(map[string]any{
			"kind": ledger.KindPerson, "roles": roles, "replaced": replaced, adminEvidence: true}))
		added = true
		return nil
	})
	return added, err
}

// AddPrincipal grants a principal its kind and roles at the hub, replacing
// an earlier grant of the same name (SPEC 3.2: trust, set by a person); a
// person re-granted without an OS user keeps the one it had. Only
// a person with role owner may, and the last owner cannot drop the role.
func (f *Factory) AddPrincipal(actor, name string, p kernel.Principal) error {
	if !principalShape.MatchString(name) || slices.Contains(ReservedActors, strings.TrimPrefix(name, "agent:")) {
		return fmt.Errorf("principal name %q must be a plain name and not one of %s", name, strings.Join(ReservedActors, ", "))
	}
	if len(p.Roles) == 0 {
		return errors.New("a principal needs at least one role")
	}
	for _, role := range p.Roles {
		if !nameShape.MatchString(role) {
			return fmt.Errorf("role %q must be a plain name", role)
		}
	}
	if !p.Person && p.OSUser != "" {
		return errors.New("only a person principal maps an OS user (SPEC 15.4)")
	}
	asked := p
	return f.update(func(s *State) error {
		p := asked // a stale-head retry starts from the grant asked (transact)
		if !s.Blank {
			return errors.New("this ledger runs the v2 compiled substrate; its authority is set at commission")
		}
		if err := requirePerson(s.Authority, actor, "owner", "principal add"); err != nil {
			return err
		}
		owners := 0
		for other, q := range s.Authority {
			if other != name && q.Person && slices.Contains(q.Roles, "owner") {
				owners++
			}
			if other != name && p.OSUser != "" && q.OSUser == p.OSUser {
				return fmt.Errorf("OS user %q already maps to principal %q", p.OSUser, other)
			}
		}
		if owners == 0 && !(p.Person && slices.Contains(p.Roles, "owner")) {
			return fmt.Errorf("%q is the last owner; another person must hold role owner first", name)
		}
		prior, replaced := s.Authority[name]
		if replaced && prior.Person != p.Person {
			tokens, err := f.tokens()
			if err != nil {
				return err
			}
			for _, token := range tokens {
				if token.Principal == name {
					return fmt.Errorf("revoke tokens for %s before changing principal kind", name)
				}
			}
		}
		if p.Person && p.OSUser == "" && prior.Person && prior.OSUser != "" {
			p.OSUser = prior.OSUser // a re-grant that names no OS user keeps the mapping
		}
		if p.Person && prior.Person {
			p.SuperAdmin = prior.SuperAdmin // a re-grant keeps the server's registration
		}
		acting := s.actorKind(actor) // before the grant can change the actor's own kind
		if s.Authority == nil {
			s.Authority = kernel.Authority{}
		}
		s.Authority[name] = p
		kind := ledger.KindAgent
		if p.Person {
			kind = ledger.KindPerson
		}
		s.recordAs(actor, acting, "principal.add", name, "", mustJSON(map[string]any{
			"kind": kind, "roles": p.Roles, "os_user": p.OSUser, "replaced": replaced}))
		return nil
	})
}

// migrateItems moves each item onto the station the candidate's migration
// map names and fences a live lease: the lease is cleared and the epoch
// advances, so a session holding the old epoch can no longer push or
// present. Holds stay. The move is in the same transaction as the policy.
func migrateItems(s *State, actor, rev string, moves []Migration) {
	for _, m := range moves {
		it := s.Items[m.Item]
		fenced := uint64(0)
		if it.Lease != nil {
			fenced = it.Lease.Epoch
		}
		it.Station = m.To
		ev := map[string]any{"workflow": m.Workflow, "from": m.From, "to": m.To, "policy": rev}
		if fenced != 0 {
			ev["fenced_epoch"] = fenced
		}
		s.record(actor, "item.migrate", it.ID, m.To, mustJSON(ev))
		if it.Lease != nil {
			it.Lease = nil
			it.Epoch++
		}
	}
}

// checkPresentations refuses to change the applied revision to rev while a
// story's presentation waits for its gates: the gates check exactly the
// presented revision, base and policy, so a new policy would strand it, and
// moving a presentation to another policy needs a migration (stage 10). It
// runs inside the apply's transaction; once the gates advance the story the
// apply is allowed again.
func checkPresentations(s *State, rev string, blockers []string) error {
	return fmt.Errorf("%s waits for its gates on its presentation; applying %s now would strand it: run satelle policy apply %s --when-clear to apply it at the first moment none waits (new gate runs pause until then), or let its gates advance it first",
		s.describeWaiting(blockers), short(rev), short(rev))
}

func agentFamilies(proc kernel.Process) map[string]string {
	var out map[string]string
	for name, a := range proc.Agents {
		if a.Family == "" {
			continue
		}
		if out == nil {
			out = map[string]string{}
		}
		out[name] = a.Family
	}
	return out
}
