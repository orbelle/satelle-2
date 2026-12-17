package factory

import (
	"encoding/json"
	"fmt"
	"slices"

	"github.com/orbelle/satelle/v2/kernel"
)

const (
	OwnerRole        = "owner"
	OrchestratorRole = "orchestrator"
)

type Guard struct {
	Command, Role string
	Person        bool
}

var Guards = []Guard{
	{Command: "park", Role: OrchestratorRole, Person: true},
	{Command: "unpark", Role: OrchestratorRole, Person: true},
	{Command: "resume", Role: OrchestratorRole, Person: true},
	{Command: "return", Role: OrchestratorRole},
	{Command: "land", Role: OrchestratorRole},
	{Command: "policy apply", Role: OrchestratorRole},
	{Command: "story new", Role: IntakeRole},
	{Command: "story cancel", Role: OrchestratorRole},
	{Command: "story close", Role: OwnerRole},
	{Command: "story done", Role: OwnerRole},
	{Command: "principal add", Role: OwnerRole},
	{Command: "advisory accept", Role: OwnerRole},
	{Command: "hub token", Role: OwnerRole},
}

func (s *State) orchestrates(actor, act, subject string, anyPerson bool) error {
	p, declared := s.Authority[actor]
	switch {
	case actor == "" || !declared:
		return fmt.Errorf("principal %q is not declared; %s needs role %s or %s", actor, act, OrchestratorRole, OwnerRole)
	case p.Person && slices.Contains(p.Roles, OwnerRole):
		return nil
	case slices.Contains(p.Roles, OrchestratorRole):
		if subject != "" {
			if id := s.judgedBy(actor, subject); id != "" {
				return fmt.Errorf("principal %q performed or reviewed %s; the orchestrator does not judge its own work, so %s on it needs another orchestrator or role %s", actor, id, act, OwnerRole)
			}
		}
		return nil
	case p.Person && anyPerson:
		return nil
	}
	kind := map[bool]string{true: "a person", false: "an agent"}[p.Person]
	return fmt.Errorf("principal %q (%s) lacks role %s and is not a person with role %s, one of which %s needs", actor, kind, OrchestratorRole, OwnerRole, act)
}

func (s *State) MayLand(actor, id string) error {
	if err := s.orchestrates(actor, "landing", id, false); err != nil {
		return err
	}
	it := s.Items[id]
	if s.ownerPerson(actor) || it == nil || s.Policy == nil {
		return nil
	}
	flow, _ := s.Policy.Workflow(it.Workflow)
	if err := s.passedGates(it, flow.Stations[it.Station]); err != nil {
		return fmt.Errorf("landing needs an item that passed every gate of its workflow: %w", err)
	}
	return nil
}

func (s *State) judgedBy(actor, id string) string {
	subjects := []string{id}
	if it := s.Items[id]; it != nil && it.Train != nil {
		subjects = append(subjects, it.Train.Stories...)
	}
	for _, e := range s.Events {
		if e.Actor != actor || !slices.Contains(subjects, e.Subject) {
			continue
		}
		switch e.Operation {
		case OpClaim, OpPush, OpPresent, OpGateResult:
			return e.Subject
		}
	}
	return ""
}

func (s *State) passedGates(it *Item, st kernel.Station) error {
	if it.Hold != nil {
		return fmt.Errorf("%s is held at %s for %s", it.ID, it.Hold.Station, it.Hold.Obligation)
	}
	if it.CheckWait != nil {
		return fmt.Errorf("%s is waiting on the gates of %s", it.ID, it.Station)
	}
	results := map[string]CheckResult{}
	for i := len(s.Events) - 1; i >= 0; i-- {
		e := s.Events[i]
		if e.Subject != it.ID || e.Station != it.Station {
			continue
		}
		if e.Operation == OpAdvance || e.Operation == OpReturn || e.Operation == "item.place" {
			break
		}
		var r CheckResult
		if e.Operation == OpGateResult && json.Unmarshal([]byte(e.Evidence), &r) == nil {
			if _, later := results[r.Gate]; !later {
				results[r.Gate] = r
			}
		}
	}
	for _, g := range st.Gates {
		r, ok := results[g]
		if !ok || (r.Result != "pass" && r.Mode == kernel.Enforce) {
			return fmt.Errorf("%s has not passed gate %s at %s", it.ID, g, it.Station)
		}
	}
	return nil
}

func (s *State) ownerPerson(actor string) bool {
	p, ok := s.Authority[actor]
	return ok && p.Person && slices.Contains(p.Roles, OwnerRole)
}

func (s *State) flowRole(actor string) bool {
	p, ok := s.Authority[actor]
	return s.ownerPerson(actor) || ok && slices.Contains(p.Roles, OrchestratorRole)
}
