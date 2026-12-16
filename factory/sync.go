package factory

import (
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

// VerifyReplica checks both the event history and the hub's seal over the
// materialized fields, under seal 1 or seal 2. Story events contain digests,
// not the fields themselves. A replica holding only some items checks them
// with VerifyPartial (seal.go).
func VerifyReplica(s *State) error {
	if s == nil || s.HubID == "" || s.Integrity == "" {
		return errors.New("missing sealed hub snapshot")
	}
	if err := checkIntegrity(s); err != nil {
		return err
	}
	return validateState(s)
}

// Observation has no authority to advance an item or supply a verdict.
type Observation struct {
	ID        string          `json:"id"`
	Op        string          `json:"op"`
	Item      string          `json:"item"`
	LeaseItem string          `json:"lease_item,omitempty"`
	Epoch     uint64          `json:"epoch"`
	At        time.Time       `json:"at"`
	Evidence  json.RawMessage `json:"evidence"`
}

func (o Observation) Validate() error {
	switch o.Op {
	case OpSessionSeen, OpWouldRefuse, OpRefused, OpTripwire, OpHookGap, OpHookRun:
	default:
		return fmt.Errorf("%q is not a hook observation", o.Op)
	}
	if o.ID == "" || o.At.IsZero() || len(o.Evidence) > opSessionLimit || !json.Valid(o.Evidence) {
		return errors.New("invalid observation")
	}
	return nil
}

// RecordLate deduplicates retries (including an acknowledgement lost after
// commit) under the same lock that determines whether the epoch is stale.
func (f *Factory) RecordLate(actor string, o Observation) error {
	if err := o.Validate(); err != nil {
		return err
	}
	return f.update(func(s *State) error {
		if _, ok := s.Authority[actor]; !ok {
			return errors.New("unknown principal")
		}
		for _, e := range s.Events {
			if e.Operation != o.Op || e.Subject != o.Item || e.Session != s.origin.Session {
				continue
			}
			var old struct {
				ID string `json:"observation_id"`
			}
			if o.Op == OpSessionSeen || (e.Actor == actor && json.Unmarshal([]byte(e.Evidence), &old) == nil && old.ID == o.ID) {
				return nil
			}
		}
		var data map[string]json.RawMessage
		if json.Unmarshal(o.Evidence, &data) != nil || data == nil {
			return errors.New("observation evidence must be an object")
		}
		stale := false
		if o.Epoch != 0 {
			id := o.LeaseItem
			if id == "" {
				id = o.Item
			}
			it := s.Items[id]
			stale = it == nil || it.Lease == nil || it.Lease.Owner != actor || it.Lease.Epoch != o.Epoch || it.Lease.Until <= f.now().UnixMilli()
		}
		for k, v := range map[string]any{"late": true, "stale": stale, "observed_at": o.At, "observation_id": o.ID, "epoch": o.Epoch} {
			data[k] = json.RawMessage(mustJSON(v))
		}
		s.recordEpoch(actor, o.Op, o.Item, "", o.Epoch, mustJSON(data))
		return nil
	})
}

// RecordOrphan is evidence only. It cannot change the recorded branch tip.
func (f *Factory) RecordOrphan(actor, id string, epoch uint64, rev, branch string) error {
	return f.update(func(s *State) error {
		if !revisionShape.MatchString(rev) || epoch == 0 {
			return errors.New("invalid orphan revision or epoch")
		}
		if _, err := s.held(actor, id, epoch, f.now().UnixMilli()); err == nil {
			return errors.New("lease is still live")
		}
		evidence := mustJSON(map[string]string{"revision": rev, "branch": branch})
		for i := len(s.Events) - 1; i >= 0; i-- {
			e := s.Events[i]
			if e.Subject != id || e.Actor != actor || e.Epoch != epoch {
				continue
			}
			if e.Operation == "lease.orphan" && e.Evidence == evidence {
				return nil
			}
			if e.Operation == OpClaim {
				s.recordEpoch(actor, "lease.orphan", id, "", epoch, evidence)
				return nil
			}
		}
		return errors.New("no such prior lease")
	})
}

func (f *Factory) RecordDivergence(actor, evidence string) error {
	return f.update(func(s *State) error {
		if !s.Authority[actor].Person {
			return errors.New("pull --reset requires a person")
		}
		s.record(actor, "replica.diverged", s.HubID, "", evidence)
		return nil
	})
}
