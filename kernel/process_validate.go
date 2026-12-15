package kernel

import (
	"fmt"
	"iter"
	"path"
	"slices"
	"strings"

	"github.com/orbelle/satelle/v2/ledger"
)

// Diagnose checks one complete process. A nil authority means a file-only
// preview; a non-nil (even empty) hub snapshot also checks principal grants.
func (p Process) Diagnose(auth Authority) Diagnostics {
	out := p.declarations()
	hasProcessRoute := false
	for _, name := range names(p.Workflows) {
		file := ".satelle/workflows/" + name + ".toml"
		f := p.Workflows[name]
		out = append(out, Diagnose(file, f)...)
		if f.Name != name || f.Kind == "" || f.Prefix == "" || f.Version < 1 {
			out = append(out, diagnostic(file, "flow", "invalid workflow identity", "items cannot identify their workflow version", "match name to the filename and set kind, prefix and a positive version"))
		}
		out = append(out, diagnoseMode(file, "mode", f.Mode)...)
		out = append(out, p.diagnoseWork(file, f, auth)...)
		out = append(out, p.diagnoseShapeGates(file, f)...)
		out = append(out, p.diagnoseApply(file, f)...)
		hasProcessRoute = hasProcessRoute || p.processRoute(f)
	}
	_, kinds := p.Kinds()
	out = append(out, kinds...)
	out = append(out, p.diagnoseShapes()...)
	out = append(out, p.diagnoseStationCommands()...)
	out = append(out, p.diagnoseLaunchPlaceholders()...)
	if _, ok := p.Workflows[p.Jidoka.Correction]; !hasProcessRoute || !ok {
		out = append(out, warning(repoFile, "jidoka.correction", "no-process-route: missing policy change route or correction workflow", "repeat faults cannot lead to a governed process change", "declare a .satelle/ writer followed by policy-validate and apply, and name a correction workflow"))
	}
	return out
}

// Kinds returns the effective ID prefix of every item kind: each kind a
// workflow declares, plus the kernel's intake kinds (request, story) with
// their built-in prefixes unless declared. Diagnostics report a prefix that
// is not three lowercase letters, a kind declared with two prefixes, a
// request prefix other than req, and two kinds sharing a prefix.
func (p Process) Kinds() (map[string]string, Diagnostics) {
	var out Diagnostics
	kinds, from := map[string]string{}, map[string]string{}
	for _, name := range names(p.Workflows) {
		file, f := ".satelle/workflows/"+name+".toml", p.Workflows[name]
		if f.Kind == "" {
			continue
		}
		if !ledger.ValidPrefix(f.Prefix) {
			out = append(out, diagnostic(file, "prefix", fmt.Sprintf("prefix %q is not three lowercase letters", f.Prefix), "items of this kind cannot be given IDs (<prefix>_<8 hex>)", "use three lowercase letters, such as sto"))
			continue
		}
		if prev, ok := kinds[f.Kind]; ok && prev != f.Prefix {
			out = append(out, diagnostic(file, "prefix", fmt.Sprintf("kind %q takes prefix %q here and %q in %s", f.Kind, f.Prefix, prev, from[f.Kind]), "IDs of one kind would differ by workflow", "use one prefix per kind"))
			continue
		}
		kinds[f.Kind], from[f.Kind] = f.Prefix, file
	}
	if p, ok := kinds["request"]; ok && p != ledger.Prefixes["request"] {
		out = append(out, diagnostic(from["request"], "prefix", fmt.Sprintf("kind request takes prefix %q", p), "requests are the kernel's own kind with prefix req", "use prefix req or another kind name"))
	}
	for _, kind := range ledger.IntakeKinds {
		if _, ok := kinds[kind]; !ok {
			kinds[kind], from[kind] = ledger.Prefixes[kind], "the built-in "+kind+" kind"
		}
	}
	owner := map[string]string{}
	for _, kind := range names(kinds) {
		if other, ok := owner[kinds[kind]]; ok {
			file := from[kind]
			if !strings.HasPrefix(file, ".satelle/") {
				file = from[other]
			}
			out = append(out, diagnostic(file, "prefix", fmt.Sprintf("kinds %q and %q both take prefix %q", other, kind, kinds[kind]), "their item IDs could not be told apart", "give each kind its own prefix"))
			continue
		}
		owner[kinds[kind]] = kind
	}
	return kinds, out
}

func (p Process) diagnoseWork(file string, f Flow, auth Authority) Diagnostics {
	var out Diagnostics
	performers := map[string]bool{}
	families := map[string]bool{}
	reachable := reachableStations(f)
	for name, st := range f.Stations {
		if reachable[name] {
			for _, agent := range p.Performers(st) {
				performers[agent] = true
				families[p.Agents[agent].Family] = true
			}
		}
	}
	out = append(out, p.diagnoseRunners(file, f)...)
	independent, blockedJudge := false, false
	for _, name := range stationNames(f.Stations) {
		st := f.Stations[name]
		loc := stationLocation(name)
		if st.Agent != "" {
			if a, ok := p.Agents[st.Agent]; !ok || st.Worktree && a.ReadOnly {
				out = append(out, diagnostic(file, loc+".agent", fmt.Sprintf("undeclared or incompatible agent %q", st.Agent), "the station cannot be dispatched", "name an agent able to perform this station in agents.toml"))
			}
			if st.Role == "" || auth != nil && !agentHasRole(auth, st.Agent, st.Role) {
				out = append(out, diagnostic(file, loc+".role", fmt.Sprintf("agent %q lacks role %q", st.Agent, st.Role), "no authorised agent can perform this assignment", "name a role held by the agent or have a person grant it at the hub"))
			}
		}
		if Level(st.Risk, "low") < 0 {
			out = append(out, diagnostic(file, loc+".risk", fmt.Sprintf("unknown risk %q", st.Risk), "the pool cannot be matched against it", "use low, medium or high"))
		}
		if st.Agent == "" && st.Task != "" {
			pool := p.Performers(st)
			var roled []string
			for _, agent := range pool {
				if auth == nil || agentHasRole(auth, agent, st.Role) {
					roled = append(roled, agent)
				}
			}
			switch {
			case len(pool) == 0:
				out = append(out, diagnostic(file, loc+".task", fmt.Sprintf("no agent in the pool suits task %q at risk %s", st.Task, orDefault(st.Risk, "low")), "the driver can never select a performer, so the station waits forever", "declare an agent with this task in suited_to and a max_risk at least the station's"))
			case st.Role == "" || len(roled) == 0:
				out = append(out, diagnostic(file, loc+".role", fmt.Sprintf("no agent suited to task %q holds role %q", st.Task, st.Role), "no authorised agent can perform this assignment", "name a role and have a person grant it to a suited agent at the hub"))
			}
		}
		for i, cmd := range st.Commands {
			out = append(out, p.command(file, fmt.Sprintf("%s.commands[%d]", loc, i), cmd)...)
		}
		if st.Command != "" {
			out = append(out, p.command(file, loc+".command", st.Command)...)
		}
		if st.Worktree {
			out = append(out, p.diagnoseOutput(file, f, name)...)
		}
		out = append(out, diagnoseBuildSupport(file, name, loc, st)...)
		if st.Action == "select" || st.Extract != "" {
			out = append(out, p.diagnoseSelection(file, loc, f, st)...)
		}
		for i, gate := range st.Gates {
			at := fmt.Sprintf("%s.gates[%d]", loc, i)
			g, ok := p.Gates[gate]
			if !ok {
				out = append(out, diagnostic(file, at, fmt.Sprintf("undeclared gate %q", gate), "the station cannot present", "declare the gate in gates.toml or correct its name"))
				continue
			}
			switch g.Kind {
			case "judge":
				legal := map[string]bool{}
				for _, agent := range p.Rosters[g.Roster] {
					if family := p.Agents[agent].Family; family != "" && !families[family] {
						legal[agent] = true
					}
				}
				if len(legal) < max(1, g.Panel) {
					blockedJudge = true
					out = append(out, warning(file, at, "no-independent-check: no independent panel for "+gate, "review cannot run", "include another model family"))
					out = append(out, diagnostic(file, at, fmt.Sprintf("roster %q cannot fill the panel outside performer families", g.Roster), "independent judgement is impossible", "add judges from another family to the roster"))
				} else if reachable[name] {
					independent = true
				}
			case "approval":
				if auth != nil && !hasApprover(auth, performers, g.Role) {
					out = append(out, diagnostic(file, at, fmt.Sprintf("role %q has no non-performing approver", g.Role), "no independent principal can approve this revision", "have a person grant the role to a distinct reviewer at the hub"))
				} else if auth != nil {
					_, roster := p.ReviewRoster(st, g)
					legal := map[string]bool{}
					for _, agent := range roster {
						if !families[p.Agents[agent].Family] && agentHasRole(auth, agent, g.Role) {
							legal[agent] = true
						}
					}
					if len(legal) < max(1, g.Panel) {
						out = append(out, diagnostic(file, at, "no-independent-check: approval lacks an independent reviewer agent", "the approval cannot run", "grant the role to an agent of another family in the roster"))
					}
				}
			}
		}
	}
	if len(performers) > 0 && !independent && !blockedJudge {
		out = append(out, warning(file, "stations", "no-independent-check: no independent judge", "performers' work lacks review by another family", "add a judge gate with a roster outside all performer families"))
	}
	return out
}

func diagnoseBuildSupport(file, name, loc string, st Station) Diagnostics {
	var out Diagnostics
	if len(st.Outputs) > 0 {
		out = append(out, diagnostic(file, loc+".outputs",
			fmt.Sprintf("station %q declares outputs (%s), which need \"satelle attach\" (not built in this build; built in a later stage with satelle attach)", name, strings.Join(st.Outputs, ", ")),
			"the station can never present and items wait here forever",
			"remove outputs until satelle attach is built"))
	}
	if st.Performed() && !st.Worktree {
		out = append(out, diagnostic(file, loc+".worktree",
			fmt.Sprintf("agent station %q declares no worktree; tree-less agent stations need \"satelle attach\" to present (not built in this build; built in a later stage with satelle attach)", name),
			"the driver cannot present a tree-less agent station and items wait here forever",
			"set worktree = true (with scope and a scope gate) or remove this station until satelle attach is built"))
	}
	if st.Action != "" && !slices.Contains(BuiltActions, st.Action) {
		out = append(out, diagnostic(file, loc+".action",
			fmt.Sprintf("action %q is not implemented in this build (built by %s)", st.Action, actionBuilder(st.Action)),
			"the driver cannot perform this action and items wait here forever",
			"remove the action or station until that stage is built (implemented in this build: "+strings.Join(BuiltActions, ", ")+")"))
	}
	return out
}

// BuiltActions are the station actions this build performs: apply (a
// person's satelle land) and the train's select, merge, isolate and land,
// which satelle serve performs (SPEC 14).
var BuiltActions = []string{"apply", "select", "merge", "isolate", "land"}

func actionBuilder(action string) string {
	switch action {
	case "rebase":
		return "driver pr-station / stage 7 (SPEC 11)"
	default:
		return "no planned stage (supported in this build: " + strings.Join(BuiltActions, ", ") + "; planned: rebase in stage 7)"
	}
}

// Selection and extraction refer to the selected kind, not to the candidate
// graph. A standalone pack may not include the supplying workflow yet: with
// no workflow of the selected kind declared, nothing is checked. Otherwise
// select.workflow names the supplying workflow, which must be of the kind
// and declare both the select station and the extract stations; left
// unset, exactly one workflow of the kind may declare the select station,
// or the train would gather unrelated items that share its name.
func (p Process) diagnoseSelection(file, loc string, f Flow, st Station) Diagnostics {
	field, target, sel := ".select.station", st.Select.Station, st.Select
	extract := st.Extract != ""
	if extract {
		field, target, sel = ".extract", st.Extract, Selection{}
		for step := range normalPath(f, f.Start) {
			if step.Action == "select" {
				sel = step.Select
				break
			}
		}
	}
	kind := sel.Kind
	if kind == "" || target == "" {
		return Diagnostics{diagnostic(file, loc+field, "missing selection kind or station", "the selected items cannot be routed", "declare a select action with kind and station")}
	}
	var sources, supplying []string
	for _, name := range names(p.Workflows) {
		if w := p.Workflows[name]; w.Kind == kind && name != f.Name {
			sources = append(sources, name)
			if _, ok := w.Stations[sel.Station]; ok {
				supplying = append(supplying, name)
			}
		}
	}
	if sel.Workflow != "" {
		source, ok := p.Workflows[sel.Workflow]
		switch {
		case !ok && len(sources) == 0:
			return nil
		case extract && (!ok || source.Kind != kind):
			return nil // the select station reports its workflow
		case !ok:
			return Diagnostics{diagnostic(file, loc+".select.workflow", fmt.Sprintf("undeclared workflow %q", sel.Workflow), "the train selects from a workflow that does not exist, so no item ever arrives", "name a declared "+kind+" workflow ("+strings.Join(sources, ", ")+")")}
		case source.Kind != kind:
			return Diagnostics{diagnostic(file, loc+".select.workflow", fmt.Sprintf("workflow %q is of kind %q, not %q", sel.Workflow, source.Kind, kind), "the train selects items of one kind from a workflow of another", "name a "+kind+" workflow or change select.kind")}
		}
		if _, ok := source.Stations[target]; !ok {
			return Diagnostics{diagnostic(file, loc+field, fmt.Sprintf("workflow %q declares no station %q", sel.Workflow, target), "the candidate cannot select or return the item", "name a station on workflow "+sel.Workflow)}
		}
		return nil
	}
	if len(sources) == 0 {
		return nil
	}
	if !extract && len(supplying) > 1 {
		return Diagnostics{diagnostic(file, loc+".select.workflow", fmt.Sprintf("ambiguous selection: workflows %s of kind %q all declare station %q", strings.Join(supplying, ", "), kind, sel.Station), "items of an unrelated workflow that shares the station name enter the train", "set select.workflow to the workflow the train selects from")}
	}
	candidates := supplying
	if len(candidates) == 0 {
		candidates = sources
	}
	for _, name := range candidates {
		if _, ok := p.Workflows[name].Stations[target]; ok {
			return nil
		}
	}
	return Diagnostics{diagnostic(file, loc+field, fmt.Sprintf("undeclared %s station %q", kind, target), "the candidate cannot select or return the item", "name a station on the selected workflow")}
}

func agentHasRole(auth Authority, agent, role string) bool {
	id, ok := AgentPrincipal(auth, agent)
	return ok && Require(auth, id, role) == nil
}

func hasApprover(auth Authority, performers map[string]bool, role string) bool {
	for id, principal := range auth {
		if !performers[strings.TrimPrefix(id, "agent:")] && hasRole(principal, role) {
			return true
		}
	}
	return false
}

// Only the normal path carries successful output. Rejection routes cannot
// supply a missing check, and cycles must not hang a preview.
func normalPath(f Flow, start string) iter.Seq[Station] {
	return func(yield func(Station) bool) {
		seen := map[string]bool{}
		for at := start; at != "" && !seen[at]; {
			st, ok := f.Stations[at]
			if !ok || !yield(st) {
				return
			}
			seen[at] = true
			at = st.Next
		}
	}
}

func (p Process) diagnoseOutput(file string, f Flow, name string) Diagnostics {
	var out Diagnostics
	scoped, checked, first := false, false, true
route:
	for st := range normalPath(f, name) {
		if !first && st.Worktree {
			break
		}
		first = false
		for _, key := range st.Gates {
			g := p.Gates[key]
			switch g.Kind {
			case "check":
				scoped = scoped || g.Builtin == "scope"
				checked = checked || g.Command != ""
			case "judge", "approval":
				if !checked {
					out = append(out, warning(file, stationLocation(name)+".gates", "no-stop-at-source: output reaches review before a named command check", "a reviewer may be the first to discover a test failure", "run a named-command check before review"))
				}
				break route
			}
		}
	}
	if !scoped {
		out = append(out, diagnostic(file, stationLocation(name)+".gates", "tree-writing station lacks a scope gate", "out-of-scope changes can advance unchecked", "add a scope builtin check before another writer or review"))
	}
	return out
}

// diagnoseApply reports an apply station reachable from the start without
// both a policy-validate check and a review gate (judge or approval).
func (p Process) diagnoseApply(file string, f Flow) Diagnostics {
	validated, reviewed := false, false
	seen := map[string]bool{}
	var out Diagnostics
	for at := f.Start; at != "" && !seen[at]; {
		st, ok := f.Stations[at]
		if !ok {
			break
		}
		seen[at] = true
		for _, key := range st.Gates {
			g := p.Gates[key]
			if p.policyValidate(g) {
				validated = true
			}
			if g.Kind == "judge" || g.Kind == "approval" {
				reviewed = true
			}
		}
		if st.Action == "apply" && (!validated || !reviewed) {
			out = append(out, diagnostic(file, stationLocation(at), "ungated-apply: an apply station is reachable without a policy-validate check and a review gate", "a revision can be applied that no gate reviewed", "put a policy-validate check and a judge or approval on the path before apply"))
		}
		at = st.Next
	}
	return out
}

func (p Process) processRoute(f Flow) bool {
	wrote, validated := false, false
	for st := range normalPath(f, f.Start) {
		if st.Worktree {
			wrote, validated = p.writesProcess(st.Scope), false
		}
		for _, key := range st.Gates {
			if wrote && p.policyValidate(p.Gates[key]) {
				validated = true
			}
		}
		if validated && st.Action == "apply" {
			return true
		}
	}
	return false
}

// policyValidate is the check that reads a candidate revision: the
// policy-validate builtin, or a named command that runs satelle validate
// (the kaikaku pack's "satelle validate --rev"). Advisories from that
// command are listed; errors fail it.
func (p Process) policyValidate(g Gate) bool {
	if g.Kind != "check" {
		return false
	}
	if g.Builtin == "policy-validate" {
		return true
	}
	if g.Command == "" {
		return false
	}
	for _, member := range p.Members {
		if strings.HasPrefix(strings.TrimSpace(member.Commands[g.Command]), "satelle validate") {
			return true
		}
	}
	return false
}

func (p Process) writesProcess(scope Scope) bool {
	files := []string{repoFile, agentFile, gateFile, requestFile}
	for name := range p.Workflows {
		files = append(files, ".satelle/workflows/"+name+".toml")
	}
	for _, file := range files {
		if matchesAny(scope.Write, file) && !matchesAny(scope.Deny, file) {
			return true
		}
	}
	return false
}

func matchesAny(globs []string, file string) bool {
	for _, glob := range globs {
		if glob == "**" || strings.HasSuffix(glob, "/**") && strings.HasPrefix(file, strings.TrimSuffix(glob, "**")) {
			return true
		}
		if matches, _ := path.Match(glob, file); matches {
			return true
		}
	}
	return false
}
