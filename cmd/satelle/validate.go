package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/policy"
	"github.com/orbelle/satelle/v2/replica"
)

func validateCommand(args []string) error {
	flags := flag.NewFlagSet("validate", flag.ContinueOnError)
	rev := flags.String("rev", "", "Git commit or ref (default: working tree)")
	plan := flags.Bool("plan", false, "show each station's scope, commands, permissions and gates")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 0 {
		return errors.New("usage: satelle validate [--rev REV] [--plan]")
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
	p, ds, err := policy.Validate(repo, *rev, auth)
	shown, accepted := printAdvisories(ds.Warnings(), ledgerState)
	if err != nil {
		var d kernel.Diagnostic
		if ds.HasErrors() || errors.As(err, &d) {
			return fmt.Errorf("%w: %w", errAgentStopped, err)
		}
		return err
	}
	for _, d := range localDiagnostics(repo, p) {
		fmt.Println(d)
	}
	if *plan {
		printPlan(p)
		load := func(rev string) (factory.PolicyView, error) {
			was, err := policy.Load(repo, rev)
			if err != nil {
				return factory.PolicyView{}, err
			}
			return factory.ProcessView(rev, was.Process), nil
		}
		if err := printMigrations(os.Stdout, ledgerState, p, load); err != nil {
			return fmt.Errorf("%w: %w", errAgentStopped, err)
		}
	}
	if auth == nil && len(p.Workflows) != 0 {
		fmt.Println("No local hub grants available; principal roles not checked.")
	}
	fmt.Printf("valid: %d workflows, %d advisories%s\n", len(p.Workflows), shown, acceptedNote(accepted))
	return nil
}

// localDiagnostics checks this machine's members.local.toml against the
// policy: every entry names a declared member and an existing checkout
// directory. They are machine facts, not policy: reported, never counted.
func localDiagnostics(repo string, p *policy.Policy) kernel.Diagnostics {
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
			fmt.Printf("%s/%s mode=%s harness=%s permission-mode=%s scope.write=%q scope.deny=%q commands=%q command=%q gates=%q\n",
				name, station, mode, harness, permission, s.Scope.Write, s.Scope.Deny, s.Commands, s.Command, gates)
		}
	}
}

// printMigrations previews what policy apply of p would do to the items
// in flight in the ledger: each migration its maps make, or the error
// that would refuse the apply, and then each reconciliation the driver
// would make after it (factory.PreviewReconciles): a story at a judge
// station whose presentation would predate the applied policy returns to
// the earliest station p inserted or changed, or is presented again. load
// reads the policy an already stale presentation was made under. With no
// ledger there is nothing to move.
func printMigrations(w io.Writer, s *factory.State, p *policy.Policy, load func(string) (factory.PolicyView, error)) error {
	if s == nil {
		fmt.Fprintln(w, "No ledger; item migrations not previewed.")
		return nil
	}
	moves, err := factory.PreviewMigrations(s, p.Process, p.Revision)
	if err != nil {
		return fmt.Errorf("policy apply would be refused: %w", err)
	}
	for _, m := range moves {
		fmt.Fprintf(w, "would migrate %s %s/%s -> %s\n", m.Item, m.Workflow, m.From, m.To)
	}
	if len(moves) == 0 {
		fmt.Fprintln(w, "No item migrations: every item in flight stays on its station.")
	}
	reconciles := factory.PreviewReconciles(s, p.Process, p.Revision, load)
	for _, r := range reconciles {
		if r.To != "" {
			fmt.Fprintf(w, "would return %s %s/%s -> %s after apply: %s\n", r.Item, r.Workflow, r.Station, r.To, r.Why)
			continue
		}
		fmt.Fprintf(w, "would present %s again at %s/%s after apply: %s\n", r.Item, r.Workflow, r.Station, r.Why)
	}
	if len(reconciles) == 0 {
		fmt.Fprintln(w, "No post-apply reconciliations: no item at a judge station holds a presentation the apply would make stale.")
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
