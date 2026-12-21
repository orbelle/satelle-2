package factory

import (
	"cmp"
	"errors"
	"fmt"
	"strings"
)

const OpCannot = "lease.cannot"

const MaxCannotReason = 2048

const CannotWaitMarker = "returned it with satelle done --cannot"

func (w *CheckWait) IsCannot() bool {
	return w != nil && w.Gate == "" && len(w.WaitsFor) == 0 && strings.Contains(w.Cause, CannotWaitMarker)
}

type Cannot struct {
	Station string `json:"station"`
	Host    string `json:"host"`
	Reason  string `json:"reason"`
	Epoch   uint64 `json:"epoch"`
	By      string `json:"by"`
}

func (it *Item) CannotOn(station, host string) *Cannot {
	for i := range it.Cannot {
		if c := &it.Cannot[i]; c.Station == station && c.Host == host {
			return c
		}
	}
	return nil
}

func (it *Item) CannotAt(station string) []Cannot {
	var out []Cannot
	for _, c := range it.Cannot {
		if c.Station == station {
			out = append(out, c)
		}
	}
	return out
}

func (s *State) claimHost() string {
	return cmp.Or(s.origin.Host, hostname())
}

func (f *Factory) Cannot(actor, id string, epoch uint64, reason string) (Cannot, error) {
	var out Cannot
	reason = strings.TrimSpace(reason)
	err := f.update(func(s *State) error {
		out = Cannot{}
		switch {
		case reason == "":
			return errors.New("satelle done --cannot needs a reason: what this host lacks to do the work")
		case len(reason) > MaxCannotReason:
			return fmt.Errorf("the reason is %d bytes; at most %d are recorded", len(reason), MaxCannotReason)
		}
		now := f.now().UnixMilli()
		it, err := s.held(actor, id, epoch, now)
		if err != nil {
			return err
		}
		if it.Station == "" {
			return fmt.Errorf("%s is at no station", id)
		}
		c := Cannot{Station: it.Station, Host: cmp.Or(it.Lease.Host, s.claimHost()), Reason: reason, Epoch: epoch, By: actor}
		it.Lease = nil
		it.Git.pending("")
		if prev := it.CannotOn(c.Station, c.Host); prev != nil {
			*prev = c
		} else {
			it.Cannot = append(it.Cannot, c)
		}
		s.recordEpoch(actor, OpCannot, it.ID, it.Station, epoch, mustJSON(c))
		out = c
		return nil
	})
	return out, err
}
