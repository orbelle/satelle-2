package driver

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/policy"
)

// A launch that found the agent's service unavailable is the
// infrastructure's, not the work's (SPEC 22.3 decision 2): the driver
// records agent.unavailable, the agent cools, and the lapse that follows
// has cause unavailable, which counts toward no abandonment and no round.

// Keys of a lapse's evidence the classification reads.
const (
	// exitKey is the session's exit status, when the driver saw it exit.
	exitKey = "exit_code"
	// unrunnableKey is why the session's program could not be executed.
	unrunnableKey = "unrunnable"
)

// maxOutput is how much of a session's log is read to classify its end.
const maxOutput = 1 << 20

// exitCode is a session's exit status from its wait error: 0 for a clean
// exit, the status of an exit error, and false when it is not known.
func exitCode(err error) (int, bool) {
	if err == nil {
		return 0, true
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() >= 0 {
		return exit.ExitCode(), true
	}
	return 0, false
}

// unrunnable reports whether a start error says the session's program
// cannot be executed (not found, not executable).
func unrunnable(err error) bool {
	var e *exec.Error
	return err != nil && (errors.As(err, &e) || errors.Is(err, exec.ErrNotFound) || errors.Is(err, fs.ErrNotExist) || errors.Is(err, fs.ErrPermission))
}

// classify decides whether the session of the item's lease epoch, which
// ended without satelle done, was unavailable: it exited 75, printed a
// first line SATELLE-WAIT quota|busy|rate-limit|expired|auth [reset], its
// program could not be executed, or it ended before its session bound
// with output matching one of the agent's [agents.X.unavailable] output
// patterns (or the shell's exit 126 or 127, a program it could not run).
// It returns the record to make and the agent's declaration.
func (d *Driver) classify(id string, epoch uint64, extra map[string]any) (factory.Unavailable, kernel.Unavailability, bool) {
	s, err := d.Factory.Snapshot()
	if err != nil || s.Policy == nil {
		return factory.Unavailable{}, kernel.Unavailability{}, false
	}
	it := s.Items[id]
	if it == nil || it.Lease == nil || it.Lease.Epoch != epoch || it.Lease.Interactive {
		return factory.Unavailable{}, kernel.Unavailability{}, false
	}
	agent := strings.TrimPrefix(it.Lease.Owner, "agent:")
	var decl kernel.Unavailability
	if pol, err := policy.Load(d.Control, s.Policy.Revision); err == nil {
		a, ok := pol.Agents[agent]
		if !ok {
			a, ok = pol.Agents[it.Lease.Owner]
			if ok {
				agent = it.Lease.Owner
			}
		}
		decl = a.Unavailable
	}
	name := fmt.Sprintf("%s-%d", id, epoch)
	output := readHead(filepath.Join(d.runtime(), "logs", name+".log"), maxOutput)
	exit, exited := extra[exitKey].(int)
	if !exited {
		exit = -1
	}
	u := factory.Unavailable{Agent: agent, Exit: exit, Session: name}
	bound := it.Lease.Session != ""
	switch cause, reset, waitLine := kernel.WaitLine(output); {
	case extra[unrunnableKey] != nil:
		u.Cause, u.Why = kernel.CauseLaunch, fmt.Sprint(extra[unrunnableKey])
		if len(output) == 0 {
			output = []byte(u.Why)
		}
	case exited && exit == 75:
		u.Cause, u.Reset = kernel.CauseQuota, ""
		if waitLine {
			u.Cause, u.Reset = cause, reset
		}
		u.Why = "the session exited 75"
	case waitLine:
		u.Cause, u.Reset, u.Why = cause, reset, "the session's first line is SATELLE-WAIT"
	case !bound && exited && (exit == 126 || exit == 127):
		u.Cause, u.Why = kernel.CauseLaunch, fmt.Sprintf("the session exited %d before it bound: its program could not be run", exit)
	case !bound:
		if u.Cause = decl.Match(string(output)); u.Cause == "" {
			return factory.Unavailable{}, decl, false
		}
		u.Why = "the session ended before it bound, its output matching the agent's unavailable output patterns"
	default:
		return factory.Unavailable{}, decl, false
	}
	if digest, err := d.Factory.PutBlob(output); err == nil {
		u.Output = digest
	}
	return u, decl, true
}

// readHead reads at most limit bytes from the start of a file.
func readHead(path string, limit int64) []byte {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	b, _ := io.ReadAll(io.LimitReader(f, limit))
	return b
}

// lapseUnavailable settles the lease of a session classify found
// unavailable. It reports whether it settled the lease.
func (d *Driver) lapseUnavailable(id string, epoch uint64, u factory.Unavailable, decl kernel.Unavailability, extra map[string]any) bool {
	rec, err := d.Factory.LapseUnavailable(id, epoch, u, decl, extra)
	if err != nil {
		d.logf("%s: epoch %d: agent %s unavailable (%s): %v", id, epoch, u.Agent, u.Cause, err)
		return false
	}
	d.logf("%s: epoch %d: agent %s unavailable (%s, %s); it cools until %s; dispatching again", id, epoch, rec.Agent, rec.Cause, rec.Scope, rec.Until)
	return true
}

// waitUnavailable records that no agent that may perform the item's
// station is available (driver.wait cause quota), until the earliest end
// of their cooling. Once the item's unavailable streak has reached the
// bound (factory.UnavailableBound unavailable lapses within
// factory.UnavailableWindow, no agent available to it since) and
// factory.WaitBound has passed since with none available, the item holds
// as infrastructure naming the agents that suit it.
func (d *Driver) waitUnavailable(s *factory.State, p *kernel.Process, it *factory.Item, st kernel.Station, sel Selection, reset string) {
	now := d.Factory.Now()
	if reached, ok := s.UnavailableBoundReached(it.ID); ok && now.Sub(reached) >= factory.WaitBound {
		agents := p.Performers(st)
		why := fmt.Sprintf("%d unavailable lapses within %s by %s, and for %s since then no agent that suits station %s has been available (%s)",
			factory.UnavailableBound, factory.UnavailableWindow, reached.UTC().Format(time.RFC3339), factory.WaitBound, it.Station, sel.Why)
		wrote, err := d.primaryLedger().InfrastructureHold(it.ID, it.Station, why, agents)
		switch {
		case d.fencedOut(err):
		case err != nil:
			d.logf("%s: hold at %s: %v", it.ID, it.Station, err)
		case wrote:
			d.logf("%s: held at %s as infrastructure: %s", it.ID, it.Station, why)
		}
		return
	}
	wrote, err := d.primaryLedger().DriverWaitQuota(it.ID, it.Station, sel.Why, reset)
	switch {
	case d.fencedOut(err):
	case err != nil:
		d.logf("%s: wait at %s: %v", it.ID, it.Station, err)
	case wrote:
		d.logf("%s: waits at %s until %s: %s", it.ID, it.Station, reset, sel.Why)
	}
}
