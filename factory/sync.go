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

type LateObservation struct {
	Origin Origin `json:"origin"`
	Observation
}

func (f *Factory) RecordLate(actor string, o Observation) error {
	return f.RecordLateBatch(actor, []LateObservation{{Origin: f.Origin, Observation: o}})
}

func (f *Factory) RecordLateBatch(actor string, batch []LateObservation) error {
	log := f.observationLog()
	var held *State
	var pending []ObsLine
	flush := func() error {
		err := appendOnce(log, pending)
		pending = nil
		return err
	}
	for _, l := range batch {
		if err := l.Validate(); err != nil {
			return err
		}
		at := *f
		at.Origin = l.Origin
		o := l.Observation
		if log == nil || o.Op == OpRefused || !logged(o.Op, o.Evidence, false) {
			if err := flush(); err != nil {
				return err
			}
			if err := at.update(func(s *State) error { return at.recordLateInChain(s, actor, o) }); err != nil {
				return err
			}
			held = nil
			continue
		}
		if held == nil {
			s, err := f.atHead()
			if err != nil {
				return err
			}
			held = s
		}
		_, evidence, err := at.lateEvidence(held, actor, o)
		if err != nil {
			return err
		}
		if o.Op == OpSessionSeen {
			if err := flush(); err != nil {
				return err
			}
			if err := at.recordLateInLog(log, actor, o, []byte(evidence)); err != nil {
				return err
			}
			continue
		}
		pending = append(pending, at.obsLine(actor, o.ID, o.Op, o.Item, o.Epoch, []byte(evidence)))
	}
	return flush()
}

type ObservationBatchLog interface {
	AppendObservationsOnce(lines []ObsLine) (int, error)
}

func appendOnce(log ObservationLog, lines []ObsLine) error {
	if len(lines) == 0 {
		return nil
	}
	if b, ok := log.(ObservationBatchLog); ok {
		_, err := b.AppendObservationsOnce(lines)
		return err
	}
	for _, line := range lines {
		if _, err := log.AppendObservation(line, ObsMatch{ID: line.ID}, func(x ObsLine) bool { return x.ID == line.ID }); err != nil {
			return err
		}
	}
	return nil
}

func (f *Factory) atHead() (*State, error) {
	if err := f.logReady(); err != nil {
		return nil, err
	}
	s, err := View(f).Current()
	if err != nil {
		return nil, err
	}
	if f.Guard != nil {
		if err := f.Guard(s); err != nil {
			return nil, err
		}
	}
	return s, nil
}

func (f *Factory) recordLateInChain(s *State, actor string, o Observation) error {
	subject, evidence, err := f.lateEvidence(s, actor, o)
	if err != nil {
		return err
	}
	for _, e := range s.Events {
		if e.Operation != o.Op || e.Subject != subject || e.Session != f.Origin.Session {
			continue
		}
		var old struct {
			ID string `json:"observation_id"`
		}
		if o.Op == OpSessionSeen || (e.Actor == actor && json.Unmarshal([]byte(e.Evidence), &old) == nil && old.ID == o.ID) {
			return nil
		}
	}
	if log := f.observationLog(); log != nil && logged(o.Op, []byte(evidence), s.Items[subject] != nil) {
		return f.recordLateInLog(log, actor, o, []byte(evidence))
	}
	s.recordEpoch(actor, o.Op, subject, "", o.Epoch, evidence)
	return nil
}

func (f *Factory) lateEvidence(s *State, actor string, o Observation) (string, string, error) {
	if _, ok := s.Authority[actor]; !ok {
		return "", "", errors.New("unknown principal")
	}
	subject := o.Item
	if lease := o.LeaseItem; o.Op == OpRefused && o.Epoch != 0 && lease != "" && s.Items[lease] != nil {
		subject = lease
	}
	var data map[string]json.RawMessage
	if json.Unmarshal(o.Evidence, &data) != nil || data == nil {
		return "", "", errors.New("observation evidence must be an object")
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
	return subject, mustJSON(data), nil
}

// recordLateInLog appends a late observation to the log once: a line with
// the same observation ID from the same principal, or for session.seen the
// same session, means it is already recorded.
func (f *Factory) recordLateInLog(log ObservationLog, actor string, o Observation, evidence []byte) error {
	line := f.obsLine(actor, o.ID, o.Op, o.Item, o.Epoch, evidence)
	m := ObsMatch{ID: o.ID}
	dup := func(x ObsLine) bool { return x.ID == o.ID }
	if o.Op == OpSessionSeen {
		m = ObsMatch{Ops: []string{o.Op}}
		dup = func(x ObsLine) bool {
			return x.Op == o.Op && x.Subject == o.Item && x.Session == line.Session || x.ID == o.ID
		}
	}
	_, err := log.AppendObservation(line, m, dup)
	return err
}

// RecordOrphan is evidence only. It cannot change the recorded branch tip.
func (f *Factory) RecordOrphan(actor, id string, epoch uint64, rev, branch string) error {
	return f.update(func(s *State) error {
		if !revisionShape.MatchString(rev) || epoch == 0 {
			return errors.New("invalid orphan revision or epoch")
		}
		if _, err := s.heldOrDispatched(actor, id, epoch, f.now().UnixMilli()); err == nil {
			return errors.New("lease is still live")
		}
		evidence := mustJSON(map[string]string{"revision": rev, "branch": branch})
		events := s.ItemEvents(id)
		for i := len(events) - 1; i >= 0; i-- {
			e := events[i]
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
