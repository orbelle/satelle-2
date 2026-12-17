package driver

import (
	"context"
	"errors"
	"io"
	"os/exec"
	"time"

	"github.com/orbelle/satelle/v2/kernel"
)

// ProbeResult is how a probe launch ended.
type ProbeResult struct {
	// Argv is the expanded launch that ran.
	Argv []string
	// Exit is the session's exit status, -1 when it did not exit itself.
	Exit     int
	TimedOut bool
	// Err is a launch that did not start or a session that failed other
	// than by its exit status.
	Err error
}

// Probe launches agent's exact launch template, expanded with v, through
// the headless launcher's own start path (start: its own process group,
// the session gate, output appended to log) in dir with env added, and
// waits for it at most timeout (satelle doctor --agents --live). On a
// timeout, a cancelled ctx and after any exit, the whole process group is
// stopped, so nothing the probe started is left running. No ledger is
// touched: the session is registered with nothing.
func Probe(ctx context.Context, agent kernel.Agent, v Vars, dir string, env []string, log io.Writer, timeout time.Duration) ProbeResult {
	plan := Resolve(kernel.Launcher{Name: kernel.Headless}, agent, v, nil)
	r := ProbeResult{Argv: plan.Start, Exit: -1}
	p, out, err := start(ctx, plan, dir, env, log, func(int) error { return nil })
	if out != started {
		r.Err = err
		if r.Err == nil {
			r.Err = errors.New("the probe did not start")
		}
		return r
	}
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case <-p.exited:
	case <-timer.C:
		r.TimedOut = true
	case <-ctx.Done():
		r.Err = ctx.Err()
	}
	stopGroup(context.WithoutCancel(ctx), p.group)
	<-p.exited
	if r.TimedOut || r.Err != nil {
		return r
	}
	var exit *exec.ExitError
	switch {
	case p.err == nil:
		r.Exit = 0
	case errors.As(p.err, &exit) && exit.ExitCode() >= 0:
		r.Exit = exit.ExitCode()
	default:
		r.Err = p.err
	}
	return r
}

// ProbeVars sets the prompt placeholders for a probe as a session's are
// set: the prompt inline (or a pointer, were it too large), {prompt_file}
// and {context} the file holding it.
func (v *Vars) ProbeVars(agent kernel.Agent, prompt, file string) {
	v.promptVars(agent, prompt, file)
	v.Context = file
}
