package factory

import (
	"errors"
	"strings"
)

// Acceptance is an owner's recorded decision to live with one advisory.
type Acceptance struct {
	By  string
	Why string
}

// AcceptAdvisory records that the owner (a person) accepts the advisory key
// (kernel.Diagnostic.Key) for a stated reason; validate and apply then stop
// repeating it. The decision is a ledger event, so who and why are kept.
func (f *Factory) AcceptAdvisory(actor, key, why string) error {
	key, why = strings.TrimSpace(key), strings.TrimSpace(why)
	if !strings.Contains(key, "@") {
		return errors.New("an advisory key is CODE@FILE:LOCATION, as validate prints it")
	}
	if why == "" {
		return errors.New("accepting an advisory needs a reason (--why)")
	}
	return f.update(func(s *State) error {
		if err := requirePerson(s.Authority, actor, "owner", "accepting an advisory"); err != nil {
			return err
		}
		if s.Accepted == nil {
			s.Accepted = map[string]Acceptance{}
		}
		s.Accepted[key] = Acceptance{By: actor, Why: why}
		s.record(actor, "advisory.accept", key, "", mustJSON(map[string]string{"why": why}))
		return nil
	})
}

// IsAccepted reports whether the owner accepted the advisory key.
func (s *State) IsAccepted(key string) bool {
	_, ok := s.Accepted[key]
	return ok
}
