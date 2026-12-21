package driver

import (
	"fmt"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/frame"
	"github.com/orbelle/satelle/v2/kernel"
)

func otherHosts(hosts []factory.HostLoad, host string) []factory.HostLoad {
	var out []factory.HostLoad
	for _, h := range hosts {
		if h.Host != host {
			out = append(out, h)
		}
	}
	return out
}

func lessLoaded(others []factory.HostLoad, running int) (factory.HostLoad, bool) {
	var least factory.HostLoad
	found := false
	for _, h := range others {
		if !h.Ready || !h.Free() || h.Running >= running {
			continue
		}
		if !found || h.Running < least.Running {
			least, found = h, true
		}
	}
	return least, found
}

func (d *Driver) noteBalance(id, host string, running int, least factory.HostLoad) {
	line := fmt.Sprintf("balance: host %s runs %d session(s), more than host %s's %d of %d; %s and the stories after it wait for that host to take its share",
		host, running, least.Host, least.Running, least.MaxParallel, id)
	d.mu.Lock()
	same := d.balancing == line
	d.balancing = line
	d.mu.Unlock()
	if !same {
		d.logf("%s", line)
	}
}

func (d *Driver) noteLapsed(id, host, deferredTo string) {
	d.logf("balance: %s waited one sweep for host %s, which did not start it; the deferral lapsed, so host %s starts it in its free slot", id, deferredTo, host)
}

func (d *Driver) setHeldBack(held bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.heldBack = held
	if !held {
		d.balancing = ""
	}
}

func (d *Driver) HeldBack() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.heldBack
}

func (d *Driver) reports() bool { return d.AtEpoch != nil && !d.Once }

func (d *Driver) reportDue(s *factory.State) (time.Time, bool) {
	if !d.reports() || d.drainingNow() {
		return time.Time{}, false
	}
	r := s.Drivers[d.host()]
	if r == nil {
		return time.Time{}, false
	}
	at := time.UnixMilli(r.At)
	d.mu.Lock()
	if d.reportedAt.After(at) {
		at = d.reportedAt
	}
	d.mu.Unlock()
	return at.Add(factory.HostReportEvery), true
}

func (d *Driver) report(s *factory.State, limit, reviewers int, ready bool, admission *factory.HostAdmission, now int64) {
	if !d.reports() {
		return
	}
	host := d.host()
	c := d.leaseClaim(0)
	c.MaxParallel, c.MaxReviewers, c.Ready, c.Checking, c.Admission = &limit, reviewers, ready, d.checkingIDs(), admission
	if s.Pending != nil {
		c.Pending = s.Pending.Seq
	}
	c.HostAgents = d.hostAgents(s, now)
	if !s.ReportDue(host, c, now) {
		return
	}
	c.Pressure = ReadPressure(d.pressureDir())
	err := d.Factory.ReportDriver(driverActor, c)
	if err != nil && d.noteHub(err) {
		return
	}
	why := ""
	if err != nil {
		why = fmt.Sprintf("driver report: host %s with max_parallel %d: %v; the other hosts do not count this one when they balance", host, limit, err)
	}
	d.mu.Lock()
	if err == nil {
		d.reportedAt = d.Factory.Now()
	}
	same := d.reportRefused == why
	d.reportRefused = why
	d.mu.Unlock()
	if !same && why != "" {
		d.logf("%s", why)
	}
}

func (d *Driver) hostAgents(s *factory.State, now int64) []factory.ReportedAgent {
	d.mu.Lock()
	declared := d.declared
	d.mu.Unlock()
	as := frame.HostAgents(s, declared, d.host(), time.UnixMilli(now))
	for i, a := range as {
		if spec, ok := declared[a.Agent]; ok && !d.installed(spec.Launch) {
			as[i].State, as[i].Until, as[i].Recovering = frame.AgentMissing, "", false
			as[i].Cause = fmt.Sprintf("not installed (%s not found)", firstOr(spec.Launch, "no launch command"))
		}
	}
	return frame.ReportAgents(as)
}

func (d *Driver) performerLimit(declared kernel.Driver) int {
	limit, err := d.HostDriver.Sessions(declared.MaxParallel)
	why := ""
	if err != nil {
		why = fmt.Sprintf("host %s: %v; refused, so this host keeps the policy's limit of %d", d.host(), err, limit)
	}
	d.mu.Lock()
	same := d.limitRefused == why
	d.limitRefused = why
	d.mu.Unlock()
	if !same && why != "" {
		d.logf("%s", why)
	}
	return limit
}

func balanceWait(every time.Duration) time.Duration { return every / 4 }
