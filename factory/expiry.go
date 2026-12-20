package factory

import (
	"maps"
	"slices"
	"time"
)

type Expiry struct {
	Subject string        `json:"subject"`
	Epoch   uint64        `json:"epoch"`
	Until   int64         `json:"until"`
	Renewed int64         `json:"renewed"`
	Version string        `json:"version,omitempty"`
	Commit  string        `json:"commit,omitempty"`
	Report  *DriverStatus `json:"report,omitempty"`
}

type Expiries map[string]Expiry

type ExpiryStore interface {
	LoadExpiries() (Expiries, error)
	PutExpiries(expected Head, rows []Expiry) error
}

type ExpiryKeeper interface {
	ExpiryStore() ExpiryStore
}

func ExpiriesOf(store LedgerStore) ExpiryStore {
	if k, ok := store.(ExpiryKeeper); ok {
		return k.ExpiryStore()
	}
	if x, ok := store.(ExpiryStore); ok {
		return x
	}
	return nil
}

func (x Expiries) Put(rows []Expiry) Expiries {
	out := maps.Clone(x)
	if out == nil {
		out = Expiries{}
	}
	for _, r := range rows {
		out[r.Subject] = r
	}
	return out
}

func (x Expiries) Rows() []Expiry {
	out := make([]Expiry, 0, len(x))
	for _, k := range slices.Sorted(maps.Keys(x)) {
		out = append(out, x[k])
	}
	return out
}

func (x Expiries) leaseRow(l *Lease, subject string) (Expiry, bool) {
	row, ok := x[subject]
	return row, ok && l != nil && row.Epoch == l.Epoch
}

func (x Expiries) driverRow(l *DriverLease) (Expiry, bool) {
	row, ok := x[DriverLeaseSubject]
	return row, ok && l != nil && !l.Released && row.Epoch == l.Epoch
}

func (l *DriverLease) renewedTo(row Expiry) {
	l.Until, l.Version, l.Commit = row.Until, row.Version, row.Commit
	if row.Report != nil {
		l.Report = row.Report
	}
}

func Overlaid(s *State, x Expiries) *State {
	if s == nil || len(x) == 0 {
		return s
	}
	var items map[string]*Item
	for id := range x {
		it := s.Items[id]
		if it == nil {
			continue
		}
		row, ok := x.leaseRow(it.Lease, id)
		if !ok {
			continue
		}
		if items == nil {
			items = maps.Clone(s.Items)
		}
		c := *it
		l := *it.Lease
		l.Until = row.Until
		c.Lease = &l
		items[id] = &c
	}
	row, driver := x.driverRow(s.DriverLease)
	c := *s
	c.expiries = x
	if items != nil {
		c.Items = items
	}
	if driver {
		l := *s.DriverLease
		l.renewedTo(row)
		c.DriverLease = &l
	}
	return &c
}

func (s *State) overlay(x Expiries) func() {
	s.expiries = x
	var undo []func()
	for id := range x {
		it := s.Items[id]
		if it == nil {
			continue
		}
		row, ok := x.leaseRow(it.Lease, id)
		if !ok {
			continue
		}
		l, chained := it.Lease, it.Lease.Until
		l.Until = row.Until
		undo = append(undo, func() {
			if l.Until == row.Until {
				l.Until = chained
			}
		})
	}
	if row, ok := x.driverRow(s.DriverLease); ok {
		l := s.DriverLease
		chained := *l
		l.renewedTo(row)
		renewed := *l
		undo = append(undo, func() {
			if *l == renewed {
				*l = chained
			}
		})
	}
	return func() {
		for _, u := range undo {
			u()
		}
	}
}

func (s *State) LastRenewal(subject string, epoch uint64) int64 {
	if row, ok := s.expiries[subject]; ok && row.Epoch == epoch {
		return row.Renewed
	}
	return 0
}

func (s *State) renewInPlace(row Expiry) bool {
	if s.renewing == nil {
		return false
	}
	*s.renewing = append(*s.renewing, row)
	return true
}

func withExpiries(store LedgerStore, s *State) (*State, error) {
	x := ExpiriesOf(store)
	if x == nil || s == nil {
		return s, nil
	}
	rows, err := x.LoadExpiries()
	if err != nil {
		return nil, err
	}
	return Overlaid(s, rows), nil
}

func (f *Factory) Expiries() (Expiries, error) {
	x := ExpiriesOf(f.ledger())
	if x == nil {
		return nil, nil
	}
	return x.LoadExpiries()
}

const ResumedSubject = "hub.resumed"

func (x Expiries) LastHeard() time.Time {
	var last int64
	for _, r := range x {
		last = max(last, r.Renewed)
	}
	if last == 0 {
		return time.Time{}
	}
	return time.UnixMilli(last)
}

func (f *Factory) ResumeLeases(quiet time.Duration) (int, error) {
	moved := 0
	err := f.update(func(s *State) error {
		moved = 0
		now := f.now().UnixMilli()
		by := quiet.Milliseconds()
		from := now - by
		if s.renewing == nil || by <= 0 {
			return nil
		}
		for _, id := range slices.Sorted(maps.Keys(s.Items)) {
			l := s.Items[id].Lease
			if l == nil || l.Until <= from {
				continue
			}
			s.renewInPlace(Expiry{Subject: id, Epoch: l.Epoch, Until: l.Until + by, Renewed: s.LastRenewal(id, l.Epoch)})
			moved++
		}
		if l := s.DriverLease; l != nil && !l.Released && l.Until > from {
			s.renewInPlace(Expiry{Subject: DriverLeaseSubject, Epoch: l.Epoch, Until: l.Until + by, Renewed: s.LastRenewal(DriverLeaseSubject, l.Epoch),
				Version: l.Version, Commit: l.Commit, Report: l.Report})
			moved++
		}
		s.renewInPlace(Expiry{Subject: ResumedSubject, Until: now, Renewed: now})
		return nil
	})
	return moved, err
}
