package driver

import (
	"cmp"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/frame"
	"github.com/orbelle/satelle/v2/gate"
	"github.com/orbelle/satelle/v2/gitx"
	"github.com/orbelle/satelle/v2/hub"
	"github.com/orbelle/satelle/v2/kernel"
)

const driverActor = "satelle"

const (
	RolePrimary = "primary"
	RoleStandby = "standby"
)

func (d *Driver) leaseClaim(epoch uint64) factory.DriverClaim {
	return factory.DriverClaim{Host: d.host(), Version: d.Build.Version, Commit: d.Build.Commit, Hooks: d.hookBuild(), Epoch: epoch, Programs: d.hostPrograms()}
}

func (d *Driver) setDeclared(agents map[string]kernel.Agent) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.declared = agents
}

func (d *Driver) reportedClaim(s *factory.State, epoch uint64) factory.DriverClaim {
	c := d.leaseClaim(epoch)
	d.mu.Lock()
	last, declared := d.reported, d.declared
	d.mu.Unlock()
	now := d.Factory.Now()
	if !last.IsZero() && now.Sub(last) < factory.DriverStatusEvery {
		return c
	}
	fr := frame.Build(s, frame.Settings{Agents: declared, Host: d.host(), Now: now})
	c.Report = &factory.DriverStatus{Build: d.Build.Kind, Agents: frame.ReportAgents(fr.Agents), Stopped: d.currentSpell()}
	return c
}

func (d *Driver) noteReport(c factory.DriverClaim) {
	if c.Report != nil {
		d.reported = d.Factory.Now()
	}
}

func (d *Driver) Primary() bool {
	if d.AtEpoch == nil {
		return true
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.leading != nil
}

func (d *Driver) primaryLedger() Ledger {
	if d.AtEpoch == nil {
		return d.Factory
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.primaryLocked()
}

func (d *Driver) primaryLocked() Ledger {
	if d.leading != nil {
		return d.leading
	}
	return d.AtEpoch(cmp.Or(d.lastEpoch, math.MaxUint64))
}

func (d *Driver) lead(s *factory.State) bool {
	if d.AtEpoch == nil {
		return true
	}
	if d.Once {
		return d.leadOnce(s)
	}
	d.mu.Lock()
	held, renewed := d.lease, d.renewed
	d.mu.Unlock()
	if held == nil && d.drainingNow() {
		return false
	}
	if held != nil && s.DriverLease != nil && s.DriverLease.Epoch > held.Epoch {
		d.drop(held, s.DriverFence(held.Epoch))
		held = nil
	}
	if held != nil {
		if time.Since(renewed.Round(0)) < d.tick() {
			return true
		}
		c := d.reportedClaim(s, held.Epoch)
		asked := d.now()
		l, err := d.Factory.RenewDriver(driverActor, c)
		took := d.now().Sub(asked)
		if err == nil {
			d.hubAnswered(took)
			d.mu.Lock()
			if d.lease != nil && d.lease.Epoch == l.Epoch {
				d.lease, d.renewed = &l, time.Now()
			}
			d.noteReport(c)
			d.mu.Unlock()
			return true
		}
		d.hubReplied(err, took)
		switch {
		case hub.Revoked(err) && d.noteHub(err):
			return false
		case factory.DriverFenced(err):
			d.drop(held, err)
		case d.noteHubTook(err, took) && time.Since(renewed.Round(0)) < factory.LeaseSeconds*time.Second:
			return true
		case time.Since(renewed.Round(0)) < factory.LeaseSeconds*time.Second:
			d.logf("driver lease: renewal of epoch %d: %v; this serve stays primary until the hub refuses its epoch", held.Epoch, err)
			return true
		default:
			d.drop(held, fmt.Errorf("its renewals failed for a whole lease: %w", err))
		}
	}
	c := d.reportedClaim(s, 0)
	asked := d.now()
	l, err := d.Factory.ClaimDriver(driverActor, c)
	took := d.now().Sub(asked)
	if d.noteHubTook(err, took) {
		return false
	}
	if err != nil {
		d.hubReplied(err, took)
		d.standby(err)
		return false
	}
	leading := d.AtEpoch(l.Epoch)
	d.hubAnswered(took)
	d.mu.Lock()
	reclaimed := d.lastEpoch != 0
	d.noteReport(c)
	d.lease, d.renewed, d.leading, d.lastEpoch = &l, time.Now(), leading, l.Epoch
	d.standing = ""
	if d.Train != nil {
		d.Train.actAs(leading)
	}
	d.mu.Unlock()
	if reclaimed {
		d.noteReclaim()
	}
	d.logf("driver lease: %s at epoch %d on host %s (build %s %.12s): this serve runs the gates, judges, sweeps and trains, and dispatches agent stations",
		RolePrimary, l.Epoch, l.Host, l.Version, l.Commit)
	return true
}

func (d *Driver) leadOnce(s *factory.State) bool {
	if l := s.DriverLease; l.Live(d.Factory.Now().UnixMilli()) && l.Host != d.host() {
		d.standby(fmt.Errorf("%w by %s on host %s at epoch %d", factory.ErrDriverHeld, l.Holder, l.Host, l.Epoch))
		return false
	}
	d.mu.Lock()
	d.leading = d.Factory
	d.mu.Unlock()
	return true
}

func (d *Driver) standby(err error) {
	why := err.Error()
	if factory.DriverHeld(err) {
		why = why[strings.Index(why, factory.ErrDriverHeld.Error()):]
		why, _, _ = strings.Cut(why, " until ")
	}
	d.mu.Lock()
	same := d.standing == why
	d.standing = why
	d.mu.Unlock()
	if same {
		return
	}
	if factory.DriverHeld(err) {
		d.logf("driver lease: %s: %s; this serve dispatches agent stations only and claims the lease when it is free", RoleStandby, why)
		return
	}
	d.logf("driver lease: driver.claim refused: %s; this serve is a %s and dispatches agent stations only", why, RoleStandby)
}

func (d *Driver) fencedOut(err error) bool {
	if hub.Revoked(err) && d.noteHub(err) {
		return true
	}
	if d.AtEpoch == nil || !factory.DriverFenced(err) {
		return false
	}
	d.mu.Lock()
	held := d.lease
	d.mu.Unlock()
	if held != nil {
		if l, rerr := d.Factory.RenewDriver(driverActor, d.leaseClaim(held.Epoch)); rerr == nil {
			d.mu.Lock()
			if d.lease == held {
				d.lease, d.renewed = &l, time.Now()
			}
			d.mu.Unlock()
			d.logf("driver lease: an act of an earlier driver epoch was refused as fenced (%v); epoch %d is still this serve's", err, held.Epoch)
			return false
		}
	}
	d.drop(held, err)
	return true
}

func (d *Driver) drop(held *factory.DriverLease, err error) {
	d.mu.Lock()
	if d.lease != held {
		d.mu.Unlock()
		return
	}
	d.lease, d.leading = nil, nil
	if d.Train != nil {
		d.Train.actAs(d.primaryLocked())
	}
	d.mu.Unlock()
	if held != nil {
		d.logf("driver lease: epoch %d is fenced (%v): this serve is now a %s; it records nothing more as primary and keeps supervising and renewing the sessions it launched",
			held.Epoch, err, RoleStandby)
	}
}

func (d *Driver) ReleaseLease() {
	d.mu.Lock()
	l := d.lease
	d.lease, d.leading = nil, nil
	if l != nil && d.Train != nil {
		d.Train.actAs(d.primaryLocked())
	}
	d.mu.Unlock()
	if l == nil {
		return
	}
	if err := d.Factory.ReleaseDriver(driverActor, d.leaseClaim(l.Epoch)); err != nil {
		d.logf("driver lease: release of epoch %d: %v; a standby takes it once it lapses", l.Epoch, err)
		return
	}
	d.logf("driver lease: released epoch %d; a standby takes it at its next sweep", l.Epoch)
}

func (d *Driver) renewDue() (time.Time, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.lease == nil {
		return time.Time{}, false
	}
	return d.renewed.Add(d.tick()), true
}

func (d *Driver) fetchPresented(it *factory.Item, revision string) {
	if revision == "" || it.Git != nil && it.Git.Branch == "" || it.Git == nil && it.Revision == "" {
		return
	}
	repo, err := gate.Checkout(d.Control, it.Member)
	if err != nil {
		return
	}
	if _, err := gitx.Commit(repo, revision); err == nil {
		return
	}
	if it.Git == nil {
		if _, err := gitx.Run(repo, "fetch", "--quiet", "--no-tags", "origin"); err != nil {
			d.logf("%s: fetch of origin for its gates on %s: %v", it.ID, short(revision), err)
		}
		return
	}
	branch := it.Git.Branch
	if _, err := gitx.Run(repo, "fetch", "--quiet", "--no-tags", "origin", "+refs/heads/"+branch+":refs/remotes/origin/"+branch); err != nil {
		d.logf("%s: fetch of %s for its gates: %v", it.ID, branch, err)
	}
}
