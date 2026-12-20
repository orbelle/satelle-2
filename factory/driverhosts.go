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
	Ready       bool           `json:",omitempty"`
	Admission   *HostAdmission `json:",omitempty"`
	At          int64
}

type HostPressure struct {
	Resource string  `json:"resource"`
	Avg60    float64 `json:"avg60"`
	Limit    float64 `json:"limit"`
	Unread   string  `json:"unread,omitempty"`
}

type HostBuffer struct {
	Name   string `json:"name"`
	Count  int    `json:"count"`
	Buffer int    `json:"buffer"`
}

type HostAdmission struct {
	Pressure []HostPressure `json:"pressure,omitempty"`
	Buffers  []HostBuffer   `json:"buffers,omitempty"`
	Holding  string         `json:"holding,omitempty"`
}

func (a *HostAdmission) Set() bool {
	return a != nil && (len(a.Pressure) > 0 || len(a.Buffers) > 0 || a.Holding != "")
}

func (a *HostAdmission) shape() string {
	if !a.Set() {
		return ""
	}
	out := a.Holding
	for _, p := range a.Pressure {
		out += fmt.Sprintf("|%s<%g", p.Resource, p.Limit)
	}
	for _, b := range a.Buffers {
		out += fmt.Sprintf("|%s %d/%d", b.Name, b.Count, b.Buffer)
	}
	return out
}

type HostLoad struct {
	Host        string `json:"host"`
	Running     int    `json:"running"`
	MaxParallel int    `json:"max_parallel"`
	Primary     bool   `json:"primary,omitempty"`
	Ready       bool   `json:"ready,omitempty"`

	Admission *HostAdmission `json:"admission,omitempty"`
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

func (s *State) ReportDue(host string, maxParallel int, ready bool, a *HostAdmission, now int64) bool {
	r := s.Drivers[host]
	return r == nil || r.MaxParallel != maxParallel || r.Ready != ready || r.Admission.shape() != a.shape() || now-r.At >= HostReportEvery.Milliseconds()
}

func (s *State) Hosts(now int64) []HostLoad {
	var out []HostLoad
	for _, host := range slices.Sorted(maps.Keys(s.Drivers)) {
		r := s.Drivers[host]
		if !r.live(now) {
			continue
		}
		out = append(out, HostLoad{Host: host, MaxParallel: r.MaxParallel, Ready: r.Ready, Admission: r.Admission,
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
		var admission *HostAdmission
		if c.Admission.Set() {
			admission = c.Admission
		}
		r := &DriverReport{Host: c.Host, Holder: actor, MaxParallel: limit, Ready: c.Ready, Admission: admission, At: f.now().UnixMilli()}
		if s.Drivers == nil {
			s.Drivers = map[string]*DriverReport{}
		}
		s.Drivers[c.Host] = r
		evidence := map[string]any{"host": c.Host, "max_parallel": limit, "ready": c.Ready}
		if admission != nil {
			evidence["admission"] = admission
		}
		s.record(actor, OpDriverReport, DriverLeaseSubject, "", mustJSON(evidence))
		return nil
	})
}
