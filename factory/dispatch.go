package factory

import (
	"fmt"

	"github.com/orbelle/satelle/v2/kernel"
)

// Dispatch is a selector, not a privileged transition. Each pool participant
// can offer only its own role. The normal command path rechecks every gate.
var deliveryRoles = map[string]string{
	"build": "scheduler", "integrate": "tester", "validate": "evaluator",
	"release": "publisher", "close": "evaluator",
}

func checkGate(s *State, actor, op string, automatic bool) error {
	if s.Blank {
		return ErrBlank
	}
	if s.Config.Substrate == Workflows {
		return ErrDeliveryOnly
	}
	gate := s.Config.Delivery[op]
	if automatic && (!gate.Automatic || s.Authority[actor].Person) {
		return ErrIdle
	}
	if err := kernel.Require(s.Authority, actor, deliveryRoles[op]); err != nil {
		return err
	}
	if gate.Role != "" {
		return kernel.Require(s.Authority, actor, gate.Role)
	}
	return nil
}

func authorizeDelivery(s *State, actor string, c Command, autoGoal string) error {
	if autoGoal == "" {
		return checkGate(s, actor, c.Op, false)
	}
	current, err := nextDelivery(s, actor, autoGoal)
	if err != nil {
		return err
	}
	if digest(current) != digest(c) {
		return errChanged
	}
	return nil
}

func nextDelivery(s *State, actor, id string) (Command, error) {
	g := s.Goals[id]
	if g == nil {
		return Command{}, fmt.Errorf("unknown goal %q", id)
	}
	if g.Closed {
		return Command{}, ErrIdle
	}
	for _, item := range g.Items {
		if !approved(s, s.Items[item]) {
			return Command{}, ErrIdle
		}
	}
	// Use the deterministic candidate ID reserved for the complete set.
	// Explicit subset rebuilds after a fault remain a separate decision.
	key := "candidate-" + deliveryCandidateScope(s, g.Items)[:20]
	candidate := s.Candidates[key]
	c := Command{ID: key}
	switch {
	case candidate == nil:
		c.Op, c.Items = "build", g.Items
	case candidate.Hold != nil:
		return Command{}, ErrIdle
	case candidate.Integration == nil:
		c.Op = "integrate"
	case g.Candidate == key && g.Validation == nil:
		return Command{}, ErrIdle // known failed objective: no repeated attempts
	case g.Candidate != key || g.Validation.Scope != deliveryGoalScope(g, candidate):
		c.Op, c.ID, c.Revision = "validate", g.ID, key
	case !candidate.Released:
		c.Op = "release"
	default:
		c.Op, c.ID = "close", g.ID
	}
	if checkGate(s, actor, c.Op, true) != nil {
		return Command{}, ErrIdle
	}
	return c, nil
}

// Keep current completion consistent with the ledger. Published bytes and
// historical events are immutable even when a prior verdict is withdrawn.
func invalidateDelivery(s *State, actor, itemID string) {
	for _, candidate := range s.Candidates {
		if itemID != "" && !deliveryContains(candidate.Items, itemID) {
			continue
		}
		if candidate.Scope == deliveryCandidateScope(s, candidate.Items) {
			continue
		}
		candidate.Integration = nil
		for _, goal := range s.Goals {
			if goal.Candidate == candidate.ID && (goal.Closed || goal.Validation != nil) {
				goal.Validation, goal.Closed = nil, false
				s.record(actor, "invalidate", goal.ID, "objective", candidate.ID)
			}
		}
	}
}
