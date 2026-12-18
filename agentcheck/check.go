package agentcheck

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/orbelle/satelle/v2/kernel"
)

// VersionTimeout bounds each PROGRAM --version (or --help) run.
const VersionTimeout = 10 * time.Second

// DefaultTimeout bounds a live launch (--timeout).
const DefaultTimeout = 120 * time.Second

// Statuses an agent's check ends with.
const (
	Pass        = "pass"
	Fail        = "fail"
	Unavailable = "unavailable"
)

// Role is what an agent does in the applied policy.
type Role struct{ Performer, Reviewer bool }

func (r Role) String() string {
	switch {
	case r.Performer && r.Reviewer:
		return "both"
	case r.Performer:
		return "performer"
	case r.Reviewer:
		return "reviewer"
	}
	return "none"
}

// Use is one place agents are used: a station that pins or selects its
// performer (WORKFLOW/STATION), a roster (roster:NAME) or a role-only
// review gate (WORKFLOW/STATION gate:GATE), with the agents that may serve
// it.
type Use struct {
	Name   string
	Agents []string
}

// Usage is who does what in a policy.
type Usage struct {
	Roles    map[string]Role
	Uses     []Use
	Stations map[string]bool
}

// Inventory reads the roles and uses of every agent of p: a performer is
// pinned or selected by a performed station (kernel.Process.Performers); a
// reviewer is one the judge runner may launch (kernel.Process.ReviewerAgents).
func Inventory(p kernel.Process) Usage {
	u := Usage{Roles: map[string]Role{}, Stations: map[string]bool{}}
	for name := range p.Agents {
		u.Roles[name] = Role{}
	}
	reviewers := p.ReviewerAgents()
	for _, wf := range slices.Sorted(maps.Keys(p.Workflows)) {
		f := p.Workflows[wf]
		for _, sn := range slices.Sorted(maps.Keys(f.Stations)) {
			st := f.Stations[sn]
			if st.Performed() {
				agents := p.Performers(st)
				for _, a := range agents {
					r := u.Roles[a]
					r.Performer = true
					u.Roles[a] = r
				}
				u.Uses = append(u.Uses, Use{Name: wf + "/" + sn, Agents: agents})
				u.Stations[wf+"/"+sn] = true
			}
			for _, gn := range st.Gates {
				g := p.Gates[gn]
				if (g.Kind != "judge" && g.Kind != "approval") || g.Roster != "" {
					continue
				}
				resolved, roster := p.ReviewRoster(st, g)
				if resolved.Roster != "" {
					continue // the named roster is listed as a roster
				}
				var agents []string
				for _, a := range roster {
					if reviewers[a] {
						agents = append(agents, a)
					}
				}
				if len(agents) > 0 {
					u.Uses = append(u.Uses, Use{Name: wf + "/" + sn + " gate:" + gn, Agents: agents})
				}
			}
		}
	}
	for _, name := range slices.Sorted(maps.Keys(p.Rosters)) {
		u.Uses = append(u.Uses, Use{Name: "roster:" + name, Agents: p.Rosters[name]})
	}
	for a, ok := range reviewers {
		if ok {
			r := u.Roles[a]
			r.Reviewer = true
			u.Roles[a] = r
		}
	}
	return u
}

// UsesOf lists where agent is used.
func (u Usage) UsesOf(agent string) []string {
	var out []string
	for _, use := range u.Uses {
		if slices.Contains(use.Agents, agent) {
			out = append(out, use.Name)
		}
	}
	return out
}

// Probe is one live launch for Live to run.
type Probe struct {
	Agent string
	Decl  kernel.Agent
	// Nonce names this launch; Prompt asks for its line (ProbeLine).
	Nonce, Prompt string
	Timeout       time.Duration
}

// Outcome is how a live launch ended.
type Outcome struct {
	// Output is stdout (a reviewer) or the session log (a performer).
	Output []byte
	// Exit is the exit status, -1 when the program did not exit itself.
	Exit     int
	TimedOut bool
	// Err is a launch that could not start or failed other than by its
	// exit status.
	Err error
	// HookSession is the session ID the harness's hook recorded for the
	// probe (runtime/probes/NONCE.json), "" when it recorded none.
	HookSession string
}

// Live runs live launches: a performer through the driver's headless start
// path, a reviewer as the judge runner launches one.
type Live interface {
	Performer(context.Context, Probe) Outcome
	Reviewer(context.Context, Probe) Outcome
}

// Options configure Check.
type Options struct {
	Process  kernel.Process
	Revision string
	// Settings is the applied revision's {settings} file for a performer.
	Settings string
	// ReviewSettings is a Claude reviewer's {settings} value, or the error
	// generating it.
	ReviewSettings    string
	ReviewSettingsErr error
	// Live, when set, launches every used agent (--live).
	Live    Live
	Timeout time.Duration
	// LookPath resolves a program (exec.LookPath when nil).
	LookPath func(string) (string, error)
	// RunProbe, with Live, runs an agent's declared probe (SPEC 22.3
	// decision 5) as the driver runs it before returning to the agent.
	RunProbe func(ctx context.Context, argv []string, timeout time.Duration) Outcome
	Starts   map[string]StartSample
	GOOS     string
	Accepted func(key string) bool
}

// Expanded is a launch template expanded for one role.
type Expanded struct {
	Role string
	Argv []string
	// Stdin says the prompt goes on stdin (a reviewer template naming
	// neither {prompt} nor {prompt_file}).
	Stdin bool
}

// LiveResult is one role's live launch, judged.
type LiveResult struct {
	Role, Status, Detail string
	Tail                 []string
}

// Report is one agent's check.
type Report struct {
	Agent, Harness string
	Role           Role
	Uses           []string
	Program, Path  string
	Version        string
	Notes          []string
	Limits         []string
	Warnings       []string
	Problems       []string
	Argv           []Expanded
	Live           []LiveResult
	Status         string
}

// Used reports whether any station, gate or roster uses the agent.
func (r Report) Used() bool { return len(r.Uses) > 0 }

// ErrFailed is returned when a used agent fails.
var ErrFailed = errors.New("an agent in use cannot run as configured")

// ProbeLine is the line a live launch must answer with.
func ProbeLine(nonce string) string { return "SATELLE-PROBE " + nonce }

// ProbePrompt is a live launch's prompt.
func ProbePrompt(nonce string) string {
	return "Reply with exactly this line and nothing else: " + ProbeLine(nonce)
}

// NewNonce is a fresh probe name.
func NewNonce() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// Check checks every agent of o.Process, prints one line per agent (with
// its expanded launches, live results and problems beneath it) and a
// summary, and returns ErrFailed when an agent in use fails.
func Check(ctx context.Context, w io.Writer, o Options) ([]Report, error) {
	if o.LookPath == nil {
		o.LookPath = exec.LookPath
	}
	if o.Timeout <= 0 {
		o.Timeout = DefaultTimeout
	}
	u := Inventory(o.Process)
	names := slices.Sorted(maps.Keys(o.Process.Agents))
	reports := make([]Report, len(names))
	var wg sync.WaitGroup
	for i, name := range names {
		wg.Go(func() { reports[i] = checkAgent(ctx, o, u, name) })
	}
	wg.Wait()
	for _, r := range reports {
		Print(w, r)
	}
	return reports, Summarize(w, u, reports)
}

func checkAgent(ctx context.Context, o Options, u Usage, name string) Report {
	a := o.Process.Agents[name]
	r := Report{Agent: name, Harness: a.Harness, Role: u.Roles[name], Uses: u.UsesOf(name)}
	h, registered := Lookup(a.Harness)
	if len(a.Launch) > 0 {
		r.Program = a.Launch[0]
	}
	if r.Program == "" {
		r.Problems = append(r.Problems, fmt.Sprintf("agents.%s.launch is empty; declare its launch in agents.toml through a process item", name))
		r.Status = Fail
		return r
	}
	cli := CheckCLI(ctx, a.Harness, r.Program, o.LookPath)
	r.Path, r.Version = cli.Path, cli.Version
	switch {
	case cli.Missing:
		r.Problems = append(r.Problems, fmt.Sprintf("%s, or otherwise change agents.%s in agents.toml through a process item", cli.Problem, name))
	case cli.Problem != "":
		r.Problems = append(r.Problems, cli.Problem)
	case cli.Note != "":
		r.Notes = append(r.Notes, cli.Note)
	}
	// Every declared agent's launch is expanded and checked, an unused one
	// as a performer (as validate reads an agent no judge runner launches).
	if r.Role.Performer || !r.Role.Reviewer {
		r.Argv = append(r.Argv, r.expand(o, a, false))
	}
	if r.Role.Reviewer {
		r.Argv = append(r.Argv, r.expand(o, a, true))
	}
	var sample *StartSample
	if s, ok := o.Starts[name]; ok {
		sample = &s
	}
	r.limits(a, cmp.Or(o.GOOS, runtime.GOOS), sample)
	r.headlessPermission(o, a, u)
	if !r.Used() {
		r.Status = r.status()
		return r
	}
	if o.Live != nil && len(r.Problems) == 0 {
		if r.Role.Performer {
			r.Live = append(r.Live, judgeLive(ctx, o, a, h, registered, name, "performer"))
		}
		if r.Role.Reviewer {
			r.Live = append(r.Live, judgeLive(ctx, o, a, h, registered, name, "reviewer"))
		}
		if len(a.Probe) > 0 && o.RunProbe != nil {
			r.Live = append(r.Live, JudgeProbe(a, o.RunProbe(ctx, a.Probe, o.Timeout), o.Timeout))
		}
	}
	r.Status = r.status()
	return r
}

type CLI struct {
	Harness, Program, Path, Version string
	Missing                         bool
	Problem, Note                   string
}

func (c CLI) Line() string {
	if c.Problem != "" {
		return fmt.Sprintf("cli %s: %s", c.Harness, c.Problem)
	}
	line := fmt.Sprintf("cli %s: %s at %s (%s)", c.Harness, c.Program, c.Path, c.Version)
	if c.Note != "" {
		line += "; " + c.Note
	}
	return line
}

func CheckCLI(ctx context.Context, harness, program string, lookPath func(string) (string, error)) CLI {
	if lookPath == nil {
		lookPath = exec.LookPath
	}
	c := CLI{Harness: harness, Program: program}
	h, registered := Lookup(harness)
	path, err := lookPath(program)
	if err != nil {
		c.Path, c.Missing = "not found", true
		install := "install " + program
		if registered {
			install = fmt.Sprintf("install %s: %s", h.Name, h.Install)
		}
		c.Problem = fmt.Sprintf("%s not found on PATH; %s", program, install)
		return c
	}
	c.Path = path
	if abs, err := filepath.Abs(path); err == nil {
		c.Path = abs
	}
	version, verr := firstLine(ctx, c.Path, "--version")
	c.Version = version
	if version == "" {
		c.Version = fmt.Sprintf("(--version: %v)", verr)
	}
	if !registered {
		c.Note = fmt.Sprintf("harness not registered: identity unverified (%q)", harness)
		return c
	}
	ident := version
	if h.IdentityFlag != "--version" {
		ident, _ = firstLine(ctx, c.Path, h.IdentityFlag)
	}
	if !h.Identity.MatchString(ident) {
		c.Problem = fmt.Sprintf("found %s at %s, which is not %s (%s %s: %q); install %s: %s",
			program, c.Path, h.Name, program, h.IdentityFlag, ident, h.Name, h.Install)
	}
	return c
}

func (r *Report) headlessPermission(o Options, a kernel.Agent, u Usage) {
	d := kernel.HeadlessPermissionDiagnostic(r.Agent, a)
	if d == nil || o.Accepted != nil && o.Accepted(d.Key()) {
		return
	}
	for _, use := range u.Uses {
		if !slices.Contains(use.Agents, r.Agent) || !u.Stations[use.Name] {
			continue
		}
		r.Warnings = append(r.Warnings, fmt.Sprintf("station %s dispatches it: %s; repair: %s; or the owner accepts it: satelle advisory accept '%s' --why REASON",
			use.Name, d.Message, d.Suggestion, d.Key()))
	}
}

func (r Report) status() string {
	if len(r.Problems) > 0 {
		return Fail
	}
	status := Pass
	for _, l := range r.Live {
		switch l.Status {
		case Fail:
			return Fail
		case Unavailable:
			status = Unavailable
		}
	}
	return status
}

// expand expands the agent's launch as the driver (a performer) or the
// judge runner (a reviewer) would, with a sample prompt and a throwaway
// directory, and records any placeholder left unexpanded or a {settings}
// that cannot be supplied.
func (r *Report) expand(o Options, a kernel.Agent, reviewer bool) Expanded {
	nonce := "NONCE"
	dir := filepath.Join(os.TempDir(), "satelle-probe-"+nonce)
	prompt := ProbePrompt(nonce)
	headless, _ := a.HeadlessLaunch()
	role, launch := "performer", slices.Clone(headless)
	settings := o.Settings
	if reviewer {
		role, settings, launch = "reviewer", "", slices.Clone(a.Launch)
		if a.Harness == "claude" {
			l, err := kernel.ClaudeReviewLaunch(launch)
			if err != nil {
				r.Problems = append(r.Problems, fmt.Sprintf("reviewer launch: %v; remove --settings and --setting-sources from agents.%s.launch", err, r.Agent))
			} else {
				launch = l
			}
			settings = o.ReviewSettings
			if o.ReviewSettingsErr != nil {
				r.Problems = append(r.Problems, fmt.Sprintf("reviewer {settings} cannot be generated: %v", o.ReviewSettingsErr))
			}
		}
	}
	uses := func(ph string) bool {
		return slices.ContainsFunc(launch, func(s string) bool { return strings.Contains(s, ph) })
	}
	if uses("{settings}") {
		switch {
		case reviewer && a.Harness != "claude":
			r.Problems = append(r.Problems, fmt.Sprintf("{settings} expands to nothing for a %s reviewer (the judge runner supplies settings to claude only); remove it from agents.%s.launch", a.Harness, r.Agent))
		case !reviewer && !exists(settings):
			r.Problems = append(r.Problems, fmt.Sprintf("{settings} names %s, which does not exist for the applied revision %s; run satelle install --harness claude", orNone(settings), orNone(o.Revision)))
		}
	}
	values := map[string]string{
		"{prompt}": prompt, kernel.PromptFilePlaceholder: filepath.Join(dir, "prompt.md"), "{settings}": settings,
		"{session}": "probe-" + nonce, "{dir}": dir, "{context}": filepath.Join(dir, "prompt.md"),
		"{log}": filepath.Join(dir, "probe.log"), "{model}": a.Model, "{item}": "probe", "{epoch}": "0",
	}
	var pairs []string
	for _, ph := range kernel.LaunchPlaceholders(reviewer) {
		pairs = append(pairs, ph, values[ph])
	}
	rep := strings.NewReplacer(pairs...)
	argv := make([]string, len(launch))
	for i, arg := range launch {
		if reviewer && i == 0 {
			argv[i] = arg // the judge runner expands arguments, not the program
			continue
		}
		argv[i] = rep.Replace(arg)
	}
	// The template, not the expanded argv, is checked: a value (a Claude
	// reviewer's {settings} embeds station commands verbatim) may itself
	// hold text shaped like a placeholder.
	for _, ph := range unexpanded(launch, reviewer) {
		r.Problems = append(r.Problems, fmt.Sprintf("placeholder %s is left unexpanded in the %s launch (it expands only %s); use a literal or a supported placeholder in agents.%s.launch through a process item",
			ph, role, strings.Join(kernel.LaunchPlaceholders(reviewer), " "), r.Agent))
	}
	return Expanded{Role: role, Argv: argv, Stdin: reviewer && !uses("{prompt}") && !kernel.DeclaresPromptFile(launch)}
}

// unexpanded lists the placeholders of a launch template that the role's
// launcher leaves as they are: any it does not expand, and for a reviewer
// any in the program (the judge runner expands arguments only).
func unexpanded(launch []string, reviewer bool) []string {
	allowed := kernel.LaunchPlaceholders(reviewer)
	var out []string
	for i, arg := range launch {
		for _, ph := range kernel.UnexpandedPlaceholders([]string{arg}) {
			if (reviewer && i == 0 || !slices.Contains(allowed, ph)) && !slices.Contains(out, ph) {
				out = append(out, ph)
			}
		}
	}
	return out
}

// judgeLive runs one live launch and judges it: pass, unavailable, or a
// failure with its output's tail and the fix; a performer of a harness
// whose hooks this build runs also needs its hook's record of the session.
func judgeLive(ctx context.Context, o Options, a kernel.Agent, h Harness, registered bool, name, role string) LiveResult {
	nonce := NewNonce()
	p := Probe{Agent: name, Decl: a, Nonce: nonce, Prompt: ProbePrompt(nonce), Timeout: o.Timeout}
	var out Outcome
	if role == "performer" {
		out = o.Live.Performer(ctx, p)
	} else {
		out = o.Live.Reviewer(ctx, p)
	}
	l := Judge(p, out)
	l.Role = role
	fix := fmt.Sprintf("check the model and flags in agents.%s.launch", name)
	if registered {
		fix = fmt.Sprintf("sign in with %s, or %s", h.SignIn, fix)
	}
	if l.Status == Fail {
		l.Detail += "; fix: " + fix
		return l
	}
	if role == "performer" && l.Status == Pass {
		switch {
		case registered && h.Hooks && out.HookSession == "":
			l.Status = Fail
			l.Detail = fmt.Sprintf("the %s hook recorded no session for the probe (runtime/probes/%s.json); run satelle install --harness %s", h.Name, nonce, h.Name)
		case registered && h.Hooks:
			l.Detail = "hook recorded session " + out.HookSession
		default:
			l.Detail = "unverified: no hook for " + a.Harness
		}
	}
	return l
}

// Judge decides a live launch: unavailable when it exits 75 or its first
// line is SATELLE-WAIT (or its output matches the agent's unavailable
// patterns, as the judge runner reads them); a failure when it could not
// start, outlived its timeout, exited non-zero or answered without the
// probe's line; else a pass.
func Judge(p Probe, out Outcome) LiveResult {
	tail := Tail(out.Output, 20)
	cause, reset, wait := kernel.WaitLine(out.Output)
	switch {
	case out.TimedOut:
		return LiveResult{Status: Fail, Detail: fmt.Sprintf("timeout after %s", p.Timeout), Tail: tail}
	case out.Exit == 75 || wait:
		if !wait {
			cause = kernel.CauseQuota
		}
		return LiveResult{Status: Unavailable, Detail: fmt.Sprintf("unavailable (%s) until %s", cause, orNone(reset))}
	case out.Err != nil && out.Exit < 0:
		return LiveResult{Status: Fail, Detail: fmt.Sprintf("could not start: %v", out.Err), Tail: tail}
	case out.Exit != 0:
		if c := p.Decl.Unavailable.Match(string(out.Output)); c != "" {
			return LiveResult{Status: Unavailable, Detail: fmt.Sprintf("unavailable (%s) until %s", c, "its cooldown passes")}
		}
		return LiveResult{Status: Fail, Detail: fmt.Sprintf("exit %d", out.Exit), Tail: tail}
	case out.Err != nil:
		return LiveResult{Status: Fail, Detail: out.Err.Error(), Tail: tail}
	case !Answered(out.Output, p.Prompt, p.Nonce):
		return LiveResult{Status: Fail, Detail: "wrong answer", Tail: tail}
	}
	return LiveResult{Status: Pass}
}

// JudgeProbe decides a run of agent a's declared probe: a pass on exit 0;
// unavailable when it exits 75, its first line is SATELLE-WAIT or its
// output matches the agent's unavailable patterns (the driver would cool
// the agent again); otherwise a failure with its output's tail.
func JudgeProbe(a kernel.Agent, out Outcome, timeout time.Duration) LiveResult {
	l := LiveResult{Role: "probe"}
	tail := Tail(out.Output, 20)
	cause, reset, wait := kernel.WaitLine(out.Output)
	argv := strings.Join(a.Probe, " ")
	switch {
	case out.TimedOut:
		l.Status, l.Detail, l.Tail = Fail, fmt.Sprintf("probe %q: timeout after %s", argv, timeout), tail
	case out.Exit == 75 || wait:
		if !wait {
			cause = kernel.CauseQuota
		}
		l.Status, l.Detail = Unavailable, fmt.Sprintf("unavailable (%s) until %s", cause, orNone(reset))
	case out.Err != nil && out.Exit < 0:
		l.Status, l.Detail, l.Tail = Fail, fmt.Sprintf("probe %q could not start: %v; fix the probe in agents.toml through a process item", argv, out.Err), tail
	case out.Exit != 0:
		if c := a.Unavailable.Match(string(out.Output)); c != "" {
			l.Status, l.Detail = Unavailable, fmt.Sprintf("unavailable (%s) until its cooldown passes", c)
			break
		}
		l.Status, l.Detail, l.Tail = Fail, fmt.Sprintf("probe %q exited %d; the driver would keep the agent cooling", argv, out.Exit), tail
	default:
		l.Status, l.Detail = Pass, fmt.Sprintf("probe %q exited 0", argv)
	}
	return l
}

// Answered reports whether output holds the probe's line other than in an
// echo of the prompt itself.
func Answered(output []byte, prompt, nonce string) bool {
	return strings.Contains(strings.ReplaceAll(string(output), prompt, ""), ProbeLine(nonce))
}

// Tail is the last n lines of output.
func Tail(output []byte, n int) []string {
	lines := strings.Split(strings.TrimRight(string(output), "\n"), "\n")
	if len(lines) == 1 && lines[0] == "" {
		return nil
	}
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return lines
}

// Print writes an agent's line and the lines beneath it.
func Print(w io.Writer, r Report) {
	uses := strings.Join(r.Uses, ",")
	if uses == "" {
		uses = "unused"
	}
	status := r.Status
	if status == Unavailable {
		for _, l := range r.Live {
			if l.Status == Unavailable {
				status = l.Detail
				break
			}
		}
	}
	fmt.Fprintf(w, "agent %s harness=%s role=%s uses=%s program=%s path=%s version=%q %s\n",
		r.Agent, orNone(r.Harness), r.Role, uses, orNone(r.Program), orNone(r.Path), r.Version, status)
	for _, n := range r.Notes {
		fmt.Fprintf(w, "  note: %s\n", n)
	}
	for _, l := range r.Limits {
		fmt.Fprintf(w, "  %s\n", l)
	}
	for _, warn := range r.Warnings {
		fmt.Fprintf(w, "  warning: %s\n", warn)
	}
	for _, e := range r.Argv {
		stdin := ""
		if e.Stdin {
			stdin = " (prompt on stdin)"
		}
		fmt.Fprintf(w, "  %s argv: %q%s\n", e.Role, e.Argv, stdin)
	}
	for _, p := range r.Problems {
		fmt.Fprintf(w, "  fail: %s\n", p)
	}
	for _, l := range r.Live {
		switch {
		case l.Status == Unavailable:
			fmt.Fprintf(w, "  live %s: %s\n", l.Role, l.Detail)
		case l.Detail != "":
			fmt.Fprintf(w, "  live %s: %s: %s\n", l.Role, l.Status, l.Detail)
		default:
			fmt.Fprintf(w, "  live %s: %s\n", l.Role, l.Status)
		}
		if len(l.Tail) > 0 {
			fmt.Fprintf(w, "    last %d lines of output:\n", len(l.Tail))
			for _, t := range l.Tail {
				fmt.Fprintf(w, "    | %s\n", t)
			}
		}
	}
}

// Summarize writes the summary: counts, and each failing agent in use with
// the stations, gates and rosters it would leave without an agent (every
// agent able to serve them fails). It returns ErrFailed when an agent in
// use fails; an unused agent never changes the result.
func Summarize(w io.Writer, u Usage, reports []Report) error {
	status := map[string]string{}
	counts := map[string]int{}
	for _, r := range reports {
		status[r.Agent] = r.Status
		if !r.Used() {
			counts["unused"]++
			continue
		}
		counts[r.Status]++
	}
	fmt.Fprintf(w, "summary: %d pass, %d fail, %d unavailable, %d unused\n", counts[Pass], counts[Fail], counts[Unavailable], counts["unused"])
	failed := false
	for _, r := range reports {
		if !r.Used() || r.Status != Fail {
			continue
		}
		failed = true
		var orphaned []string
		for _, use := range u.Uses {
			if !slices.Contains(use.Agents, r.Agent) {
				continue
			}
			if !slices.ContainsFunc(use.Agents, func(a string) bool { s, ok := status[a]; return ok && s != Fail }) {
				orphaned = append(orphaned, use.Name)
			}
		}
		if len(orphaned) == 0 {
			fmt.Fprintf(w, "fail: %s (other agents still serve %s)\n", r.Agent, strings.Join(r.Uses, ", "))
		} else {
			fmt.Fprintf(w, "fail: %s leaves without an agent: %s\n", r.Agent, strings.Join(orphaned, ", "))
		}
	}
	if failed {
		return ErrFailed
	}
	return nil
}

// firstLine runs path with flag directly (no shell) within VersionTimeout
// and returns the first non-empty line of its output.
func firstLine(ctx context.Context, path, flag string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, VersionTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, flag)
	cmd.WaitDelay = time.Second
	out, err := cmd.CombinedOutput()
	for _, line := range strings.Split(string(out), "\n") {
		if line = strings.TrimSpace(line); line != "" {
			return line, err
		}
	}
	if err == nil && ctx.Err() != nil {
		err = ctx.Err()
	}
	if err == nil {
		err = errors.New("no output")
	}
	return "", err
}

func exists(path string) bool {
	if path == "" {
		return false
	}
	_, err := os.Stat(path)
	return err == nil
}

func orNone(s string) string {
	if s == "" {
		return "none"
	}
	return s
}
