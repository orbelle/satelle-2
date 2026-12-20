package factory

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"time"
)

const OpDriverReport = "driver.report"

const (
	HostLive        = 2 * time.Minute
	HostReportEvery = time.Minute
)

type DriverReport struct {
	Host        string
	Holder      string
	MaxParallel int
	Ready       bool `json:",omitempty"`
	At          int64
}

type HostLoad struct {
	Host        string `json:"host"`
	Running     int    `json:"running"`
	MaxParallel int    `json:"max_parallel"`
	Primary     bool   `json:"primary,omitempty"`
	Ready       bool   `json:"ready,omitempty"`
}

func (h HostLoad) Free() bool { return h.Running < h.MaxParallel }

func (it *Item) HoldsPerformerSlot(now int64) bool {
	return it.Finished() == "" && it.Lease != nil && !it.Lease.Interactive && !it.Lease.Train && it.Lease.Until > now
}

func (it *Item) SessionHost() string {
	if it.Lease == nil {
		return ""
	}
	if it.Lease.Host != "" {
		return it.Lease.Host
	}
	if r := it.Run; r != nil && r.Epoch == it.Lease.Epoch {
		return r.Host()
	}
	return ""
}

func (r *DriverReport) live(now int64) bool {
	return r != nil && now-r.At < HostLive.Milliseconds()
}

func (s *State) ReportDue(host string, maxParallel int, ready bool, now int64) bool {
	r := s.Drivers[host]
	return r == nil || r.MaxParallel != maxParallel || r.Ready != ready || now-r.At >= HostReportEvery.Milliseconds()
}

func (s *State) Hosts(now int64) []HostLoad {
	var out []HostLoad
	for _, host := range slices.Sorted(maps.Keys(s.Drivers)) {
		r := s.Drivers[host]
		if !r.live(now) {
			continue
		}
		out = append(out, HostLoad{Host: host, MaxParallel: r.MaxParallel, Ready: r.Ready,
			Primary: s.DriverLease.Live(now) && s.DriverLease.Host == host})
	}
	for _, it := range s.Items {
		if !it.HoldsPerformerSlot(now) {
			continue
		}
		host := it.SessionHost()
		for i := range out {
			if out[i].Host == host {
				out[i].Running++
			}
		}
	}
	return out
}

func (f *Factory) ReportDriver(actor string, c DriverClaim) error {
	return f.update(func(s *State) error {
		if err := s.MayHoldDriverLease(actor); err != nil {
			return err
		}
		if c.Host == "" {
			return errors.New("driver.report names no host")
		}
		if c.MaxParallel == nil {
			return fmt.Errorf("driver.report of host %s names no max_parallel", c.Host)
		}
		limit := *c.MaxParallel
		if limit < 0 {
			return fmt.Errorf("driver.report of host %s names max_parallel %d, not zero or more", c.Host, limit)
		}
		r := &DriverReport{Host: c.Host, Holder: actor, MaxParallel: limit, Ready: c.Ready, At: f.now().UnixMilli()}
		if s.Drivers == nil {
			s.Drivers = map[string]*DriverReport{}
		}
		s.Drivers[c.Host] = r
		s.record(actor, OpDriverReport, DriverLeaseSubject, "", mustJSON(map[string]any{
			"host": c.Host, "max_parallel": limit, "ready": c.Ready}))
		return nil
	})
}
