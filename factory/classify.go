package factory

import (
	"errors"
	"fmt"

	"github.com/orbelle/satelle/v2/kernel"
)

const (
	OpClassify = "classify"
	OpHookRun  = "hook.run"
)

// Classification is a classify event's evidence: the would_refuse chain
// event (Event), or the observation log line (Observation, with Hash the
// line's hash, Event 0), and its class.
type Classification struct {
	Event       uint64 `json:"event"`
	Class       string `json:"class"`
	Observation string `json:"observation,omitempty"`
	Hash        string `json:"hash,omitempty"`
}

// Classify appends an attributed decision, never rewriting the observation.
// A later classification supersedes an earlier one in the observe report.
func (f *Factory) Classify(actor string, seq uint64, class string) error {
	if class != "tp" && class != "fp" {
		return errors.New("classification must be tp or fp")
	}
	return f.update(func(s *State) error {
		if err := canClassify(s, actor); err != nil {
			return err
		}
		if seq == 0 || seq > s.Sequence || s.Events[seq-1].Operation != OpWouldRefuse {
			return fmt.Errorf("event %d is not a would_refuse event", seq)
		}
		e := s.Events[seq-1]
		s.record(actor, OpClassify, e.Subject, e.Station, mustJSON(Classification{Event: seq, Class: class}))
		return nil
	})
}

// ClassifyObservation classifies a would_refuse in the hub's observation
// log by its observation ID: the classify event in the chain names the ID
// and the line's hash.
func (f *Factory) ClassifyObservation(actor, id, class string) error {
	if class != "tp" && class != "fp" {
		return errors.New("classification must be tp or fp")
	}
	return f.update(func(s *State) error {
		if err := canClassify(s, actor); err != nil {
			return err
		}
		o, ok, err := s.findObservation(id)
		if err != nil {
			return err
		}
		if !ok || o.Op != OpWouldRefuse {
			return fmt.Errorf("observation %s is not a would_refuse in the observation log", id)
		}
		s.record(actor, OpClassify, o.Subject, "", mustJSON(Classification{Class: class, Observation: o.ID, Hash: o.Hash}))
		return nil
	})
}

func canClassify(s *State, actor string) error {
	if !s.Authority[actor].Person && kernel.Require(s.Authority, actor, "screener") != nil {
		return errors.New("classify requires a person or screener")
	}
	return nil
}
