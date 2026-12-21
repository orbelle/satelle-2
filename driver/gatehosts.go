package driver

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/gate"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/policy"
)

// gateRunner is the gate host that runs an item's gates at a station: a
// named live host already running them keeps them (running), so the
// pressure a run raises never starts it again on a second host; else the
// first named live host not over its pressure limit; else the first live
// one. Hosts read each other's pressure from their reports, and their own
// from their own report too, so they agree; only a host absent from the
// live list (not yet reported) goes by its own reading, selfOver.
func gateRunner(hosts []string, live []factory.HostLoad, self string, selfOver bool, running func(host string) bool) string {
	var named []string
	var over []bool
	for _, h := range hosts {
		i := slices.IndexFunc(live, func(l factory.HostLoad) bool { return l.Host == h })
		if h != self && i < 0 {
			continue
		}
		if running != nil && running(h) {
			return h
		}
		o := h == self && i < 0 && selfOver
		if i >= 0 {
			_, o = live[i].OverLimit()
		}
		named, over = append(named, h), append(over, o)
	}
	for i, h := range named {
		if !over[i] {
			return h
		}
	}
	if len(named) > 0 {
		return named[0]
	}
	return ""
}

// runnerFor is gateRunner for the item: this host keeps a run it has in
// progress, another host one its report shows it checking.
func (d *Driver) runnerFor(pol *policy.Policy, s *factory.State, it *factory.Item, hosts []string, now time.Time) string {
	host := d.host()
	running := func(h string) bool {
		if h == host {
			return d.checkingNow(it.ID)
		}
		r := s.Drivers[h]
		return r != nil && slices.Contains(r.Checking, it.ID)
	}
	return gateRunner(hosts, s.Hosts(now.UnixMilli()), host, len(d.overLimits(pol)) > 0, running)
}

// GatePressureWait bounds how long a new gate run waits for its host to
// come under its pressure limit when no other host can run it; past it the
// run starts anyway, at the gate's lowered priority.
const GatePressureWait = 10 * time.Minute

// pressureHeldGap is how long a pressure hold lasts unasked: a hold the
// sweep has not renewed for longer (the item left the station, or the
// driver stopped) starts its bound afresh when the run is held again.
const pressureHeldGap = 5 * time.Minute

// pressureHold is a gate run's wait for its host's pressure: since it
// first waited, and when a sweep last held it.
type pressureHold struct{ since, seen time.Time }

// MaxGatesWaitCause is the wait of a gate run held by [driver] max_gates.
func MaxGatesWaitCause(host string, limit int) string {
	return fmt.Sprintf("host %s runs at most max_gates %d gate runs at once and all are in progress; this gate run starts when one ends", host, limit)
}

// PressureWaitCause is the wait of a gate run held by its host's pressure
// (over: each resource over its limit, with the limit).
func PressureWaitCause(host string, over []string) string {
	return fmt.Sprintf("host %s is over its pressure limit (%s): new gate runs wait until it is under it, or %s while no other host can run them",
		host, strings.Join(over, ", "), GatePressureWait)
}

// overLimits names each resource whose pressure is above its limit (the
// policy's [driver] pressure, as host.local.toml overrides it) with that
// limit, such as "cpu 20". A resource that cannot be read is not over.
func (d *Driver) overLimits(pol *policy.Policy) []string {
	return overLimits(pol, d.hostDriver())
}

// overLimits is Driver.overLimits for the host settings local.
func overLimits(pol *policy.Policy, local policy.HostDriver) []string {
	limits := merged(pol.Driver.Pressure, local.Pressure)
	dir := cmp.Or(local.PressureDir, DefaultPressureDir)
	var over []string
	for _, name := range slices.Sorted(maps.Keys(limits)) {
		if v, err := readPressure(dir, name); err == nil && v > limits[name] {
			over = append(over, fmt.Sprintf("%s %g", name, limits[name]))
		}
	}
	return over
}

func (d *Driver) gatesRunning() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return len(d.checking)
}

// gateAdmit reports whether a new gate run of the item may start on this
// host now: not while max_gates runs are in progress, and not while the
// host is over its pressure limit, until GatePressureWait has passed (the
// caller has already routed the run to another live host under its limit
// when one can run it). Otherwise it returns the wait's cause.
func (d *Driver) gateAdmit(pol *policy.Policy, it *factory.Item, now time.Time) (bool, string) {
	host := d.host()
	if n := pol.Driver.MaxGates; n > 0 && d.gatesRunning() >= n {
		return false, MaxGatesWaitCause(host, n)
	}
	over := d.overLimits(pol)
	key := it.ID + "@" + it.Station
	d.mu.Lock()
	defer d.mu.Unlock()
	if len(over) == 0 {
		delete(d.pressureHeld, key)
		return true, ""
	}
	h := d.pressureHeld[key]
	if h == nil || now.Sub(h.seen) > pressureHeldGap {
		if d.pressureHeld == nil {
			d.pressureHeld = map[string]*pressureHold{}
		}
		h = &pressureHold{since: now}
		d.pressureHeld[key] = h
	}
	h.seen = now
	if now.Sub(h.since) >= GatePressureWait {
		delete(d.pressureHeld, key)
		return true, ""
	}
	return false, PressureWaitCause(host, over)
}

// admitGate is gateAdmit recording the wait (the primary records it on the
// item, where satelle status shows it) and logging the first hold.
func (d *Driver) admitGate(pol *policy.Policy, it *factory.Item, now time.Time) bool {
	ok, cause := d.gateAdmit(pol, it, now)
	key := it.ID + "@" + it.Station
	d.mu.Lock()
	logged := d.gateLogged[key]
	switch {
	case ok:
		delete(d.gateLogged, key)
	case d.gateLogged == nil:
		d.gateLogged = map[string]string{key: cause}
	default:
		d.gateLogged[key] = cause
	}
	d.mu.Unlock()
	if ok {
		return true
	}
	switch {
	case !d.Primary():
		// The item's wait is the primary's to record: log a hold here once.
		if logged != cause {
			d.logf("%s: gates at %s wait: %s", it.ID, it.Station, cause)
		}
	case it.CheckWait == nil || it.CheckWait.Gate != "" || it.CheckWait.Cause != cause:
		d.wait(it, cause)
	}
	return false
}

// pressureContext is ctx naming, while its host is over its pressure
// limit, the pressure for a check's timeout (gate.WithPressure).
func (d *Driver) pressureContext(ctx context.Context, pol *policy.Policy) context.Context {
	return pressureContext(ctx, d.host(), func() []string { return d.overLimits(pol) })
}

func pressureContext(ctx context.Context, host string, overLimits func() []string) context.Context {
	return gate.WithPressure(ctx, func() string {
		if over := overLimits(); len(over) > 0 {
			return fmt.Sprintf("host %s was over its pressure limit (%s)", host, strings.Join(over, ", "))
		}
		return ""
	})
}

func lastLive(s *factory.State, hosts []string) time.Time {
	var at int64
	for _, h := range hosts {
		if r := s.Drivers[h]; r != nil {
			at = max(at, r.At+factory.HostLive.Milliseconds())
		}
	}
	if at == 0 {
		return time.Time{}
	}
	return time.UnixMilli(at)
}

func GateHostWaitCause(station string, hosts []string) string {
	if len(hosts) == 0 {
		return fmt.Sprintf("the gate_hosts of station %s's resources name no host in common; the primary runs its gates once it has waited %s", station, gate.QueueWait)
	}
	return fmt.Sprintf("its gates at %s run on gate host %s, none of which is live; the primary runs them once none has been live for %s",
		station, strings.Join(hosts, ", "), gate.QueueWait)
}

func gateHostFallback(station string, hosts []string, primary string) string {
	named := strings.Join(hosts, ", ")
	if named == "" {
		named = "none in common"
	}
	return fmt.Sprintf("no gate host of station %s (%s) was live for %s, so primary host %s ran its gates", station, named, gate.QueueWait, primary)
}

func (d *Driver) gateRoute(pol *policy.Policy, s *factory.State, it *factory.Item, st kernel.Station, now time.Time) (bool, string) {
	hosts, named := pol.Process.StationGateHosts(st)
	if !named {
		return d.admitGate(pol, it, now), ""
	}
	host := d.host()
	switch runner := d.runnerFor(pol, s, it, hosts, now); {
	case runner == host:
		d.fallingBack(it, false)
		return d.admitGate(pol, it, now), ""
	case runner != "":
		d.fallingBack(it, false)
		return false, ""
	}
	fallback := gateHostFallback(it.Station, hosts, host)
	cause := GateHostWaitCause(it.Station, hosts)
	w := it.CheckWait
	if w != nil && w.Gate != "" && d.fellBackAt(it) {
		return true, fallback
	}
	if w == nil || w.Gate != "" || w.Cause != cause {
		d.fallingBack(it, false)
		d.wait(it, cause)
		return false, ""
	}
	since := lastLive(s, hosts)
	if w.Since.After(since) {
		since = w.Since
	}
	if now.Sub(since) < gate.QueueWait {
		return false, ""
	}
	d.fallingBack(it, true)
	return true, fallback
}

func (d *Driver) fallingBack(it *factory.Item, on bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if !on {
		delete(d.fellBack, it.ID)
		return
	}
	if d.fellBack == nil {
		d.fellBack = map[string]string{}
	}
	d.fellBack[it.ID] = it.Station
}

func (d *Driver) fellBackAt(it *factory.Item) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	station, ok := d.fellBack[it.ID]
	return ok && station == it.Station
}

func (d *Driver) runsGatesHere(pol *policy.Policy, s *factory.State, it *factory.Item, st kernel.Station, now time.Time) bool {
	hosts, named := pol.Process.StationGateHosts(st)
	return named && d.runnerFor(pol, s, it, hosts, now) == d.host()
}

func (d *Driver) gateHostChecks(ctx context.Context, pol *policy.Policy, s *factory.State, it *factory.Item, st kernel.Station) {
	if p, ok := s.PresentedRevision(it.ID); ok && p.Policy != s.Policy.Revision {
		return
	}
	if d.pausedForApply(s, it) {
		return
	}
	if !d.checkingNow(it.ID) && !d.admitGate(pol, it, d.Factory.Now()) {
		return
	}
	d.checks(ctx, pol, s, it, st, d.Factory, "")
}
