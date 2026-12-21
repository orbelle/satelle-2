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

// gateRunner is the gate host that runs a station's gates: the first named
// host that is live and not over its reported pressure limit, else the
// first live one. Every host decides from the same reports, so they agree.
func gateRunner(hosts []string, live []factory.HostLoad, self string) string {
	first := ""
	for _, h := range hosts {
		i := slices.IndexFunc(live, func(l factory.HostLoad) bool { return l.Host == h })
		if h != self && i < 0 {
			continue
		}
		if first == "" {
			first = h
		}
		if i >= 0 {
			if _, over := live[i].OverLimit(); over {
				continue
			}
		}
		return h
	}
	return first
}

// GatePressureWait bounds how long a new gate run waits for its host to
// come under its pressure limit when no other host can run it; past it the
// run starts anyway, at the gate's lowered priority.
const GatePressureWait = 10 * time.Minute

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
	local := d.hostDriver()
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
	since, ok := d.pressureHeld[key]
	if !ok {
		if d.pressureHeld == nil {
			d.pressureHeld = map[string]time.Time{}
		}
		since = now
		d.pressureHeld[key] = since
	}
	if now.Sub(since) >= GatePressureWait {
		delete(d.pressureHeld, key)
		return true, ""
	}
	return false, PressureWaitCause(host, over)
}

// admitGate is gateAdmit recording the wait (the primary records it on the
// item, where satelle status shows it) and logging the first hold.
func (d *Driver) admitGate(pol *policy.Policy, it *factory.Item, now time.Time) bool {
	ok, cause := d.gateAdmit(pol, it, now)
	if ok {
		return true
	}
	if it.CheckWait == nil || it.CheckWait.Gate != "" || it.CheckWait.Cause != cause {
		if !d.Primary() {
			d.logf("%s: gates at %s wait: %s", it.ID, it.Station, cause)
		}
		d.wait(it, cause)
	}
	return false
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
	switch runner := gateRunner(hosts, s.Hosts(now.UnixMilli()), host); {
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

func (d *Driver) runsGatesHere(pol *policy.Policy, s *factory.State, st kernel.Station, now time.Time) bool {
	hosts, named := pol.Process.StationGateHosts(st)
	return named && gateRunner(hosts, s.Hosts(now.UnixMilli()), d.host()) == d.host()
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
	d.checks(ctx, s, it, st, d.Factory, "")
}
