package factory

import (
	"errors"
	"fmt"
	"strings"
	"time"
)

const (
	OpDriverClaim   = "driver.claim"
	OpDriverRenew   = "driver.renew"
	OpDriverRelease = "driver.release"
)

const DriverLeaseSubject = "driver"

var (
	ErrDriverHeld   = errors.New("the driver lease is held")
	ErrDriverFenced = errors.New("driver epoch fenced")
)

type DriverLease struct {
	Epoch    uint64
	Holder   string
	Host     string
	Version  string `json:",omitempty"`
	Commit   string `json:",omitempty"`
	Since    int64
	Until    int64
	Released bool          `json:",omitempty"`
	Report   *DriverStatus `json:",omitempty"`
}

type DriverClaim struct {
	Host    string        `json:"host"`
	Version string        `json:"version,omitempty"`
	Commit  string        `json:"commit,omitempty"`
	Hooks   string        `json:"hooks,omitempty"`
	Epoch   uint64        `json:"epoch,omitempty"`
	Report  *DriverStatus `json:"report,omitempty"`

	MaxParallel  *int            `json:"max_parallel,omitempty"`
	MaxReviewers int             `json:"max_reviewers,omitempty"`
	Ready        bool            `json:"ready,omitempty"`
	Admission    *HostAdmission  `json:"admission,omitempty"`
	Pending      uint64          `json:"pending,omitempty"`
	Checking     []string        `json:"checking,omitempty"`
	Pressure     *Pressure       `json:"pressure,omitempty"`
	HostAgents   []ReportedAgent `json:"host_agents,omitempty"`
	Programs     map[string]bool `json:"programs,omitempty"`
	Seq          int64           `json:"seq,omitempty"`

	// ReadsRows is set by the hub, never sent: the reporting client reads
	// host reports from the hub's expiry rows (it sent ReadsRowsHeader).
	// Only such a client's unchanged report is kept in place; an older
	// client's, and any report that changes, is appended as an event, so a
	// host that reads state.Drivers from the chain alone still sees it.
	ReadsRows bool `json:"-"`
}

const DriverStatusEvery = time.Minute

type DriverStatus struct {
	Build   string          `json:"build,omitempty"`
	Agents  []ReportedAgent `json:"agents"`
	At      int64           `json:"at,omitempty"`
	Stopped *StoppedSpell   `json:"stopped,omitempty"`
}

type ReportedAgent struct {
	Agent        string   `json:"agent"`
	Availability string   `json:"availability"`
	Until        string   `json:"until,omitempty"`
	Cause        string   `json:"cause,omitempty"`
	InsteadOf    []string `json:"instead_of,omitempty"`
	Items        []string `json:"items,omitempty"`
	Spend        string   `json:"spend,omitempty"`
	Recovering   bool     `json:"recovering,omitempty"`
}

func (c DriverClaim) report(now int64, prev *DriverStatus) *DriverStatus {
	if c.Report == nil {
		return prev
	}
	r := *c.Report
	r.At, r.Agents = now, append([]ReportedAgent{}, r.Agents...)
	return &r
}

func (l *DriverLease) Live(now int64) bool { return l != nil && !l.Released && l.Until > now }

func DriverFenced(err error) bool {
	return err != nil && (errors.Is(err, ErrDriverFenced) || strings.Contains(err.Error(), ErrDriverFenced.Error()))
}

func DriverHeld(err error) bool {
	return err != nil && (errors.Is(err, ErrDriverHeld) || strings.Contains(err.Error(), ErrDriverHeld.Error()))
}

func (s *State) DriverFence(epoch uint64) error {
	l := s.DriverLease
	switch {
	case l == nil:
		return fmt.Errorf("%w (%w): no driver lease was ever held, so epoch %d is not the primary's", ErrFenced, ErrDriverFenced, epoch)
	case l.Epoch != epoch:
		return fmt.Errorf("%w (%w): the driver lease is at epoch %d, held by %s on host %s, not at epoch %d", ErrFenced, ErrDriverFenced, l.Epoch, l.Holder, l.Host, epoch)
	case l.Released:
		return fmt.Errorf("%w (%w): the driver lease of epoch %d was released", ErrFenced, ErrDriverFenced, epoch)
	}
	return nil
}

func (s *State) MayHoldDriverLease(actor string) error {
	if actor == "satelle" {
		return nil
	}
	p, ok := s.Authority[actor]
	switch {
	case !ok:
		return fmt.Errorf("principal %q is not declared", actor)
	case p.Person:
		return fmt.Errorf("principal %q is a person: satelle serve holds the driver lease with a principal of role %s", actor, DriverRole)
	case !hasDriverRole(p.Roles):
		return fmt.Errorf("principal %q lacks role %s, which the driver lease needs", actor, DriverRole)
	}
	return nil
}

func hasDriverRole(roles []string) bool {
	for _, r := range roles {
		if r == DriverRole {
			return true
		}
	}
	return false
}

func (f *Factory) AtDriverEpoch(epoch uint64) *Factory {
	c := *f
	c.DriverEpoch = epoch
	return &c
}

func (f *Factory) ClaimDriver(actor string, c DriverClaim) (DriverLease, error) {
	var out DriverLease
	err := f.update(func(s *State) error {
		out = DriverLease{}
		if err := s.MayHoldDriverLease(actor); err != nil {
			return err
		}
		if c.Host == "" {
			return errors.New("driver.claim names no host")
		}
		now := f.now().UnixMilli()
		prev := s.DriverLease
		if prev.Live(now) && (prev.Host != c.Host || prev.Holder != actor) {
			return fmt.Errorf("%w by %s on host %s at epoch %d until %s", ErrDriverHeld, prev.Holder, prev.Host, prev.Epoch,
				time.UnixMilli(prev.Until).UTC().Format(time.RFC3339))
		}
		var carried *DriverStatus
		if prev != nil && prev.Host == c.Host {
			carried = prev.Report
		}
		l := &DriverLease{Epoch: 1, Holder: actor, Host: c.Host, Version: c.Version, Commit: c.Commit, Since: now, Until: now + 1000*LeaseSeconds,
			Report: c.report(now, carried)}
		ev := map[string]any{"host": c.Host, "holder": actor, "version": c.Version, "commit": c.Commit, "until": l.Until}
		if c.Report != nil {
			ev["report"] = l.Report
		}
		if prev != nil {
			l.Epoch = prev.Epoch + 1
			previous := map[string]any{"epoch": prev.Epoch, "host": prev.Host, "holder": prev.Holder, "released": prev.Released, "until": prev.Until}
			if renewed := s.LastRenewal(DriverLeaseSubject, prev.Epoch); renewed != 0 {
				previous["renewed"] = renewed
			}
			ev["previous"] = previous
		}
		s.DriverLease = l
		s.recordEpoch(actor, OpDriverClaim, DriverLeaseSubject, "", l.Epoch, mustJSON(ev))
		out = *l
		return nil
	})
	return out, err
}

func (f *Factory) RenewDriver(actor string, c DriverClaim) (DriverLease, error) {
	var out DriverLease
	err := f.update(func(s *State) error {
		out = DriverLease{}
		if err := s.MayHoldDriverLease(actor); err != nil {
			return err
		}
		now := f.now().UnixMilli()
		l, err := s.heldDriver(actor, c, now)
		if err != nil {
			return err
		}
		row := Expiry{Subject: DriverLeaseSubject, Epoch: l.Epoch, Until: now + 1000*LeaseSeconds, Renewed: now,
			Version: c.Version, Commit: c.Commit, Report: c.report(now, l.Report)}
		if s.renewInPlace(row) {
			out = *l
			out.renewedTo(row)
			out.Report = row.Report
			return nil
		}
		l.Until, l.Version, l.Commit, l.Report = row.Until, row.Version, row.Commit, row.Report
		ev := map[string]any{"host": c.Host, "version": c.Version, "commit": c.Commit, "until": l.Until}
		if c.Report != nil {
			ev["report"] = l.Report
		}
		s.recordEpoch(actor, OpDriverRenew, DriverLeaseSubject, "", l.Epoch, mustJSON(ev))
		out = *l
		return nil
	})
	return out, err
}

func (f *Factory) ReleaseDriver(actor string, c DriverClaim) error {
	return f.update(func(s *State) error {
		now := f.now().UnixMilli()
		l, err := s.heldDriver(actor, c, now)
		if err != nil {
			return err
		}
		l.Released, l.Until = true, now
		s.recordEpoch(actor, OpDriverRelease, DriverLeaseSubject, "", l.Epoch, mustJSON(map[string]any{"host": c.Host}))
		return nil
	})
}

func (s *State) heldDriver(actor string, c DriverClaim, now int64) (*DriverLease, error) {
	if err := s.DriverFence(c.Epoch); err != nil {
		return nil, err
	}
	l := s.DriverLease
	switch {
	case l.Holder != actor || l.Host != c.Host:
		return nil, fmt.Errorf("%w (%w): the driver lease of epoch %d is held by %s on host %s", ErrFenced, ErrDriverFenced, l.Epoch, l.Holder, l.Host)
	case l.Until <= now:
		return nil, fmt.Errorf("%w (%w): the driver lease of epoch %d expired at %s", ErrFenced, ErrDriverFenced, l.Epoch,
			time.UnixMilli(l.Until).UTC().Format(time.RFC3339))
	}
	return l, nil
}
