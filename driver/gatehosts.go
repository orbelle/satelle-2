package driver

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/gate"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/policy"
)

func gateRunner(hosts []string, live []factory.HostLoad, self string) string {
	for _, h := range hosts {
		if h == self || slices.ContainsFunc(live, func(l factory.HostLoad) bool { return l.Host == h }) {
			return h
		}
	}
	return ""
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
		return true, ""
	}
	host := d.host()
	switch runner := gateRunner(hosts, s.Hosts(now.UnixMilli()), host); {
	case runner == host:
		d.fallingBack(it, false)
		return true, ""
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

func (d *Driver) gateHostChecks(ctx context.Context, s *factory.State, blockers []string, it *factory.Item, st kernel.Station) {
	if p, ok := s.PresentedRevision(it.ID); ok && p.Policy != s.Policy.Revision {
		return
	}
	if d.pausedForApply(s, blockers, it) {
		return
	}
	d.checks(ctx, s, it, st, d.Factory, "")
}
