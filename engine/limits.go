package engine

import (
	"errors"
	"time"

	"github.com/orbelle/satelle/v2/ledger"
)

const (
	OpLimitSaid  = "limit.said"
	OpLimitAsked = "limit.asked"
	OpLimitEnded = "limit.ended"
)

type AtMachine struct {
	Account
	ID   int64
	Host string
}

type LimitSaid struct {
	AtMachine
	Until  time.Time
	Named  bool   `json:",omitempty"`
	Reason string `json:",omitempty"`
}

type Probe struct {
	Said    uint64
	SaidAt  time.Time
	Asked   uint64
	AskedAt time.Time
	ID      int64
	Ended   uint64
}

func (f *folder) probed(account Account, change func(*Probe)) {
	p := f.state.Probes[account]
	change(&p)
	f.state.Probes[account] = p
}

func (f *folder) limits(e ledger.Event) error {
	at, err := time.Parse(time.RFC3339Nano, e.At)
	if err != nil {
		return err
	}
	switch e.Operation {
	case OpLimitSaid:
		return with(e, func(v LimitSaid) {
			if v.Until.After(f.state.Limits[v.Account].Until) {
				f.state.Limits[v.Account] = Limit{Account: v.Account, Until: v.Until, Named: v.Named, Reason: v.Reason}
			}
			f.probed(v.Account, func(p *Probe) { p.Said, p.SaidAt = e.Sequence, at })
		})
	case OpLimitAsked:
		return with(e, func(v AtMachine) {
			f.probed(v.Account, func(p *Probe) { p.Asked, p.AskedAt, p.ID = e.Sequence, at, v.ID })
		})
	case OpLimitEnded:
		return with(e, func(v AtMachine) {
			delete(f.state.Limits, v.Account)
			f.probed(v.Account, func(p *Probe) { p.Asked, p.Ended = 0, e.Sequence })
		})
	}
	return errors.New("this version does not know the operation")
}
