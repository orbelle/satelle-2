package factory

import (
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

// VerifyReplica checks both the event history and the hub's seal over the
// materialized fields. Story events contain digests, not the fields themselves.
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
	ID       string          `json:"id"`
	Op       string          `json:"op"`
	Item     string          `json:"item"`
	Epoch    uint64          `json:"epoch"`
	At       time.Time       `json:"at"`
	Evidence json.RawMessage `json:"evidence"`
}

func (o Observation) Validate() error {
	switch o.Op {
	case OpSessionSeen, OpWouldRefuse, OpTripwire, OpHookGap, OpHookRun:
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
			it := s.Items[o.Item]
			stale = it == nil || it.Lease == nil || it.Lease.Epoch != o.Epoch || it.Lease.Until <= f.now().UnixMilli()
		}
		for k, v := range map[string]any{"late": true, "stale": stale, "observed_at": o.At, "observation_id": o.ID, "epoch": o.Epoch} {
			data[k] = json.RawMessage(mustJSON(v))
		}
		s.recordEpoch(actor, o.Op, o.Item, "", o.Epoch, mustJSON(data))
		return nil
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
