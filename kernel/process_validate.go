package kernel

import (
	"fmt"
	"iter"
	"path"
	"regexp"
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
		out = append(out, p.diagnoseAssess(file, f)...)
		out = append(out, p.diagnoseApply(file, f)...)
		out = append(out, p.diagnoseRecovery(file, f)...)
		out = append(out, diagnoseDefaultCategories(file, f)...)
		hasProcessRoute = hasProcessRoute || p.processRoute(f)
	}
	out = append(out, p.diagnoseRecoveryCount()...)
	_, kinds := p.Kinds()
	out = append(out, kinds...)
	out = append(out, p.diagnoseShapes()...)
	out = append(out, p.diagnoseStationCommands()...)
	out = append(out, p.diagnoseLaunchPlaceholders()...)
	out = append(out, p.diagnoseLandPlaceholders()...)
	out = append(out, p.diagnoseConstitutions()...)
	out = append(out, p.DiagnoseSchedules()...)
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
		out = append(out, p.diagnoseSettle(file, name, loc, st)...)
		switch {
		case st.Action == "run" && st.Actions != "":
			out = append(out, diagnoseDispatch(file, name, loc, f, st)...)
		case st.Action == "update":
			out = append(out, diagnoseUpdate(file, name, loc, f, st)...)
		case st.Actions != "":
			out = append(out, diagnostic(file, loc+".actions",
				fmt.Sprintf("station %q names GitHub Actions workflow %q but its action is %q, not run", name, st.Actions, st.Action),
				"only a run station dispatches a GitHub Actions workflow; nothing would dispatch it here",
				"set action = \"run\" on the station, or remove actions"))
		}
		switch st.Action {
		case "run":
			if st.Actions == "" {
				out = append(out, diagnoseRun(file, name, loc, f, st)...)
			}
		case "land":
			out = append(out, diagnoseLandNext(file, name, loc, f, st)...)
		}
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
			if st.Action == "rebase" && g.Kind != "check" {
				out = append(out, diagnostic(file, at, fmt.Sprintf("rebase station %q declares %s gate %q", name, g.Kind, gate),
					"the rebase station runs check gates on the updated revision; reviews belong to the station after it",
					"move the gate to the review station the rebase station's next names"))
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

var RecordName = regexp.MustCompile(`^[a-z][a-z0-9-]{0,62}$`)

func diagnoseBuildSupport(file, name, loc string, st Station) Diagnostics {
	var out Diagnostics
	for _, read := range st.Reads {
		if !RecordName.MatchString(read) {
			out = append(out, diagnostic(file, loc+".reads",
				fmt.Sprintf("station %q reads record %q, which is not a record name", name, read),
				"satelle attach never records such a name, so every item that reaches the station waits for it",
				"name records with lower case letters, digits and hyphens, starting with a letter"))
		}
	}
	for _, output := range st.Outputs {
		if !RecordName.MatchString(output) {
			out = append(out, diagnostic(file, loc+".outputs",
				fmt.Sprintf("station %q requires record %q, which is not a record name", name, output),
				"satelle attach never records such a name, so satelle done at the station is always refused",
				"name records with lower case letters, digits and hyphens, starting with a letter"))
		}
	}
	if len(st.Outputs) > 0 && !st.PresentsRecords() {
		out = append(out, diagnostic(file, loc+".outputs",
			fmt.Sprintf("station %q declares outputs (%s), which only an agent station without a worktree attaches (satelle attach)", name, strings.Join(st.Outputs, ", ")),
			"the station can never present its outputs: satelle serve holds each item that reaches it once as not-built, and it stays there until the workflow changes or a person unparks it",
			"declare outputs on an agent station with worktree = false, or remove them"))
	}
	if st.Action != "" && !slices.Contains(BuiltActions, st.Action) {
		out = append(out, diagnostic(file, loc+".action",
			fmt.Sprintf("action %q is not implemented in this build (built by %s)", st.Action, actionBuilder(st.Action)),
			"the driver cannot perform this action: satelle serve holds each item that reaches it once as not-built, and it stays there until the workflow changes or a person unparks it",
			"remove the action or station until that stage is built (implemented in this build: "+strings.Join(BuiltActions, ", ")+")"))
	}
	if st.Action == "rebase" {
		out = append(out, diagnoseRebase(file, name, loc, st)...)
	}
	return out
}

// diagnoseRebase checks a station with action = "rebase": the driver
// merges the member's main into the story branch there (no agent, no
// worktree session), a conflict takes its return route within its rounds,
// and opening or updating a pull request (a command) is not built.
func diagnoseRebase(file, name, loc string, st Station) Diagnostics {
	var out Diagnostics
	if st.Failure != "" && st.Rounds <= 0 && len(st.Gates) == 0 {
		// A gated station's return is already checked by diagnoseStation.
		out = append(out, diagnostic(file, loc+".rounds",
			fmt.Sprintf("rebase station %q declares return %q without positive rounds", name, st.Failure),
			"merge conflicts could return the story forever without raising a fault",
			"set rounds to a positive limit of conflict returns"))
	}
	if st.Command != "" {
		out = append(out, diagnostic(file, loc+".command",
			fmt.Sprintf("action \"rebase\" at station %q runs no command (%q): opening or updating a pull request is not built in this build", name, st.Command),
			"the driver would merge main but never run the command, so the station would not do what it declares",
			"remove command from the rebase station"))
	}
	if st.Performed() || st.Worktree {
		out = append(out, diagnostic(file, loc+".action",
			fmt.Sprintf("action \"rebase\" at station %q is the driver's: it takes no agent, task or worktree", name),
			"an agent would be dispatched instead of the merge of main",
			"move the agent work to its own station before the rebase station"))
	}
	if st.Next == "" {
		out = append(out, diagnostic(file, loc+".next",
			fmt.Sprintf("rebase station %q has no next station", name),
			"an updated story has nowhere to go",
			"name the review station the updated revision goes to"))
	}
	return out
}

// BuiltActions are the station actions this build performs: apply (a
// person's satelle land), rebase (the driver merges the member's main into
// the story branch before review) and the train's select, merge, isolate,
// land and run (a post-land command), which satelle serve performs (SPEC 14).
var BuiltActions = []string{"apply", "rebase", "select", "merge", "isolate", "land", "run", "update"}

// postLand is the set of stations on f's normal path after its first land
// station: where a post-land command station (action = "run") may stand.
func postLand(f Flow) map[string]bool {
	out := map[string]bool{}
	landed := false
	for st := range normalPath(f, f.Start) {
		if st.Action == "land" {
			landed = true
		}
		if landed && st.Next != "" {
			out[st.Next] = true
		}
	}
	return out
}

// diagnoseRun checks a post-land command station (action = "run"): after
// a train's land station has landed the candidate (its stories already done
// at the landed revision), the driver runs the member's declared command
// named by command there, with the land command's placeholders and
// environment. It is the driver's: no agent, task or worktree; it never
// returns a landed candidate (no return, no gates), and it stands only after
// land on the normal path, followed by another run station or the terminal.
func diagnoseRun(file, name, loc string, f Flow, st Station) Diagnostics {
	var out Diagnostics
	if f.Stations[f.Start].Action != "select" {
		out = append(out, diagnostic(file, loc+".action",
			fmt.Sprintf("action \"run\" at station %q stands on a workflow that is not a train", name),
			"only a release train runs a post-land command; nothing would run it here",
			"move the station after the land station of a train workflow (one whose start station selects)"))
	} else if !postLand(f)[name] {
		out = append(out, diagnostic(file, loc+".action",
			fmt.Sprintf("post-land station %q does not follow the land station on the normal path", name),
			"a post-land command must run only once the candidate has landed and its stories are done",
			"place it after the land station: land's next names it (or another post-land station does)"))
	}
	if st.Command == "" {
		out = append(out, diagnostic(file, loc+".command",
			fmt.Sprintf("post-land station %q names no command", name),
			"the driver has nothing to run after the landing",
			"set command to a named command the member declares under members.<name>.commands"))
	}
	if st.Performed() || st.Worktree || st.Skill != "" {
		out = append(out, diagnostic(file, loc+".action",
			fmt.Sprintf("action \"run\" at station %q is the driver's: it takes no agent, task, skill or worktree", name),
			"an agent would be dispatched instead of the post-land command",
			"remove agent, task, skill and worktree from the post-land station"))
	}
	if len(st.Gates) > 0 || st.Failure != "" || st.Extract != "" {
		out = append(out, diagnostic(file, loc+".gates",
			fmt.Sprintf("post-land station %q declares gates, return or extract", name),
			"the candidate has already landed: nothing can be returned, extracted or un-landed after it",
			"remove gates, return and extract; a failing command holds the candidate after its rounds"))
	}
	if st.Rounds < 0 {
		out = append(out, diagnostic(file, loc+".rounds", fmt.Sprintf("post-land station %q declares negative rounds", name),
			"failures cannot be counted", "set rounds to zero (hold on the first failure) or a positive count"))
	}
	if next, ok := f.Stations[st.Next]; st.Next == "" || !ok || !next.Terminal && next.Action != "run" {
		out = append(out, diagnostic(file, loc+".next",
			fmt.Sprintf("post-land station %q must be followed by another post-land station or the terminal station, not %q", name, st.Next),
			"a landed candidate would be sent back into the train",
			"name the terminal station (such as done) or another post-land station as next"))
	}
	return out
}

func diagnoseDispatch(file, name, loc string, f Flow, st Station) Diagnostics {
	var out Diagnostics
	if strings.ContainsAny(st.Actions, " \t\n;&|`$") {
		out = append(out, diagnostic(file, loc+".actions",
			fmt.Sprintf("run station %q names GitHub Actions workflow %q, which is not one workflow name or file", name, st.Actions),
			"the primary cannot dispatch it",
			"name the workflow's file (such as regression.yml) or its name"))
	}
	if st.Command != "" || st.Performed() || st.Worktree || st.Skill != "" || len(st.Gates) > 0 || st.Extract != "" || st.Settle != "" {
		out = append(out, diagnostic(file, loc+".action",
			fmt.Sprintf("run station %q dispatches GitHub Actions workflow %q and takes no command, agent, task, skill, worktree, gates, extract or settle", name, st.Actions),
			"the primary dispatches the workflow and records its run as the station's gate result; anything else would never run",
			"remove them from the station"))
	}
	if _, ok := f.Stations[st.Next]; st.Next == "" || !ok {
		out = append(out, diagnostic(file, loc+".next",
			fmt.Sprintf("run station %q names no declared next station (%q)", name, st.Next),
			"a passing run has nowhere to move the item",
			"name the station the item moves to once the run concludes success"))
	}
	return out
}

func diagnoseUpdate(file, name, loc string, f Flow, st Station) Diagnostics {
	var out Diagnostics
	if st.Command != "" || st.Performed() || st.Worktree || st.Skill != "" || len(st.Gates) > 0 || st.Extract != "" || st.Settle != "" {
		out = append(out, diagnostic(file, loc+".action",
			fmt.Sprintf("update station %q takes no command, agent, task, skill, worktree, gates, extract or settle", name),
			"every joined worker updates itself there between sweeps; anything else would never run",
			"remove them from the station"))
	}
	if _, ok := f.Stations[st.Next]; st.Next == "" || !ok {
		out = append(out, diagnostic(file, loc+".next",
			fmt.Sprintf("update station %q names no declared next station (%q)", name, st.Next),
			"an item every worker has updated to has nowhere to move",
			"name the station the item moves to once every joined worker reports the published version"))
	}
	return out
}

// diagnoseSettle checks a station's settle: only "upgrade", only on a
// post-land run station, and only while [driver] reload lists "binary"
// (the reload is what records driver.upgraded for the installed digest).
func (p Process) diagnoseSettle(file, name, loc string, st Station) Diagnostics {
	switch {
	case st.Settle == "":
		return nil
	case st.Settle != SettleUpgrade:
		return Diagnostics{diagnostic(file, loc+".settle", fmt.Sprintf("unknown settle %q at station %q", st.Settle, name),
			"the driver cannot tell when the station's command has settled",
			"use settle = \"upgrade\" (the candidate waits for driver.upgraded of the installed executable) or remove settle")}
	case st.Action != "run":
		return Diagnostics{diagnostic(file, loc+".settle", fmt.Sprintf("settle at station %q, whose action is %q, not run", name, st.Action),
			"only a post-land command installs an executable whose upgrade can settle it",
			"move settle to the post-land station (action = \"run\") that installs the build")}
	case !p.Driver.ReloadsOn(ReloadBinary):
		return Diagnostics{diagnostic(file, loc+".settle", fmt.Sprintf("settle = \"upgrade\" at station %q while [driver] reload lacks \"binary\"", name),
			"satelle serve never re-executes into the installed build, so no driver.upgraded settles the candidate",
			"add \"binary\" to [driver] reload in .satelle/satelle.toml, or remove settle")}
	}
	return nil
}

// diagnoseLandNext checks that a land station is followed by the terminal
// station or a post-land command station: nothing else can follow a landing.
func diagnoseLandNext(file, name, loc string, f Flow, st Station) Diagnostics {
	if f.Stations[f.Start].Action != "select" {
		return diagnoseStationLand(file, name, loc, f, st)
	}
	next, ok := f.Stations[st.Next]
	if st.Next == "" || !ok || next.Terminal || next.Action == "run" {
		return nil
	}
	return Diagnostics{diagnostic(file, loc+".next",
		fmt.Sprintf("land station %q is followed by %q, which is neither terminal nor a post-land station (action = \"run\")", name, st.Next),
		"a landed candidate's stories are done; nothing but a post-land command can follow the landing",
		"name the terminal station, or a post-land station with action = \"run\" and a command")}
}

func diagnoseStationLand(file, name, loc string, f Flow, st Station) Diagnostics {
	var out Diagnostics
	if next, ok := f.Stations[st.Next]; !ok || next.Action != "apply" {
		out = append(out, diagnostic(file, loc+".next",
			fmt.Sprintf("land station %q stands outside a train and is followed by %q, which is not an apply station", name, st.Next),
			"outside a train the primary lands the control repository's reviewed revision, which only an apply station takes on",
			"name a station with action = \"apply\" as next, or move the land station to a train"))
	}
	if st.Command == "" {
		out = append(out, diagnostic(file, loc+".command",
			fmt.Sprintf("land station %q names no command", name),
			"the primary has no land command to run",
			"name the member's land command"))
	}
	if st.Performed() || st.Worktree || len(st.Gates) > 0 {
		out = append(out, diagnostic(file, loc+".action",
			fmt.Sprintf("land station %q outside a train takes no agent, task, worktree or gates", name),
			"the primary runs the land command there; nothing else would run",
			"move the agent work or gates to a station before the land station"))
	}
	if st.Failure != "" && st.Rounds <= 0 {
		out = append(out, diagnostic(file, loc+".rounds",
			fmt.Sprintf("land station %q declares return %q without positive rounds", name, st.Failure),
			"a refused land would hold the story instead of taking the return",
			"set rounds to a positive limit of land refusals"))
	}
	return out
}

func actionBuilder(string) string {
	return "no planned stage (supported in this build: " + strings.Join(BuiltActions, ", ") + ")"
}

// Selection and extraction refer to the selected kind, not to the candidate
// graph. A partial policy may not include the supplying workflow yet: with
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
		return Diagnostics{AmbiguousSelection.diagnostic(file, loc+".select.workflow", fmt.Sprintf("workflows %s of kind %q all declare station %q", strings.Join(supplying, ", "), kind, sel.Station), "items of an unrelated workflow that shares the station name enter the train", "set select.workflow to the workflow the train selects from")}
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
// (a substrate workflow's "satelle validate --rev"). Advisories from that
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
