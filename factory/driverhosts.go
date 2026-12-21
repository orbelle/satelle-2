package factory

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"
)

const OpDriverReport = "driver.report"

const (
	HostLive        = 2 * time.Minute
	HostReportEvery = time.Minute
)

type DriverReport struct {
	Host         string
	Holder       string
	Version      string `json:",omitempty"`
	Commit       string `json:",omitempty"`
	Hooks        string `json:",omitempty"`
	MaxParallel  int
	MaxReviewers int             `json:",omitempty"`
	Ready        bool            `json:",omitempty"`
	Admission    *HostAdmission  `json:",omitempty"`
	Pending      uint64          `json:",omitempty"`
	Checking     []string        `json:",omitempty"`
	Pressure     *Pressure       `json:",omitempty"`
	Agents       []ReportedAgent `json:",omitempty"`
	Programs     map[string]bool `json:",omitempty"`
	Seq          int64           `json:",omitempty"`
	At           int64
}

type Pressure struct {
	CPU float64 `json:"cpu"`
	IO  float64 `json:"io"`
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
	Host        string    `json:"host"`
	Running     int       `json:"running"`
	MaxParallel int       `json:"max_parallel"`
	Primary     bool      `json:"primary,omitempty"`
	Ready       bool      `json:"ready,omitempty"`
	Pressure    *Pressure `json:"pressure,omitempty"`

	Admission *HostAdmission  `json:"admission,omitempty"`
	Programs  map[string]bool `json:"programs,omitempty"`
}

func (h HostLoad) Lacks(needs []string) []string {
	var out []string
	for _, program := range needs {
		if !h.Programs[program] {
			out = append(out, program)
		}
	}
	return out
}

func (h HostLoad) OverLimit() (HostPressure, bool) {
	var worst HostPressure
	over := false
	if h.Admission == nil {
		return worst, false
	}
	for _, p := range h.Admission.Pressure {
		if p.Unread != "" || p.Limit <= 0 || p.Avg60 <= p.Limit {
			continue
		}
		if !over || p.Avg60-p.Limit > worst.Avg60-worst.Limit {
			worst, over = p, true
		}
	}
	return worst, over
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

func (s *State) SessionsOn(host string, now int64) int {
	n := 0
	for _, it := range s.Items {
		if it.HoldsPerformerSlot(now) && it.SessionHost() == host {
			n++
		}
	}
	return n
}

func (r *DriverReport) live(now int64) bool {
	return r != nil && now-r.At < HostLive.Milliseconds()
}

func (s *State) ReportDue(host string, c DriverClaim, now int64) bool {
	r := s.Drivers[host]
	return !r.sameAs(c) || now-r.At >= HostReportEvery.Milliseconds()
}

// sameAs reports whether c reports what r holds, its time apart (and its
// pressure, a sample that moves with every report).
func (r *DriverReport) sameAs(c DriverClaim) bool {
	return r != nil && c.MaxParallel != nil && r.MaxParallel == *c.MaxParallel && r.MaxReviewers == c.MaxReviewers && r.Ready == c.Ready && r.Admission.shape() == c.Admission.shape() &&
		r.Pending == c.Pending && slices.Equal(r.Checking, c.Checking) && r.Version == c.Version && r.Commit == c.Commit && r.Hooks == c.Hooks && SameAgents(r.Agents, c.HostAgents) && maps.Equal(r.Programs, c.Programs)
}

func (c DriverClaim) SameReport(prev DriverClaim) bool {
	if c.Host != prev.Host || c.Epoch != prev.Epoch || prev.MaxParallel == nil {
		return false
	}
	r := &DriverReport{MaxParallel: *prev.MaxParallel, MaxReviewers: prev.MaxReviewers, Ready: prev.Ready, Admission: prev.Admission, Pending: prev.Pending,
		Checking: prev.Checking, Version: prev.Version, Commit: prev.Commit, Hooks: prev.Hooks, Agents: prev.HostAgents, Programs: prev.Programs}
	return r.sameAs(c)
}

func SameAgents(a, b []ReportedAgent) bool {
	return slices.EqualFunc(a, b, func(x, y ReportedAgent) bool {
		return x.Agent == y.Agent && x.Availability == y.Availability && x.Until == y.Until && x.Cause == y.Cause &&
			slices.Equal(x.InsteadOf, y.InsteadOf) && slices.Equal(x.Items, y.Items) && x.Spend == y.Spend && x.Recovering == y.Recovering
	})
}

func (s *State) HostRunsInFlight(now int64) []string {
	if s.Pending == nil {
		return nil
	}
	var out []string
	for _, host := range slices.Sorted(maps.Keys(s.Drivers)) {
		r := s.Drivers[host]
		if !r.live(now) || s.DriverLease.Live(now) && s.DriverLease.Host == host {
			continue
		}
		for _, id := range r.Checking {
			if it := s.Items[id]; it != nil && active(it) && s.Pending.Touches(it.Workflow, it.Station) && !slices.Contains(out, id) {
				out = append(out, id)
			}
		}
	}
	slices.Sort(out)
	return out
}

func (s *State) HostsUnaware(hosts []string, now int64) []string {
	if s.Pending == nil {
		return nil
	}
	var out []string
	for _, host := range hosts {
		r := s.Drivers[host]
		if r.live(now) && r.Pending != s.Pending.Seq && !slices.Contains(out, host) {
			out = append(out, host)
		}
	}
	slices.Sort(out)
	return out
}

func (s *State) Hosts(now int64) []HostLoad {
	var out []HostLoad
	for _, host := range slices.Sorted(maps.Keys(s.Drivers)) {
		r := s.Drivers[host]
		if !r.live(now) {
			continue
		}
		out = append(out, HostLoad{Host: host, MaxParallel: r.MaxParallel, Ready: r.Ready, Admission: r.Admission, Pressure: r.Pressure, Programs: r.Programs,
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

type HostAgents struct {
	Host   string          `json:"host"`
	Agents []ReportedAgent `json:"agents"`
}

func (s *State) WorkerAgents(now int64) []HostAgents {
	var out []HostAgents
	for _, host := range slices.Sorted(maps.Keys(s.Drivers)) {
		if r := s.Drivers[host]; r.live(now) && len(r.Agents) > 0 {
			out = append(out, HostAgents{Host: host, Agents: slices.Clone(r.Agents)})
		}
	}
	return out
}

func (c DriverClaim) ReportError() error {
	switch {
	case c.Host == "":
		return errors.New("driver.report names no host")
	case c.MaxParallel == nil:
		return fmt.Errorf("driver.report of host %s names no max_parallel", c.Host)
	case *c.MaxParallel < 0:
		return fmt.Errorf("driver.report of host %s names max_parallel %d, not zero or more", c.Host, *c.MaxParallel)
	case c.MaxReviewers < 0:
		return fmt.Errorf("driver.report of host %s names max_reviewers %d, not zero or more", c.Host, c.MaxReviewers)
	}
	return nil
}

func (f *Factory) ReportDriver(actor string, c DriverClaim) error {
	return f.update(func(s *State) error { return f.reportIn(s, actor, c) })
}

func (f *Factory) reportIn(s *State, actor string, c DriverClaim) error {
	if err := s.MayHoldDriverLease(actor); err != nil {
		return err
	}
	if err := c.ReportError(); err != nil {
		return err
	}
	limit := *c.MaxParallel
	prev := s.reportOf(c.Host)
	if c.Seq != 0 && prev != nil && c.Seq <= prev.Seq {
		return nil
	}
	var admission *HostAdmission
	if c.Admission.Set() {
		admission = c.Admission
	}
	r := &DriverReport{Host: c.Host, Holder: actor, Version: c.Version, Commit: c.Commit, Hooks: c.Hooks, MaxParallel: limit, MaxReviewers: c.MaxReviewers, Ready: c.Ready, Admission: admission,
		Pending: c.Pending, Checking: slices.Clone(c.Checking), Pressure: c.Pressure, Agents: slices.Clone(c.HostAgents), Programs: maps.Clone(c.Programs), Seq: c.Seq, At: f.now().UnixMilli()}
	row := Expiry{Subject: HostReportSubject + c.Host, Until: r.At, Renewed: r.At, Host: r}
	if c.ReadsRows && prev.sameAs(c) && s.renewInPlace(row) {
		return nil
	}
	s.dropRenewal(row.Subject)
	if _, held := s.expiries[row.Subject]; held {
		s.renewInPlace(row)
	}
	if s.Drivers == nil {
		s.Drivers = map[string]*DriverReport{}
	}
	s.Drivers[c.Host] = r
	evidence := map[string]any{"host": c.Host, "max_parallel": limit, "ready": c.Ready, "pending": c.Pending, "checking": c.Checking}
	if c.Version != "" || c.Commit != "" {
		evidence["version"], evidence["commit"] = c.Version, c.Commit
	}
	if admission != nil {
		evidence["admission"] = admission
	}
	if c.Pressure != nil {
		evidence["pressure"] = c.Pressure
	}
	if len(c.Programs) > 0 {
		evidence["programs"] = c.Programs
	}
	if c.MaxReviewers > 0 {
		evidence["max_reviewers"] = c.MaxReviewers
	}
	if c.Version != "" {
		evidence["version"] = c.Version
	}
	if c.Hooks != "" {
		evidence["hooks"] = c.Hooks
	}
	if len(c.HostAgents) > 0 {
		evidence["agents"] = c.HostAgents
	}
	s.record(actor, OpDriverReport, DriverLeaseSubject, "", mustJSON(evidence))
	return nil
}

func Capable(hosts []HostLoad, needs []string) []HostLoad {
	if len(needs) == 0 {
		return hosts
	}
	var out []HostLoad
	for _, h := range hosts {
		if len(h.Lacks(needs)) == 0 {
			out = append(out, h)
		}
	}
	return out
}

func NoHostHasProgramsCause(member string, needs []string, joined []HostLoad) string {
	if len(needs) == 0 || len(Capable(joined, needs)) > 0 {
		return ""
	}
	var lacking []string
	for _, h := range joined {
		lacking = append(lacking, fmt.Sprintf("host %s lacks %s", h.Host, strings.Join(h.Lacks(needs), ", ")))
	}
	if len(lacking) == 0 {
		lacking = []string{"no host has reported"}
	}
	return fmt.Sprintf("no joined host has every program member %s needs (%s): %s; a host claims the story once the program is on its satelle serve's PATH",
		member, strings.Join(needs, ", "), strings.Join(lacking, "; "))
}

type HostBuild struct {
	Host    string `json:"host"`
	Version string `json:"version,omitempty"`
	Hooks   string `json:"hooks,omitempty"`
}

func (s *State) HostBuilds(now int64) []HostBuild {
	var out []HostBuild
	for _, host := range slices.Sorted(maps.Keys(s.Drivers)) {
		if r := s.Drivers[host]; r.live(now) {
			out = append(out, HostBuild{Host: host, Version: r.Version, Hooks: r.Hooks})
		}
	}
	return out
}
