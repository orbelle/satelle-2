package driver

import (
	"cmp"
	"time"
)

const (
	nextFloor    = 5 * time.Second
	provingFloor = time.Second
)

func (d *Driver) Next() time.Time {
	if at, ok := d.retryAt(); ok {
		return at
	}
	if at, ok := d.busyAt(); ok {
		// A busy hub is sent nothing before its Retry-After, but the
		// driver lease's renewal when that falls due first.
		if renew, due := d.renewDue(); due && renew.Before(at) {
			return renew
		}
		return at
	}
	next := d.scheduled()
	if at, ok := d.proving(); ok && (next.IsZero() || at.Before(next)) {
		return at
	}
	return next
}

func (d *Driver) proving() (time.Time, bool) {
	local := time.Now()
	h := d.window()
	if h == nil {
		d.mu.Lock()
		retry := d.unrecorded
		d.mu.Unlock()
		if retry {
			return local.Add(cmp.Or(d.RetryWait, time.Minute)), true
		}
		return time.Time{}, false
	}
	now := d.now()
	left := max(HealthSweeps-h.count(), 1)
	pace := h.due(now).Sub(now) / time.Duration(left+1)
	return local.Add(max(pace, provingFloor)), true
}

func (d *Driver) scheduled() time.Time {
	var next time.Time
	floor := time.Now().Add(nextFloor)
	due := func(at time.Time) {
		if at.IsZero() {
			return
		}
		if at.Before(floor) {
			at = floor
		}
		if next.IsZero() || at.Before(next) {
			next = at
		}
	}
	if d.Train != nil {
		due(d.Train.Next())
	}
	if d.HeldBack() {
		due(time.Now())
	}
	s, err := d.Factory.Snapshot()
	if err != nil || s.Policy == nil {
		return next
	}
	now := d.Factory.Now()
	local := time.Now()
	if at, ok := d.renewDue(); ok {
		due(at)
	} else if d.AtEpoch != nil && s.DriverLease.Live(now.UnixMilli()) {
		due(time.UnixMilli(s.DriverLease.Until).Add(local.Sub(now)).Add(time.Second))
	} else if d.AtEpoch != nil {
		due(local)
	}
	retry := local.Add(cmp.Or(d.RetryWait, time.Minute))
	if d.waitingForPolicy() {
		due(retry)
	}
	hubDue := func(at time.Time) { due(at.Add(local.Sub(now))) }
	if at, ok := d.reportDue(s); ok {
		hubDue(at)
	}
	for _, it := range items(s) {
		switch {
		case it.Done || it.Cancelled || it.Station == "":
		case it.Lease != nil && !it.Lease.Train && !d.supervising(it.ID):
			hubDue(time.UnixMilli(it.Lease.Until).Add(time.Second))
		case d.supersededHere(it):
			due(retry)
		case it.Lease == nil && it.Hold == nil && (it.CheckWait != nil || it.Run.Unresolved()):
			due(retry)
		}
	}
	for _, u := range s.Cooling(d.host(), now) {
		if until, err := time.Parse(time.RFC3339, u.Until); err == nil {
			hubDue(until.Add(time.Second))
		}
	}
	return next
}
