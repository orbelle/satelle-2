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

type Classification struct {
	Event uint64 `json:"event"`
	Class string `json:"class"`
}

// Classify appends an attributed decision, never rewriting the observation.
// A later classification supersedes an earlier one in the observe report.
func (f *Factory) Classify(actor string, seq uint64, class string) error {
	if class != "tp" && class != "fp" {
		return errors.New("classification must be tp or fp")
	}
	return f.update(func(s *State) error {
		if !s.Authority[actor].Person && kernel.Require(s.Authority, actor, "screener") != nil {
			return errors.New("classify requires a person or screener")
		}
		if seq == 0 || seq > s.Sequence || s.Events[seq-1].Operation != OpWouldRefuse {
			return fmt.Errorf("event %d is not a would_refuse event", seq)
		}
		e := s.Events[seq-1]
		s.record(actor, OpClassify, e.Subject, e.Station, mustJSON(Classification{seq, class}))
		return nil
	})
}
