package driver

import (
	"cmp"
	"context"
	"fmt"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/kernel"
)

const DefaultUpdateEvery = 15 * time.Minute

type SelfUpdate struct {
	Every  time.Duration
	Update func(ctx context.Context) (from, to string, err error)
	Now    func() time.Time
	next   time.Time
	failed string
}

func (u *SelfUpdate) now() time.Time {
	if u.Now != nil {
		return u.Now()
	}
	return time.Now()
}

func (d *Driver) selfUpdate(ctx context.Context) {
	u := d.SelfUpdate
	if u == nil || u.Update == nil || d.Reload == nil || d.Reload.requested != "" {
		return
	}
	if onDisk, err := d.Reload.onDisk(); err != nil || onDisk != d.Reload.digest {
		if err == nil {
			d.Reload.Request(fmt.Sprintf("its executable %s was replaced while it ran", d.Reload.Path))
		}
		return
	}
	now := u.now()
	if now.Before(u.next) {
		return
	}
	u.next = now.Add(cmp.Or(u.Every, DefaultUpdateEvery))
	from, to, err := u.Update(ctx)
	if err != nil {
		d.logf("update: %v; serve keeps running its current build", err)
		d.recordUpdateFailed(from, to, err)
		return
	}
	u.failed = ""
	if to == "" {
		return
	}
	if err := d.Factory.RecordDriverUpdated(factory.DriverUpdated{From: from, To: to, Path: d.Reload.Path}); err != nil {
		d.logf("update: driver.updated (%s -> %s) not recorded: %v", from, to, err)
	}
	d.logf("update: installed release %s over %s at %s; restarting into it between sweeps (live sessions keep running)", to, from, d.Reload.Path)
	d.repinHooks(to)
	d.Reload.Request(fmt.Sprintf("satelle update installed release %s over %s", to, from))
}

func (d *Driver) recordUpdateFailed(from, to string, err error) {
	u := d.SelfUpdate
	if to == "" || u.failed == to {
		return
	}
	u.failed = to
	f := factory.DriverUpdateFailed{From: from, Release: to, Path: d.Reload.Path, Error: err.Error()}
	if rerr := d.Factory.RecordDriverUpdateFailed(f); rerr != nil {
		d.logf("update: driver.update-failed (%s -> %s) not recorded: %v", from, to, rerr)
	}
}

func (d *Driver) reloadDue(ctx context.Context, settings kernel.Driver) *reload {
	if d.halted(ctx) {
		return nil
	}
	return d.Reload.due(settings, d.logf)
}
