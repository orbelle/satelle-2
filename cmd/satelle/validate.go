package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/gate"
	"github.com/orbelle/satelle/v2/gitx"
	"github.com/orbelle/satelle/v2/hook"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/policy"
	"github.com/orbelle/satelle/v2/replica"
	"github.com/orbelle/satelle/v2/worktree"
)

func validateCommand(args []string) error {
	flags := flag.NewFlagSet("validate", flag.ContinueOnError)
	rev := flags.String("rev", "", "Git commit or ref (default: working tree)")
	plan := flags.Bool("plan", false, "show each station's scope, commands, permissions and gates")
	asJSON := flags.Bool("json", false, "print the diagnostics as JSON (exit 2 on an error)")
	candidate := flags.String("candidate", "", "check that the satelle binary at PATH reports no error on the applied policy that this build does not")
	control := flags.String("control", "", "with --candidate, the control checkout (default SATELLE_CONTROL, else the checkout of the working directory)")
	base := flags.String("base", "", "with --candidate, the base revision whose merged stories are named (default SATELLE_BASE)")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 0 || *candidate != "" && (*plan || *asJSON) || *candidate == "" && (*control != "" || *base != "") || *plan && *asJSON {
		return errors.New("usage: satelle validate [--rev REV] [--plan | --json] | satelle validate --candidate PATH [--rev REV] [--control DIR] [--base REV]")
	}
	if *candidate != "" {
		return candidateCommand(context.Background(), *candidate, *control, *rev, *base)
	}
	repo, err := os.Getwd()
	if err != nil {
		return err
	}
	project, err := findProject(repo)
	if err != nil {
		return err
	}
	// A first policy can exist only on the branch under inspection.
	var auth kernel.Authority
	var ledgerState *factory.State
	if project != "" {
		repo = filepath.Dir(project)
		state, err := replica.Snapshot(filepath.Join(project, "runtime"))
		if err == nil {
			auth, ledgerState = state.Authority, state
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}
	} else if *rev == "" {
		return errors.New("no .satelle project found")
	}
	if *asJSON {
		evidence, runtime, err := promotionEvidence(repo, project, ledgerState)
		if err != nil {
			return err
		}
		return printValidateJSON(repo, *rev, auth, ledgerState, runtime, evidence)
	}
	p, ds, err := policy.Validate(repo, *rev, auth)
	shown, accepted := printAdvisories(ds.Warnings(), ledgerState)
	if err != nil {
		var d kernel.Diagnostic
		if ds.HasErrors() || errors.As(err, &d) {
			return fmt.Errorf("%w: %w", errAgentStopped, err)
		}
		return err
	}
	// A harness moved to enforce needs its observe evidence in the factory's
	// ledger (SPEC 10.2); policy apply runs the same check inside its
	// transaction. A story or check worktree has no ledger of its own: the
	// evidence is the control repository's.
	evidence, runtime, err := promotionEvidence(repo, project, ledgerState)
	if err != nil {
		return err
	}
	ds, unavailable := hookPromotion(runtime, evidence, p.Process)
	if unavailable != "" {
		fmt.Println(unavailable)
	}
	if len(ds) != 0 {
		return fmt.Errorf("%w: %w", errAgentStopped, ds)
	}
	for _, d := range localDiagnostics(repo, p) {
		fmt.Println(d)
	}
	if err := validateHarness(repo, *rev, p); err != nil {
		return fmt.Errorf("%w: %w", errAgentStopped, err)
	}
	if err := dependencyCycles(evidence); err != nil {
		return fmt.Errorf("%w: %w", errAgentStopped, err)
	}
	if *plan {
		printPlan(p)
		if err := printMigrations(repo, ledgerState, p); err != nil {
			return fmt.Errorf("%w: %w", errAgentStopped, err)
		}
	}
	if auth == nil && len(p.Workflows) != 0 {
		fmt.Println("No local hub grants available; principal roles not checked.")
	}
	fmt.Printf("valid: %d workflows, %d advisories%s\n", len(p.Workflows), shown, acceptedNote(accepted))
	return nil
}

func dependencyCycles(s *factory.State) error {
	var errs []error
	for _, d := range cycleDiagnostics(s) {
		errs = append(errs, errors.New(d.Message+"; "+d.Suggestion))
	}
	return errors.Join(errs...)
}

func cycleDiagnostics(s *factory.State) kernel.Diagnostics {
	if s == nil {
		return nil
	}
	var ds kernel.Diagnostics
	for _, c := range s.DependencyCycles() {
		ds = append(ds, kernel.Diagnostic{Severity: kernel.SeverityError, File: c[0], Location: "Depends on",
			Message:     fmt.Sprintf("open stories depend on each other in a cycle: %s -> %s", strings.Join(c, " -> "), c[0]),
			Consequence: "none of these stories leaves its start station",
			Suggestion:  "remove one Depends on entry (satelle story revise while it is in the inbox, or cancel it --superseded-by a story without it)"})
	}
	return ds
}

func promotionEvidence(repo, project string, ledger *factory.State) (*factory.State, string, error) {
	if ledger != nil {
		return ledger, filepath.Join(project, "runtime"), nil
	}
	return controlLedger(repo)
}

// controlLedger reads the factory ledger for a checkout that has none of its
// own: a story worktree's pointer names its factory, and a detached check
// worktree (gate.Detached) shares the control repository's git directory.
// No ledger found is nil, not an error.
func controlLedger(repo string) (*factory.State, string, error) {
	var candidates []string
	if ptr, _, ok := worktree.ReadPointer(repo); ok {
		candidates = append(candidates, filepath.Join(ptr.Project, "runtime"))
	}
	if common, err := gitx.CommonDir(repo); err == nil {
		candidates = append(candidates, filepath.Join(filepath.Dir(common), ".satelle", "runtime"))
	}
	for _, dir := range candidates {
		if _, err := os.Stat(dir); err != nil {
			continue
		}
		state, err := replica.Snapshot(dir)
		if err == nil {
			return state, dir, nil
		}
		if !errors.Is(err, os.ErrNotExist) {
			return nil, "", err
		}
	}
	return nil, "", nil
}

// localDiagnostics checks this machine's members.local.toml against the
// policy: every entry names a declared member and an existing checkout
// directory. They are machine facts, not policy: reported, never counted.
func localDiagnostics(repo string, p *policy.Policy) kernel.Diagnostics {
	return append(memberDiagnostics(repo, p), hostDiagnostics(repo, p)...)
}

func hostDiagnostics(repo string, p *policy.Policy) kernel.Diagnostics {
	host, err := policy.LoadHostSettings(repo)
	if err == nil && p != nil {
		_, err = host.Driver.Sessions(p.Driver.MaxParallel)
	}
	if err == nil {
		return nil
	}
	d := kernel.Diagnostic{Severity: kernel.SeverityWarning, File: ".satelle/" + policy.HostFile, Location: "file", Message: err.Error(),
		Consequence: "satelle serve refuses to start on this machine until it is corrected",
		Suggestion:  `set [driver] update = "release" to let serve update itself from published releases, or remove the key`}
	var de kernel.Diagnostic
	if errors.As(err, &de) {
		d.Location, d.Message = de.Location, de.Message
	}
	if d.Location == "driver.max_parallel" {
		d.Suggestion = "set [driver] max_parallel to the policy's max_parallel or fewer (0 starts no session on this host), or remove the key"
	}
	return kernel.Diagnostics{d}
}

func memberDiagnostics(repo string, p *policy.Policy) kernel.Diagnostics {
	const file = ".satelle/members.local.toml"
	warn := func(loc, msg string) kernel.Diagnostic {
		return kernel.Diagnostic{Severity: kernel.SeverityWarning, File: file, Location: loc, Message: msg,
			Consequence: "worktrees for this member cannot be prepared on this machine",
			Suggestion:  "correct members.local.toml (machine-local; satelle member add will write it)"}
	}
	local, err := policy.LoadLocal(repo)
	if err != nil {
		d := warn("file", err.Error())
		var de kernel.Diagnostic
		if errors.As(err, &de) {
			d.Location, d.Message = de.Location, de.Message
		}
		return kernel.Diagnostics{d}
	}
	var out kernel.Diagnostics
	for _, name := range slices.Sorted(maps.Keys(local.Members)) {
		m, loc := local.Members[name], "members."+name
		if _, ok := p.Members[name]; !ok {
			out = append(out, warn(loc, fmt.Sprintf("member %q is not declared in satelle.toml", name)))
		}
		switch info, err := os.Stat(m.Checkout); {
		case m.Checkout == "":
			out = append(out, warn(loc+".checkout", "no checkout path"))
		case !filepath.IsAbs(m.Checkout):
			out = append(out, warn(loc+".checkout", fmt.Sprintf("checkout %q is not an absolute path", m.Checkout)))
		case err != nil:
			out = append(out, warn(loc+".checkout", fmt.Sprintf("checkout %s does not exist on this machine", m.Checkout)))
		case !info.IsDir():
			out = append(out, warn(loc+".checkout", fmt.Sprintf("checkout %s is not a directory", m.Checkout)))
		}
		if m.Worktrees != "" && !filepath.IsAbs(m.Worktrees) {
			out = append(out, warn(loc+".worktrees", fmt.Sprintf("worktrees %q is not an absolute path", m.Worktrees)))
		}
	}
	return out
}

func printPlan(p *policy.Policy) {
	for _, name := range slices.Sorted(maps.Keys(p.Workflows)) {
		f := p.Workflows[name]
		for _, station := range slices.Sorted(maps.Keys(f.Stations)) {
			s := f.Stations[station]
			mode := kernel.EffectiveMode(p.Mode, f.Mode, s.Mode)
			harness, permission := "driver", "n/a"
			if s.Agent != "" {
				a := p.Agents[s.Agent]
				harness, permission = a.Harness, permissionMode(a.Launch)
			} else if s.Task != "" {
				harness = "pool(" + strings.Join(p.Performers(s), ",") + ")"
			}
			var gates []string
			for _, key := range s.Gates {
				gates = append(gates, key+":"+string(kernel.EffectiveMode(mode, p.Gates[key].Mode)))
			}
			// An approval that needs a second reviewer when the weakening
			// check before it reports findings (SPEC 13), a constitution
			// file changed among them (SPEC 22.2 decision 5).
			second := ""
			if approvals := gate.SecondApprovals(p.Gates, f, station); len(approvals) > 0 {
				second = fmt.Sprintf(" second-approval=%q (when weakening reports findings, a gate removed, weakened or demoted, or a constitution file changed (%s): a second reviewer of another family than the author's)", approvals, gate.ConstitutionChanged)
			}
			fmt.Printf("%s/%s mode=%s harness=%s permission-mode=%s scope.write=%q scope.deny=%q commands=%q command=%q gates=%q%s\n",
				name, station, mode, harness, permission, s.Scope.Write, s.Scope.Deny, s.Commands, s.Command, gates, second)
		}
	}
}

// printMigrations previews what policy apply of p would do to the items
// in flight in the ledger: each migration its maps make, or the error
// that would refuse the apply. With no ledger there is nothing to move.
func printMigrations(repo string, s *factory.State, p *policy.Policy) error {
	if s == nil {
		fmt.Println("No ledger; item migrations not previewed.")
		return nil
	}
	moves, err := factory.PreviewMigrations(s, p.Process, p.Revision)
	if err != nil {
		return fmt.Errorf("policy apply would be refused: %w", err)
	}
	for _, m := range moves {
		fmt.Printf("would migrate %s %s/%s -> %s\n", m.Item, m.Workflow, m.From, m.To)
	}
	if len(moves) == 0 {
		fmt.Println("No item migrations: every item in flight stays on its station.")
	}
	if s.Policy != nil && s.Policy.Revision == p.Revision {
		return nil // the applied policy itself: apply would change nothing
	}
	return printReconciles(repo, s, p, moves)
}

// printReconciles previews the driver's post-apply reconciliation of the
// items at a judge or approval station whose presentation the candidate
// would leave under an earlier policy: each route-back (item, workflow,
// station, target, reason) and each re-presentation.
func printReconciles(repo string, s *factory.State, p *policy.Policy, moves []factory.Migration) error {
	prior := func(rev string) (factory.PolicyDefs, error) {
		if s.Policy != nil && rev == s.Policy.Revision {
			return s.Policy.Defs(), nil
		}
		if rev == "" {
			return factory.PolicyDefs{}, errors.New("the presentation names no policy revision")
		}
		old, err := policy.Load(repo, rev)
		if err != nil {
			return factory.PolicyDefs{}, err
		}
		return factory.DefsOf(rev, old.Process), nil
	}
	plan, err := factory.PreviewReconcile(s, factory.DefsOf(p.Revision, p.Process), moves, prior)
	if err != nil {
		return fmt.Errorf("post-apply reconciliation cannot be previewed: %w", err)
	}
	for _, r := range plan {
		if r.To != "" {
			fmt.Printf("would route back %s %s/%s -> %s: %s\n", r.Item, r.Workflow, r.Station, r.To, r.Reason)
		} else {
			fmt.Printf("would re-present %s %s/%s %s (presented under %s): %s\n", r.Item, r.Workflow, r.Station, short(r.Revision), short(r.Previous), r.Reason)
		}
	}
	if len(plan) == 0 {
		fmt.Println("No post-apply reconciliation: no item at a judge, approval or land station would hold a presentation under an earlier policy.")
	}
	return nil
}

func permissionMode(argv []string) string {
	for i, arg := range argv {
		if arg == "--permission-mode" && i+1 < len(argv) {
			return argv[i+1]
		}
		if value, ok := strings.CutPrefix(arg, "--permission-mode="); ok {
			return value
		}
	}
	return "default"
}

// validationChecks runs satelle validate's checks of the policy at rev (""
// for the working tree) and returns what they find as diagnostics (satelle
// factory doctor): the policy files' errors and the advisories the owner has
// not accepted, the hook promotion evidence in ledger, and the claude harness
// files' drift. p is nil when the policy has errors; err is set only when rev
// cannot be read at all. It writes nothing.
func validationChecks(repo, rev string, auth kernel.Authority, ledger *factory.State) (*policy.Policy, kernel.Diagnostics, error) {
	p, ds, _, err := validationChecksWith(repo, rev, auth, ledger, "", ledger)
	return p, ds, err
}

func validationChecksWith(repo, rev string, auth kernel.Authority, ledger *factory.State, runtime string, evidence *factory.State) (p *policy.Policy, ds kernel.Diagnostics, unavailable string, err error) {
	p, ds, err = policy.Validate(repo, rev, auth)
	var isAccepted func(string) bool
	if ledger != nil {
		isAccepted = ledger.IsAccepted
	}
	ds, _ = ds.Unaccepted(isAccepted)
	if err != nil {
		var d kernel.Diagnostic
		switch {
		case ds.HasErrors():
			return nil, ds, "", nil
		case errors.As(err, &d):
			return nil, append(ds, d), "", nil
		}
		return nil, ds, "", err
	}
	promotion, unavailable := hookPromotion(runtime, evidence, p.Process)
	ds = append(ds, promotion...)
	if err := validateHarness(repo, rev, p); err != nil {
		ds = append(ds, kernel.Diagnostic{Severity: kernel.SeverityError, File: hook.SettingsFile, Location: "file", Message: err.Error(),
			Consequence: "satelle validate and policy apply refuse this revision", Suggestion: harnessFix + " in a process story"})
	}
	return p, ds, unavailable, nil
}
