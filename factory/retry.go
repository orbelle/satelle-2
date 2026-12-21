package factory

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
)

const OpRetry = "item.retry"

var ErrRetry = errors.New("retry is refused")

type Retried struct {
	Station string   `json:"station"`
	Cleared []Cannot `json:"cleared"`
	Person  string   `json:"person"`
	Why     string   `json:"why"`
	Policy  string   `json:"policy,omitempty"`
	At      string   `json:"at,omitempty"`
}

func (f *Factory) Retry(actor, id, why string) (Retried, error) {
	why = strings.TrimSpace(why)
	var out Retried
	err := f.update(func(s *State) error {
		out = Retried{}
		if err := s.cleansUp(actor, "retry", id); err != nil {
			return fmt.Errorf("%w: %w", ErrRetry, err)
		}
		if why == "" {
			return fmt.Errorf("%w: a retry names why (--why REASON)", ErrRetry)
		}
		if len(why) > MaxCannotReason {
			return fmt.Errorf("%w: the reason is %d bytes; at most %d are recorded", ErrRetry, len(why), MaxCannotReason)
		}
		it := s.Items[id]
		switch {
		case it == nil || it.Kind == "" || !active(it) || s.Policy == nil:
			return fmt.Errorf("%w: %s is not an active kernel item", ErrRetry, id)
		case it.Station == "":
			return fmt.Errorf("%w: %s is at no station", ErrRetry, id)
		case it.Lease != nil && it.Lease.Until > f.now().UnixMilli():
			return fmt.Errorf("%w: %s holds a live lease (epoch %d, %s); a host is working it", ErrRetry, id, it.Lease.Epoch, it.Lease.Owner)
		case it.Lease != nil && it.Lease.Dispatched:
			return fmt.Errorf("%w: %s's dispatched lease (epoch %d) expired unsettled; the driver records its lapse first, retry it after", ErrRetry, id, it.Lease.Epoch)
		case it.Hold != nil:
			return fmt.Errorf("%w: %s is held at %s for %s; release the hold first (%s)", ErrRetry, id, it.Hold.Station, it.Hold.Obligation,
				cmpOr(HoldRecovery(it), "its own recovery releases it"))
		}
		cleared := it.CannotAt(it.Station)
		if len(cleared) == 0 {
			return fmt.Errorf("%w: no host returned %s with satelle done --cannot at %s, so there is no return to clear; it is already offered to every host that can do its work", ErrRetry, id, it.Station)
		}
		it.Cannot = slices.DeleteFunc(it.Cannot, func(c Cannot) bool { return c.Station == it.Station })
		if len(it.Cannot) == 0 {
			it.Cannot = nil
		}
		if it.CheckWait.IsCannot() {
			it.CheckWait = nil
		}
		out = Retried{Station: it.Station, Cleared: cleared, Person: actor, Why: why, Policy: s.Policy.Revision}
		s.record(actor, OpRetry, id, it.Station, mustJSON(out))
		out.At = s.Events[len(s.Events)-1].At
		return nil
	})
	return out, err
}

func (s *State) RetriesAt(id, station string) []Retried {
	var out []Retried
	events := s.ItemEvents(id)
	for i := len(events) - 1; i >= 0; i-- {
		e := events[i]
		if e.Subject != id {
			continue
		}
		if e.Operation == OpAdvance || e.Operation == OpReturn {
			break
		}
		if e.Operation != OpRetry || e.Station != station {
			continue
		}
		var r Retried
		if json.Unmarshal([]byte(e.Evidence), &r) != nil {
			continue
		}
		r.Station, r.Person, r.At = cmp.Or(r.Station, e.Station), cmp.Or(r.Person, e.Actor), cmp.Or(r.At, e.At)
		out = append(out, r)
	}
	slices.Reverse(out)
	return out
}
