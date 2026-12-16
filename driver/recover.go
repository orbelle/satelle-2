package driver

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/policy"
)

// Back to the primary (SPEC 22.3 decision 5). A cooling agent is offered
// no work until its reset or cooldown passes (Select drops it). Then, when
// a station wants it and it declares a probe, the driver runs the probe
// once before selecting: exit 0 records agent.recovered and the agent is
// selected as before; any other end records agent.unavailable (role probe,
// the cause read from the probe's output) and the agent cools again with
// its cooldown doubled. Without a probe its next real launch is the test
// (factory: a session that binds, or a verdict, records agent.recovered).
// Every selection tries the primary first, so the next station or round
// after a recovery goes back to it; a session running on a backup is never
// interrupted.

// DefaultProbeTimeout bounds one probe run (Driver.ProbeTimeout).
const DefaultProbeTimeout = 2 * time.Minute

// maxProbeOutput is how much of a probe's output is kept as its blob.
const maxProbeOutput = 1 << 20

// ProbeOutcome is how a probe command ended.
type ProbeOutcome struct {
	// Output is its combined stdout and stderr (at most 1 MiB).
	Output []byte
	// Exit is its exit status, -1 when it did not exit itself.
	Exit     int
	TimedOut bool
	// Err is a probe that could not start, or failed other than by its
	// exit status.
	Err error
}

// RunProbe runs an agent's probe command (argv, as declared: no
// placeholders) in dir, in its own process group, and waits at most
// timeout; on a timeout or a cancelled ctx the whole group is stopped.
func RunProbe(ctx context.Context, argv []string, dir string, timeout time.Duration) ProbeOutcome {
	o := ProbeOutcome{Exit: -1}
	if len(argv) == 0 || argv[0] == "" {
		o.Err = errors.New("the agent declares no probe")
		return o
	}
	if timeout <= 0 {
		timeout = DefaultProbeTimeout
	}
	var out limitedBuffer
	out.limit = maxProbeOutput
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Dir = dir
	cmd.Stdout, cmd.Stderr = &out, &out
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		o.Err = err
		o.Output = []byte(err.Error())
		return o
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	var err error
	select {
	case err = <-done:
	case <-timer.C:
		o.TimedOut = true
	case <-ctx.Done():
		o.Err = ctx.Err()
	}
	if o.TimedOut || o.Err != nil {
		stopGroup(context.WithoutCancel(ctx), cmd.Process.Pid)
		<-done
		o.Output = out.Bytes()
		return o
	}
	o.Output = out.Bytes()
	if code, ok := exitCode(err); ok {
		o.Exit = code
	} else {
		o.Err = err
	}
	return o
}

// limitedBuffer keeps the first limit bytes written to it.
type limitedBuffer struct {
	bytes.Buffer
	limit int
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	if room := b.limit - b.Len(); room > 0 {
		b.Buffer.Write(p[:min(len(p), room)])
	}
	return len(p), nil
}

// probeCause reads why a failed probe found agent a still unavailable,
// as a launch's end is read (SPEC 22.3 decision 2): a first line
// SATELLE-WAIT, exit 75, a program that cannot run, or one of the agent's
// unavailable output patterns; otherwise the cause it cooled under stands.
func probeCause(o ProbeOutcome, a kernel.Agent, cooled factory.Unavailable, timeout time.Duration) (cause, reset, why string) {
	wcause, wreset, waitLine := kernel.WaitLine(o.Output)
	switch {
	case o.Err != nil && unrunnable(o.Err):
		return kernel.CauseLaunch, "", fmt.Sprintf("the probe could not be run: %v", o.Err)
	case waitLine:
		return wcause, wreset, "the probe's first line is SATELLE-WAIT"
	case o.Exit == 75:
		return kernel.CauseQuota, "", "the probe exited 75"
	case o.Exit == 126 || o.Exit == 127:
		return kernel.CauseLaunch, "", fmt.Sprintf("the probe exited %d: its program could not be run", o.Exit)
	}
	what := fmt.Sprintf("the probe exited %d", o.Exit)
	switch {
	case o.TimedOut:
		what = fmt.Sprintf("the probe did not end within %s", timeout)
	case o.Err != nil:
		what = fmt.Sprintf("the probe failed: %v", o.Err)
	}
	if c := a.Unavailable.Match(string(o.Output)); c != "" {
		return c, "", what + ", its output matching the agent's unavailable output patterns"
	}
	return cmpOr(cooled.Cause, kernel.CauseQuota), "", what + "; its output names no cause, so the cause it cooled under stands"
}

// wantedAgents lists the agents station st may be offered, each followed
// by its declared backups: the pinned agent or the pool's suited ones for
// a performed station, and every judge or approval gate's roster entries.
func wantedAgents(p *kernel.Process, st kernel.Station) []string {
	var out []string
	add := func(names ...string) {
		for _, n := range names {
			if n != "" && !slices.Contains(out, n) {
				out = append(out, n)
			}
		}
	}
	if st.Performed() {
		for _, a := range p.Performers(st) {
			add(a)
			add(p.Agents[a].Backup...)
		}
	}
	for _, name := range st.Gates {
		g := p.Gates[name]
		if g.Kind != "judge" && g.Kind != "approval" {
			continue
		}
		_, roster := p.ReviewRoster(st, g)
		entries, _ := p.RosterWithBackups(roster)
		add(entries...)
	}
	return out
}

// recoverAgents runs the probe of each of agents that is recovering on
// this host (its cooling passed, not proved available since) and declares
// one, at most once per cooling period per agent, recording the outcome
// on item it at its station. It reports whether it recorded anything, so
// the caller selects from a fresh snapshot.
func (d *Driver) recoverAgents(ctx context.Context, pol *policy.Policy, s *factory.State, it *factory.Item, agents []string) bool {
	host, _ := os.Hostname()
	recovering := s.Recovering(host, d.Factory.Now())
	recorded := false
	for _, name := range agents {
		cooled, ok := recovering[name]
		a := pol.Agents[name]
		if !ok || len(a.Probe) == 0 || ctx.Err() != nil {
			continue
		}
		// One probe per cooling period: the period is named by the cooling
		// record's end, and a probe that ran for it is not run again, even
		// when its outcome could not be recorded.
		period := cooled.Until + " " + cooled.Cause
		d.mu.Lock()
		if d.probed == nil {
			d.probed = map[string]string{}
		}
		if d.probed[name] == period {
			d.mu.Unlock()
			continue
		}
		d.probed[name] = period
		d.mu.Unlock()
		if d.probe(ctx, a, name, cooled, it) {
			recorded = true
		}
	}
	return recorded
}

// probe runs agent name's probe once and records its outcome: the probe's
// output as a blob, named by the agent.recovered or agent.unavailable
// event it records. It reports whether it recorded one.
func (d *Driver) probe(ctx context.Context, a kernel.Agent, name string, cooled factory.Unavailable, it *factory.Item) bool {
	timeout := d.ProbeTimeout
	if timeout <= 0 {
		timeout = DefaultProbeTimeout
	}
	d.logf("%s: probing agent %s, whose cooling (%s) ended at %s: %s", it.ID, name, cooled.Cause, cooled.Until, strings.Join(a.Probe, " "))
	o := RunProbe(ctx, a.Probe, d.Control, timeout)
	if ctx.Err() != nil {
		return false // stopped mid-probe: nothing was proved either way
	}
	output := o.Output
	if len(output) == 0 && o.Err != nil {
		output = []byte(o.Err.Error())
	}
	digest, err := d.Factory.PutBlob(output)
	if err != nil {
		d.logf("%s: agent %s's probe output: %v", it.ID, name, err)
	}
	if o.Exit == 0 && o.Err == nil && !o.TimedOut {
		wrote, err := d.Factory.RecordRecovered(it.ID, it.Station, factory.Recovered{Agent: name, By: factory.RecoveredByProbe,
			Probe: a.Probe, Output: digest, Exit: 0})
		switch {
		case err != nil:
			d.logf("%s: agent %s recovered: %v", it.ID, name, err)
		case wrote:
			d.logf("%s: agent %s recovered: its probe exited 0", it.ID, name)
		}
		return wrote
	}
	cause, reset, why := probeCause(o, a, cooled, timeout)
	u, wrote, err := d.Factory.RecordProbeUnavailable(it.ID, it.Station, factory.Unavailable{Agent: name, Cause: cause, Reset: reset,
		Output: digest, Exit: o.Exit, Why: why}, a.Unavailable)
	switch {
	case err != nil:
		d.logf("%s: agent %s still unavailable: %v", it.ID, name, err)
	case wrote:
		d.logf("%s: agent %s still unavailable (%s): %s; it cools until %s", it.ID, name, u.Cause, why, u.Until)
	}
	return wrote
}
