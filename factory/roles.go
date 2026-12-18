package factory

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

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
	{Command: "resume", Role: OrchestratorRole},
	{Command: "return", Role: OrchestratorRole},
	{Command: "land", Role: OrchestratorRole},
	{Command: "policy apply", Role: OrchestratorRole},
	{Command: "story new", Role: IntakeRole},
	{Command: "story cancel", Role: OrchestratorRole},
	{Command: "story close", Role: OwnerRole},
	{Command: "story done", Role: OwnerRole},
	{Command: "principal add", Role: OwnerRole},
	{Command: "advisory accept", Role: OwnerRole},
	{Command: "policy apply --cancel", Role: OwnerRole},
	{Command: "hub token", Role: OwnerRole},
	{Command: "hub seed", Role: OwnerRole},
	{Command: "hub invite", Role: OwnerRole},
	{Command: "hub members", Role: OwnerRole},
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
	if s.ownerPerson(actor) {
		return nil
	}
	it := s.Items[id]
	if it == nil {
		return fmt.Errorf("no item %s", id)
	}
	if err := s.passedGates(it); err != nil {
		return fmt.Errorf("landing needs an item that passed every gate of its workflow: %w", err)
	}
	return nil
}

func (s *State) MayApply(actor, item string) error {
	if s.ownerPerson(actor) {
		return nil
	}
	it, err := s.atApplyStation(item)
	if err != nil {
		return fmt.Errorf("principal %q: %w", actor, err)
	}
	if err := s.orchestrates(actor, "policy apply", item, false); err != nil {
		return err
	}
	if err := s.passedGates(it); err != nil {
		return fmt.Errorf("policy apply needs an item that passed every gate of its workflow: %w", err)
	}
	return nil
}

func (s *State) atApplyStation(item string) (*Item, error) {
	if item == "" {
		return nil, fmt.Errorf("policy apply without an item at its apply station needs a person with role %s", OwnerRole)
	}
	it := s.Items[item]
	ok := false
	var st kernel.Station
	if it != nil && s.Policy != nil {
		var flow kernel.Flow
		if flow, ok = s.Policy.Workflow(it.Workflow); ok {
			st = flow.Stations[it.Station]
		}
	}
	if it == nil || !active(it) || !ok || st.Action != "apply" {
		return nil, fmt.Errorf("%s is not an active item at a station whose action is apply; policy apply without one needs a person with role %s", item, OwnerRole)
	}
	return it, nil
}

func principalName(name string) string {
	return strings.TrimPrefix(name, "agent:")
}

func (s *State) judgedBy(actor, id string) string {
	me := principalName(actor)
	subjects := []string{id}
	if it := s.Items[id]; it != nil && it.Train != nil {
		subjects = append(subjects, it.Train.Stories...)
	}
	for _, subject := range subjects {
		if it := s.Items[subject]; it != nil && (principalName(it.Performer) == me || principalName(it.ApprovedBy) == me) {
			return subject
		}
	}
	for _, e := range s.Events {
		if slices.Contains(subjects, e.Subject) && judgedIn(e, me) {
			return e.Subject
		}
	}
	return ""
}

func judgedIn(e Event, me string) bool {
	switch e.Operation {
	case OpClaim:
		var c struct {
			For string `json:"for"`
		}
		if json.Unmarshal([]byte(e.Evidence), &c) == nil && c.For != "" {
			return principalName(c.For) == me
		}
		return principalName(e.Actor) == me
	case OpPush, OpPresent:
		return principalName(e.Actor) == me
	case OpGateResult:
		if principalName(e.Actor) == me {
			return true
		}
		var r CheckResult
		if json.Unmarshal([]byte(e.Evidence), &r) != nil {
			return false
		}
		return slices.ContainsFunc(r.Reviews, func(a ReviewAttempt) bool { return principalName(a.Agent) == me })
	}
	return false
}

func (s *State) passedGates(it *Item) error {
	switch {
	case it.Hold != nil:
		return fmt.Errorf("%s is held at %s for %s", it.ID, it.Hold.Station, it.Hold.Obligation)
	case it.CheckWait != nil && !s.waitsForItsApply(it):
		return fmt.Errorf("%s is waiting on the gates of %s (%s)", it.ID, it.Station, it.CheckWait.Reason())
	case s.Policy == nil:
		return errors.New("no policy is applied")
	}
	flow, ok := s.Policy.Workflows[it.Workflow]
	if !ok {
		return fmt.Errorf("%s is on no workflow of the applied policy", it.ID)
	}
	route := Route(flow)
	at := slices.Index(route, it.Station)
	if at < 0 {
		return fmt.Errorf("%s is at %s, which the route of workflow %s does not reach", it.ID, it.Station, it.Workflow)
	}
	latest := map[[2]string]CheckResult{}
	rebased := map[string]rebaseRecord{}
	for _, e := range s.Events {
		if e.Subject != it.ID {
			continue
		}
		var r CheckResult
		var rb rebaseRecord
		switch {
		case e.Operation == OpGateResult && json.Unmarshal([]byte(e.Evidence), &r) == nil:
			latest[[2]string{e.Station, r.Gate}] = r
		case e.Operation == OpRebase && json.Unmarshal([]byte(e.Evidence), &rb) == nil:
			rebased[e.Station] = rb
		}
	}
	reviewed := ""
	if it.Git != nil {
		reviewed = it.Git.Pushed
	}
	gates := 0
	for i := at; i >= 0; i-- {
		station := route[i]
		for _, g := range flow.Stations[station].Gates {
			gates++
			r, ok := latest[[2]string{station, g}]
			switch {
			case !ok || r.Result != "pass":
				return fmt.Errorf("%s has not passed gate %s at %s", it.ID, g, station)
			case r.Revision == "":
			case reviewed == "":
				reviewed = r.Revision
			case r.Revision != reviewed:
				return fmt.Errorf("%s passed gate %s at %s on revision %s, not the reviewed revision %s", it.ID, g, station, r.Revision, reviewed)
			}
		}
		if flow.Stations[station].Action != "rebase" {
			continue
		}
		rb, ok := rebased[station]
		switch {
		case !ok:
			return fmt.Errorf("%s has no rebase recorded at %s", it.ID, station)
		case reviewed != "" && rb.Revision != reviewed:
			return fmt.Errorf("%s was rebased at %s to revision %s, not the reviewed revision %s", it.ID, station, rb.Revision, reviewed)
		}
		reviewed = rb.From
	}
	if gates == 0 {
		return fmt.Errorf("workflow %s declares no gate before %s, so nothing judged %s", it.Workflow, it.Station, it.ID)
	}
	return nil
}

func (s *State) waitsForItsApply(it *Item) bool {
	if it.CheckWait == nil || it.CheckWait.Gate != "" || s.Policy == nil {
		return false
	}
	flow, ok := s.Policy.Workflow(it.Workflow)
	return ok && flow.Stations[it.Station].Action == "apply"
}

type rebaseRecord struct {
	From     string `json:"from"`
	Revision string `json:"revision"`
}

func (s *State) ownerPerson(actor string) bool {
	p, ok := s.Authority[actor]
	return ok && p.Person && slices.Contains(p.Roles, OwnerRole)
}

func (s *State) flowRole(actor string) bool {
	p, ok := s.Authority[actor]
	return s.ownerPerson(actor) || ok && slices.Contains(p.Roles, OrchestratorRole)
}
