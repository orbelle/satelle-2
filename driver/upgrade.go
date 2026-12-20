package driver

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/hub"
)

// A binary reload is an upgrade attempt guarded from outside the binary
// (SPEC 22.1 decision 5). Before it re-executes into a new build, satelle
// serve writes runtime/driver-upgrade.json: the digests it goes from and
// to, the executable and the previous build kept beside it (satelle.prev),
// the candidate whose install step installed the new build, and a deadline
// (now plus [driver] health). The new image must complete HealthSweeps
// sweeps that reach the hub by the deadline (ticks at which the hub is
// unreachable do not count, and the deadline moves by the outage); then it
// records driver.upgraded and removes the file. Otherwise it exits with
// ExitUnhealthy, and the systemd watchdog (pinged once per completed sweep)
// kills an image that stops sweeping. The service's guard script (POSIX
// sh, scripts/upgrade-guard.sh, run as ExecStopPost and ExecStartPre)
// finds the attempt still pending at the next service start, restores
// satelle.prev without running the new build and marks the attempt rolled
// back; the restored serve records driver.rolled-back and the candidate's
// fault, removes the file, and does not try that build again until the
// executable's content changes.

const (
	// HealthSweeps is how many sweeps reaching the hub prove a new build.
	HealthSweeps = 3
	// ExitUnhealthy is the exit status of a build that did not complete its
	// health window by the deadline (EX_TEMPFAIL).
	ExitUnhealthy = 75
	// GuardName is the guard script's name beside the executable.
	GuardName = "satelle-upgrade-guard"
	// PrevSuffix names the previous build kept beside the executable.
	PrevSuffix = ".prev"
)

// Attempt states in driver-upgrade.json.
const (
	AttemptPending      = "pending"      // written before exec; the new build is in its window
	AttemptRolledBack   = "rolled-back"  // the guard restored the previous build
	AttemptUnrestorable = "unrestorable" // the guard found no previous build to restore
)

// Attempt is runtime/driver-upgrade.json. Its JSON is written one field
// per line, so the guard script reads it with sed; every field is a plain
// string the guard can match.
type Attempt struct {
	State     string `json:"state"`
	From      string `json:"from"`
	To        string `json:"to"`
	Path      string `json:"path"`
	Prev      string `json:"prev"`
	Candidate string `json:"candidate"`
	Deadline  string `json:"deadline"`
	Health    string `json:"health"`
	Host      string `json:"host"`
	PID       int    `json:"pid"`
	Started   string `json:"started"`
	// Status is the exit status the service reported for the new build,
	// written by the guard (ExecStopPost), and Reason why the guard could
	// not restore.
	Status string `json:"status"`
	Reason string `json:"reason"`
}

// UpgradeFile is the upgrade attempt file in the control repository.
func UpgradeFile(control string) string {
	return filepath.Join(control, ".satelle", "runtime", "driver-upgrade.json")
}

// ReadAttempt reads the upgrade attempt (nil, nil when there is none).
func ReadAttempt(control string) (*Attempt, error) {
	data, err := os.ReadFile(UpgradeFile(control))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var a Attempt
	if err := json.Unmarshal(data, &a); err != nil {
		return nil, fmt.Errorf("%s: %w", UpgradeFile(control), err)
	}
	return &a, nil
}

// Describe is the attempt in one line, for doctor and the serve log.
func (a *Attempt) Describe() string {
	return fmt.Sprintf("%s upgrade %.12s -> %.12s (candidate %s, deadline %s, previous build %s)",
		a.State, a.From, a.To, cmp.Or(a.Candidate, "none"), a.Deadline, a.Prev)
}

// guardSafe reports whether path can be written into the attempt file and
// read back by the guard's sed: no quote, backslash or line break.
func guardSafe(path string) bool { return !strings.ContainsAny(path, "\"\\\n\r") }

// RollbackGuard reports whether a rollback of the executable at path is
// guarded from outside the binary: serve runs under a systemd unit with a
// watchdog (NOTIFY_SOCKET and WATCHDOG_USEC set), the guard script stands
// beside the executable and the previous build is kept as satelle.prev.
// Otherwise it says why rollback is best effort.
func RollbackGuard(path string, getenv func(string) string) (bool, string) {
	if getenv == nil {
		getenv = os.Getenv
	}
	var missing []string
	if getenv("NOTIFY_SOCKET") == "" || getenv("WATCHDOG_USEC") == "" {
		missing = append(missing, "serve does not run under the systemd user unit with WatchdogSec (no NOTIFY_SOCKET or WATCHDOG_USEC)")
	}
	if fi, err := os.Stat(filepath.Join(filepath.Dir(path), GuardName)); err != nil || !fi.Mode().IsRegular() {
		missing = append(missing, "no guard script "+filepath.Join(filepath.Dir(path), GuardName))
	}
	if _, err := os.Stat(path + PrevSuffix); err != nil {
		missing = append(missing, "no previous build "+path+PrevSuffix)
	}
	if !guardSafe(path) {
		missing = append(missing, "the executable's path has a quote, backslash or line break the guard cannot read")
	}
	if len(missing) == 0 {
		return true, ""
	}
	return false, "rollback is best effort: " + strings.Join(missing, "; ") + " (see docs/RUN.md, the user unit)"
}

// SdNotify sends state to the service manager (sd_notify), when serve runs
// under one; it is a no-op otherwise.
func SdNotify(state string) error {
	socket := os.Getenv("NOTIFY_SOCKET")
	if socket == "" {
		return nil
	}
	if strings.HasPrefix(socket, "@") {
		socket = "\x00" + socket[1:]
	}
	conn, err := net.DialUnix("unixgram", nil, &net.UnixAddr{Name: socket, Net: "unixgram"})
	if err != nil {
		return err
	}
	defer conn.Close()
	_, err = conn.Write([]byte(state))
	return err
}

// health is a new build's health window: it is proven by HealthSweeps
// sweeps that reach the hub before the deadline; while the hub is
// unreachable no tick counts and the deadline moves by the outage.
type health struct {
	mu       sync.Mutex
	attempt  Attempt
	deadline time.Time
	sweeps   int
	down     time.Time // when the hub became unreachable; zero while reachable
	settled  bool
}

// tick counts one completed sweep at now: hub says whether the hub could
// be reached (an unreachable hub is an outage: nothing counts and the
// deadline moves by it), ok whether the sweep itself succeeded (a failed
// sweep with the hub reachable counts nothing and moves nothing). It
// reports whether the window is now complete.
func (h *health) tick(hub, ok bool, now time.Time) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if !hub {
		if h.down.IsZero() {
			h.down = now
		}
		return false
	}
	if !h.down.IsZero() {
		h.deadline = h.deadline.Add(now.Sub(h.down))
		h.down = time.Time{}
	}
	if ok {
		h.sweeps++
	}
	return h.sweeps >= HealthSweeps
}

// due is the deadline as it stands at now (an outage in progress moves it).
func (h *health) due(now time.Time) time.Time {
	h.mu.Lock()
	defer h.mu.Unlock()
	if !h.down.IsZero() {
		return h.deadline.Add(now.Sub(h.down))
	}
	return h.deadline
}

// expired reports whether the window ended unproven at now.
func (h *health) expired(now time.Time) bool {
	h.mu.Lock()
	settled := h.settled
	h.mu.Unlock()
	return !settled && now.After(h.due(now))
}

func (h *health) settle() {
	h.mu.Lock()
	h.settled = true
	h.mu.Unlock()
}

func (h *health) count() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.sweeps
}

func (d *Driver) now() time.Time {
	if d.Clock != nil {
		return d.Clock()
	}
	return time.Now()
}

// reach reports whether the hub can be reached now: Hub when set, else the
// local ledger (this host is the hub).
func (d *Driver) reach() error {
	if d.Hub != nil {
		return d.Hub()
	}
	_, err := d.Factory.Snapshot()
	return err
}

func (d *Driver) running() string {
	if d.Reload != nil {
		return d.Reload.Running()
	}
	if d.Bin != "" {
		digest, _ := Digest(d.Bin)
		return digest
	}
	return ""
}

// settleAttempt reads the upgrade attempt at start (or again after a
// failed record): a pending attempt to the build this process runs opens
// its health window; one the guard rolled back, or a pending one to
// another build (this is the previous build, restored), is recorded as
// driver.rolled-back with the candidate's fault, the file removed and that
// build refused until the executable changes.
func (d *Driver) settleAttempt() {
	if d.Control == "" {
		return
	}
	a, err := ReadAttempt(d.Control)
	if err != nil {
		d.logf("upgrade: %v", err)
		return
	}
	if a == nil {
		return
	}
	running := d.running()
	switch {
	case a.State == AttemptUnrestorable:
		d.logf("upgrade: the guard could not restore the previous build for the %s (%s); this build %.12s runs unguarded",
			a.Describe(), cmp.Or(a.Reason, "no reason given"), running)
		_ = os.Remove(UpgradeFile(d.Control))
	case a.State == AttemptPending && a.To == running:
		deadline, err := time.Parse(time.RFC3339Nano, a.Deadline)
		if err != nil {
			deadline = d.now() // an unreadable deadline proves nothing: the window is over
		}
		d.mu.Lock()
		d.health = &health{attempt: *a, deadline: deadline}
		d.mu.Unlock()
		d.logf("upgrade: build %.12s (from %.12s) is in its health window until %s: %d sweeps that reach the hub prove it",
			a.To, a.From, deadline.UTC().Format(time.RFC3339), HealthSweeps)
	default:
		u := factory.Upgrade{Host: cmp.Or(a.Host, d.host()), From: a.From, To: a.To, Candidate: a.Candidate, Status: a.Status}
		if u.Status == "" && a.State == AttemptPending {
			u.Status = "unknown: the attempt was still pending and this is not that build (restored without the guard)"
		}
		if err := d.Factory.RolledBack(d.actor(), u); err != nil {
			d.logf("upgrade: driver.rolled-back for %.12s not recorded (tried again next sweep): %v", a.To, err)
			d.mu.Lock()
			d.unrecorded = true
			d.mu.Unlock()
			return
		}
		d.mu.Lock()
		d.unrecorded = false
		d.mu.Unlock()
		_ = os.Remove(UpgradeFile(d.Control))
		if d.Reload != nil {
			d.Reload.refuse(a.To)
		}
		d.logf("upgrade: build %.12s was rolled back to %.12s (exit status %s); recorded driver.rolled-back%s; it is not tried again until the executable changes",
			a.To, running, cmp.Or(u.Status, "unknown"), cmpCandidate(a.Candidate))
	}
}

func cmpCandidate(id string) string {
	if id == "" {
		return ""
	}
	return " and the fault on " + id
}

func (d *Driver) actor() string { return cmp.Or(d.Actor, "satelle") }

// window is the health window in progress (nil when none).
func (d *Driver) window() *health {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.health
}

// afterSweep is run once per completed sweep: it pings the watchdog,
// counts the sweep towards a health window in progress and, once the
// window is complete, records driver.upgraded and removes the attempt.
func (d *Driver) afterSweep(sweepErr error) {
	ping := d.Notify
	if ping == nil {
		ping = SdNotify
	}
	if err := ping("WATCHDOG=1"); err != nil {
		d.logf("watchdog: %v", err)
	}
	d.mu.Lock()
	retry := d.unrecorded
	d.mu.Unlock()
	if retry {
		d.settleAttempt()
	}
	h := d.window()
	if h == nil {
		return
	}
	// A busy hub answered: it shed work, which is the hub's load and never
	// the new build's fault, so it is neither an outage nor a failed sweep.
	hubErr := d.reach()
	if hub.Busy(hubErr) {
		hubErr = nil
	}
	if !h.tick(hubErr == nil, (sweepErr == nil || hub.Busy(sweepErr)) && !d.waitingForPolicy(), d.now()) {
		if hubErr != nil {
			d.logf("upgrade: the hub is unreachable; this sweep does not count and the deadline moves by the outage (now %s)", h.due(d.now()).UTC().Format(time.RFC3339))
		}
		return
	}
	a := h.attempt
	u := factory.Upgrade{Host: cmp.Or(a.Host, d.host()), From: a.From, To: a.To, Commit: d.Build.Commit, Candidate: a.Candidate}
	if err := d.Factory.Upgraded(d.actor(), u); err != nil {
		d.logf("upgrade: driver.upgraded for %.12s not recorded (tried again next sweep): %v", a.To, err)
		return
	}
	h.settle()
	_ = os.Remove(UpgradeFile(d.Control))
	d.mu.Lock()
	d.health = nil
	d.mu.Unlock()
	moved := ""
	if a.Candidate != "" {
		moved = "; " + a.Candidate + " moves on"
	}
	d.logf("upgrade: build %.12s completed %d sweeps that reached the hub; recorded driver.upgraded%s", a.To, h.count(), moved)
}

// guardHealth exits with ExitUnhealthy once a health window in progress
// ends unproven; it returns when ctx ends or the window settles.
func (d *Driver) guardHealth(ctx context.Context) {
	every := cmp.Or(d.HealthTick, time.Second)
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		h := d.window()
		if h == nil {
			return
		}
		if h.expired(d.now()) {
			d.logf("upgrade: build %.12s did not complete %d sweeps that reach the hub by %s (%d done); exiting with status %d so the service's guard restores the previous build",
				h.attempt.To, HealthSweeps, h.due(d.now()).UTC().Format(time.RFC3339), h.count(), ExitUnhealthy)
			exit := d.Exit
			if exit == nil {
				exit = os.Exit
			}
			exit(ExitUnhealthy)
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// writeAttempt writes the upgrade attempt before the re-execution into rl.
func (d *Driver) writeAttempt(rl *reload) error {
	r := d.Reload
	candidate := ""
	if s, err := d.Factory.Snapshot(); err == nil {
		if it := s.Awaiting(rl.digest); it != nil {
			candidate = it.ID
		}
	}
	now := d.now()
	a := Attempt{State: AttemptPending, From: r.digest, To: rl.digest, Path: r.Path, Prev: r.Path + PrevSuffix,
		Candidate: candidate, Deadline: now.Add(rl.health).UTC().Format(time.RFC3339Nano), Health: rl.health.String(),
		Host: d.host(), PID: os.Getpid(), Started: now.UTC().Format(time.RFC3339Nano)}
	return writeJSON(UpgradeFile(d.Control), a)
}
