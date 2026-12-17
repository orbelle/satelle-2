package main

import (
	"bytes"
	"cmp"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/orbelle/satelle/v2/agentcheck"
	"github.com/orbelle/satelle/v2/hook"
	"github.com/orbelle/satelle/v2/internal/release"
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
		Launch:     launchIdentity(),
		Probe:      os.Getenv(agentcheck.ProbeEnv),
		Principal:  os.Getenv(principalEnv),
		Member:     member,
		Item:       item,
		Update:     func() string { return updateNotice(true) },
		HostChecks: func() []string { return startupLines(startupChecks(control, runtime)) },
	}, event, stdin)
	if herr != nil {
		hook.AppendGap(runtime, event, herr)
	}
	if len(out) > 0 {
		fmt.Printf("%s\n", out)
	}
	return nil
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

// harnessCommand is `satelle install|uninstall --harness LIST`. It writes only
// repository files (SPEC 9.1).
func harnessCommand(op string, args []string) error {
	fs := flag.NewFlagSet(op, flag.ContinueOnError)
	list := fs.String("harness", "", "comma-separated harnesses (claude)")
	binary := fs.String("binary", "", "absolute path of the Satelle 2 binary the hooks run (machine-local, not tracked)")
	if err := fs.Parse(args); err != nil || fs.NArg() != 0 || *list == "" {
		return fmt.Errorf("usage: satelle %s --harness claude", op)
	}
	for _, h := range strings.Split(*list, ",") {
		switch strings.TrimSpace(h) {
		case "claude":
		case "grok", "pi", "cursor":
			return fmt.Errorf("harness %q is not built yet (stage 15); only claude is supported", h)
		default:
			return fmt.Errorf("unknown harness %q", h)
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
		if err := hook.Uninstall(installOptions(root)); err != nil {
			return err
		}
		fmt.Println("Removed Satelle's claude registration (only the entries its manifest lists).")
		return nil
	}
	if *binary == "" {
		*binary = installPin()
	}
	if *binary != "" {
		if err := hook.CheckPin(*binary); err != nil {
			return fmt.Errorf("--binary: %w", err)
		}
	}
	res, opts, rev, err := installHarness(root)
	if err != nil {
		return err
	}
	if *binary != "" { // only an install that succeeded replaces the pin
		if err := hook.Pin(root, *binary); err != nil {
			return fmt.Errorf("--binary: %w", err)
		}
		fmt.Printf("Pinned %s as the binary the hooks run (%s, machine-local and ignored by Git).\n", *binary, hook.PinFile(root))
	}
	fmt.Printf("Registered claude hooks in %s (manifest %s).\n", res.Settings, res.Manifest)
	reportBinary(os.Stdout, hook.ResolveBinary(root))
	reportIgnored(os.Stdout, root, res.Settings, res.Manifest)
	if opts.Policy == nil {
		fmt.Println("Blank install: no applied policy, so no permissions or auto-mode rules were generated.")
		return nil
	}
	if rev == worktreePolicy {
		fmt.Println("Generated permissions from this story worktree's policy: commit .claude/settings.json and .satelle/harness/claude.manifest with the policy change; satelle validate checks them, and policy apply writes neither in the control checkout.")
		return nil
	}
	fmt.Printf("Generated permissions from policy revision %s. Auto-mode settings for sessions Satelle launches:\n  claude --settings %s\n", rev, res.AutoSettings)
	fmt.Println("A session started outside Satelle does not see the autoMode block (Claude reads it only from user, managed or --settings); Satelle edits no user-level settings.")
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

// installHarness registers the claude hooks and generates their rules from the
// applied revision (none for a blank install). In a story worktree it
// generates them from the worktree's own policy instead (rev "worktree"): the
// process story that changes the policy commits the files with it, and
// satelle validate holds them to it.
func installHarness(root string) (hook.InstallResult, hook.InstallOptions, string, error) {
	opts := installOptions(root)
	if _, top, ok := worktree.ReadPointer(root); ok && sameDir(top, root) {
		p, err := policy.Load(root, "")
		if err != nil {
			return hook.InstallResult{}, opts, worktreePolicy, fmt.Errorf("this worktree's policy: %w", err)
		}
		opts.Policy = p
		res, err := hook.Install(opts)
		return res, opts, worktreePolicy, err
	}
	rev, err := appliedRevision(root)
	if err != nil {
		return hook.InstallResult{}, opts, "", err
	}
	if rev != "" {
		if opts.Policy, err = policy.Load(root, rev); err != nil {
			return hook.InstallResult{}, opts, rev, fmt.Errorf("applied policy %s: %w", rev, err)
		}
	}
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

// regenerateHarness runs after a successful policy apply: where the claude
// harness is already installed, its rules are regenerated from the newly
// applied revision. It never fails the apply; a problem is reported with the
// command that retries it.
func regenerateHarness(root string, w io.Writer) {
	installed, err := hook.Installed(root)
	if err != nil {
		fmt.Fprintf(w, "warning: claude harness: %v; run satelle install --harness claude to regenerate its rules\n", err)
		return
	}
	if !installed {
		return
	}
	before := snapshotGenerated(root)
	if _, _, rev, err := installHarness(root); err != nil {
		fmt.Fprintf(w, "warning: the policy is applied, but the claude harness rules were not regenerated: %v; run satelle install --harness claude\n", err)
	} else {
		fmt.Fprintf(w, "regenerated the claude harness rules from %s\n", rev)
		reportDirty(w, root, before)
	}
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
