package main

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"

	"github.com/orbelle/satelle/v2/driver"
	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/help"
	"github.com/orbelle/satelle/v2/hook"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/policy"
	"github.com/orbelle/satelle/v2/replica"
)

// errRefused marks a refusal: the command was understood and Satelle said
// no (exit 2, SPEC 18).
var errRefused = errors.New("refused")

func refused(err error) error { return fmt.Errorf("%w: %w", errRefused, err) }

// globals are the global flags the kernel commands read.
type globals struct{ dir, actor string }

// kernelCommand runs the schema 3 commands: help, policy, principal and
// story. It reports false for any other command, which main handles.
func kernelCommand(ctx context.Context, op string, args []string, g globals) (bool, error) {
	run := map[string]func([]string, globals) error{
		"judge":    func(args []string, g globals) error { return judgeCommand(ctx, args, g) },
		"classify": classifyCommand,
		"doctor":   doctorCommand,
		"help":     helpCommand, "version": versionCommand, "advisory": advisoryCommand, "policy": policyCommand, "principal": principalCommand,
		"story":  func(args []string, g globals) error { return storyCommand(ctx, args, g) },
		"member": memberCommand, "open": openCommand, "commit": commitCommand, "push": pushCommand, "done": doneCommand, "attach": attachCommand,
		"serve": func(args []string, g globals) error { return serveCommand(ctx, args, g) },
		"ask":   askCommand, "answer": answerCommand, "fault": faultCommand,
		"park":      func(args []string, g globals) error { return parkCommand("park", args, g) },
		"unpark":    func(args []string, g globals) error { return parkCommand("unpark", args, g) },
		"return":    returnCommand,
		"candidate": trainCandidateCommand,
		"request":   requestCommand,
		"resume":    resumeCommand,
		"land":      func(args []string, g globals) error { return landCommand(ctx, args, g) },
		"show":      showCommand, "constitution": constitutionCommand, "context": contextCommand, "lease": leaseCommand,
		"factory": func(args []string, g globals) error { return factoryCommand(ctx, args, g) },
		"service": serviceCommand, "update": updateCommand,
		"migrate":    migrateCommand,
		"ledger":     ledgerCommand,
		"flow":       flowCommand,
		"priority":   priorityCommand,
		"breakglass": breakGlassCommand,
	}[op]
	if run == nil {
		return false, nil
	}
	var stray []string
	flag.Visit(func(f *flag.Flag) {
		if f.Name != "dir" && f.Name != "actor" && f.Name != "root" {
			stray = append(stray, "-"+f.Name)
		}
	})
	if len(stray) != 0 {
		return true, fmt.Errorf("%s does not take %s (global flags for it: -dir, -actor, -root)", op, strings.Join(stray, ", "))
	}
	return true, run(args, g)
}

var Version = "2.0.0-dev"

// Commit is the Git commit the binary was built from, stamped at build time
// (-ldflags -X main.Commit=...); unstamped, the Go build's vcs.revision
// stands in (a go build inside the repository records it).
var Commit = ""

// Build says what kind of build this binary is: "release" when the release
// workflow built it (go run ./cmd/dist -release stamps -X main.Build=release),
// "dev" for make build, go build and go run. A release binary is an installed
// file: satelle install --harness pins it (installPin).
var Build = "dev"

// buildInfo is the build this binary runs: its version and commit.
func buildInfo() driver.Build {
	b := driver.Build{Version: Version, Commit: Commit, Kind: Build}
	if info, ok := debug.ReadBuildInfo(); ok {
		for _, s := range info.Settings {
			switch s.Key {
			case "vcs.revision":
				if b.Commit == "" {
					b.Commit = s.Value
				}
			case "vcs.modified":
				b.Modified = b.Modified || s.Value == "true" && Commit == ""
			}
		}
	}
	return b
}

func versionCommand(args []string, _ globals) error {
	selfTest := len(args) == 1 && (args[0] == "--self-test" || args[0] == "-self-test")
	if len(args) != 0 && !selfTest {
		return errors.New("usage: satelle version [--self-test]")
	}
	fmt.Println(versionLine())
	if selfTest {
		return runSelfTest(os.Stdout)
	}
	return nil
}

func versionLine() string {
	line := fmt.Sprintf("satelle %s (schema 3)", Version)
	if b := buildInfo(); b.Commit != "" {
		line += " commit " + b.Commit
		if b.Modified {
			line += " (modified)"
		}
	}
	return line + " " + Build
}

func usage(w io.Writer) {
	fmt.Fprint(w, help.Overview())
	fmt.Fprintln(w, "\nAll global flags (most serve the v2.1 commands):")
	flag.CommandLine.SetOutput(w)
	flag.PrintDefaults()
}

func helpCommand(args []string, _ globals) error {
	// --json may come before or after the topic (appendix L: help [TOPIC] [--json]).
	asJSON, topics := new(bool), []string{}
	for _, arg := range args {
		switch {
		case arg == "--json" || arg == "-json":
			*asJSON = true
		case strings.HasPrefix(arg, "-"):
			return errors.New("usage: satelle help [TOPIC] [--json]")
		default:
			topics = append(topics, arg)
		}
	}
	if len(topics) > 1 {
		return errors.New("usage: satelle help [TOPIC] [--json]")
	}
	if len(topics) == 0 {
		if *asJSON {
			return printJSON(help.Topics())
		}
		fmt.Print(help.Overview())
		return nil
	}
	topic, ok := help.Lookup(topics[0])
	if !ok {
		return fmt.Errorf("no help topic %q; topics: %s", topics[0], strings.Join(help.Order, ", "))
	}
	if *asJSON {
		return printJSON(topic)
	}
	fmt.Print(topic.Body)
	return nil
}

// ledgerPaths resolves the ledger directory and the project (.satelle)
// directory. With -dir, a satelle.toml beside the ledger directory makes
// that its project, so -dir does not skip the project's checks.
func ledgerPaths(dir string) (string, string, error) {
	if dir == "" {
		state, _, err := projectPaths("story")
		if err != nil {
			return "", "", err
		}
		return state, filepath.Dir(state), nil
	}
	parent := filepath.Dir(filepath.Clean(dir))
	if _, err := os.Stat(filepath.Join(parent, "satelle.toml")); err == nil {
		return dir, parent, nil
	}
	return dir, "", nil
}

func openStore(dir string) (*replica.Store, error) {
	f, err := replica.Open(dir)
	if err != nil {
		return nil, err
	}
	f.Origin = localOrigin()
	if f.Local == nil {
		if _, ok := f.Age(); !ok {
			return nil, refused(replica.ErrQuarantined)
		}
		if p := orchestratorTokenPrincipal(); p != "" {
			f.ActAs(p)
		}
	}
	return f, nil
}

func orchestratorTokenPrincipal() string {
	if os.Getenv("SATELLE_EPOCH") != "" || os.Getenv(hook.TokenFileEnv) == "" || os.Getenv(hook.RoleEnv) != hook.OrchestratorRole {
		return ""
	}
	return os.Getenv(principalEnv)
}

func openLedger(dir, actor string) (*replica.Store, string, error) {
	f, err := openStore(dir)
	if err != nil {
		return nil, "", err
	}
	if f.Local == nil {
		if actor != "" && actor != f.Principal {
			if os.Getenv("SATELLE_ITEM") == "" || os.Getenv("SATELLE_TOKEN_FILE") == "" {
				return nil, "", refused(errors.New("actor does not match hub token"))
			}
			f.ActAs(actor)
		}
		return f, f.Principal, nil
	}
	if actor == "" {
		if actor, err = principalForOSUser(f); err != nil {
			return nil, "", err
		}
	}
	return f, actor, nil
}

func storyUsage() error {
	format, _ := help.Lookup("stories")
	fmt.Fprint(os.Stderr, format.Body)
	return errors.New("usage: satelle story new FILE|- [--superseding ID] [--follow-up-of ID] [--park] | satelle story revise FILE --why REASON | satelle story template [KIND] [--member M] | satelle story list [--state S] [--station S] [--member M] [--kind K] [--tag T]... [--category C] [--raised-by P] [--mine] [--q TEXT] [--id PREFIX] [--sort activity|id|raised] [--limit N] [--cursor C] [--all] [--json] | satelle story tag ITEM [--add TAG...] [--rm TAG...] | satelle story confirm ITEM | satelle story archive [--dry-run] [--raised] [ID...] | satelle story export ID [--out FILE] | satelle story import-1x FILE --member M [--dry-run] [--allow-unverified] | satelle story done ID --revision SHA | satelle story close ID --landed REV --why REASON | satelle story cancel ID --why REASON [--superseded-by OTHER | --landed-at COMMIT] | satelle story stale keep|archive --why REASON ID...")
}

// storyNewArgs reads story new's FILE|- and an optional --superseding ID
// (or --superseding=ID), in either order.
func storyNewArgs(args []string) (file, superseding string, ok bool) {
	seen := false
	for i := 0; i < len(args); i++ {
		switch a := args[i]; {
		case (a == "--superseding" || a == "-superseding") && i+1 < len(args) && !seen:
			i++
			superseding, seen = args[i], true
		case strings.HasPrefix(a, "--superseding=") && !seen:
			superseding, seen = strings.TrimPrefix(a, "--superseding="), true
		case (a == "-" || !strings.HasPrefix(a, "-")) && file == "":
			file = a
		default:
			return "", "", false
		}
	}
	if seen && strings.TrimSpace(superseding) == "" {
		return "", "", false
	}
	return file, strings.TrimSpace(superseding), file != ""
}

func storyCommand(ctx context.Context, args []string, g globals) error {
	if len(args) == 0 {
		return storyUsage()
	}
	switch args[0] {
	case "template":
		return storyTemplate(args[1:], g)
	case "list":
		return storyList(args[1:], g)
	case "tag":
		return storyTag(args[1:], g)
	case "confirm":
		return storyConfirm(ctx, args[1:], g)
	case "archive":
		return storyArchive(args[1:], g)
	case "export":
		return storyExport(args[1:], g)
	case "import-1x":
		return storyImport1x(args[1:], g)
	case "close":
		return storyClose(args[1:], g)
	case "cancel":
		return storyCancel(args[1:], g)
	case "stale":
		return storyStale(args[1:], g)
	case "new":
		rest, park := cutParkFlag(args[1:])
		rest, followUpOf, ok := cutFollowUpFlag(rest)
		if !ok {
			return storyUsage()
		}
		file, superseding, ok := storyNewArgs(rest)
		if !ok {
			return storyUsage()
		}
		dir, project, err := ledgerPaths(g.dir)
		if err != nil {
			return err
		}
		return storySubmit(ctx, dir, project, g.actor, file, superseding, followUpOf, park)
	case "revise":
		if os.Getenv("SATELLE_ITEM") != "" {
			return refused(errors.New("story revise is a person's act; SATELLE_ITEM is set, so this is not a person with role intake or operator"))
		}
		file, why, err := storyReviseArgs(args[1:])
		if err != nil {
			return err
		}
		dir, project, err := ledgerPaths(g.dir)
		if err != nil {
			return err
		}
		return storyRevise(ctx, dir, project, g.actor, file, why)
	case "done":
		flags := flag.NewFlagSet("story done", flag.ContinueOnError)
		revision := flags.String("revision", "", "the landed commit")
		if len(args) < 2 || flags.Parse(args[2:]) != nil || flags.NArg() != 0 || *revision == "" {
			return errors.New("usage: satelle story done ID --revision SHA (the owner, for a bootstrap story whose work landed)")
		}
		dir, project, err := ledgerPaths(g.dir)
		if err != nil {
			return err
		}
		f, actor, err := guardedLedger(dir, g.actor)
		if err != nil {
			return err
		}
		it, err := f.RecordDone(actor, args[1], *revision)
		if err != nil {
			return refused(err)
		}
		fmt.Printf("%s done at %s (recorded by %s)\n", args[1], *revision, actor)
		if err := storyDoneWriteBack(it, project, *revision); err != nil {
			fmt.Printf("warning: the ledger holds the story as done, but its file was not updated: %v; set state = \"done\" and revision = %q in its front matter by hand\n", err, *revision)
		}
		return nil
	}
	return storyUsage()
}

func policyCommand(args []string, g globals) error {
	const policyUsage = "usage: satelle policy apply REV [--branch BRANCH] [--when-clear] | satelle policy apply --cancel [--why REASON] (REV: a commit or branch of this repository at the tip of the control branch; --branch names the control branch at the first apply, default main; --when-clear records the apply to happen at the first moment no story waits on its gates, pausing new gate runs until then)"
	if len(args) < 2 || args[0] != "apply" {
		return errors.New(policyUsage)
	}
	var rev, branch, why string
	var whenClear, cancel bool
	for i := 1; i < len(args); i++ {
		switch a := args[i]; {
		case (a == "--branch" || a == "-branch") && i+1 < len(args) && branch == "":
			i++
			branch = args[i]
			if branch == "" {
				return errors.New(policyUsage)
			}
		case (a == "--why" || a == "-why") && i+1 < len(args) && why == "":
			i++
			why = args[i]
		case a == "--when-clear" || a == "-when-clear":
			whenClear = true
		case a == "--cancel" || a == "-cancel":
			cancel = true
		case !strings.HasPrefix(a, "-") && rev == "":
			rev = a
		default:
			return errors.New(policyUsage)
		}
	}
	if cancel {
		if rev != "" || branch != "" || whenClear {
			return errors.New(policyUsage)
		}
		return cancelPendingApply(g, why)
	}
	if rev == "" || why != "" {
		return errors.New(policyUsage)
	}
	via := os.Getenv("SATELLE_ITEM")
	dir, project, err := ledgerPaths(g.dir)
	if err != nil {
		return err
	}
	if project == "" {
		return errors.New("policy apply needs the control repository: run it inside the repository whose .satelle/ holds satelle.toml")
	}
	repo := filepath.Dir(project)
	f, actor, err := guardedLedger(dir, g.actor)
	if err != nil {
		return err
	}
	var ds kernel.Diagnostics
	var loadErr error
	var harnessCommitted bool
	source := appliedSource(repo, rev, func(d kernel.Diagnostics, e error) { ds, loadErr = d, e }, &harnessCommitted)
	var rep factory.ApplyReport
	if via != "" {
		var epoch uint64
		if raw := os.Getenv("SATELLE_EPOCH"); raw != "" {
			var nerr error
			epoch, nerr = strconv.ParseUint(raw, 10, 64)
			if nerr != nil || epoch == 0 {
				return refused(errors.New("policy apply under SATELLE_ITEM needs SATELLE_EPOCH matching a live lease on that item"))
			}
		}
		rep, err = f.ApplyPolicyWhen(actor, factory.ApplyRequest{Via: via, Epoch: epoch, Branch: branch, WhenClear: whenClear}, source)
	} else {
		rep, err = f.ApplyPolicyWhen(actor, factory.ApplyRequest{Branch: branch, WhenClear: whenClear}, source)
	}
	after, _ := f.Snapshot() // the owner's accepted advisories, if any
	shown, accepted := printAdvisories(ds, after)
	switch {
	case errors.Is(err, factory.ErrPolicyUnchanged):
		fmt.Printf("policy %s is already applied; nothing changed\n", rep.Revision)
		return nil
	case err != nil && loadErr != nil && len(ds) == 0 && !errors.As(loadErr, new(kernel.Diagnostic)):
		return err // the revision could not be read
	case err != nil:
		return refused(err)
	}
	if p := rep.Pending; p != nil {
		waits := "nothing waits for its gates any more, so the driver applies it at its next sweep"
		if len(p.Waits) != 0 {
			waits = strings.Join(p.Waits, ", ") + " waits for its gates; presentations made after it pause their gate runs, and the driver applies it at the first sweep none waits"
		}
		fmt.Printf("policy apply of %s is pending (recorded by %s%s): %s. Nothing is applied yet; satelle status shows it, and satelle policy apply --cancel withdraws it\n",
			p.Revision, p.By, viaNote(p.Via), waits)
		return nil
	}
	previous := rep.Previous
	if previous == "" {
		previous = "none"
	}
	if rep.Via != "" {
		fmt.Printf("applied policy %s (previous: %s) from control branch %s by %s via %s\n", rep.Revision, previous, rep.Branch, actor, rep.Via)
	} else {
		fmt.Printf("applied policy %s (previous: %s) from control branch %s by %s\n", rep.Revision, previous, rep.Branch, actor)
	}
	for _, m := range rep.Migrated {
		fmt.Printf("migrated %s %s/%s -> %s\n", m.Item, m.Workflow, m.From, m.To)
	}
	for _, p := range rep.Placed {
		fmt.Printf("placed %s at %s/%s\n", p.Item, p.Workflow, p.Station)
	}
	for _, u := range rep.Unplaced {
		fmt.Printf("unplaced %s: %s\n", u.Item, u.Reason)
	}
	fmt.Printf("%d advisories%s\n", shown, acceptedNote(accepted))
	harnessApplied(repo, rep.Revision, harnessCommitted, os.Stdout)
	return nil
}

func harnessApplied(repo, rev string, committed bool, w io.Writer) {
	switch {
	case committed:
		afterApplyHarness(repo, rev, w)
	case !staleHarness(repo, rev, w):
		regenerateHarness(repo, w)
	}
}

func viaNote(via string) string {
	if via == "" {
		return ""
	}
	return " via " + via
}

func cancelPendingApply(g globals, why string) error {
	dir, _, err := ledgerPaths(g.dir)
	if err != nil {
		return err
	}
	f, actor, err := guardedLedger(dir, g.actor)
	if err != nil {
		return err
	}
	p, err := f.CancelPendingApply(actor, why)
	if err != nil {
		return refused(err)
	}
	fmt.Printf("cancelled the pending policy apply of %s%s (recorded by %s); gate runs resume\n", p.Revision, viaNote(p.Via), p.By)
	return nil
}

func principalCommand(args []string, g globals) error {
	const use = "usage: satelle principal add NAME --kind person|agent --roles R,... [--os-user U]"
	if len(args) < 2 || args[0] != "add" || strings.HasPrefix(args[1], "-") {
		return errors.New(use)
	}
	flags := flag.NewFlagSet("principal add", flag.ContinueOnError)
	kind := flags.String("kind", "", "person or agent")
	roles := flags.String("roles", "", "comma-separated roles")
	osUser := flags.String("os-user", "", "OS user mapped to a person (attribution, SPEC 15.4)")
	if err := flags.Parse(args[2:]); err != nil || flags.NArg() != 0 || (*kind != "person" && *kind != "agent") {
		return errors.New(use)
	}
	p := kernel.Principal{Person: *kind == "person", OSUser: *osUser}
	for role := range strings.SplitSeq(*roles, ",") {
		if role = strings.TrimSpace(role); role != "" && !slices.Contains(p.Roles, role) {
			p.Roles = append(p.Roles, role)
		}
	}
	dir, _, err := ledgerPaths(g.dir)
	if err != nil {
		return err
	}
	f, actor, err := guardedLedger(dir, g.actor)
	if err != nil {
		return err
	}
	if os.Getenv("SATELLE_ITEM") != "" {
		return refused(errors.New("granting principals requires a person outside an item lease"))
	}
	if err := f.AddPrincipal(actor, args[1], p); err != nil {
		return refused(err)
	}
	out, _ := json.Marshal(p)
	fmt.Printf("principal %s: %s (granted by %s)\n", args[1], out, actor)
	return nil
}

// A local apply or joined client checks its own Git tip before applying.
// The generated claude harness files committed at the resolved commit must be
// what its policy generates (applyHarness), checked on that one commit inside
// the source, so the ledger is unchanged on refusal; harnessCommitted, when
// not nil, reports whether that commit carries them.
func appliedSource(repo, rev string, report func(kernel.Diagnostics, error), harnessCommitted *bool) factory.PolicySource {
	return func(auth kernel.Authority, control string) (kernel.Process, string, error) {
		p, d, err := policy.Validate(repo, rev, auth)
		if report != nil {
			report(d, err)
		}
		if err != nil {
			return kernel.Process{}, "", err
		}
		// The control branch comes from the ledger (or the owner at the first
		// apply), never from the candidate: until landing is automated, only
		// its merged tip may apply, and the candidate must keep it.
		if declared := cmp.Or(p.Members["self"].Main, factory.DefaultBranch); declared != control {
			return kernel.Process{}, "", fmt.Errorf("%s declares members.self.main = %q, but the control branch is %q; the control branch is set at the first apply (--branch) and a candidate cannot move it", rev, declared, control)
		}
		tips := policy.MainTips(repo, control)
		if !slices.Contains(tips, p.Revision) {
			return kernel.Process{}, "", fmt.Errorf("%s resolves to %s, which is not the tip of %s (%s); merge it into %s first: until landing is automated, only the merged %s tip is applied (SPEC 20)",
				rev, p.Revision, control, strings.Join(tips, " or "), control, control)
		}
		committed, err := applyHarness(repo, p)
		if err != nil {
			return kernel.Process{}, "", err
		}
		if harnessCommitted != nil {
			*harnessCommitted = committed
		}
		return p.Process, p.Revision, nil
	}
}
