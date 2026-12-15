package driver

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/orbelle/satelle/v2/kernel"
)

// Launchers are substrate (SPEC 8.2): agents.toml declares how a session
// starts, in a terminal manager (so the operator can attach and restart it)
// or headless. The kernel knows neither by name; it expands the declared
// commands.

// Vars are the placeholders a launch or launcher command may use.
type Vars struct {
	Prompt, Settings, Session, Dir, Context, Log, Model, Item string
	Epoch                                                     uint64
}

func (v Vars) expand(arg string) string {
	r := strings.NewReplacer("{prompt}", v.Prompt, "{settings}", v.Settings, "{session}", v.Session, "{dir}", v.Dir,
		"{context}", v.Context, "{log}", v.Log, "{model}", v.Model, "{item}", v.Item, "{epoch}", fmt.Sprint(v.Epoch))
	return r.Replace(arg)
}

// Plan is a resolved launch: the launcher used, the command to start and,
// for a launcher whose sessions live on, the liveness probe.
type Plan struct {
	Launcher string   `json:"launcher"`
	Start    []string `json:"start"`
	Alive    []string `json:"alive,omitempty"`
	Stop     []string `json:"stop,omitempty"`
	// Fallback says why the default launcher was not used.
	Fallback string `json:"fallback,omitempty"`
}

// Resolve expands the agent's launch command and the launcher's start
// command. env is the session's identity: headless sessions inherit it from
// the driver; a declared launcher may start the program elsewhere (a
// terminal manager's server), so there the launch command is wrapped in env.
func Resolve(l kernel.Launcher, agent kernel.Agent, v Vars, env []string) Plan {
	launch := make([]string, 0, len(agent.Launch))
	for _, a := range agent.Launch {
		launch = append(launch, v.expand(a))
	}
	p := Plan{Launcher: l.Name}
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
// session itself, or a launcher's start command) and, for a launcher whose
// sessions live on, the probe that says whether it still lives and the
// command that stops it.
type process struct {
	cmd         *exec.Cmd
	done        chan error
	alive, stop []string
	dir         string
}

// launch starts plan, and the fallback only after plan definitely did not
// start and ctx is not cancelled: a launcher that failed after its session
// may have started is asked by session (its alive probe), and while that is
// unknown nothing else is launched, so a lease never has two sessions.
// record is called before each start with the plan about to start, so the
// ledger names a session before it can exist.
func launch(ctx context.Context, plan Plan, fallback *Plan, dir string, env []string, log io.Writer, record func(Plan) error) (*process, Plan, outcome, error) {
	if err := record(plan); err != nil {
		return nil, plan, notStarted, err
	}
	p, out, err := start(ctx, plan, dir, env, log)
	if out != notStarted || fallback == nil || fallback.Launcher == plan.Launcher || ctx.Err() != nil {
		return p, plan, out, err
	}
	fb := *fallback
	fb.Fallback = fmt.Sprintf("launcher %s did not start: %v", plan.Launcher, err)
	if err := record(fb); err != nil {
		return nil, fb, notStarted, err
	}
	p, out, err = start(ctx, fb, dir, env, log)
	return p, fb, out, err
}

// start runs the plan's start command in dir (its own process group) with
// env added, its output appended to log. A start command that cannot be
// run did not start. For a launcher with a liveness probe the start command
// must exit 0 within startLimit; when it fails, times out or is cancelled,
// only the client is killed (a session it handed to the manager lives on)
// and the probe decides: live is started, absent did not start, unknown is
// ambiguous.
func start(ctx context.Context, plan Plan, dir string, env []string, log io.Writer) (*process, outcome, error) {
	if len(plan.Start) == 0 {
		return nil, notStarted, errors.New("empty launch command")
	}
	if err := ctx.Err(); err != nil {
		return nil, notStarted, err
	}
	cmd := exec.Command(plan.Start[0], plan.Start[1:]...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), env...)
	cmd.Stdout, cmd.Stderr = log, log
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		return nil, notStarted, err
	}
	p := &process{cmd: cmd, done: make(chan error, 1), alive: plan.Alive, stop: plan.Stop, dir: dir}
	go func() { p.done <- cmd.Wait() }()
	if !p.detached() {
		return p, started, nil
	}
	var failed error
	select {
	case err := <-p.done:
		if err == nil {
			return p, started, nil
		}
		failed = fmt.Errorf("%s: %w", plan.Start[0], err)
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
// by whether it has exited.
func (p *process) state(ctx context.Context) state {
	if p.detached() {
		return probe(ctx, p.alive, p.dir)
	}
	select {
	case err := <-p.done:
		p.done <- err // keep it for the supervisor
		return absent
	default:
		return live
	}
}

// terminate stops a session the driver no longer owns and reports what is
// known of it afterwards: a child's process group is signalled, a
// launcher-held session is stopped with the launcher's stop command (one
// without stop cannot be stopped by the driver).
func (p *process) terminate(ctx context.Context) state {
	if p.detached() {
		if len(p.stop) > 0 {
			c, cancel := context.WithTimeout(ctx, probeLimit)
			_ = exec.CommandContext(c, p.stop[0], p.stop[1:]...).Run()
			cancel()
		}
		return settle(ctx, func() state { return p.state(ctx) })
	}
	pid := p.cmd.Process.Pid
	_ = syscall.Kill(-pid, syscall.SIGTERM)
	select {
	case err := <-p.done:
		p.done <- err
		return absent
	case <-time.After(stopGrace):
	}
	_ = syscall.Kill(-pid, syscall.SIGKILL)
	select {
	case err := <-p.done:
		p.done <- err
		return absent
	case <-time.After(stopGrace):
		return live
	}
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

// pidState is what is known of a session the driver started as a child,
// from its pid file: live only while that pid is a process carrying the
// session's SATELLE_SESSION (so a reused pid is not mistaken for it).
func pidState(pidfile, session string) (state, int) {
	b, err := os.ReadFile(pidfile)
	if errors.Is(err, fs.ErrNotExist) {
		return absent, 0
	}
	if err != nil {
		return unknown, 0
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(b)))
	if err != nil || pid <= 0 {
		return unknown, 0
	}
	env, err := os.ReadFile(fmt.Sprintf("/proc/%d/environ", pid))
	switch {
	case err == nil:
		if slices.Contains(strings.Split(string(env), "\x00"), "SATELLE_SESSION="+session) {
			return live, pid
		}
		return absent, 0 // another process, or one already exited
	case errors.Is(err, fs.ErrNotExist):
		if _, e := os.Stat("/proc/self"); e == nil {
			return absent, 0
		}
	}
	// No /proc: only the pid's existence can be read.
	switch err := syscall.Kill(pid, 0); {
	case err == nil || errors.Is(err, syscall.EPERM):
		return live, pid
	case errors.Is(err, syscall.ESRCH):
		return absent, 0
	}
	return unknown, 0
}
