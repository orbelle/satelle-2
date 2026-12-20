package main

import (
	"cmp"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/driver"
	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/frame"
	"github.com/orbelle/satelle/v2/gitx"
	"github.com/orbelle/satelle/v2/hook"
	"github.com/orbelle/satelle/v2/hub"
	"github.com/orbelle/satelle/v2/internal/hostfs"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/policy"
	"github.com/orbelle/satelle/v2/replica"
)

const factoryUsage = "usage: satelle factory doctor [--agents] [--json] [--root DIR] | satelle factory setup [--no-clone] [--root DIR] (run in the factory's control checkout; ROOT, where members are cloned, defaults to the control checkout's parent directory)"

// Check statuses.
const (
	statusPass = "pass"
	statusWarn = "warn"
	statusFail = "fail"
)

// hostCheck is one line of the doctor's report.
type hostCheck struct {
	Check   string `json:"check"`
	Subject string `json:"subject"`
	Status  string `json:"status"`
	Detail  string `json:"detail"`
	Fix     string `json:"fix"`
}

// doctorReport is satelle factory doctor --json.
type doctorReport struct {
	Host        string                 `json:"host"`
	OS          string                 `json:"os"`
	Arch        string                 `json:"arch"`
	Version     string                 `json:"version"`
	Commit      string                 `json:"commit"`
	Checks      []hostCheck            `json:"checks"`
	Boundary    *hook.Boundary         `json:"boundary,omitempty"`
	Containment *hook.ShellContainment `json:"containment,omitempty"`
	Invalid     *frame.InvalidPolicy   `json:"invalid,omitempty"`
}

func (h *factoryHost) invalid() *frame.InvalidPolicy {
	if !h.applied || h.declErr != nil {
		return nil
	}
	return frame.InvalidOf(h.rev, Version, h.diags)
}

// The stories whose checks this build does not have yet (AC6).
const (
	harnessStory = "harness-02-orchestrate-every-harness.md"
	serviceStory = "service-01-user-service-linux.md"
)

// hubTimeout bounds the hub's answer to the doctor's head request.
const hubTimeout = 10 * time.Second

// exitStatus ends the CLI with this status and no further message: the
// command has already printed its report.
type exitStatus int

func (e exitStatus) Error() string { return fmt.Sprintf("exit status %d", int(e)) }

func factoryCommand(ctx context.Context, args []string, g globals) error {
	if len(args) == 0 {
		return errors.New(factoryUsage)
	}
	flags := flag.NewFlagSet("factory "+args[0], flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	root := flags.String("root", "", "where member checkouts live (default: the control checkout's parent directory)")
	switch args[0] {
	case "doctor":
		asJSON := flags.Bool("json", false, "print one JSON object")
		agents := flags.Bool("agents", false, "run only the agent checks")
		if flags.Parse(args[1:]) != nil || flags.NArg() != 0 {
			return errors.New(factoryUsage)
		}
		return factoryDoctor(ctx, g, *root, *asJSON, *agents)
	case "setup":
		clone := flags.Bool("clone", true, "clone each missing member from its declared origin (the default)")
		noClone := flags.Bool("no-clone", false, "map members already cloned at ROOT/NAME and clone none")
		if flags.Parse(args[1:]) != nil || flags.NArg() != 0 {
			return errors.New(factoryUsage)
		}
		return factorySetup(ctx, g, *root, *clone && !*noClone)
	}
	return errors.New(factoryUsage)
}

// factoryHost is what doctor and setup read about this host's control
// checkout. Reading it writes nothing.
type factoryHost struct {
	control, project, runtime string
	// root is where setup places members: ROOT/NAME and ROOT/NAME-wt.
	root string
	// state is the ledger (local or replica); nil when there is none or it
	// cannot be read (stateErr).
	state     *factory.State
	stateErr  error
	principal string // the principal the replica joined as
	// rev is the applied policy revision, or HEAD before the first apply.
	rev     string
	applied bool
	// decl is the policy at rev, validated or (when it has errors) only
	// decoded; nil when it cannot be read (declErr).
	decl    *policy.Policy
	declErr error
	diags   kernel.Diagnostics
	local   policy.Local
	// membersErr is a members.local.toml and hubErr a hub.local.toml that
	// cannot be read. They are loaded apart, so each check reports only its
	// own file and still checks the other.
	membersErr error
	hubErr     error
}

func openFactoryHost(g globals, root, command string) (*factoryHost, error) {
	cwd, err := factoryStart()
	if err != nil {
		return nil, err
	}
	gov, err := resolveFactory(cwd)
	if err != nil {
		return nil, err
	}
	project := gov.project
	if _, err := os.Stat(filepath.Join(project, "satelle.toml")); err != nil {
		return nil, fmt.Errorf("%s has no satelle.toml, so this is not a factory's control checkout", project)
	}
	if l := findLegacy(project, command); l != nil {
		return nil, l
	}
	h := &factoryHost{project: project, control: filepath.Dir(project), runtime: filepath.Join(project, "runtime")}
	if g.dir != "" {
		if h.runtime, err = filepath.Abs(g.dir); err != nil {
			return nil, err
		}
	}
	if root == "" {
		root = filepath.Dir(h.control)
	}
	if h.root, err = filepath.Abs(root); err != nil {
		return nil, err
	}
	h.local.MemberPaths, h.membersErr = policy.LoadMemberPaths(h.control)
	h.local.HubSettings, h.hubErr = policy.LoadHubSettings(h.control)
	if _, err := os.Lstat(h.runtime); err == nil {
		h.state, h.principal, h.stateErr = replica.Peek(h.runtime)
		if factory.IsNewerLedger(h.stateErr) {
			return nil, h.stateErr
		}
		if errors.Is(h.stateErr, os.ErrNotExist) && h.local.Hub == "" {
			h.state, h.stateErr = nil, nil // an empty runtime/: no ledger yet
		}
	}
	if h.state != nil && h.state.Policy != nil {
		h.rev, h.applied = h.state.Policy.Revision, true
	} else if h.rev, err = gitQuiet(h.control, "rev-parse", "--verify", "HEAD^{commit}"); err != nil {
		h.declErr = fmt.Errorf("this checkout has no commit to read the policy from: %w", err)
		return h, nil
	}
	var auth kernel.Authority
	if h.state != nil {
		auth = h.state.Authority
	}
	h.decl, h.diags, h.declErr = validationChecks(h.control, h.rev, auth, h.state)
	if h.decl == nil && h.declErr == nil {
		// The policy has errors (reported by the substrate check); members
		// and agents are still checked from what it declares.
		h.decl, _ = policy.Load(h.control, h.rev)
	}
	return h, nil
}

// gitQuiet runs a read-only git command: no optional locks (git status does
// not refresh the index) and no prompt.
func gitQuiet(dir string, args ...string) (string, error) {
	out, err := gitx.Raw(dir, []string{"GIT_OPTIONAL_LOCKS=0", "GIT_TERMINAL_PROMPT=0"}, args...)
	return strings.TrimSpace(string(out)), err
}

// changedPaths are git status --porcelain's lines for dir (each "XY path"),
// read without refreshing the index.
func changedPaths(dir string, args ...string) ([]string, error) {
	out, err := gitx.Raw(dir, []string{"GIT_OPTIONAL_LOCKS=0"}, append([]string{"status", "--porcelain"}, args...)...)
	if err != nil {
		return nil, err
	}
	var lines []string
	for line := range strings.Lines(string(out)) {
		if line = strings.TrimRight(line, "\n"); strings.TrimSpace(line) != "" {
			lines = append(lines, strings.TrimSpace(line))
		}
	}
	return lines, nil
}

// normalOrigin is a remote URL as the doctor compares it: no userinfo and no
// trailing slash or .git.
func normalOrigin(u string) string {
	u = strings.TrimSuffix(strings.TrimRight(strings.TrimSpace(u), "/"), ".git")
	if scheme, rest, ok := strings.Cut(u, "://"); ok {
		host, path, slash := strings.Cut(rest, "/")
		if at := strings.LastIndex(host, "@"); at >= 0 {
			host = host[at+1:]
		}
		u = strings.ToLower(scheme) + "://" + host
		if slash {
			u += "/" + path
		}
		return u
	}
	// scp-like syntax, [user@]host:path (a colon before any slash).
	if colon := strings.Index(u, ":"); colon > 0 && !strings.Contains(u[:colon], "/") {
		if at := strings.LastIndex(u[:colon], "@"); at >= 0 {
			u = u[at+1:]
		}
	}
	return u
}

func sameOrigin(a, b string) bool { return normalOrigin(a) == normalOrigin(b) }

// doctor runs every check, in report order.
func (h *factoryHost) doctor(ctx context.Context) []hostCheck {
	var out []hostCheck
	out = append(out, h.controlChecks()...)
	out = append(out, h.storyFileChecks()...)
	out = append(out, h.substrateChecks()...)
	out = append(out, h.memberChecks()...)
	out = append(out, h.agentChecks()...)
	out = append(out, h.programChecks()...)
	out = append(out, h.memberProgramChecks(time.Now())...)
	out = append(out, h.orchestratorChecks()...)
	out = append(out, h.binaryCheck())
	out = append(out, h.v1Checks()...)
	out = append(out, h.hubChecks(ctx)...)
	return append(out, notChecked()...)
}

func pass(check, subject, detail string) hostCheck {
	return hostCheck{Check: check, Subject: subject, Status: statusPass, Detail: detail}
}
func warn(check, subject, detail, fix string) hostCheck {
	return hostCheck{Check: check, Subject: subject, Status: statusWarn, Detail: detail, Fix: fix}
}
func fail(check, subject, detail, fix string) hostCheck {
	return hostCheck{Check: check, Subject: subject, Status: statusFail, Detail: detail, Fix: fix}
}

// declaredOrigin is [members.self] origin at the revision, or in the working
// tree's satelle.toml when the policy cannot be read.
func (h *factoryHost) declaredOrigin() string {
	if h.decl != nil {
		return h.decl.Members["self"].Origin
	}
	if s, err := readSettings(h.project); err == nil && s != nil {
		return s.Members["self"].Origin
	}
	return ""
}

// controlChecks are AC2: the control checkout's origin, the applied
// revision, HEAD and the substrate's uncommitted changes.
func (h *factoryHost) controlChecks() []hostCheck {
	const c = "control"
	var out []hostCheck
	declared := h.declaredOrigin()
	switch actual, err := gitQuiet(h.control, "remote", "get-url", "origin"); {
	case err != nil:
		fix := "git remote add origin URL"
		if declared != "" {
			fix = "git remote add origin " + declared
		}
		out = append(out, fail(c, "origin", h.control+" has no remote named origin", fix))
	case declared == "":
		out = append(out, warn(c, "origin", fmt.Sprintf("[members.self] declares no origin; this checkout's origin is %s", actual),
			fmt.Sprintf("declare origin = %q under [members.self] in .satelle/satelle.toml, in a process story", actual)))
	case !sameOrigin(actual, declared):
		out = append(out, fail(c, "origin", fmt.Sprintf("origin is %s, but [members.self] origin is %s", actual, declared), "git remote set-url origin "+declared))
	default:
		out = append(out, pass(c, "origin", fmt.Sprintf("%s matches [members.self] origin", actual)))
	}
	head, _ := gitQuiet(h.control, "rev-parse", "--verify", "HEAD^{commit}")
	switch {
	case !h.applied && h.rev == "":
		out = append(out, fail(c, "HEAD", "this checkout has no commit", "git fetch origin && git checkout main"))
	case !h.applied && h.stateErr != nil:
		out = append(out, warn(c, "applied revision", fmt.Sprintf("the ledger cannot be read, so the applied revision is unknown: checking HEAD %s", short(h.rev)),
			"see the hub check for the ledger"))
	case !h.applied:
		out = append(out, pass(c, "applied revision", fmt.Sprintf("no policy is applied in this checkout's ledger yet: checking HEAD %s (before the first apply)", short(h.rev))))
	case !gitx.HasCommit(h.control, h.rev):
		out = append(out, fail(c, "applied revision", fmt.Sprintf("the applied policy revision %s is not a commit in this checkout", h.rev), "git fetch origin"))
	case head != h.rev:
		fix := fmt.Sprintf("git merge --ff-only %s", short(h.rev))
		detail := fmt.Sprintf("HEAD %s is not the applied revision %s", short(head), short(h.rev))
		if ahead, _ := gitx.IsAncestor(h.control, h.rev, head); ahead {
			detail += " (HEAD has commits not yet applied)"
			fix = "the owner applies the merged tip: satelle policy apply main"
		}
		out = append(out, warn(c, "HEAD", detail, fix))
	default:
		out = append(out, pass(c, "HEAD", fmt.Sprintf("HEAD is the applied revision %s", short(h.rev))))
	}
	switch lines, err := changedPaths(h.control, "--untracked-files=all", "--", ".satelle"); {
	case err != nil:
		out = append(out, warn(c, ".satelle/", "git status failed: "+err.Error(), "git status -- .satelle"))
	case len(lines) != 0:
		out = append(out, warn(c, ".satelle/", fmt.Sprintf("%d uncommitted changes: %s", len(lines), listNames(lines, 3)),
			"commit them in a process story, or discard them (git status -- .satelle)"))
	default:
		out = append(out, pass(c, ".satelle/", "no uncommitted changes"))
	}
	return out
}

func (h *factoryHost) storyFileChecks() []hostCheck {
	const c, subject = "stories", "story files"
	if h.decl == nil || h.decl.KeepStoryFiles() || h.state == nil {
		return nil
	}
	repo, err := filepath.Abs(h.control)
	if err != nil {
		return []hostCheck{warn(c, subject, err.Error(), "satelle story archive --raised --dry-run")}
	}
	lines, err := planArchive(h.state, repo, filepath.Join(repo, filepath.Base(h.project)), nil, true)
	if err != nil {
		return []hostCheck{warn(c, subject, err.Error(), "satelle story archive --raised --dry-run")}
	}
	var held []string
	for _, l := range lines {
		if l.Keep == "" {
			held = append(held, l.Path)
		}
	}
	tracked, err := trackedPaths(repo, held)
	switch {
	case err != nil:
		return []hostCheck{warn(c, subject, "git ls-files failed: "+err.Error(), "satelle story archive --raised --dry-run")}
	case len(tracked) == 0:
		return []hostCheck{pass(c, subject, "[stories] keep_files = false and no tracked file holds a raised story: the ledger is the only copy")}
	}
	return []hostCheck{warn(c, subject, fmt.Sprintf("[stories] keep_files = false, but %d tracked files hold stories the ledger already keeps: %s",
		len(tracked), strings.Join(tracked, ", ")), "satelle story archive --raised")}
}

func trackedPaths(dir string, paths []string) ([]string, error) {
	if len(paths) == 0 {
		return nil, nil
	}
	out, err := gitx.Raw(dir, []string{"GIT_OPTIONAL_LOCKS=0", "GIT_LITERAL_PATHSPECS=1"}, append([]string{"ls-files", "-z", "--"}, paths...)...)
	if err != nil {
		return nil, err
	}
	var tracked []string
	for p := range strings.SplitSeq(string(out), "\x00") {
		if p != "" {
			tracked = append(tracked, p)
		}
	}
	return tracked, nil
}

// substrateChecks are AC3: satelle validate's checks at the revision, and
// the absolute paths in member commands that this host lacks.
func (h *factoryHost) substrateChecks() []hostCheck {
	const c = "substrate"
	subject := "policy " + cmp.Or(short(h.rev), "HEAD")
	if h.declErr != nil {
		return []hostCheck{fail(c, subject, h.declErr.Error(), "git fetch origin, then satelle factory doctor")}
	}
	var out []hostCheck
	for _, d := range h.diags {
		where := d.File + ":" + cmp.Or(d.Location, "workflow")
		detail := d.Message
		if d.Consequence != "" {
			detail += "; consequence: " + d.Consequence
		}
		fix := cmp.Or(d.Suggestion, "satelle validate --rev "+short(h.rev))
		if d.Severity == kernel.SeverityError {
			out = append(out, fail(c, where, detail, fix))
		} else {
			out = append(out, warn(c, where, detail, fmt.Sprintf("%s; or the owner accepts it: satelle advisory accept '%s' --why REASON", fix, d.Key())))
		}
	}
	if len(out) == 0 && h.decl != nil {
		out = append(out, pass(c, subject, fmt.Sprintf("valid at %s: %d workflows (satelle validate --rev %s)", h.rev, len(h.decl.Workflows), short(h.rev))))
	}
	if h.decl == nil {
		return out
	}
	for _, name := range slices.Sorted(maps.Keys(h.decl.Members)) {
		commands := h.decl.Members[name].Commands
		for _, key := range slices.Sorted(maps.Keys(commands)) {
			for _, p := range hostPaths(commands[key]) {
				if _, err := os.Stat(p); err == nil {
					continue
				}
				out = append(out, warn(c, fmt.Sprintf(".satelle/satelle.toml:members.%s.commands.%s", name, key),
					fmt.Sprintf("names %s, which does not exist on this host", p), portableFix(p)))
			}
		}
	}
	return out
}

// hostPaths are the absolute paths a command names as words of its own.
func hostPaths(command string) []string {
	var out []string
	for _, word := range strings.Fields(command) {
		word = strings.Trim(word, `'";()`)
		if len(word) > 1 && strings.HasPrefix(word, "/") && !strings.Contains(word, "{") && !slices.Contains(out, word) {
			out = append(out, word)
		}
	}
	return out
}

// portableFix suggests the {scripts} form for a path into a control
// checkout's scripts (SPEC 22.1).
func portableFix(p string) string {
	if _, rest, ok := strings.Cut(filepath.ToSlash(p), "/.satelle/scripts/"); ok {
		return fmt.Sprintf("name it {scripts}/%s, which every host resolves from the applied policy (SPEC 22.1), in a process story", rest)
	}
	return "use the {scripts} form or a path relative to the member checkout (SPEC 22.1), in a process story"
}

// members are the declared members other than self, sorted.
func (h *factoryHost) members() []string {
	if h.decl == nil {
		return nil
	}
	var out []string
	for _, name := range slices.Sorted(maps.Keys(h.decl.Members)) {
		if name != "self" {
			out = append(out, name)
		}
	}
	return out
}

func selfWorkflow(p *policy.Policy) string {
	m, ok := p.Members["self"]
	if !ok {
		return ""
	}
	if _, ok := p.Workflows[m.DefaultWorkflow]; ok {
		return m.DefaultWorkflow
	}
	for _, category := range slices.Sorted(maps.Keys(m.Workflows)) {
		if _, ok := p.Workflows[m.Workflows[category]]; ok {
			return m.Workflows[category]
		}
	}
	return ""
}

func (h *factoryHost) placed() []string {
	if h.decl == nil {
		return nil
	}
	if selfWorkflow(h.decl) != "" {
		return append([]string{"self"}, h.members()...)
	}
	return h.members()
}

// memberChecks are AC4: each member's place on this host.
func (h *factoryHost) memberChecks() []hostCheck {
	if h.decl == nil {
		return []hostCheck{fail("member", "members", "not checked: the policy that declares them cannot be read", "fix the substrate check first")}
	}
	if h.membersErr != nil {
		return []hostCheck{fail("member", ".satelle/members.local.toml", h.membersErr.Error(), "correct it, or move it aside and run satelle factory setup")}
	}
	var out []hostCheck
	for _, name := range h.placed() {
		if name == "self" {
			out = append(out, h.selfCheck())
			continue
		}
		out = append(out, h.memberCheck(name, h.decl.Members[name])...)
	}
	return out
}

func (h *factoryHost) selfCheck() hostCheck {
	const c, name = "member", "self"
	entry := h.local.Members[name]
	co := cmp.Or(entry.Checkout, h.control)
	why := fmt.Sprintf("; workflow %s runs on member self, so its stories' worktrees cannot be prepared on this host", selfWorkflow(h.decl))
	if info, err := os.Stat(co); !filepath.IsAbs(co) || err != nil || !info.IsDir() {
		return fail(c, name, fmt.Sprintf("checkout %s is not a directory on this host", co)+why, selfFix(h.control, false))
	}
	fix := selfFix(co, entry.Worktrees == "")
	if problem := worktreeRootProblem(co, entry.Worktrees); problem != "" {
		return fail(c, name, problem+why, fix)
	}
	if problem := creatable(entry.Worktrees); problem != "" {
		return fail(c, name, problem+why, fix)
	}
	return pass(c, name, fmt.Sprintf("checkout %s, worktrees under %s", co, entry.Worktrees))
}

func selfFix(checkout string, setupRegisters bool) string {
	fix := fmt.Sprintf("satelle member add self --checkout %s --worktrees %s-wt", checkout, checkout)
	if setupRegisters {
		fix += " (or satelle factory setup)"
	}
	return fix
}

func worktreeRootProblem(co, wt string) string {
	switch {
	case wt == "":
		return "no worktree root in .satelle/members.local.toml"
	case !filepath.IsAbs(wt):
		return fmt.Sprintf("worktree root %q is not an absolute path", wt)
	}
	physicalCo := co
	if p, err := filepath.EvalSymlinks(co); err == nil {
		physicalCo = p
	}
	for _, base := range []string{co, physicalCo} {
		if rel, err := filepath.Rel(base, wt); err == nil && filepath.IsLocal(rel) {
			return fmt.Sprintf("worktree root %s is inside the checkout %s", wt, co)
		}
	}
	return ""
}

func (h *factoryHost) memberCheck(name string, m kernel.Member) []hostCheck {
	const c = "member"
	entry := h.local.Members[name]
	co, wt := entry.Checkout, entry.Worktrees
	add := fmt.Sprintf("satelle member add %s --checkout PATH --worktrees PATH", name)
	if co == "" {
		target := filepath.Join(h.root, name)
		return []hostCheck{fail(c, name, "no entry in .satelle/members.local.toml",
			fmt.Sprintf("satelle factory setup (or git clone %s %s, then satelle factory setup; or %s)", cmp.Or(m.Origin, "ORIGIN"), target, add))}
	}
	if !filepath.IsAbs(co) {
		return []hostCheck{fail(c, name, fmt.Sprintf("checkout %q is not an absolute path", co), add)}
	}
	clone := fmt.Sprintf("git clone %s %s", cmp.Or(m.Origin, "ORIGIN"), co)
	info, err := os.Stat(co)
	switch {
	case err != nil:
		return []hostCheck{fail(c, name, fmt.Sprintf("checkout %s does not exist on this host", co), clone)}
	case !info.IsDir():
		return []hostCheck{fail(c, name, fmt.Sprintf("checkout %s is not a directory", co), add)}
	}
	if top, err := gitx.TopLevel(co); err != nil || !sameDir(top, co) {
		return []hostCheck{fail(c, name, fmt.Sprintf("checkout %s is not the top level of a Git checkout", co), fmt.Sprintf("%s (into an empty directory), or %s", clone, add))}
	}
	actual, err := gitQuiet(co, "remote", "get-url", "origin")
	switch {
	case err != nil:
		return []hostCheck{fail(c, name, fmt.Sprintf("checkout %s has no remote named origin", co), fmt.Sprintf("git -C %s remote add origin %s", co, cmp.Or(m.Origin, "ORIGIN")))}
	case m.Origin != "" && !sameOrigin(actual, m.Origin):
		return []hostCheck{fail(c, name, fmt.Sprintf("checkout %s has origin %s, but the policy declares %s", co, actual, m.Origin),
			fmt.Sprintf("%s (a checkout of %s), or git -C %s remote set-url origin %s", add, m.Origin, co, m.Origin))}
	}
	if problem := worktreeRootProblem(co, wt); problem != "" {
		return []hostCheck{fail(c, name, problem, fmt.Sprintf("satelle member add %s --checkout %s --worktrees %s-wt", name, co, co))}
	}
	if problem := creatable(wt); problem != "" {
		return []hostCheck{fail(c, name, problem, fmt.Sprintf("make it writable, or choose another root: satelle member add %s --checkout %s --worktrees PATH", name, co))}
	}
	detail := fmt.Sprintf("checkout %s", co)
	if m.Origin != "" {
		detail += " (origin matches)"
	}
	out := []hostCheck{pass(c, name, detail+", worktrees under "+wt)}
	if lines, err := changedPaths(co); err == nil && len(lines) != 0 {
		out = append(out, warn(c, name, fmt.Sprintf("checkout %s has %d uncommitted changes", co, len(lines)),
			fmt.Sprintf("commit, stash or discard them (git -C %s status); story worktrees branch from main, not from this tree", co)))
	}
	main := cmp.Or(m.Main, factory.DefaultBranch)
	if _, err := gitQuiet(co, "rev-parse", "--verify", "--quiet", "refs/remotes/origin/"+main); err == nil {
		if n, err := gitQuiet(co, "rev-list", "--count", "refs/remotes/origin/"+main+"..refs/heads/"+main); err == nil && n != "0" {
			out = append(out, warn(c, name, fmt.Sprintf("%s in %s has %s commits that origin's %s lacks", main, co, n, main),
				fmt.Sprintf("push them through a story, or move them to a branch (git -C %s log origin/%s..%s)", co, main, main)))
		}
	}
	return append(out, trackedWiringChecks(name, co, main)...)
}

func trackedWiringChecks(name, co, main string) []hostCheck {
	ref := "refs/heads/" + main
	if _, err := gitQuiet(co, "rev-parse", "--verify", "--quiet", "refs/remotes/origin/"+main); err == nil {
		ref = "refs/remotes/origin/" + main
	}
	listed, err := gitx.Raw(co, []string{"GIT_OPTIONAL_LOCKS=0"}, "ls-tree", "-r", "-z", "--name-only", "--full-tree", ref, "--", ".claude")
	if err != nil {
		return nil
	}
	var out []hostCheck
	for path := range strings.SplitSeq(string(listed), "\x00") {
		if path == "" {
			continue
		}
		out = append(out, warn("member", name,
			fmt.Sprintf("advisory: member %s's %s tracks %s; sessions ignore it (claude starts in %s's worktrees with --setting-sources user,local), and review refuses a story that changes it", name, main, path, name),
			fmt.Sprintf("remove %s in a story of member %s whose station's scope allows it; that is the clean-up", path, name)))
	}
	return out
}

// creatable explains why dir is not a writable directory and cannot be
// created ("" when it is, or can be). It writes nothing.
func creatable(dir string) string {
	info, err := os.Stat(dir)
	switch {
	case err == nil && !info.IsDir():
		return fmt.Sprintf("worktree root %s is not a directory", dir)
	case err == nil && !hostfs.Writable(dir):
		return fmt.Sprintf("worktree root %s is not writable", dir)
	case err == nil:
		return ""
	case !errors.Is(err, os.ErrNotExist):
		return fmt.Sprintf("worktree root %s: %v", dir, err)
	}
	for parent := filepath.Dir(dir); ; parent = filepath.Dir(parent) {
		info, err := os.Stat(parent)
		switch {
		case err == nil && !info.IsDir():
			return fmt.Sprintf("worktree root %s cannot be created: %s is not a directory", dir, parent)
		case err == nil && !hostfs.Writable(parent):
			return fmt.Sprintf("worktree root %s does not exist and cannot be created: %s is not writable", dir, parent)
		case err == nil:
			return ""
		}
		if parent == filepath.Dir(parent) {
			return fmt.Sprintf("worktree root %s cannot be created", dir)
		}
	}
}

// agentChecks are AC5: each agent a station or roster names.
func (h *factoryHost) agentChecks() []hostCheck {
	if h.decl == nil {
		return nil
	}
	p := h.decl
	served := map[string][]string{} // "station W/S" or "roster R" -> its agents
	for _, wf := range slices.Sorted(maps.Keys(p.Workflows)) {
		for _, name := range slices.Sorted(maps.Keys(p.Workflows[wf].Stations)) {
			if st := p.Workflows[wf].Stations[name]; st.Performed() {
				served["station "+wf+"/"+name] = p.Performers(st)
			}
		}
	}
	for name, list := range p.Rosters {
		served["roster "+name] = list
	}
	installed := map[string]bool{}
	for _, list := range served {
		for _, agent := range list {
			a, ok := p.Agents[agent]
			installed[agent] = ok && driver.Installed(a.Launch)
		}
	}
	var out []hostCheck
	for _, agent := range slices.Sorted(maps.Keys(installed)) {
		launch := p.Agents[agent].Launch
		program := firstWord(launch)
		if installed[agent] {
			path := program
			if !filepath.IsAbs(path) {
				path, _ = exec.LookPath(program)
			}
			out = append(out, pass("agent", agent, fmt.Sprintf("launch program %s found at %s", program, path)))
			continue
		}
		var alone []string
		for _, group := range slices.Sorted(maps.Keys(served)) {
			list := served[group]
			if !slices.Contains(list, agent) {
				continue
			}
			if !slices.ContainsFunc(list, func(other string) bool { return other != agent && installed[other] }) {
				alone = append(alone, group)
			}
		}
		fix := fmt.Sprintf("install %s on this host (agents.toml [agents.%s] launch), with its own sign-in", program, agent)
		detail := fmt.Sprintf("launch program %s not found", program)
		if len(alone) == 0 {
			out = append(out, warn("agent", agent, detail+"; every station and roster it serves has another installed agent", fix))
		} else {
			out = append(out, fail("agent", agent, detail+"; it leaves "+strings.Join(alone, ", ")+" with no installed agent", fix))
		}
	}
	return append(out, h.headlessPermissionChecks(served)...)
}

func (h *factoryHost) headlessPermissionChecks(served map[string][]string) []hostCheck {
	var out []hostCheck
	for _, group := range slices.Sorted(maps.Keys(served)) {
		station, ok := strings.CutPrefix(group, "station ")
		if !ok {
			continue
		}
		for _, agent := range served[group] {
			d := kernel.HeadlessPermissionDiagnostic(agent, h.decl.Agents[agent])
			if d == nil || h.state != nil && h.state.IsAccepted(d.Key()) {
				continue
			}
			out = append(out, warn("agent", "station "+station, fmt.Sprintf("dispatches agent %s: %s; consequence: %s", agent, d.Message, d.Consequence),
				fmt.Sprintf("%s; or the owner accepts it: satelle advisory accept '%s' --why REASON", d.Suggestion, d.Key())))
		}
	}
	return out
}

func (h *factoryHost) programChecks() []hostCheck {
	if h.decl == nil {
		return nil
	}
	needed := h.decl.ProgramsNeeded()
	var out []hostCheck
	for _, program := range slices.Sorted(maps.Keys(needed)) {
		gates := needed[program]
		by := "gate " + strings.Join(gates, ", gate ")
		if path, err := exec.LookPath(program); err == nil {
			out = append(out, pass("program", program, fmt.Sprintf("found at %s; needed by %s", path, by)))
			continue
		}
		out = append(out, fail("program", program, fmt.Sprintf("not found on this host's PATH; %s needs it, so a story fails there", by),
			fmt.Sprintf("install %s on this host (gates.toml [needs] %s), then satelle factory doctor", program, strings.Join(gates, ", "))))
	}
	return out
}

func (h *factoryHost) memberProgramChecks(now time.Time) []hostCheck {
	if h.decl == nil {
		return nil
	}
	var members []string
	for _, name := range slices.Sorted(maps.Keys(h.decl.Members)) {
		if len(h.decl.Members[name].Needs) > 0 {
			members = append(members, name)
		}
	}
	if len(members) == 0 {
		return nil
	}
	var hosts []factory.HostLoad
	if h.state != nil {
		hosts = h.state.Hosts(now.UnixMilli())
	}
	if len(hosts) == 0 {
		return []hostCheck{warn("member program", "joined hosts", "no joined host has reported within "+factory.HostLive.String()+", so no host is known to have the programs members "+strings.Join(members, ", ")+" need",
			"start satelle serve on a host that has them")}
	}
	var out []hostCheck
	for _, host := range hosts {
		for _, member := range members {
			for _, program := range h.decl.Members[member].Needs {
				subject := fmt.Sprintf("host %s member %s", host.Host, member)
				if host.Programs[program] {
					out = append(out, pass("member program", subject, fmt.Sprintf("%s: found on the PATH of host %s's satelle serve", program, host.Host)))
					continue
				}
				report := warn
				if len(capableHosts(hosts, program)) == 0 {
					report = fail
				}
				out = append(out, report("member program", subject, fmt.Sprintf("%s: not found on the PATH of host %s's satelle serve, so that host claims no story of member %s", program, host.Host, member),
					fmt.Sprintf("install %s on host %s, on its satelle serve's PATH", program, host.Host)))
			}
		}
	}
	return out
}

func capableHosts(hosts []factory.HostLoad, program string) []string {
	var out []string
	for _, h := range hosts {
		if h.Programs[program] {
			out = append(out, h.Host)
		}
	}
	return out
}

func firstWord(argv []string) string {
	if len(argv) == 0 || argv[0] == "" {
		return "(no launch command)"
	}
	return argv[0]
}

// hubURL is the hub to name in a fix: the one this checkout joined, the one
// satelle.toml names, or the placeholder URL.
func (h *factoryHost) hubURL() string {
	if h.local.Hub != "" {
		return hub.HubURL(h.local.Hub)
	}
	if h.decl != nil && h.decl.Hub != "" {
		return hub.HubURL(h.decl.Hub)
	}
	return "URL"
}

// driverPrincipals are the agent principals with role driver in the ledger;
// "driver" when it holds none (or cannot be read).
func (h *factoryHost) driverPrincipals() []string {
	var out []string
	if h.state != nil {
		for _, name := range slices.Sorted(maps.Keys(h.state.Authority)) {
			if p := h.state.Authority[name]; !p.Person && slices.Contains(p.Roles, factory.DriverRole) {
				out = append(out, name)
			}
		}
	}
	if len(out) == 0 {
		out = []string{"driver"}
	}
	return out
}

// hubChecks are AC6: the hub, this checkout's credential and the driver's
// device grant.
func (h *factoryHost) hubChecks(ctx context.Context) []hostCheck {
	const c = "hub"
	url := h.hubURL()
	if h.hubErr != nil {
		return []hostCheck{fail(c, ".satelle/hub.local.toml", h.hubErr.Error(), "correct it, or move it aside and join again: satelle login "+url)}
	}
	if h.stateErr != nil {
		return []hostCheck{fail(c, h.runtime, "the ledger cannot be read: "+h.stateErr.Error(),
			"a person inspects it; a quarantined replica is reset with satelle pull --reset")}
	}
	if h.local.Hub == "" {
		if h.state != nil {
			return []hostCheck{
				pass(c, "local hub", "this host is the hub: the ledger is "+h.runtime),
				warn(c, "local hub", "no other host can join until the ledger is at a hub URL (SPEC 22.1 migration)",
					"the owner seeds it at a hub: satelle login URL, then satelle hub seed URL"),
			}
		}
		return []hostCheck{fail(c, "not joined", "this checkout has no .satelle/hub.local.toml and no local ledger",
			fmt.Sprintf("satelle login %s (a sign-in hub), or satelle hub join %s --token-file FILE", url, url))}
	}
	var out []hostCheck
	if status, err := hub.Answers(ctx, url, h.local.CA, hubTimeout); err != nil {
		out = append(out, fail(c, url, fmt.Sprintf("no answer to HEAD %s/healthz within %s: %v", url, hubTimeout, err),
			"check the network and the hub at "+url+" (.satelle/hub.local.toml names it)"))
	} else {
		out = append(out, pass(c, url, fmt.Sprintf("answered HEAD %s/healthz: %s", url, status)))
	}
	if h.local.Auth != policy.AuthLogin {
		file := h.local.TokenFile
		if info, err := os.Stat(file); file == "" || err != nil || info.Size() == 0 {
			out = append(out, fail(c, "token file", fmt.Sprintf("hub.local.toml's token file %q is missing or empty", file),
				fmt.Sprintf("restore it (a token from satelle hub token add PRINCIPAL at the hub), or sign in instead: satelle login %s", url)))
		} else {
			out = append(out, pass(c, "token file", file+" is present (not read)"))
		}
		return out
	}
	all, err := hub.LoadCredentials()
	if err != nil {
		return append(out, fail(c, "hubs.toml", err.Error(), "correct or remove it, then satelle login "+url))
	}
	resource := hub.ResourceOf(url)
	now := time.Now()
	if cred, err := hub.SelectCredential(all, resource, h.principal); err != nil {
		out = append(out, fail(c, "sign-in", err.Error(), "satelle login "+url))
	} else if !cred.Expires.IsZero() && !now.Before(cred.Expires) {
		out = append(out, fail(c, "sign-in", fmt.Sprintf("the sign-in to %s as %s expired", url, cred.Principal), "satelle login "+url))
	} else {
		out = append(out, pass(c, "sign-in", fmt.Sprintf("hubs.toml holds a %s sign-in as %s", cred.Kind, cred.Principal)))
	}
	for _, principal := range h.driverPrincipals() {
		fix := fmt.Sprintf("satelle login %s --device --as %s (a person with role owner approves it)", url, principal)
		grants := slices.DeleteFunc(slices.Clone(all), func(c hub.Credential) bool {
			return c.Resource != resource || c.Principal != principal || c.Kind != hub.KindDevice
		})
		live := slices.ContainsFunc(grants, func(c hub.Credential) bool {
			return c.Expires.IsZero() || now.Before(c.Expires)
		})
		switch {
		case live:
			out = append(out, pass(c, "device grant "+principal, "hubs.toml holds the driver principal's device grant"))
		case len(grants) > 0:
			out = append(out, warn(c, "device grant "+principal, fmt.Sprintf("the device grant to %s for the driver principal %s expired, so satelle serve cannot drive from this host", url, principal), fix))
		default:
			out = append(out, warn(c, "device grant "+principal, fmt.Sprintf("hubs.toml holds no device grant for the driver principal %s, so satelle serve cannot drive from this host", principal), fix))
		}
	}
	return out
}

// notChecked are the checks another story adds to satelle doctor; this
// build does not have them (AC6).
func notChecked() []hostCheck {
	return []hostCheck{
		warn("harness", "agent CLIs and orchestrator file", "not checked: this build lacks the check "+harnessStory+" adds to satelle doctor", "a satelle build with "+harnessStory),
		warn("service", "satelle serve unit", "not checked: this build lacks the check "+serviceStory+" adds to satelle doctor", "a satelle build with "+serviceStory),
	}
}

// failed reports whether any check failed.
func failed(checks []hostCheck) bool {
	return slices.ContainsFunc(checks, func(c hostCheck) bool { return c.Status == statusFail })
}

func doctorSummary(checks []hostCheck) string {
	n := map[string]int{}
	for _, c := range checks {
		n[c.Status]++
	}
	return fmt.Sprintf("factory doctor: %d pass, %d warn, %d fail", n[statusPass], n[statusWarn], n[statusFail])
}

func checkLine(c hostCheck) string {
	line := fmt.Sprintf("%s  %-9s %s: %s", c.Status, c.Check, c.Subject, c.Detail)
	if c.Status != statusPass && c.Fix != "" {
		line += "  fix: " + c.Fix
	}
	return line
}

func factoryDoctor(ctx context.Context, g globals, root string, asJSON, agentsOnly bool) error {
	h, err := openFactoryHost(g, root, "factory doctor")
	var legacy *legacyInstall
	if errors.As(err, &legacy) && asJSON {
		host, _ := os.Hostname()
		b := buildInfo()
		lines := strings.Split(legacy.Error(), "\n")
		check := fail("install", ".satelle/satelle.toml", lines[0], strings.Join(lines[1:], " "))
		if err := printJSON(doctorReport{Host: host, OS: runtime.GOOS, Arch: runtime.GOARCH, Version: Version, Commit: b.Commit, Checks: []hostCheck{check}}); err != nil {
			return err
		}
		return exitStatus(1)
	}
	if err != nil {
		return err
	}
	if agentsOnly {
		return reportDoctor(asJSON, h.agentChecks(), nil, nil, nil)
	}
	checks := h.doctor(ctx)
	bnd, bndErr := hook.LoadBoundary(h.control, h.runtime)
	if bndErr != nil {
		checks = append(checks, fail("boundary", "members.local.toml", bndErr.Error(), "correct .satelle/members.local.toml, then satelle factory doctor"))
	} else {
		checks = append(checks, pass("boundary", "factory", "the only paths a factory session may write: "+bnd.String()))
	}
	var shell *hook.ShellContainment
	var boundary *hook.Boundary
	if bndErr == nil {
		c := bnd.Containment()
		shell, boundary = &c, &bnd
		checks = append(checks, pass("containment", "factory", c.Line()))
	}
	return reportDoctor(asJSON, checks, h.invalid(), shell, boundary)
}

func reportDoctor(asJSON bool, checks []hostCheck, invalid *frame.InvalidPolicy, shell *hook.ShellContainment, boundary *hook.Boundary) error {
	if asJSON {
		host, _ := os.Hostname()
		b := buildInfo()
		report := doctorReport{Host: host, OS: runtime.GOOS, Arch: runtime.GOARCH, Version: Version, Commit: b.Commit, Checks: checks, Containment: shell, Invalid: invalid, Boundary: boundary}
		if err := printJSON(report); err != nil {
			return err
		}
	} else {
		printDoctor(os.Stdout, invalid, checks)
	}
	if failed(checks) {
		return exitStatus(1)
	}
	return nil
}

func compactSteps(steps []string) []string {
	var out []string
	for _, s := range steps {
		if !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	return out
}

// personSteps are the commands left for a person, each exact: sign-in and
// joining, the driver's device grant, the first policy apply, and (when this
// host drives) the service and lingering.
func (h *factoryHost) personSteps(checks []hostCheck) []string {
	url := h.hubURL()
	var out []string
	for _, c := range checks {
		switch {
		case c.Check == "hub" && c.Subject == "not joined":
			out = append(out, fmt.Sprintf("satelle login %s   sign in and join this checkout (a token-file hub: satelle hub join %s --token-file FILE)", url, url))
		case c.Check == "hub" && c.Subject == "sign-in" && c.Status == statusFail:
			out = append(out, fmt.Sprintf("satelle login %s   sign in again", url))
		case c.Check == "hub" && strings.HasPrefix(c.Subject, "device grant ") && c.Status != statusPass:
			out = append(out, fmt.Sprintf("satelle login %s --device --as %s   the driver principal's device grant, approved by a person with role owner", url, strings.TrimPrefix(c.Subject, "device grant ")))
		}
	}
	if h.state != nil && h.state.Policy == nil {
		out = append(out, "satelle policy apply main   the owner applies the first policy")
	}
	if grant, missing := orchestratorGrant(h.state); missing {
		out = append(out, orchestratorStep(grant))
	}
	u := "$USER"
	if cur, err := user.Current(); err == nil {
		u = cur.Username
	}
	out = append(out,
		"satelle service install   when this host drives ("+serviceStory+"; until it lands, start satelle serve yourself)",
		"loginctl enable-linger "+u+"   keep the user service running after logout (Linux)")
	return out
}

func (h *factoryHost) setupSelf() (result, detail string) {
	entry := h.local.Members["self"]
	if entry.Worktrees != "" {
		return resultAlready, fmt.Sprintf("members.local.toml has checkout %s, worktrees under %s", cmp.Or(entry.Checkout, h.control), entry.Worktrees)
	}
	co := cmp.Or(entry.Checkout, h.control)
	top, root, err := placeMember(co, co+"-wt")
	if err == nil {
		err = os.MkdirAll(root, 0o755)
	}
	var path string
	if err == nil {
		path, err = writeMemberEntry(h.project, "self", top, root)
	}
	if err != nil {
		return resultFailed, err.Error()
	}
	if h.local.Members == nil {
		h.local.Members = map[string]struct{ Checkout, Worktrees string }{}
	}
	h.local.Members["self"] = struct{ Checkout, Worktrees string }{top, root}
	return resultDone, fmt.Sprintf("workflow %s runs on member self: checkout %s, worktrees under %s (created) (%s)", selfWorkflow(h.decl), top, root, path)
}

func (h *factoryHost) setupMember(name string, m kernel.Member, clone bool) (result, detail string, left []string) {
	target, wt := filepath.Join(h.root, name), filepath.Join(h.root, name+"-wt")
	add := fmt.Sprintf("satelle member add %s --checkout PATH --worktrees PATH", name)
	if entry := h.local.Members[name]; entry.Checkout != "" {
		_, statErr := os.Stat(entry.Checkout)
		switch {
		case statErr == nil && sameDir(entry.Checkout, target):
			return resultAlready, fmt.Sprintf("members.local.toml has checkout %s", entry.Checkout), nil
		case statErr == nil:
			return resultAlready, fmt.Sprintf("members.local.toml points at %s, not %s; left as it is (satelle factory doctor checks it)", entry.Checkout, target), nil
		case !errors.Is(statErr, os.ErrNotExist):
			return resultFailed, statErr.Error(), nil
		case !samePlace(entry.Checkout, target):
			return resultPerson, fmt.Sprintf("members.local.toml points at %s, which does not exist on this host; setup re-clones only %s, so it leaves an entry pointing elsewhere alone", entry.Checkout, target),
				[]string{fmt.Sprintf("git clone %s %s   (or %s)", cmp.Or(m.Origin, "ORIGIN"), entry.Checkout, add)}
		}
		if entry.Worktrees != "" {
			wt = entry.Worktrees
		}
	}
	if m.Origin == "" {
		return resultPerson, "the policy declares no origin, so setup cannot place it", []string{add}
	}
	plain := fmt.Sprintf("git clone %s %s", m.Origin, target)
	how := "mapped"
	info, err := os.Stat(target)
	switch {
	case err == nil && info.IsDir() && isTopLevel(target):
		actual, _ := gitQuiet(target, "remote", "get-url", "origin")
		if !sameOrigin(actual, m.Origin) {
			return resultPerson, fmt.Sprintf("%s is a checkout of %s, not %s; left alone", target, cmp.Or(actual, "no origin"), m.Origin), []string{add + "   (a checkout of " + m.Origin + ")"}
		}
	case err == nil && (!info.IsDir() || !emptyDir(target)):
		return resultPerson, fmt.Sprintf("%s exists and is not a checkout of %s; setup never clones into a non-empty directory", target, m.Origin),
			[]string{fmt.Sprintf("git clone %s PATH, then %s (or satelle factory setup --root DIR)", m.Origin, add)}
	case err != nil && !errors.Is(err, os.ErrNotExist):
		return resultFailed, err.Error(), nil
	case !clone:
		return resultPerson, fmt.Sprintf("no checkout at %s, and --no-clone: %s", target, plain), []string{plain + "   then satelle factory setup"}
	default:
		main := cmp.Or(m.Main, factory.DefaultBranch)
		if out, err := cloneMember(h.root, m.Origin, main, target); err != nil {
			return resultFailed, fmt.Sprintf("the clone failed: %s; command: %s", strings.Join(strings.Fields(cmp.Or(out, err.Error())), " "), plain),
				[]string{plain + "   (with your own Git credentials), then satelle factory setup"}
		}
		how = fmt.Sprintf("cloned %s at %s into %s;", m.Origin, main, target)
	}
	top, root, err := placeMember(target, wt)
	if err == nil {
		err = os.MkdirAll(root, 0o755)
	}
	var path string
	if err == nil {
		path, err = writeMemberEntry(h.project, name, top, root)
	}
	if err != nil {
		return resultFailed, err.Error(), nil
	}
	if h.local.Members == nil {
		h.local.Members = map[string]struct{ Checkout, Worktrees string }{}
	}
	h.local.Members[name] = struct{ Checkout, Worktrees string }{top, root}
	return resultDone, fmt.Sprintf("%s checkout %s, worktrees under %s (created) (%s)", how, top, root, path), nil
}

func samePlace(a, b string) bool {
	return filepath.Clean(a) == filepath.Clean(b) || filepath.Base(a) == filepath.Base(b) && sameDir(filepath.Dir(a), filepath.Dir(b))
}

func isTopLevel(dir string) bool {
	top, err := gitx.TopLevel(dir)
	return err == nil && sameDir(top, dir)
}

func emptyDir(dir string) bool {
	entries, err := os.ReadDir(dir)
	return err == nil && len(entries) == 0
}

// cloneMember clones origin's main into target without ever waiting for
// input: stdin closed, no terminal prompt, ssh in batch mode (AC9). It
// returns git's output on failure.
func cloneMember(root, origin, main, target string) (string, error) {
	if err := os.MkdirAll(root, 0o755); err != nil {
		return "", err
	}
	ssh := cmp.Or(os.Getenv("GIT_SSH_COMMAND"), "ssh")
	cmd := exec.Command("git", "clone", "--quiet", "--branch", main, "--", origin, target)
	cmd.Dir = root
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0", "GIT_SSH_COMMAND="+ssh+" -o BatchMode=yes", "GCM_INTERACTIVE=never", "GIT_ASKPASS=", "SSH_ASKPASS=")
	cmd.Stdin = nil
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func printDoctor(w io.Writer, invalid *frame.InvalidPolicy, checks []hostCheck) {
	if invalid != nil {
		for _, line := range invalid.Lines() {
			fmt.Fprintln(w, line)
		}
	}
	for _, c := range checks {
		fmt.Fprintln(w, checkLine(c))
	}
	fmt.Fprintln(w, doctorSummary(checks))
}
