package factory

import (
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
// the process with the resolved commit it was read from.
type PolicySource func(auth kernel.Authority) (kernel.Process, string, error)

// Placement is an item placed at a workflow's start station.
type Placement struct{ Item, Workflow, Station string }

// Unplaced is an item an apply could not place, and why.
type Unplaced struct{ Item, Reason string }

// ApplyReport is what satelle policy apply changed.
type ApplyReport struct {
	Revision, Previous string
	Placed             []Placement
	Unplaced           []Unplaced
}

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
// on: the one it names, else the member's default workflow of that kind,
// else the only workflow of that kind. "" means the policy (or no policy)
// has no workflow for the kind, and the item stays unplaced.
func (p *AppliedPolicy) workflowFor(kind, member, named string) (string, error) {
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
		}
		return named, nil
	}
	if d := p.Members[member]; d != "" && p.Workflows[d].Kind == kind {
		return d, nil
	}
	var of []string
	for _, name := range slices.Sorted(maps.Keys(p.Workflows)) {
		if p.Workflows[name].Kind == kind {
			of = append(of, name)
		}
	}
	switch len(of) {
	case 0:
		return "", nil
	case 1:
		return of[0], nil
	}
	return "", fmt.Errorf("several workflows carry kind %q (%s); name one with workflow = \"...\" or set members.%s.default_workflow",
		kind, strings.Join(of, ", "), member)
}

// place puts an item on the start station of workflow in the applied policy.
func (s *State) place(actor string, it *Item, workflow string) {
	flow := s.Policy.Workflows[workflow]
	it.Workflow, it.Station = workflow, flow.Start
	s.record(actor, "item.place", it.ID, flow.Start, mustJSON(map[string]any{
		"workflow": workflow, "version": flow.Version, "policy": s.Policy.Revision}))
}

// declaredKinds collects the item kinds the workflows declare with their ID
// prefixes. A kind's prefix cannot change while items of it exist: that is a
// migration (SPEC 13), not an apply.
func declaredKinds(flows map[string]kernel.Flow, items map[string]*Item) (map[string]string, error) {
	kinds := map[string]string{}
	for _, name := range slices.Sorted(maps.Keys(flows)) {
		f := flows[name]
		if !ledger.ValidPrefix(f.Prefix) {
			return nil, fmt.Errorf("workflows/%s.toml: prefix %q must be three lowercase letters (IDs are <prefix>_<8 hex>)", name, f.Prefix)
		}
		if prev, ok := kinds[f.Kind]; ok && prev != f.Prefix {
			return nil, fmt.Errorf("workflows/%s.toml: kind %q takes prefix %q here and %q in another workflow", name, f.Kind, f.Prefix, prev)
		}
		kinds[f.Kind] = f.Prefix
	}
	if p, ok := kinds["request"]; ok && p != ledger.Prefixes["request"] {
		return nil, fmt.Errorf("kind request is the kernel's own and takes prefix req, not %q", p)
	}
	byPrefix := map[string]string{}
	for _, kind := range slices.Sorted(maps.Keys(kinds)) {
		if other, ok := byPrefix[kinds[kind]]; ok {
			return nil, fmt.Errorf("kinds %q and %q both take prefix %q", other, kind, kinds[kind])
		}
		byPrefix[kinds[kind]] = kind
	}
	for _, id := range slices.Sorted(maps.Keys(items)) {
		it := items[id]
		want, ok := kinds[it.Kind]
		if it.Kind == "" || !ok {
			continue
		}
		if err := ledger.CheckPrefix(it.Kind, want, id); err != nil {
			return nil, fmt.Errorf("%w; changing the prefix of a kind with items needs a migration", err)
		}
	}
	return kinds, nil
}

// ApplyPolicy records a policy revision as the applied policy (SPEC 13) and
// places every unplaced item it has a workflow for at that workflow's start
// station, in one transaction. Only a person with role owner applies, and
// only until the applied policy has a substrate workflow (ErrPolicyWriter).
// load runs inside the transaction against the ledger's authority, never a
// nil map, so an empty hub cannot pass as a file-only preview.
func (f *Factory) ApplyPolicy(actor string, load PolicySource) (ApplyReport, error) {
	var rep ApplyReport
	err := f.update(func(s *State) error {
		if !s.Blank {
			return errors.New("this ledger runs the v2 compiled substrate; policy apply needs a ledger created by satelle init")
		}
		if err := requirePerson(s.Authority, actor, "owner", "policy apply"); err != nil {
			return err
		}
		if s.Policy != nil {
			rep.Previous = s.Policy.Revision
			if name := SubstrateWorkflow(s.Policy.Workflows); name != "" {
				return fmt.Errorf("%w: the applied policy %s has workflow %q with an apply station, so process changes are its items now (SPEC 13); raise one instead",
					ErrPolicyWriter, short(s.Policy.Revision), name)
			}
		}
		auth := s.Authority
		if auth == nil {
			auth = kernel.Authority{}
		}
		proc, rev, err := load(auth)
		if err != nil {
			return err
		}
		if !regexp.MustCompile(`^[0-9a-f]{40,64}$`).MatchString(rev) {
			return fmt.Errorf("policy apply needs a resolved commit ID, got %q", rev)
		}
		rep.Revision = rev
		if s.Policy != nil && s.Policy.Revision == rev {
			return ErrPolicyUnchanged
		}
		kinds, err := declaredKinds(proc.Workflows, s.Items)
		if err != nil {
			return err
		}
		for _, id := range slices.Sorted(maps.Keys(s.Items)) {
			it := s.Items[id]
			if it.Station == "" {
				continue
			}
			flow, ok := proc.Workflows[it.Workflow]
			if _, declared := flow.Stations[it.Station]; !ok || !declared || flow.Kind != it.Kind {
				return fmt.Errorf("%s is at %s/%s, which %s does not declare; moving items needs a migration (SPEC 13)",
					id, it.Workflow, it.Station, short(rev))
			}
		}
		members := map[string]string{}
		for name, m := range proc.Members {
			members[name] = m.DefaultWorkflow
		}
		s.Policy = &AppliedPolicy{Revision: rev, Kinds: kinds, Members: members, Workflows: proc.Workflows}
		versions := map[string]int{}
		for name, flow := range proc.Workflows {
			versions[name] = flow.Version
		}
		s.record(actor, "policy.apply", rev, "", mustJSON(map[string]any{
			"previous": rep.Previous, "workflows": versions, "kinds": kinds, "digest": digest(proc)}))
		for _, id := range slices.Sorted(maps.Keys(s.Items)) {
			it := s.Items[id]
			if it.Kind == "" || it.Station != "" || it.Done || it.Cancelled {
				continue
			}
			if _, ok := members[it.Member]; !ok && len(members) != 0 {
				rep.Unplaced = append(rep.Unplaced, Unplaced{id, fmt.Sprintf("member %q is not declared", it.Member)})
				continue
			}
			workflow, err := s.Policy.workflowFor(it.Kind, it.Member, it.Workflow)
			switch {
			case err != nil:
				rep.Unplaced = append(rep.Unplaced, Unplaced{id, err.Error()})
			case workflow == "":
				rep.Unplaced = append(rep.Unplaced, Unplaced{id, fmt.Sprintf("no workflow carries kind %q", it.Kind)})
			default:
				s.place(actor, it, workflow)
				rep.Placed = append(rep.Placed, Placement{id, workflow, it.Station})
			}
		}
		return nil
	})
	return rep, err
}

var principalShape = regexp.MustCompile(`^(agent:)?[A-Za-z0-9][A-Za-z0-9._-]*$`)

// AddPrincipal grants a principal its kind and roles at the hub, replacing
// an earlier grant of the same name (SPEC 3.2: trust, set by a person). Only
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
	return f.update(func(s *State) error {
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
		_, replaced := s.Authority[name]
		if s.Authority == nil {
			s.Authority = kernel.Authority{}
		}
		s.Authority[name] = p
		kind := ledger.KindAgent
		if p.Person {
			kind = ledger.KindPerson
		}
		s.record(actor, "principal.add", name, "", mustJSON(map[string]any{
			"kind": kind, "roles": p.Roles, "os_user": p.OSUser, "replaced": replaced}))
		return nil
	})
}
