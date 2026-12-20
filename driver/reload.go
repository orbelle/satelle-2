package driver

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/hook"
	"github.com/orbelle/satelle/v2/hub"
	"github.com/orbelle/satelle/v2/kernel"
	remote "github.com/orbelle/satelle/v2/pool"
	"github.com/orbelle/satelle/v2/worktree"
)

// Self-reload: satelle serve re-executes itself in place, strictly between
// sweeps, when the applied policy's [driver] reload asks for it: "binary"
// when the content of its executable file on disk changed (a release train
// whose post-land command rebuilt it), "policy" when the applied [driver]
// restart differs from the one in force when this process started. Which
// file, which build command and which member are never named here: the
// executable is the one this process was started from, and what replaces it
// is the substrate's business.
//
// Before it re-executes, the replacement is verified (a regular, executable,
// non-empty file that answers "satelle version" as Satelle 2); a failure is
// logged once and that file content is not tried again until the file
// changes. Then the driver stops sweeping, waits for the in-flight train
// pass and local reviews to settle (performer sessions keep running),
// renews the leases of the sessions it supervises, writes them to a
// handover file and calls exec with its original argv and environment. The
// process ID is unchanged, so the sessions it started stay its children:
// the new build reads the handover, adopts each session (renews its lease,
// supervises it, reaps it) and resumes sweeping. The factory's
// single-serve claim (serveclaim.go) is passed through the exec, so no other
// serve can start in between.

// Build is what a satelle binary says of itself: its version and the Git
// commit it was built from (-ldflags -X, or the Go build's vcs.revision).
type Build struct {
	Version  string `json:"version"`
	Commit   string `json:"commit,omitempty"`
	Modified bool   `json:"modified,omitempty"`
	Kind     string `json:"kind,omitempty"`
}

// Runtime is what satelle serve records of itself on this host
// (.satelle/runtime/driver.json): which process runs which build from which
// executable. satelle status and satelle tui read it.
type Runtime struct {
	PID     int    `json:"pid"`
	Host    string `json:"host"`
	Started string `json:"started"`
	Path    string `json:"path"`
	Digest  string `json:"digest,omitempty"`
	Build
	// Reexec is set when this process is a re-execution of an earlier
	// satelle serve (it adopted that one's sessions).
	Reexec   bool `json:"reexec,omitempty"`
	NoReload bool `json:"no_reload,omitempty"`
	// Rollback, when set, says why a binary upgrade's rollback is best
	// effort on this host (RollbackGuard); satelle doctor reports it.
	Rollback   string      `json:"rollback,omitempty"`
	ReloadHold *ReloadHold `json:"reload_hold,omitempty"`
}

type ReloadHold struct {
	Path       string `json:"path"`
	Digest     string `json:"digest"`
	Revision   string `json:"revision"`
	Diagnostic string `json:"diagnostic"`
	Since      string `json:"since"`
}

func (h *ReloadHold) Describe() string {
	return fmt.Sprintf("reload held since %s: the build %.12s at %s rejects the applied policy %.12s, so serve keeps running its current build: %s",
		h.Since, h.Digest, h.Path, h.Revision, h.Diagnostic)
}

// RuntimeFile is the driver's runtime record in the control repository.
func RuntimeFile(control string) string {
	return filepath.Join(control, ".satelle", "runtime", "driver.json")
}

// handoverFile lists the sessions a driver hands to its re-executed self.
func handoverFile(control string) string {
	return filepath.Join(control, ".satelle", "runtime", "driver-handover.json")
}

// ReadRuntime reads the driver's runtime record.
func ReadRuntime(control string) (Runtime, error) {
	var r Runtime
	data, err := os.ReadFile(RuntimeFile(control))
	if err != nil {
		return r, err
	}
	return r, json.Unmarshal(data, &r)
}

// Alive reports whether the recorded driver process still runs on this host
// (false when it ran on another host or cannot be told).
func (r Runtime) Alive() bool {
	if host, _ := os.Hostname(); r.PID <= 0 || host != r.Host {
		return false
	}
	return pidState(r.PID) == live
}

func writeJSON(path string, v any) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	tmp := fmt.Sprintf("%s.%d.tmp", path, os.Getpid())
	if err := os.WriteFile(tmp, append(data, '\n'), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// Digest is the SHA-256 of a file's content.
func Digest(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// Reloader decides when satelle serve re-executes itself and does it.
type Reloader struct {
	// Path is the executable this process was started from; Args and Env
	// its original argv and environment, given to exec unchanged.
	Path string
	Args []string
	Env  []string
	// Probe is the sanity probe of a replacement (default: it answers
	// "satelle version" with hook.VersionPrefix).
	Probe func(path string) error
	// Exec replaces the process (default syscall.Exec, which returns only
	// on failure). A nil return stops Serve: the process was replaced.
	Exec func(path string, argv, env []string) error
	// Poll is how often the settle wait looks again (default 200ms).
	Poll time.Duration
	// Claim, when set, is this serve's single-serve claim (serveclaim.go):
	// it is passed through exec, so the re-executed image keeps it.
	Claim *ServeClaim

	digest    string // the content this process runs
	stamp     string // the file's stat stamp when last hashed
	current   string // the file's digest at that stamp
	failed    string // the key of the replacement that last failed verification
	restart   *string
	requested string

	// refused is a build the service's guard rolled back: not tried again
	// while the executable's content is that build (logged once).
	refused       string
	refusedLogged bool
	Admit         func(path, revision string) error
	OnHold        func(*ReloadHold)
	revision      string
	held          *ReloadHold
}

func (r *Reloader) Held() *ReloadHold { return r.held }

func (r *Reloader) setHold(h *ReloadHold) {
	if h == nil && r.held == nil {
		return
	}
	r.held = h
	if r.OnHold != nil {
		r.OnHold(h)
	}
}

// refuse keeps the build digest out of re-execution until the executable's
// content changes to another one.
func (r *Reloader) refuse(digest string) {
	r.refused, r.refusedLogged = digest, false
}

func (r *Reloader) Request(why string) { r.requested = why }

// NewReloader records the executable this process runs: its path and the
// digest of its content now.
func NewReloader(path string, args, env []string) (*Reloader, error) {
	digest, err := Digest(path)
	if err != nil {
		return nil, fmt.Errorf("the running executable %s cannot be read: %w", path, err)
	}
	installed := InstalledPath(path)
	if installed != path {
		return &Reloader{Path: installed, Args: args, Env: env, digest: digest}, nil
	}
	return &Reloader{Path: path, Args: args, Env: env, digest: digest, current: digest, stamp: fileStamp(path)}, nil
}

func InstalledPath(running string) string {
	installed, kept := strings.CutSuffix(running, PrevSuffix)
	if !kept || installed == "" {
		return running
	}
	if fi, err := os.Stat(installed); err != nil || !fi.Mode().IsRegular() {
		return running
	}
	return installed
}

// Running is the digest of the executable this process runs.
func (r *Reloader) Running() string { return r.digest }

func fileStamp(path string) string {
	fi, err := os.Stat(path)
	if err != nil {
		return ""
	}
	ino := uint64(0)
	if st, ok := fi.Sys().(*syscall.Stat_t); ok {
		ino = st.Ino
	}
	return fmt.Sprintf("%d %d %d %o", ino, fi.Size(), fi.ModTime().UnixNano(), fi.Mode())
}

// onDisk is the digest of the executable file now (hashed again only when
// its stat stamp changed).
func (r *Reloader) onDisk() (string, error) {
	stamp := fileStamp(r.Path)
	if stamp == "" {
		r.stamp = ""
		return "", fmt.Errorf("%s is missing", r.Path)
	}
	if stamp != r.stamp {
		d, err := Digest(r.Path)
		if err != nil {
			return "", err
		}
		r.stamp, r.current = stamp, d
	}
	return r.current, nil
}

// reload is a re-execution that is due: why, and the verified content.
type reload struct {
	why, digest, key string
	// health is the applied [driver] health window, for a binary upgrade.
	health time.Duration
}

// due reports whether the applied [driver] asks for a re-execution now, and
// verifies the executable on disk when it does. A replacement that fails
// verification is logged once (log) and its content is not tried again
// until the file changes.
func (r *Reloader) due(drv kernel.Driver, log func(string, ...any)) *reload {
	if r.restart == nil {
		v := drv.Restart
		r.restart = &v
	}
	why := ""
	if drv.ReloadsOn(kernel.ReloadPolicy) && drv.Restart != *r.restart {
		why = fmt.Sprintf("the applied policy's [driver] restart changed from %q to %q", *r.restart, drv.Restart)
	}
	digest, err := r.onDisk()
	key := "missing"
	if err == nil {
		key = digest + " " + r.stamp
	}
	if r.refused != "" && err == nil {
		switch digest {
		case r.digest:
			// The restored build this process runs (the guard put it back):
			// nothing to reload, and the failed build stays refused.
		case r.refused:
			if !r.refusedLogged {
				r.refusedLogged = true
				log("reload: not re-executing into %.12s: the service's guard rolled it back; it is tried again once %s changes", digest, r.Path)
			}
			return nil
		default:
			r.refused = "" // a later build replaced it: that one is tried
		}
	}
	if why == "" && drv.ReloadsOn(kernel.ReloadBinary) && digest != r.digest {
		why = fmt.Sprintf("its executable %s changed (%.12s -> %.12s)", r.Path, r.digest, cmpOr(digest, "missing"))
	}
	if why == "" && r.requested != "" && err == nil && digest != r.digest {
		why = r.requested
	}
	if why == "" {
		if err == nil && digest == r.digest {
			r.setHold(nil)
		}
		return nil
	}
	key += " " + r.revision
	if key == r.failed {
		return nil // already logged; tried again once the file changes
	}
	if err == nil {
		err = r.verify()
	}
	if err != nil {
		r.failed = key
		log("reload: not re-executing (%s): the replacement %s fails verification: %v; serve keeps running its current build %.12s", why, r.Path, err, r.digest)
		return nil
	}
	if digest != r.digest && r.Admit != nil && r.revision != "" {
		if err := r.Admit(r.Path, r.revision); err != nil {
			r.failed = key
			r.setHold(&ReloadHold{Path: r.Path, Digest: digest, Revision: r.revision, Diagnostic: err.Error(), Since: time.Now().UTC().Format(time.RFC3339)})
			log("reload: held: not re-executing (%s): the replacement %s rejects the applied policy %.12s: %v; serve keeps running its current build %.12s until the build or the applied policy changes",
				why, r.Path, r.revision, err, r.digest)
			return nil
		}
		r.setHold(nil)
	}
	return &reload{why: why, digest: digest, key: key, health: drv.HealthWindow()}
}

// verify checks the executable file: regular, executable, not empty, and
// answering the sanity probe.
func (r *Reloader) verify() error {
	fi, err := os.Stat(r.Path)
	switch {
	case err != nil:
		return err
	case !fi.Mode().IsRegular():
		return fmt.Errorf("%s is not a regular file", r.Path)
	case fi.Mode().Perm()&0o111 == 0:
		return fmt.Errorf("%s is not executable", r.Path)
	case fi.Size() == 0:
		return fmt.Errorf("%s is empty", r.Path)
	}
	probe := r.Probe
	if probe == nil {
		probe = versionProbe
	}
	return probe(r.Path)
}

// versionProbe runs "path version" and wants a Satelle 2 answer.
func versionProbe(path string) error {
	line, ok := hook.Version(path)
	if !ok {
		return fmt.Errorf("%q version answered %q, not %s...", path, line, hook.VersionPrefix)
	}
	return nil
}

// handed is one supervised session handed to the re-executed driver.
type handed struct {
	Item       string   `json:"item"`
	Epoch      uint64   `json:"epoch"`
	Agent      string   `json:"agent"`
	Principal  string   `json:"principal"`
	Session    string   `json:"session,omitempty"`
	Group      int      `json:"group,omitempty"`
	Alive      []string `json:"alive,omitempty"`
	Stop       []string `json:"stop,omitempty"`
	Dir        string   `json:"dir,omitempty"`
	Redispatch int      `json:"redispatch,omitempty"`
	// Adopted marks a session this process adopted after a serve restart
	// (adoptLeft): not its child, so it is polled, never reaped or waited for.
	Adopted bool `json:"adopted,omitempty"`
}

// handover is the file a driver writes just before it re-executes.
type handover struct {
	PID      int      `json:"pid"`
	Digest   string   `json:"digest"`
	Sessions []handed `json:"sessions"`
}

// settled reports whether nothing the re-execution would cut short is in
// flight: no train pass, no local review, no session still being started.
func (d *Driver) settled() (bool, string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	var busy []string
	if d.training {
		busy = append(busy, "the train pass")
	}
	if n := len(d.reviewing); n > 0 {
		busy = append(busy, fmt.Sprintf("%d review(s)", n))
	}
	starting := 0
	for _, o := range d.own {
		if o.proc == nil {
			starting++
		}
	}
	if starting > 0 {
		busy = append(busy, fmt.Sprintf("%d session start(s)", starting))
	}
	return len(busy) == 0, strings.Join(busy, ", ")
}

// supervised lists the sessions this driver supervises with a started
// process, with their processes.
func (d *Driver) supervised() ([]handed, map[string]*process) {
	d.mu.Lock()
	defer d.mu.Unlock()
	var out []handed
	procs := map[string]*process{}
	for id, o := range d.own {
		if o.proc == nil {
			continue
		}
		out = append(out, handed{Item: id, Epoch: o.epoch, Agent: o.agent, Principal: o.principal, Session: o.session,
			Group: o.proc.group, Alive: o.proc.alive, Stop: o.proc.stop, Dir: o.proc.dir, Redispatch: o.redispatch, Adopted: o.proc.adopted})
		procs[id] = o.proc
	}
	return out, procs
}

// reexec settles, refreshes, hands over and re-executes. stop ends the
// sweep context (supervisors and lease keepers return; the sessions run
// on). It returns a nil error only when Exec returned nil (the process
// image was replaced); otherwise the error with the sessions it handed over
// and their processes, which the caller supervises again.
func (d *Driver) reexec(ctx context.Context, rl *reload, stop func()) ([]handed, map[string]*process, error) {
	r := d.Reload
	d.logf("reload: %s; waiting for in-flight work to settle (live sessions keep running)", rl.why)
	poll := r.Poll
	if poll <= 0 {
		poll = 200 * time.Millisecond
	}
	last := ""
	for {
		ok, busy := d.settled()
		if ok {
			break
		}
		if busy != last {
			d.logf("reload: waiting for %s", busy)
			last = busy
		}
		select {
		case <-ctx.Done():
			return nil, nil, ctx.Err()
		case <-time.After(poll):
		}
	}
	sessions, procs := d.supervised()
	for i, h := range sessions {
		renewed, err := d.Factory.Renew(h.Principal, h.Item, h.Epoch)
		if err != nil {
			// Presented or settled: the adopted session is followed until it exits.
			d.logf("reload: lease of %s epoch %d not refreshed: %v", h.Item, h.Epoch, err)
			continue
		}
		_ = worktree.Update(d.runtime(), sessions[i].Item, h.Epoch, func(l *worktree.Lease) { l.Until = renewed.Lease.Until })
	}
	if err := writeJSON(handoverFile(d.Control), handover{PID: os.Getpid(), Digest: rl.digest, Sessions: sessions}); err != nil {
		return nil, nil, fmt.Errorf("the session handover cannot be written: %w", err)
	}
	stop()
	waited := make(chan struct{})
	go func() { d.wg.Wait(); close(waited) }()
	select {
	case <-waited:
	case <-time.After(10 * time.Second):
		d.logf("reload: some supervisors did not stop within 10s; re-executing anyway")
	}
	// The content verified must still be the content on disk.
	if now, err := Digest(r.Path); err != nil || now != rl.digest {
		_ = os.Remove(handoverFile(d.Control))
		return sessions, procs, fmt.Errorf("%s changed again while settling; verifying it on the next check", r.Path)
	}
	upgrade := rl.digest != r.digest
	if upgrade {
		// The attempt is written before exec, so a new build that cannot
		// start is restored by the service's guard without running it.
		if ok, why := RollbackGuard(r.Path, nil); !ok {
			d.logf("reload: warning: %s", why)
		}
		if err := d.writeAttempt(rl); err != nil {
			_ = os.Remove(handoverFile(d.Control))
			return sessions, procs, fmt.Errorf("the upgrade attempt cannot be written: %w", err)
		}
	}
	var ids []string
	for _, h := range sessions {
		ids = append(ids, fmt.Sprintf("%s (epoch %d)", h.Item, h.Epoch))
	}
	d.logf("reload: re-executing %s (%.12s -> %.12s) with its original arguments; handing over %d live session(s)%s",
		r.Path, r.digest, rl.digest, len(sessions), list(ids))
	if err := r.execImage(); err != nil {
		r.failed = rl.key
		_ = os.Remove(handoverFile(d.Control))
		if upgrade {
			_ = os.Remove(UpgradeFile(d.Control))
		}
		return sessions, procs, fmt.Errorf("exec %s: %w", r.Path, err)
	}
	return nil, nil, nil
}

// execImage replaces the process with r.Path, its original argv and
// environment, passing the single-serve claim through when it holds one. It
// returns only when exec does (an error, or nil from a stand-in Exec).
func (r *Reloader) execImage() error {
	exec := r.Exec
	if exec == nil {
		exec = syscall.Exec
	}
	env := r.Env
	if r.Claim != nil {
		kept, restore, err := r.Claim.inherit(env)
		if err != nil {
			return err
		}
		defer restore()
		env = kept
	}
	return exec(r.Path, r.Args, env)
}

func list(ids []string) string {
	if len(ids) == 0 {
		return ""
	}
	return ": " + strings.Join(ids, ", ")
}

// adoptHandover adopts the sessions an earlier image of this process
// handed over before it re-executed: each lease is renewed and the session
// supervised as if this driver had started it. procs, when this process
// still holds them (an exec that failed), are reused; otherwise each child
// session is reaped by its process ID. A handover from another process is
// not adopted (its sessions are not this process's children): it is
// removed, and the ledger's lapse and reconcile settle them as before.
func (d *Driver) adoptHandover(ctx context.Context, procs map[string]*process) (bool, error) {
	path := handoverFile(d.Control)
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	_ = os.Remove(path)
	if err != nil {
		return false, err
	}
	var h handover
	if err := json.Unmarshal(data, &h); err != nil {
		return false, fmt.Errorf("the session handover cannot be read: %w", err)
	}
	if h.PID != os.Getpid() {
		d.logf("reload: a handover from process %d is not this process's (%d); its sessions are settled by their leases", h.PID, os.Getpid())
		return false, nil
	}
	for _, s := range h.Sessions {
		p := procs[s.Item]
		if p == nil {
			p = adopted(s)
		}
		d.adopt(ctx, s, p)
	}
	return true, nil
}

// adopted rebuilds a handed session's process. A child session (not held
// by a launcher, nor adopted after a restart) is this process's child
// still: it is reaped here; an adopted one is polled by its group.
func adopted(s handed) *process {
	p := &process{group: s.Group, exited: make(chan struct{}), alive: s.Alive, stop: s.Stop, dir: s.Dir, adopted: s.Adopted}
	if p.detached() || p.adopted || s.Group <= 0 {
		return p
	}
	go func() {
		var ws syscall.WaitStatus
		for {
			_, err := syscall.Wait4(s.Group, &ws, 0, nil)
			if errors.Is(err, syscall.EINTR) {
				continue
			}
			switch {
			case err != nil:
				// Already reaped (by the earlier image): its group decides.
			case ws.Signaled():
				p.err = fmt.Errorf("signal: %v", ws.Signal())
			case ws.ExitStatus() != 0:
				p.err = fmt.Errorf("exit status %d", ws.ExitStatus())
			}
			close(p.exited)
			return
		}
	}()
	return p
}

// adopt supervises a handed session: its lease is renewed by a keeper and
// its process followed by supervise, as a dispatched session's is.
func (d *Driver) adopt(ctx context.Context, s handed, p *process) {
	o := &owned{epoch: s.Epoch, agent: s.Agent, principal: s.Principal, session: s.Session, redispatch: s.Redispatch, proc: p}
	d.mu.Lock()
	if d.own == nil {
		d.own = map[string]*owned{}
	}
	d.own[s.Item] = o
	d.mu.Unlock()
	k := d.keep(ctx, s.Principal, s.Item, s.Epoch)
	d.logf("%s: adopted session %s (epoch %d) after the reload", s.Item, s.Session, s.Epoch)
	d.wg.Add(1)
	go func() {
		defer d.wg.Done()
		defer func() {
			k.stop()
			d.mu.Lock()
			if d.own[s.Item] == o {
				delete(d.own, s.Item)
			}
			d.mu.Unlock()
		}()
		d.supervise(ctx, p, k, worktree.Lease{Item: s.Item, Epoch: s.Epoch}, s.Session, d.abandoner(s.Item, s.Epoch, max(s.Redispatch, 1)))
	}()
}

// RecordRuntime writes this process's runtime record for a serve that
// sweeps outside Serve.
func (d *Driver) RecordRuntime() { d.recordRuntime(false) }

// recordRuntime writes this process's runtime record.
func (d *Driver) recordRuntime(reexec bool) {
	if d.Control == "" {
		return
	}
	host, _ := os.Hostname()
	r := Runtime{PID: os.Getpid(), Host: host, Started: time.Now().UTC().Format(time.RFC3339), Build: d.Build, Reexec: reexec}
	if d.Reload != nil {
		r.Path, r.Digest = d.Reload.Path, d.Reload.Running()
		if ok, why := RollbackGuard(r.Path, nil); !ok {
			r.Rollback = why
		}
	} else if d.Bin != "" {
		r.NoReload = true
		r.Path = d.Bin
		r.Digest, _ = Digest(d.Bin)
	}
	if err := writeJSON(RuntimeFile(d.Control), r); err != nil {
		d.logf("driver runtime record: %v", err)
	}
}

func (d *Driver) recordReloadHold(h *ReloadHold) {
	if d.Control == "" {
		return
	}
	r, err := ReadRuntime(d.Control)
	if err != nil || r.PID != os.Getpid() {
		return
	}
	r.ReloadHold = h
	if err := writeJSON(RuntimeFile(d.Control), r); err != nil {
		d.logf("driver runtime record: %v", err)
	}
}

func (d *Driver) appliedRevision() string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.revision
}

func (d *Driver) setAppliedRevision(rev string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.revision = rev
}

// driverSettings is the [driver] table of the policy the last sweep applied.
func (d *Driver) driverSettings() (kernel.Driver, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.settings, d.settingsKnown
}

func (d *Driver) setSettings(s kernel.Driver) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.settings, d.settingsKnown = s, true
}

// abandoner settles a session's lease that ended without satelle done (or
// whose session could not start): the item is dispatched again or, past
// redispatch, held as abandoned. A session that ended because the agent's
// service was unavailable (classify) is an unavailable lapse instead: the
// agent cools and the item is dispatched again, counting no abandonment.
func (d *Driver) abandoner(id string, epoch uint64, redispatch int) func(cause, why string, extra map[string]any) {
	return func(cause, why string, extra map[string]any) {
		_ = worktree.Remove(d.runtime(), id, epoch)
		d.dropCredential(id, epoch)
		if extra == nil {
			extra = map[string]any{}
		}
		extra["reason"] = why
		if cause == factory.LapseEnded {
			if u, decl, ok := d.classify(id, epoch, extra); ok && d.lapseUnavailable(id, epoch, u, decl, extra) {
				return
			}
		}
		held, err := d.Factory.Lapse(id, epoch, cause, redispatch, extra)
		switch {
		case err != nil && cause == factory.LapseBlocked && unknownLapseCause(err):
			d.logf("%s: epoch %d: %s; the hold was refused (%v), so the lease ends as a lapse", id, epoch, why, err)
			switch held, err := d.Factory.Lapse(id, epoch, factory.LapseEnded, redispatch, extra); {
			case err != nil:
				d.logf("%s: epoch %d: %s (%v)", id, epoch, why, err)
			case held:
				d.logf("%s: epoch %d: %s; held as abandoned", id, epoch, why)
			}
		case err != nil:
			d.logf("%s: epoch %d: %s (%v)", id, epoch, why, err)
		case held && cause == factory.LapseBlocked:
			d.logf("%s: epoch %d: %s; held", id, epoch, why)
		case held:
			d.logf("%s: epoch %d: %s; held as abandoned", id, epoch, why)
		default:
			d.logf("%s: epoch %d: %s; dispatching again", id, epoch, why)
		}
	}
}

func unknownLapseCause(err error) bool {
	if errors.Is(err, factory.ErrUnknownLapseCause) {
		return true
	}
	var refusal remote.RemoteError
	return errors.As(err, &refusal) && !errors.Is(err, hub.ErrUnreachable) && strings.HasPrefix(refusal.Message, factory.ErrUnknownLapseCause.Error()+" ")
}

// mayReexec reports whether a due re-execution may go ahead now: not while
// this build's own health window is in progress (the attempt file is its),
// nor while the hub is unreachable (a new build could not prove itself, and
// an outage never rolls a good build back). A wait is logged once.
func (d *Driver) mayReexec() bool {
	why := ""
	if d.window() != nil {
		why = "this build's health window is in progress"
	} else if err := d.reach(); err != nil && !factory.IsNewerLedger(err) {
		why = "the hub is unreachable (" + err.Error() + ")"
	}
	d.mu.Lock()
	again := why == d.deferred
	d.deferred = why
	d.mu.Unlock()
	if why != "" && !again {
		d.logf("reload: the re-execution waits: %s", why)
	}
	return why == ""
}
