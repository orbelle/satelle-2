package driver

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/kernel"
)

// Launchers are substrate (SPEC 8.2): agents.toml declares how a session
// starts, in a terminal manager (so the operator can attach and restart it)
// or headless. The kernel knows neither by name; it expands the declared
// commands.

// Vars are the placeholders a launch or launcher command may use.
type Vars struct {
	Prompt, Settings, Session, Dir, Context, Log, Model, Item string
	// PromptFile is the file holding the full prompt ({prompt_file}).
	PromptFile string
	Epoch      uint64
}

// performerContract restates, in a pointer prompt, what a performer's
// full prompt asks of it at the end.
const performerContract = "Work the station as that file describes, using the satelle commands it lists, and end as it says " +
	"(satelle done when the work is presented, satelle fault or satelle ask when it cannot be)."

func (v *Vars) promptVars(agent kernel.Agent, prompt, file string) string {
	v.Prompt, v.PromptFile = prompt, file
	limit := agent.ArgLimit()
	if _, pointer := kernel.PromptPlan(agent.Launch, prompt, limit.Bytes); pointer {
		v.Prompt = kernel.PromptPointer(file, len(prompt), performerContract)
		return kernel.PromptByFile(kernel.PromptArgBytes(agent.Launch, prompt), limit.Bytes)
	}
	return ""
}

type Fit struct {
	Vars     Vars
	Plan     Plan
	Exec     int
	Delivery string
	Refused  string
}

func FitLaunch(l kernel.Launcher, agent kernel.Agent, v Vars, prompt, file string, env, environ []string) Fit {
	fit := Fit{Vars: v}
	fit.Delivery = fit.Vars.promptVars(agent, prompt, file)
	measure := func() {
		fit.Plan = Resolve(l, agent, fit.Vars, env)
		fit.Exec = kernel.ExecBytes(execArgv(fit.Plan), append(slices.Clone(environ), env...))
	}
	measure()
	argMax, known := kernel.HostArgMax()
	if !known || fit.Exec <= argMax.Bytes {
		return fit
	}
	if fit.Vars.Prompt == prompt && kernel.DeclaresPrompt(agent.Launch) {
		fit.Delivery = "prompt by file: " + kernel.OverArgMax(fit.Exec, argMax)
		fit.Vars.Prompt = kernel.PromptPointer(file, len(prompt), performerContract)
		measure()
	}
	if fit.Exec > argMax.Bytes {
		fit.Refused = kernel.OverArgMax(fit.Exec, argMax) + " with the prompt by file"
	}
	return fit
}

func execArgv(p Plan) []string {
	if len(p.Alive) > 0 {
		return p.Start
	}
	return append([]string{"/bin/sh", "-c", SessionGate, "satelle-session"}, p.Start...)
}

func (v Vars) expand(arg string) string {
	r := strings.NewReplacer("{prompt}", v.Prompt, kernel.PromptFilePlaceholder, v.PromptFile, "{settings}", v.Settings, "{session}", v.Session, "{dir}", v.Dir,
		"{context}", v.Context, "{log}", v.Log, "{model}", v.Model, "{item}", v.Item, "{epoch}", fmt.Sprint(v.Epoch))
	return r.Replace(arg)
}

func memberAgent(agent kernel.Agent, member string) kernel.Agent {
	if member == "self" || agent.Harness != "claude" {
		return agent
	}
	agent.Launch = kernel.ClaudeMemberLaunch(agent.Launch)
	return agent
}

// Plan is a resolved launch: the launcher used, the command to start and,
// for a launcher whose sessions live on, the liveness probe.
type Plan struct {
	Launcher string   `json:"launcher"`
	Start    []string `json:"start"`
	Alive    []string `json:"alive,omitempty"`
	Stop     []string `json:"stop,omitempty"`
	// Fallback says why the default launcher was not used.
	Fallback string             `json:"fallback,omitempty"`
	Mode     *kernel.ModeChange `json:"mode,omitempty"`
}

// Resolve expands the agent's launch command and the launcher's start
// command. env is the session's identity: headless sessions inherit it from
// the driver; a declared launcher may start the program elsewhere (a
// terminal manager's server), so there the launch command is wrapped in env.
func Resolve(l kernel.Launcher, agent kernel.Agent, v Vars, env []string) Plan {
	template, mode := agent.HeadlessLaunch()
	launch := make([]string, 0, len(template))
	for _, a := range template {
		launch = append(launch, v.expand(a))
	}
	p := Plan{Launcher: l.Name, Mode: mode}
	if l.Name == kernel.Headless {
		p.Start = launch
		return p
	}
	wrapped := append(append([]string{"env"}, env...), launch...)
	for _, a := range l.Start {
		if a == "{launch}" {
			p.Start = append(p.Start, wrapped...)
			continue
		}
		p.Start = append(p.Start, v.expand(a))
	}
	for _, a := range l.Alive {
		p.Alive = append(p.Alive, v.expand(a))
	}
	for _, a := range l.Stop {
		p.Stop = append(p.Stop, v.expand(a))
	}
	return p
}

// Choose picks the launcher for agent: its own, else the default; the
// fallback (headless when undeclared) when that launcher's program is not
// installed. A definite start failure falls back at launch time (launch).
func Choose(set kernel.LauncherSet, agent kernel.Agent, installed func([]string) bool) (kernel.Launcher, kernel.Launcher, string) {
	name := cmpOr(agent.Launcher, set.Default)
	fallback, _ := set.Get(cmpOr(set.Fallback, kernel.Headless))
	l, ok := set.Get(name)
	switch {
	case !ok:
		return fallback, fallback, fmt.Sprintf("launcher %q is not declared", name)
	case l.Name != kernel.Headless && !installed(l.Start):
		return fallback, fallback, fmt.Sprintf("launcher %s is not installed (%s not found)", l.Name, firstOr(l.Start, "?"))
	}
	return l, fallback, ""
}

// state is what is known of a session: it lives, it is gone, or a probe
// could not tell.
type state int

const (
	absent state = iota
	live
	unknown
)

func (s state) String() string { return [...]string{"absent", "live", "unknown"}[s] }

// outcome is how a start attempt ended: the session started, it definitely
// did not (the only case that permits the fallback), or the launcher failed
// in a way that leaves the session's existence unknown.
type outcome int

const (
	started outcome = iota
	notStarted
	ambiguous
)

// process is one started session: the child the driver started (the
// session itself, in its own process group, or a launcher's start command)
// and, for a launcher whose sessions live on, the probe that says whether
// it still lives and the command that stops it.
type process struct {
	cmd         *exec.Cmd
	group       int           // the child's process group (its leader's pid)
	exited      chan struct{} // closed when the started command exits
	err         error         // its exit, once exited is closed
	alive, stop []string
	dir         string
	// adopted marks a session another driver process started and this one
	// adopted after a restart (adopted): it owns no child to wait for, so
	// its process group, or its launcher's probe, is polled instead.
	adopted bool
}

// adoptedProcess is the handle of a recorded session this driver did not
// start: a child's process group, or a launcher-held session's probe, stop
// command and directory. Nothing is waited for; it is polled (polled).
func adoptedProcess(r *factory.Run) *process {
	return &process{group: r.Group, alive: r.Alive, stop: r.Stop, dir: r.Dir, adopted: true}
}

// polled reports whether the session's end is learnt by polling (a
// launcher-held session, or one adopted from an earlier driver) rather
// than by waiting for the child this driver started.
func (p *process) polled() bool { return p.detached() || p.adopted }

// SessionGate holds a child session at its first instruction until the driver has
// registered its process group: the child reads a line on fd 3 and only
// then runs the session's command; if the driver dies first, the read sees
// end of file and the child exits without working.
const SessionGate = `IFS= read -r go <&3 || exit 111; exec 3<&-; exec "$@"`

// launch starts plan, and the fallback only after plan definitely did not
// start and ctx is not cancelled: a launcher that failed after its session
// may have started is asked by session (its alive probe), and while that is
// unknown nothing else is launched, so a lease never has two sessions.
// record is called before each start with the plan about to start, so the
// ledger names a session before it can exist; register is called with a
// child's process group before the child may work.
func launch(ctx context.Context, plan Plan, fallback *Plan, dir string, env []string, log io.Writer, record func(Plan) error, register func(int) error) (*process, Plan, outcome, error) {
	if err := record(plan); err != nil {
		return nil, plan, notStarted, err
	}
	p, out, err := start(ctx, plan, dir, env, log, register)
	if out != notStarted || fallback == nil || fallback.Launcher == plan.Launcher || ctx.Err() != nil {
		return p, plan, out, err
	}
	fb := *fallback
	fb.Fallback = fmt.Sprintf("launcher %s did not start: %v", plan.Launcher, err)
	if err := record(fb); err != nil {
		return nil, fb, notStarted, err
	}
	p, out, err = start(ctx, fb, dir, env, log, register)
	return p, fb, out, err
}

// start runs the plan's start command in dir (its own process group) with
// env added, its output appended to log. A start command that cannot be
// found did not start. A session started as a child is held at the gate
// until register records its process group; a failed registration kills
// it unstarted. For a launcher with a liveness probe the start command
// must exit 0 within startLimit; when it fails, times out or is cancelled,
// only the client is killed (a session it handed to the manager lives on)
// and the probe decides: live is started, absent did not start, unknown is
// ambiguous.
func start(ctx context.Context, plan Plan, dir string, env []string, log io.Writer, register func(int) error) (*process, outcome, error) {
	if len(plan.Start) == 0 {
		return nil, notStarted, errors.New("empty launch command")
	}
	if err := ctx.Err(); err != nil {
		return nil, notStarted, err
	}
	if _, err := exec.LookPath(plan.Start[0]); err != nil {
		return nil, notStarted, err
	}
	p := &process{exited: make(chan struct{}), alive: plan.Alive, stop: plan.Stop, dir: dir}
	var cmd *exec.Cmd
	var release *os.File
	if p.detached() {
		cmd = exec.Command(plan.Start[0], plan.Start[1:]...)
	} else {
		r, w, err := os.Pipe()
		if err != nil {
			return nil, notStarted, err
		}
		defer r.Close()
		release = w
		cmd = exec.Command("/bin/sh", append([]string{"-c", SessionGate, "satelle-session"}, plan.Start...)...)
		cmd.ExtraFiles = []*os.File{r}
	}
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), env...)
	cmd.Stdout, cmd.Stderr = log, log
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		if release != nil {
			release.Close()
		}
		return nil, notStarted, err
	}
	p.cmd, p.group = cmd, cmd.Process.Pid
	go func() { p.err = cmd.Wait(); close(p.exited) }()
	if !p.detached() {
		if err := register(p.group); err != nil {
			release.Close()
			_ = syscall.Kill(-p.group, syscall.SIGKILL)
			<-p.exited
			return nil, notStarted, fmt.Errorf("the session could not be registered: %w", err)
		}
		_, _ = release.WriteString("go\n")
		release.Close()
		return p, started, nil
	}
	var failed error
	select {
	case <-p.exited:
		if p.err == nil {
			return p, started, nil
		}
		failed = fmt.Errorf("%s: %w", plan.Start[0], p.err)
	case <-time.After(startLimit):
		_ = cmd.Process.Kill()
		failed = fmt.Errorf("%s did not return within %s", plan.Start[0], startLimit)
	case <-ctx.Done():
		_ = cmd.Process.Kill()
		failed = ctx.Err()
	}
	switch p.state(context.WithoutCancel(ctx)) {
	case live:
		fmt.Fprintf(log, "satelle: the start command failed (%v) but the session lives\n", failed)
		return p, started, nil
	case absent:
		return nil, notStarted, failed
	}
	return p, ambiguous, failed
}

const startLimit = time.Minute

// state probes a session: a launcher-held one by its alive probe, a child
// by its whole process group (a worker that outlived the leader counts).
func (p *process) state(ctx context.Context) state {
	if p.detached() {
		return probe(ctx, p.alive, p.dir)
	}
	return groupState(p.group)
}

// terminate stops a session and reports what is known of it afterwards: a
// child's whole process group is signalled (TERM, then KILL) until none of
// it is left; a launcher-held session is stopped with the launcher's stop
// command (one without stop cannot be stopped by the driver).
func (p *process) terminate(ctx context.Context) state {
	if p.detached() {
		return stopHeld(ctx, p.alive, p.stop, p.dir)
	}
	return stopGroup(ctx, p.group)
}

// groupState is what is known of a process group: live while any process
// is in it.
func groupState(group int) state {
	if group <= 0 {
		return unknown
	}
	switch err := syscall.Kill(-group, 0); {
	case err == nil || errors.Is(err, syscall.EPERM):
		return live
	case errors.Is(err, syscall.ESRCH):
		return absent
	}
	return unknown
}

// stopGroup signals a whole process group, TERM then KILL, and waits until
// none of it is left.
func stopGroup(ctx context.Context, group int) state {
	get := func() state { return groupState(group) }
	if s := get(); s != live {
		return s
	}
	_ = syscall.Kill(-group, syscall.SIGTERM)
	if s := settle(ctx, get); s != live {
		return s
	}
	_ = syscall.Kill(-group, syscall.SIGKILL)
	return settle(ctx, get)
}

// stopHeld stops a launcher-held session with its stop command and probes
// until it is gone.
func stopHeld(ctx context.Context, alive, stop []string, dir string) state {
	get := func() state { return probe(ctx, alive, dir) }
	if s := get(); s != live {
		return s
	}
	if len(stop) > 0 {
		c, cancel := context.WithTimeout(ctx, probeLimit)
		cmd := exec.CommandContext(c, stop[0], stop[1:]...)
		if isDir(dir) {
			cmd.Dir = dir // the recorded Run.Dir, as the probe runs in
		}
		_ = cmd.Run()
		cancel()
	}
	return settle(ctx, get)
}

const stopGrace = 5 * time.Second

// settle polls get until it reports the session gone or stopGrace passes.
func settle(ctx context.Context, get func() state) state {
	deadline := time.Now().Add(stopGrace)
	for {
		s := get()
		if s == absent || time.Now().After(deadline) || ctx.Err() != nil {
			return s
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// probe runs a launcher's alive probe: exit 0 is live, exit 1 is absent,
// anything else (another exit, a failure to run, a timeout) is unknown.
func probe(ctx context.Context, argv []string, dir string) state {
	ctx, cancel := context.WithTimeout(ctx, probeLimit)
	defer cancel()
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	if info, err := os.Stat(dir); err == nil && info.IsDir() {
		cmd.Dir = dir
	}
	err := cmd.Run()
	var exit *exec.ExitError
	switch {
	case err == nil:
		return live
	case ctx.Err() != nil:
		return unknown
	case errors.As(err, &exit) && exit.ExitCode() == 1:
		return absent
	}
	return unknown
}

const probeLimit = 30 * time.Second

// detached reports whether the session outlives the start command.
func (p *process) detached() bool { return len(p.alive) > 0 }
