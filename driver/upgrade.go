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
// records driver.upgraded and removes the file. The window is proven by
// sweeps, not by the wall clock: a build that failed its own checks (a
// sweep error that is not the hub's) by the deadline exits with
// ExitUnhealthy, while one that is only slow (a sweep still running, sweeps
// fewer than HealthSweeps) or whose sweeps the hub did not answer
// (hub.Unreachable, hub.Busy) has its window extended up to HealthCeiling;
// at the ceiling the window ends inconclusive: the attempt is marked so,
// the build is kept (the guard leaves anything but a pending attempt alone)
// and it is proven later by HealthSweeps sweeps that reach the hub. The
// systemd watchdog (pinged once per completed sweep) kills an image that
// stops sweeping. The service's guard script (POSIX
// sh, scripts/upgrade-guard.sh, run as ExecStopPost and ExecStartPre)
// finds the attempt still pending at the next service start, restores
// satelle.prev without running the new build and marks the attempt rolled
// back; the restored serve records driver.rolled-back and the candidate's
// fault, removes the file, and does not try that build again until the
// executable's content changes.

const (
	// HealthSweeps is how many sweeps reaching the hub prove a new build.
	HealthSweeps = 3
	// ExitUnhealthy is the exit status of a build that failed its own
	// checks in its health window (EX_TEMPFAIL).
	ExitUnhealthy = 75
	// HealthCeiling bounds how long a health window is extended past its
	// deadline for slow sweeps or a hub that does not answer, from the
	// start of the window (never less than the window itself).
	HealthCeiling = 30 * time.Minute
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
	// AttemptInconclusive is a window that reached HealthCeiling with no
	// failure of the build's own: the build is kept (the guard leaves it
	// alone) and sweeps that reach the hub still prove it.
	AttemptInconclusive = "inconclusive"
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
	// Unproven says why a window past its deadline was extended (or ended
	// inconclusive): sweeps are slow, or the hub did not answer, with the
	// times; Extended is when it was first extended and Ceiling when the
	// extension ends. Serve writes them for satelle status and doctor.
	Unproven string `json:"unproven,omitempty"`
	Extended string `json:"extended,omitempty"`
	Ceiling  string `json:"ceiling,omitempty"`
	// Failed is the failure of the build's own checks that ended its
	// window (the attempt pending again, so the guard restores the
	// previous build), also after a window that ended inconclusive.
	Failed string `json:"failed,omitempty"`
}

// UpgradeFile is the upgrade attempt file in the control repository.
func UpgradeFile(control string) string {
	return filepath.Join(control, ".satelle", "runtime", "driver-upgrade.json")
}

// ReadAttempt reads the upgrade attempt (nil, nil when there is none).
func ReadAttempt(control string) (*Attempt, error) {
	return readAttemptFile(UpgradeFile(control))
}

func readAttemptFile(path string) (*Attempt, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var a Attempt
	if err := json.Unmarshal(data, &a); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return &a, nil
}

// Describe is the attempt in one line, for doctor and the serve log.
func (a *Attempt) Describe() string {
	s := fmt.Sprintf("%s upgrade %.12s -> %.12s (candidate %s, deadline %s, previous build %s)",
		a.State, a.From, a.To, cmp.Or(a.Candidate, "none"), a.Deadline, a.Prev)
	if u := a.UnprovenLine(); u != "" {
		s += "; " + u
	}
	return s
}

// UnprovenLine says why a build's upgrade is still unproven past its
// deadline and until when, or "" when its window was never extended.
func (a *Attempt) UnprovenLine() string {
	if a.Failed != "" {
		return fmt.Sprintf("build %.12s failed its own checks: %s; it exits with status %d and the guard restores the previous build",
			a.To, a.Failed, ExitUnhealthy)
	}
	if a.Unproven == "" {
		return ""
	}
	if a.State == AttemptInconclusive {
		return fmt.Sprintf("build %.12s is unproven: %s; its window ended inconclusive at %s (extended from %s), the build is kept and sweeps that reach the hub prove it",
			a.To, a.Unproven, a.Ceiling, cmp.Or(a.Extended, a.Deadline))
	}
	return fmt.Sprintf("build %.12s is unproven: %s; its window was extended at %s past the deadline %s, up to %s",
		a.To, a.Unproven, a.Extended, a.Deadline, a.Ceiling)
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
// sweeps that reach the hub; while the hub is unreachable no tick counts
// and the deadline moves by the outage. Past the deadline the window fails
// only on the build's own failure; slow sweeps or a hub that did not answer
// extend it up to the ceiling, where it ends inconclusive.
type health struct {
	mu       sync.Mutex
	attempt  Attempt
	deadline time.Time
	ceiling  time.Time
	sweeps   int
	down     time.Time // when the hub became unreachable; zero while reachable
	settled  bool
	// running is when the sweep in progress began (zero between sweeps).
	running time.Time
	// failed counts sweeps that failed the build's own checks, the last
	// with failure; missed counts sweeps the hub did not answer, the last
	// at missedAt.
	failed   int
	failure  string
	missed   int
	missedAt time.Time
	neutral  int // sweeps that proved nothing (waiting for the applied policy)
	// extended is when the window was first extended past its deadline;
	// inconclusive is set at the ceiling; written is the Unproven last
	// written to the attempt file.
	extended     time.Time
	inconclusive bool
	written      string
}

// sweep outcomes, as afterSweep reads them.
type sweepResult int

const (
	sweepOK      sweepResult = iota // the sweep completed against the hub
	sweepHub                        // the hub did not answer the sweep (unreachable, or busy: it shed it)
	sweepLocal                      // the sweep failed the build's own checks
	sweepNeutral                    // the sweep proves nothing either way (waiting for the applied policy)
)

// verdicts of a health window at a guard tick.
type verdict int

const (
	windowOpen         verdict = iota // before the deadline, or settled
	windowExtended                    // past the deadline, slow or the hub did not answer
	windowInconclusive                // the ceiling reached with no failure of the build's own
	windowUnhealthy                   // the build failed its own checks (or never swept)
)

func newHealth(a Attempt, deadline, now time.Time) *health {
	start, err := time.Parse(time.RFC3339Nano, a.Started)
	if err != nil {
		start = now
	}
	ceiling := start.Add(HealthCeiling)
	if ceiling.Before(deadline) {
		ceiling = deadline
	}
	h := &health{attempt: a, deadline: deadline, ceiling: ceiling}
	if a.State == AttemptInconclusive {
		h.inconclusive = true
		h.written = a.Unproven
	}
	return h
}

// begin marks a sweep in progress from now.
func (h *health) begin(now time.Time) {
	h.mu.Lock()
	h.running = now
	h.mu.Unlock()
}

// tick counts one completed sweep at now: hub says whether the hub could
// be reached (an unreachable hub is an outage: nothing counts and the
// deadline moves by it), o how the sweep itself ended. It reports whether
// the window is now complete.
func (h *health) tick(hub bool, o sweepResult, why string, now time.Time) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.running = time.Time{}
	if !hub {
		if h.down.IsZero() {
			h.down = now
		}
		h.missed++
		h.missedAt = now
		return false
	}
	if !h.down.IsZero() {
		h.deadline = h.deadline.Add(now.Sub(h.down))
		h.down = time.Time{}
	}
	switch o {
	case sweepOK:
		h.sweeps++
	case sweepHub:
		h.missed++
		h.missedAt = now
	case sweepLocal:
		h.failed++
		h.failure = why
	case sweepNeutral:
		h.neutral++
	}
	return h.sweeps >= HealthSweeps
}

// due is the deadline as it stands at now (an outage in progress moves it).
func (h *health) due(now time.Time) time.Time {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.dueLocked(now)
}

func (h *health) dueLocked(now time.Time) time.Time {
	if !h.down.IsZero() {
		return h.deadline.Add(now.Sub(h.down))
	}
	return h.deadline
}

// judge is the window's verdict at now, and why it is unproven when it is
// extended or inconclusive.
func (h *health) judge(now time.Time) (verdict, string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.settled {
		return windowOpen, ""
	}
	if h.inconclusive {
		// Kept past the ceiling, the build is still judged on its own
		// checks: the first failure of its own ends it.
		if h.failed > 0 {
			return windowUnhealthy, ""
		}
		return windowOpen, ""
	}
	past := now.After(h.dueLocked(now))
	ceiling := !h.ceiling.IsZero() && !now.Before(h.ceiling)
	if !past && !ceiling {
		return windowOpen, ""
	}
	if h.failed > 0 {
		return windowUnhealthy, ""
	}
	// Nothing shows the build sweeps against the hub: no sweep completed
	// against it and the hub never failed one. A sweep in progress is
	// evidence only while no sweep has completed (a build that only ever
	// waits for the applied policy is not kept on that basis), and never
	// at the ceiling.
	evidence := h.sweeps > 0 || h.missed > 0 || !h.down.IsZero()
	if !evidence && (ceiling || h.neutral > 0 || h.running.IsZero()) {
		return windowUnhealthy, ""
	}
	if h.extended.IsZero() {
		h.extended = now
	}
	why := h.whyLocked(now)
	if ceiling {
		h.inconclusive = true
		return windowInconclusive, why
	}
	return windowExtended, why
}

// whyLocked says why the window is unproven at now, with the times.
func (h *health) whyLocked(now time.Time) string {
	var parts []string
	if h.missed > 0 || !h.down.IsZero() {
		s := fmt.Sprintf("the hub did not answer %d sweeps (unreachable or busy, last at %s)", h.missed, utc(h.missedAt))
		if !h.down.IsZero() {
			s += ", unreachable since " + utc(h.down)
		}
		parts = append(parts, s)
	}
	slow := fmt.Sprintf("sweeps are slow: %d of %d reached the hub by %s", h.sweeps, HealthSweeps, utc(h.deadline))
	if !h.running.IsZero() {
		slow += ", a sweep running since " + utc(h.running)
	}
	parts = append(parts, slow)
	return strings.Join(parts, "; ")
}

func utc(t time.Time) string { return t.UTC().Format(time.RFC3339) }

// expired reports whether the window ended unproven by a failure of the
// build's own at now.
func (h *health) expired(now time.Time) bool {
	v, _ := h.judge(now)
	return v == windowUnhealthy
}

// fail writes the failure that ends the window into the attempt file at
// path, with the state pending again (a window that ended inconclusive
// included), so the guard restores the previous build when this build
// exits; the failure is cut to what the guard's sed reads.
func (h *health) fail(path, why string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.settled {
		return nil
	}
	a, err := readAttemptFile(path)
	if err != nil || a == nil || a.To != h.attempt.To {
		return err
	}
	a.State = AttemptPending
	a.Failed = guardText(why)
	if err := writeJSON(path, a); err != nil {
		return err
	}
	h.attempt.State, h.attempt.Failed = a.State, a.Failed
	return nil
}

// guardText is s on one line without quotes or backslashes, at most 300
// bytes, so the guard's sed reads the attempt file around it.
func guardText(s string) string {
	s = strings.Map(func(r rune) rune {
		switch r {
		case '"', '\\':
			return '\''
		case '\n', '\r', '\t':
			return ' '
		}
		return r
	}, s)
	if len(s) > 300 {
		s = s[:300] + "..."
	}
	return s
}

// current is the attempt as the window last recorded it.
func (h *health) current() Attempt {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.attempt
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

// record writes why the window is unproven into the attempt file at path
// (inconclusive: the state too, so the guard leaves the build), unless the
// window settled meanwhile or that was written already; it reports whether
// it wrote.
func (h *health) record(path, why string, inconclusive bool) (bool, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.settled || why == h.written && (!inconclusive || h.attempt.State == AttemptInconclusive) {
		return false, nil
	}
	a, err := readAttemptFile(path)
	if err != nil || a == nil || a.To != h.attempt.To {
		return false, err
	}
	a.Unproven = why
	a.Extended = utc(h.extended)
	a.Ceiling = utc(h.ceiling)
	if inconclusive {
		a.State = AttemptInconclusive
	}
	if err := writeJSON(path, a); err != nil {
		return false, err
	}
	h.attempt.State, h.attempt.Unproven, h.attempt.Extended, h.attempt.Ceiling = a.State, a.Unproven, a.Extended, a.Ceiling
	h.written = why
	return true, nil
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
		h := newHealth(*a, deadline, d.now())
		d.mu.Lock()
		d.health = h
		d.mu.Unlock()
		d.logf("upgrade: build %.12s (from %.12s) is in its health window until %s: %d sweeps that reach the hub prove it (slow sweeps or a hub that does not answer extend it up to %s)",
			a.To, a.From, utc(deadline), HealthSweeps, utc(h.ceiling))
	case a.State == AttemptInconclusive && a.To == running:
		h := newHealth(*a, d.now(), d.now())
		d.mu.Lock()
		d.health = h
		d.mu.Unlock()
		d.logf("upgrade: build %.12s (from %.12s) is unproven (its window ended inconclusive: %s); it is kept and %d sweeps that reach the hub prove it",
			a.To, a.From, cmp.Or(a.Unproven, "no reason recorded"), HealthSweeps)
	case a.State == AttemptInconclusive:
		// Another build replaced the unproven one by hand: nothing was
		// rolled back, and the attempt is over.
		d.logf("upgrade: the inconclusive %s is not this build %.12s; the attempt is removed", a.Describe(), running)
		_ = os.Remove(UpgradeFile(d.Control))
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
	o, why := sweepOutcome(sweepErr, d.waitingForPolicy())
	if !h.tick(hubErr == nil, o, why, d.now()) {
		switch {
		case hubErr != nil:
			d.logf("upgrade: the hub is unreachable; this sweep does not count and the deadline moves by the outage (now %s)", utc(h.due(d.now())))
		case o == sweepHub:
			d.logf("upgrade: the hub did not answer this sweep (%v); it does not count, and it never fails the window", sweepErr)
		}
		return
	}
	a := h.current()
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

// sweepOutcome reads a completed sweep's error: only a sweep that completed
// against the hub proves the build; a hub that shed the sweep (busy) or
// could not be reached is the hub's, never the build's (it extends the
// window and never fails it); any other error is the build's own failure.
// A sweep waiting for the applied policy proves nothing either way.
func sweepOutcome(err error, waitingForPolicy bool) (sweepResult, string) {
	switch {
	case waitingForPolicy:
		return sweepNeutral, ""
	case err == nil:
		return sweepOK, ""
	case hub.Busy(err), hub.Unreachable(err):
		return sweepHub, ""
	}
	return sweepLocal, err.Error()
}

// failedLine says what failed the build's own checks.
func (h *health) failedLine() string {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.failed == 0 {
		if h.neutral > 0 {
			return fmt.Sprintf("no sweep completed against the hub; %d only waited for the applied policy", h.neutral)
		}
		return "no sweep completed against the hub"
	}
	return fmt.Sprintf("%d sweeps failed its own checks, the last: %s", h.failed, h.failure)
}

// sweepBegan marks a sweep in progress for a health window: a sweep still
// running at the deadline is slow, never a failure.
func (d *Driver) sweepBegan() {
	if h := d.window(); h != nil {
		h.begin(d.now())
	}
}

// guardHealth exits with ExitUnhealthy once a health window in progress
// ends unproven by a failure of the build's own, and extends (or ends
// inconclusive) a window that is only slow or that the hub did not answer; it returns when ctx ends or the window settles.
func (d *Driver) guardHealth(ctx context.Context) {
	every := cmp.Or(d.HealthTick, time.Second)
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		h := d.window()
		if h == nil {
			return
		}
		switch v, why := h.judge(d.now()); v {
		case windowExtended, windowInconclusive:
			inconclusive := v == windowInconclusive
			wrote, err := h.record(UpgradeFile(d.Control), why, inconclusive)
			if err != nil {
				d.logf("upgrade: recording the unproven window in %s: %v", UpgradeFile(d.Control), err)
			}
			switch {
			case inconclusive:
				d.logf("upgrade: build %.12s reached the window's ceiling %s unproven (%s) with no failure of its own; the window ends inconclusive, the build is kept and %d sweeps that reach the hub still prove it",
					h.attempt.To, utc(h.ceiling), why, HealthSweeps)
			case wrote:
				d.logf("upgrade: build %.12s is past its deadline %s unproven (%s) with no failure of its own; the window is extended up to %s",
					h.attempt.To, utc(h.due(d.now())), why, utc(h.ceiling))
			}
		case windowUnhealthy:
			if err := h.fail(UpgradeFile(d.Control), h.failedLine()); err != nil {
				d.logf("upgrade: recording the failure in %s: %v", UpgradeFile(d.Control), err)
			}
			d.logf("upgrade: build %.12s did not complete %d sweeps that reach the hub by %s (%d done, %s); exiting with status %d so the service's guard restores the previous build",
				h.attempt.To, HealthSweeps, utc(h.due(d.now())), h.count(), h.failedLine(), ExitUnhealthy)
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
