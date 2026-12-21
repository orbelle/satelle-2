package main

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/orbelle/satelle/v2/agentcheck"
	"github.com/orbelle/satelle/v2/hook"
	"github.com/orbelle/satelle/v2/internal/release"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/policy"
	"github.com/orbelle/satelle/v2/replica"
	"github.com/orbelle/satelle/v2/worktree"
)

// errAgentStopped marks a failure that a calling agent should stop on (exit 2
// from the CLI itself; never from a hook, which always exits 0).
var errAgentStopped = errors.New("agent stopped; report to the host")

// appliedRevision is the single seam to the applied policy (SPEC 9.2): the
// commit whose .satelle/ governs, "" for a blank install. It is the revision
// satelle policy apply recorded in the ledger, read from a validated snapshot
// (hash chain and state checked; read-only, never upgraded on disk). No local
// file can name it. hook, install and doctor all call it.
func appliedRevision(root string) (string, error) {
	s, err := replica.Snapshot(filepath.Join(root, ".satelle", "runtime"))
	if errors.Is(err, os.ErrNotExist) {
		return "", nil // no ledger here yet: nothing is applied
	}
	if err != nil {
		return "", err
	}
	if s.Policy == nil {
		return "", nil
	}
	return s.Policy.Revision, nil
}

// maxHookInput bounds stdin only against a runaway sender. Write and Edit
// payloads carry the whole file body, so it is far above any real edit; a
// payload cut off by it is still judged on the path recovered from its head.
const maxHookInput = 256 << 20

// hookCommand is `satelle hook HARNESS EVENT`, run by the repository shim with
// the harness's JSON on stdin. It never fails the harness (SPEC 9.3): a
// crash, a panic, unreadable input, a missing ledger or an unreadable policy
// leaves the action allowed and, where a runtime directory exists, a line the
// next hook run records as a hook.gap event. The only output is context JSON.
func hookCommand(args []string) (err error) {
	var runtime string
	event := ""
	defer func() {
		if r := recover(); r != nil {
			hook.AppendGap(runtime, event, fmt.Errorf("panic: %v", r))
		}
		err = nil
	}()
	if len(args) != 2 || args[0] != "claude" {
		fmt.Fprintln(os.Stderr, "satelle hook: usage: satelle hook claude EVENT (other harnesses arrive at stage 15)")
		return nil
	}
	event = args[1]
	start := os.Getenv("CLAUDE_PROJECT_DIR")
	if start == "" {
		start, _ = os.Getwd()
	}
	// A story worktree's pointer names its factory (SPEC 5: the factory is
	// found from the checkout); elsewhere the checkout's own .satelle/.
	var root, project, item, member string
	if p, top, ok := worktree.ReadPointer(start); ok {
		root, project, item = top, p.Project, p.Item
	} else if found, perr := findProject(start); perr == nil && found != "" {
		root, project = filepath.Dir(found), found
	} else if m, ok := memberCheckout(start); ok {
		root, project, member = m.top, m.project, m.name
	} else {
		return nil
	}
	control := filepath.Dir(project)
	runtime = filepath.Join(project, "runtime")
	stdin, rerr := io.ReadAll(io.LimitReader(os.Stdin, maxHookInput))
	if rerr != nil {
		hook.AppendGap(runtime, event, rerr)
		return nil
	}
	host, _ := os.Hostname()
	out, herr := hook.Handle(hook.Env{
		Root: root, Project: project, Control: control, Host: host,
		Applied: func() (string, error) { return appliedRevision(control) },
		// The mode is the applied policy's [hooks.claude] mode (SPEC 10.1),
		// read by the handler; nothing here can turn a failure into a refusal.
		Launch:       launchIdentity(),
		Probe:        os.Getenv(agentcheck.ProbeEnv),
		Principal:    os.Getenv(principalEnv),
		Member:       member,
		Item:         item,
		Orchestrator: orchestratorSession(),
		Getenv:       os.Getenv,
		Binary:       hookExecutable(),
		Version:      Version,
		Harness:      args[0],
	}, event, stdin)
	if herr != nil {
		hook.AppendGap(runtime, event, herr)
	}
	if len(out) > 0 {
		fmt.Printf("%s\n", out)
	}
	return nil
}

func hookExecutable() string {
	bin, err := os.Executable()
	if err != nil {
		return ""
	}
	if real, err := filepath.EvalSymlinks(bin); err == nil {
		return real
	}
	return bin
}

type checkoutOfMember struct{ top, project, name string }

func memberCheckout(start string) (checkoutOfMember, bool) {
	fp, top, ok := worktree.ReadFactoryPointer(start)
	if !ok {
		return checkoutOfMember{}, false
	}
	paths, err := policy.LoadMemberPaths(filepath.Dir(fp.Project))
	if err != nil {
		return checkoutOfMember{}, false
	}
	for name, m := range paths.Members {
		if m.Checkout != "" && sameDir(m.Checkout, top) {
			return checkoutOfMember{top: top, project: fp.Project, name: name}, true
		}
	}
	return checkoutOfMember{}, false
}

func harnessCommand(op string, args []string) error {
	return harnessCommandTo(os.Stdout, op, args)
}

func harnessCommandTo(w io.Writer, op string, args []string) error {
	fs := flag.NewFlagSet(op, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	list := fs.String("harness", "", "comma-separated harnesses (default: every harness the applied policy requires)")
	binary := fs.String("binary", "", "absolute path of the Satelle 2 binary the hooks run (machine-local, not tracked)")
	if err := fs.Parse(args); err != nil || fs.NArg() != 0 {
		return fmt.Errorf("usage: satelle %s [--harness NAME,...] [--binary PATH]", op)
	}
	var named []string
	for _, h := range strings.Split(*list, ",") {
		if h = strings.TrimSpace(h); h == "" {
			continue
		}
		if _, ok := kernel.LookupHarness(h); !ok {
			return fmt.Errorf("unknown harness %q; registered harnesses: %s", h, strings.Join(kernel.HarnessNames(), ", "))
		}
		if !slices.Contains(named, h) {
			named = append(named, h)
		}
	}
	cwd, err := os.Getwd()
	if err != nil {
		return err
	}
	project, err := findProject(cwd)
	if err != nil {
		return err
	}
	if project == "" {
		return errors.New("no .satelle project found; run satelle init first")
	}
	root := filepath.Dir(project)
	if op == "uninstall" {
		return uninstallHarnesses(w, root, named)
	}
	if *binary == "" {
		*binary = installPin()
	}
	if *binary != "" {
		if err := hook.CheckPin(*binary); err != nil {
			return fmt.Errorf("--binary: %w", err)
		}
	}
	pol, rev, err := harnessPolicy(root)
	if err != nil {
		return err
	}
	if pol == nil {
		if len(named) == 0 {
			return errors.New("no applied policy, so no harness is required yet: satelle install --harness claude registers the claude hooks of a blank install")
		}
		for _, h := range named {
			hh, _ := kernel.LookupHarness(h)
			if !hh.Built() {
				return fmt.Errorf("harness %s: this build cannot configure it yet; %s adds it", h, hh.Orchestrator.Pending)
			}
			if !hh.Hooks {
				return fmt.Errorf("harness %s: Satelle generates only its orchestrator rules, from an applied policy, and none is applied here: apply the factory's policy, then run satelle install --harness %s", h, h)
			}
		}
		return installClaude(w, root, *binary)
	}
	required := pol.RequiredHarnesses()
	for _, h := range named {
		if !slices.Contains(required, h) {
			return fmt.Errorf("harness %s is not required by this factory (required: %s); to add it, declare an agent with harness = %q in agents.toml, or set [orchestrator] harness = %q in satelle.toml, through a process item", h, orNoneList(required), h, h)
		}
	}
	if len(named) == 0 {
		named = required
	}
	if err := removeUnrequired(w, root, required); err != nil {
		return err
	}
	ctx := context.Background()
	for _, h := range named {
		hh, registered := kernel.LookupHarness(h)
		if !registered {
			fmt.Fprintf(w, "harness %s: not a registered harness (registered: %s); Satelle configures nothing for it\n", h, strings.Join(kernel.HarnessNames(), ", "))
			continue
		}
		if cli := agentcheck.CheckCLI(ctx, h, pol.HarnessProgram(h), nil); cli.Problem != "" {
			fmt.Fprintf(w, "%s; Satelle installs no CLI, so install it yourself or change agents.toml through a process item\n", cli.Line())
		}
		if !hh.Built() {
			fmt.Fprintf(w, "harness %s: required, but this build cannot configure it yet; %s adds it\n", h, hh.Orchestrator.Pending)
			continue
		}
		if !hh.Hooks {
			if err := installOrchestrator(w, root, pol, rev, h); err != nil {
				return err
			}
			continue
		}
		if err := installClaude(w, root, *binary); err != nil {
			return err
		}
	}
	return nil
}

func installOrchestrator(w io.Writer, root string, pol *policy.Policy, rev, harness string) error {
	if rev == worktreePolicy || pol.Revision == "" {
		fmt.Fprintf(w, "harness %s: Satelle generates its orchestrator rules only for an applied revision, in the control checkout; nothing written here\n", harness)
		return nil
	}
	path, err := hook.OrchestratorSettingsFor(root, pol, harness)
	if err != nil {
		return fmt.Errorf("harness %s: %w", harness, err)
	}
	fmt.Fprintf(w, "Orchestrator rules for %s: %s. Start the factory's orchestrator on %s with:\n  satelle orchestrate --harness %s\n(it runs %s in this checkout)\n", harness, path, harness, harness, orchestratorLine(harness, path))
	reportUnenforced(w, harness)
	return nil
}

func orchestratorLine(harness, path string) string {
	switch harness {
	case "agy":
		return "agy --settings " + path + " --mode auto --prompt-interactive CONTEXT"
	case "grok":
		return "grok --permission-mode auto with a --deny and an --allow for each rule in " + path + " and --rules with its rules text"
	}
	return harness
}

func reportUnenforced(w io.Writer, harness string) {
	h, _ := kernel.LookupHarness(harness)
	for _, e := range h.Unenforced() {
		fmt.Fprintf(w, "harness %s: unenforced until its pre-action hook exists: %s (never-list: %s)\n", harness, e.Gap, e.Prose)
	}
}

func reportOrchestratorHost(w io.Writer, root, harness, version string) {
	reportUnenforced(w, harness)
	for _, wide := range hook.WideningSettings(root, harness) {
		fmt.Fprintf(w, "harness %s: %s\n", harness, wide)
	}
	if harness == "grok" {
		home, _ := os.UserHomeDir()
		for _, line := range hook.GrokModeWarnings(root, home, version) {
			fmt.Fprintf(w, "harness grok: %s\n", line)
		}
	}
}

func regenerateOrchestrators(root, rev string, w io.Writer) {
	pol, err := policy.Load(root, rev)
	if err != nil {
		return
	}
	for _, name := range pol.RequiredHarnesses() {
		h, ok := kernel.LookupHarness(name)
		if !ok || !h.Built() || h.Hooks {
			continue
		}
		path, err := hook.OrchestratorSettingsFor(root, pol, name)
		if err != nil {
			fmt.Fprintf(w, "warning: the policy is applied, but the %s orchestrator rules were not written: %v; run satelle install --harness %s\n", name, err, name)
			continue
		}
		fmt.Fprintf(w, "wrote the %s orchestrator rules %s (start it with satelle orchestrate --harness %s)\n", name, path, name)
		reportUnenforced(w, name)
	}
}

func orNoneList(list []string) string {
	if len(list) == 0 {
		return "none"
	}
	return strings.Join(list, ", ")
}

func installClaude(w io.Writer, root, binary string) error {
	res, opts, rev, err := installHarness(root)
	if err != nil {
		return err
	}
	if binary != "" {
		if err := hook.Pin(root, binary); err != nil {
			return fmt.Errorf("--binary: %w", err)
		}
		fmt.Fprintf(w, "Pinned %s as the binary the hooks run (%s, machine-local and ignored by Git).\n", binary, hook.PinFile(root))
	}
	fmt.Fprintf(w, "Registered claude hooks in %s (manifest %s).\n", res.Settings, res.Manifest)
	fmt.Fprintln(w, containmentLine(root))
	reportBinary(w, hook.ResolveBinary(root))
	reportIgnored(w, root, res.Settings, res.Manifest)
	if opts.Policy == nil {
		fmt.Fprintln(w, "Blank install: no applied policy, so no permissions or auto-mode rules were generated.")
		return nil
	}
	if rev == worktreePolicy {
		fmt.Fprintln(w, "Generated permissions from this story worktree's policy: commit .claude/settings.json and .satelle/harness/claude.manifest with the policy change; satelle validate checks them, and policy apply writes neither in the control checkout.")
		return nil
	}
	fmt.Fprintf(w, "Generated permissions from policy revision %s. Auto-mode settings for sessions Satelle launches:\n  claude --settings %s\n", rev, res.AutoSettings)
	fmt.Fprintln(w, "A session started outside Satelle does not see the autoMode block (Claude reads it only from user, managed or --settings); Satelle edits no user-level settings.")
	reportOrchestrator(w, res.Orchestrator)
	return nil
}

func reportOrchestrator(w io.Writer, path string) {
	if path == "" {
		return
	}
	fmt.Fprintf(w, "Orchestrator settings: %s. Start the factory's orchestrator with:\n  satelle orchestrate\n(it runs claude --settings %s --permission-mode auto in this checkout)\n", path, path)
}

func configuredHarnesses(root string) ([]string, error) {
	installed, err := hook.Installed(root)
	if err != nil || !installed {
		return nil, err
	}
	return []string{"claude"}, nil
}

func removeUnrequired(w io.Writer, root string, required []string) error {
	configured, err := configuredHarnesses(root)
	if err != nil {
		return err
	}
	for _, h := range configured {
		if slices.Contains(required, h) {
			continue
		}
		if err := removeHarness(w, root, h, fmt.Sprintf("harness %s is no longer required (required: %s)", h, orNoneList(required))); err != nil {
			return err
		}
	}
	return nil
}

func removeHarness(w io.Writer, root, harness, why string) error {
	removed, err := hook.UninstallReport(installOptions(root))
	if err != nil {
		return fmt.Errorf("%s, but its configuration was not removed: %w", why, err)
	}
	fmt.Fprintf(w, "%s: removed Satelle's %s configuration, only the entries %s lists: %s; hand-written entries kept\n", why, harness, hook.ManifestFile, strings.Join(removed, "; "))
	return nil
}

func uninstallHarnesses(w io.Writer, root string, named []string) error {
	configured, err := configuredHarnesses(root)
	if err != nil {
		return err
	}
	if len(named) == 0 {
		named = configured
	}
	if len(named) == 0 {
		return errors.New("no Satelle configuration to remove (no .satelle/harness/claude.manifest)")
	}
	for _, h := range named {
		if hh, _ := kernel.LookupHarness(h); !hh.Built() || !hh.Hooks {
			fmt.Fprintf(w, "harness %s: Satelle writes no repository configuration for it in this build; nothing to remove\n", h)
			continue
		}
		if err := hook.Uninstall(installOptions(root)); err != nil {
			return err
		}
		fmt.Fprintln(w, "Removed Satelle's claude registration (only the entries its manifest lists).")
	}
	return nil
}

// installPin is the binary install pins when no --binary is given: a release
// build pins itself, so a Satelle 2 installed beside a 1.x satelle (as
// satelle-2, scripts/install.sh) is what the hooks run, never the satelle
// found on PATH. A dev build pins nothing and the shims resolve as before
// (pin, SATELLE_BIN, PATH).
func installPin() string {
	if Build != release.BuildRelease {
		return ""
	}
	self, err := os.Executable()
	if err != nil {
		return ""
	}
	if resolved, err := filepath.EvalSymlinks(self); err == nil {
		self = resolved
	}
	return self
}

// reportBinary says which binary the installed hooks will run, and warns when
// it is not Satelle 2 (the shim then does nothing and records a gap).
func reportBinary(w io.Writer, b hook.Binary) {
	switch {
	case b.Path == "":
		fmt.Fprintf(w, "warning: the hooks will find no satelle binary (%s); they record a gap and allow everything. Install Satelle 2 or pin one: satelle install --harness claude --binary PATH\n", b.Source)
	case !b.V2:
		fmt.Fprintf(w, "warning: the hooks would run %s (%s), which is not Satelle 2: the shim refuses to run it, records a gap and allows everything. Pin the right one: satelle install --harness claude --binary PATH\n", b.Path, cmp.Or(b.Version, "it printed no version"))
	default:
		fmt.Fprintf(w, "The hooks will run %s (%s, from %s).\n", b.Path, b.Version, b.Source)
	}
}

// reportIgnored warns about each file install wrote that Git ignores (in the
// repository's .gitignore or a user-level ignore), since it would never be
// committed or shared.
func reportIgnored(w io.Writer, root string, files ...string) {
	args := append([]string{"-C", root, "check-ignore", "-v", "--"}, files...)
	out, _ := exec.Command("git", args...).Output() // exit 1: none ignored; not a repository: nothing to say
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		src, path, ok := strings.Cut(line, "\t")
		if !ok {
			continue
		}
		fmt.Fprintf(w, "warning: %s is ignored by Git (%s), so it will not be committed or shared; un-ignore it (for .claude/, add \"!.claude/\" to the repository's .gitignore) if the repository should carry it\n", path, src)
	}
}

// generatedFiles are the exact files a regeneration writes.
func generatedFiles(root string) []string {
	return []string{filepath.Join(root, ".claude", "settings.json"), filepath.Join(root, ".satelle", "harness", "claude.manifest")}
}

// snapshotGenerated reads the generated files before a regeneration (nil: absent).
func snapshotGenerated(root string) map[string][]byte {
	out := map[string][]byte{}
	for _, f := range generatedFiles(root) {
		out[f], _ = os.ReadFile(f)
	}
	return out
}

// reportDirty names the generated files this regeneration changed (by content,
// not by what else Git sees), so the tree is not left silently dirty: tracked
// ones to commit, untracked ones to add if the repository should carry them,
// and those that already had uncommitted edits before.
func reportDirty(w io.Writer, root string, before map[string][]byte) {
	git := func(args ...string) (string, bool) {
		out, err := exec.Command("git", append([]string{"-C", root}, args...)...).Output()
		return string(out), err == nil
	}
	var commit, add []string
	for _, f := range generatedFiles(root) {
		now, _ := os.ReadFile(f)
		if bytes.Equal(before[f], now) {
			continue
		}
		rel, err := filepath.Rel(root, f)
		if err != nil {
			continue
		}
		rel = filepath.ToSlash(rel)
		if _, tracked := git("ls-files", "--error-unmatch", "--", rel); !tracked {
			add = append(add, rel)
			continue
		}
		note := rel
		if head, ok := git("show", "HEAD:"+rel); ok && head != string(before[f]) {
			note += " (it already had uncommitted edits before this regeneration)"
		}
		commit = append(commit, note)
	}
	if len(commit) > 0 {
		fmt.Fprintf(w, "the regeneration changed tracked files: %s; commit them with the next change (they are generated: never edit them by hand)\n", strings.Join(commit, ", "))
	}
	if len(add) > 0 {
		fmt.Fprintf(w, "the regeneration wrote files Git does not track: %s; add them if the repository should carry them\n", strings.Join(add, ", "))
	}
}

func installOptions(root string) hook.InstallOptions {
	home, _ := os.UserHomeDir()
	return hook.InstallOptions{Root: root, Home: home, Origin: gitOrigin(root)}
}

func harnessPolicy(root string) (*policy.Policy, string, error) {
	if _, top, ok := worktree.ReadPointer(root); ok && sameDir(top, root) {
		p, err := policy.Load(root, "")
		if err != nil {
			return nil, worktreePolicy, fmt.Errorf("this worktree's policy: %w", err)
		}
		return p, worktreePolicy, nil
	}
	rev, err := appliedRevision(root)
	if err != nil || rev == "" {
		return nil, rev, err
	}
	p, err := policy.Load(root, rev)
	if err != nil {
		return nil, rev, fmt.Errorf("applied policy %s: %w", rev, err)
	}
	return p, rev, nil
}

func installHarness(root string) (hook.InstallResult, hook.InstallOptions, string, error) {
	opts := installOptions(root)
	p, rev, err := harnessPolicy(root)
	if err != nil {
		return hook.InstallResult{}, opts, rev, err
	}
	opts.Policy = p
	res, err := hook.Install(opts)
	return res, opts, rev, err
}

// worktreePolicy stands for the revision when install generates from a story
// worktree's own (uncommitted) policy.
const worktreePolicy = "worktree"

func sameDir(a, b string) bool {
	pa, errA := filepath.EvalSymlinks(a)
	pb, errB := filepath.EvalSymlinks(b)
	return errA == nil && errB == nil && pa == pb
}

func regenerateHarness(root string, w io.Writer) {
	installed, err := hook.Installed(root)
	if err != nil {
		fmt.Fprintf(w, "warning: claude harness: %v; run satelle install to regenerate its rules\n", err)
		return
	}
	p, _, err := harnessPolicy(root)
	if err != nil {
		fmt.Fprintf(w, "warning: the policy is applied, but its harness configuration was not checked: %v; run satelle install\n", err)
		return
	}
	required := []string{}
	if p != nil {
		required = p.RequiredHarnesses()
	}
	before := snapshotGenerated(root)
	if installed && p != nil && !slices.Contains(required, "claude") {
		if err := removeUnrequired(w, root, required); err != nil {
			fmt.Fprintf(w, "warning: %v; run satelle install\n", err)
			return
		}
		reportDirty(w, root, before)
		return
	}
	if !installed {
		if slices.Contains(required, "claude") {
			fmt.Fprintln(w, "harness claude is required, but Satelle's claude configuration is not installed here; run satelle install")
		}
		return
	}
	res, _, rev, err := installHarness(root)
	if err != nil {
		fmt.Fprintf(w, "warning: the policy is applied, but the claude harness rules were not regenerated: %v; run satelle install\n", err)
		return
	}
	fmt.Fprintf(w, "regenerated the claude harness rules from %s\n", rev)
	if res.Orchestrator != "" {
		fmt.Fprintf(w, "wrote the orchestrator settings %s (start it with satelle orchestrate)\n", res.Orchestrator)
	}
	reportDirty(w, root, before)
}

func orchestratorSession() hook.OrchestratorSession {
	if os.Getenv(hook.RoleEnv) != hook.OrchestratorRole {
		return hook.OrchestratorSession{}
	}
	return hook.OrchestratorSession{Harness: "claude", Revision: os.Getenv(hook.OrchestratorRevisionEnv)}
}

// launchIdentity is the item and epoch satelle open launched this process
// tree for (SATELLE_ITEM, SATELLE_EPOCH); zero outside a launched session.
func launchIdentity() hook.Launch {
	item := os.Getenv("SATELLE_ITEM")
	if item == "" {
		return hook.Launch{}
	}
	epoch, _ := strconv.ParseUint(os.Getenv("SATELLE_EPOCH"), 10, 64)
	return hook.Launch{Item: item, Epoch: epoch}
}

func containmentLine(root string) string {
	c, err := hook.FactoryContainment(root)
	if err != nil {
		return "Containment: the factory boundary is unreadable: " + err.Error()
	}
	return c.Line()
}
