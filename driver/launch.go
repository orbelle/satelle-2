package driver

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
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
	return p
}

// Choose picks the launcher for agent: its own, else the default; the
// fallback (headless when undeclared) when that launcher's program is not
// installed. A start failure falls back at launch time (Session.start).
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

// process is one started session: the child the driver waits for (the
// session itself, or a launcher's start command) and, for a launcher whose
// sessions live on, the probe that says it still lives.
type process struct {
	cmd   *exec.Cmd
	done  chan error
	alive []string
	dir   string
}

// start runs the plan's start command in dir with env added, its output
// appended to log. For a launcher with a liveness probe the start command
// must exit 0 within startLimit: the session then lives in the launcher.
func start(ctx context.Context, plan Plan, dir string, env []string, log io.Writer) (*process, error) {
	if len(plan.Start) == 0 {
		return nil, errors.New("empty launch command")
	}
	cmd := exec.Command(plan.Start[0], plan.Start[1:]...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), env...)
	cmd.Stdout, cmd.Stderr = log, log
	cmd.Stdin = nil
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	p := &process{cmd: cmd, done: make(chan error, 1), alive: plan.Alive, dir: dir}
	go func() { p.done <- cmd.Wait() }()
	if len(plan.Alive) == 0 {
		return p, nil
	}
	select {
	case err := <-p.done:
		if err != nil {
			return nil, fmt.Errorf("%s: %w", plan.Start[0], err)
		}
		return p, nil
	case <-time.After(startLimit):
		_ = cmd.Process.Kill()
		return nil, fmt.Errorf("%s did not return within %s", plan.Start[0], startLimit)
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

const startLimit = time.Minute

// lives reports whether a launcher-held session still lives (its probe
// exits 0 within probeLimit).
func (p *process) lives(ctx context.Context) bool {
	ctx, cancel := context.WithTimeout(ctx, probeLimit)
	defer cancel()
	cmd := exec.CommandContext(ctx, p.alive[0], p.alive[1:]...)
	cmd.Dir = p.dir
	return cmd.Run() == nil
}

const probeLimit = 30 * time.Second

// detached reports whether the session outlives the start command.
func (p *process) detached() bool { return len(p.alive) > 0 }
