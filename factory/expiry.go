package factory

import (
	"maps"
	"slices"
)

type Expiry struct {
	Subject string        `json:"subject"`
	Epoch   uint64        `json:"epoch"`
	Until   int64         `json:"until"`
	Renewed int64         `json:"renewed"`
	Version string        `json:"version,omitempty"`
	Commit  string        `json:"commit,omitempty"`
	Report  *DriverStatus `json:"report,omitempty"`
	// Host is a joined host's driver report (driver.report), kept in place
	// under the subject HostReportSubject + host instead of as an event: a
	// heartbeat changes no work, so it does not grow the chain.
	Host *DriverReport `json:"host,omitempty"`
}

// HostReportSubject prefixes the subject of a host's driver report row.
// No item ID contains "/".
const HostReportSubject = "driver.report/"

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

// hostReports are the driver reports the rows hold, by host, over drivers;
// nil when the rows hold none.
func (x Expiries) hostReports(drivers map[string]*DriverReport) map[string]*DriverReport {
	var out map[string]*DriverReport
	for _, row := range x {
		if row.Host == nil || row.Subject != HostReportSubject+row.Host.Host {
			continue
		}
		if out == nil {
			out = maps.Clone(drivers)
			if out == nil {
				out = map[string]*DriverReport{}
			}
		}
		if was := out[row.Host.Host]; was == nil || was.At <= row.Host.At {
			out[row.Host.Host] = row.Host
		}
	}
	return out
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
	if hosts := x.hostReports(s.Drivers); hosts != nil {
		c.Drivers = hosts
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
	if hosts := x.hostReports(s.Drivers); hosts != nil {
		chained, overlaid := s.Drivers, maps.Clone(hosts)
		s.Drivers = hosts
		undo = append(undo, func() {
			// Back to the chained reports, keeping what the command itself
			// wrote over the overlay (a report it appended).
			out := maps.Clone(chained)
			for host, r := range s.Drivers {
				if overlaid[host] != r {
					if out == nil {
						out = map[string]*DriverReport{}
					}
					out[host] = r
				}
			}
			for host := range overlaid {
				if _, kept := s.Drivers[host]; !kept {
					delete(out, host)
				}
			}
			s.Drivers = out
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
	s.dropRenewal(row.Subject)
	*s.renewing = append(*s.renewing, row)
	return true
}

func (s *State) dropRenewal(subject string) {
	if s.renewing != nil {
		*s.renewing = slices.DeleteFunc(*s.renewing, func(row Expiry) bool { return row.Subject == subject })
	}
}

func (s *State) reportOf(host string) *DriverReport {
	if s.renewing != nil {
		for _, row := range slices.Backward(*s.renewing) {
			if row.Subject == HostReportSubject+host && row.Host != nil {
				return row.Host
			}
		}
	}
	return s.Drivers[host]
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
