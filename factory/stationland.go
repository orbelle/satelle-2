package factory

import (
	"errors"
	"fmt"

	"github.com/orbelle/satelle/v2/kernel"
)

const OpStationLand = "driver.land"

type StationLand struct {
	Station, Reviewed, Landed, Refusal, Output string
}

func StationLands(flow kernel.Flow, st kernel.Station) bool {
	return st.Action == "land" && !IsTrain(flow)
}

func (s *State) LandReady(id string) error {
	it := s.Items[id]
	if it == nil {
		return fmt.Errorf("no item %s", id)
	}
	at := *it
	at.CheckWait = nil
	return s.passedGates(&at)
}

func (f *Factory) RecordStationLand(before *State, id string, l StationLand) error {
	return f.RecordStationLandAt(PreconditionOf(before, id), id, l)
}

func (f *Factory) RecordStationLandAt(pre Precondition, id string, l StationLand) error {
	switch {
	case l.Landed == "" && l.Refusal == "", l.Landed != "" && l.Refusal != "":
		return errors.New("a station land records either the landed tip or the refusal")
	case l.Landed != "" && !commitShape.MatchString(l.Landed):
		return fmt.Errorf("a landing records a commit ID, got %q", l.Landed)
	case l.Output != "" && !blobName.MatchString(l.Output):
		return errors.New("a station land carries the land command's output as a blob")
	}
	return f.update(func(s *State) error {
		it := s.Items[id]
		if it == nil || !active(it) || it.Hold != nil || it.Lease != nil || it.Station != l.Station || s.Policy == nil {
			return errChanged
		}
		if err := pre.Check(s, id); err != nil {
			return err
		}
		flow, ok := s.Policy.Workflow(it.Workflow)
		st, declared := flow.Stations[l.Station]
		if !ok || !declared || !StationLands(flow, st) {
			return fmt.Errorf("%s is not a land station outside a train", l.Station)
		}
		if l.Refusal != "" {
			return s.refuseStationLand(it, flow, st, l)
		}
		if err := s.LandReady(id); err != nil {
			return fmt.Errorf("landing needs an item that passed every gate of its workflow: %w", err)
		}
		ev := map[string]any{"revision": l.Landed, "reviewed": l.Reviewed, "policy": s.Policy.Revision}
		if l.Output != "" {
			ev["output"] = l.Output
		}
		s.record("satelle", "item.land", it.ID, it.Station, mustJSON(ev))
		it.CheckWait = nil
		it.Completed = append(it.Completed, it.Station)
		it.Station = st.Next
		s.record("satelle", "item.advance", it.ID, st.Next, mustJSON(map[string]any{"revision": l.Landed}))
		return s.raiseFollowUps(it, l.Landed)
	})
}

func (s *State) refuseStationLand(it *Item, flow kernel.Flow, st kernel.Station, l StationLand) error {
	if it.Rejections == nil {
		it.Rejections = map[string]int{}
	}
	round := it.Rejections[it.Station] + 1
	it.Rejections[it.Station] = round
	findings := []Finding{{ID: "land:refused", Text: "the land command refused: " + l.Refusal}}
	failed := []map[string]any{{
		"gate": "land", "obligation": "land", "kind": "land", "output": l.Output, "why": l.Refusal,
		"revision": l.Reviewed, "findings": findings, "action": "return", "round": round,
		"mode": kernel.Enforce, "applied_mode": kernel.Enforce,
	}}
	if !returns(st, true, round) {
		failed[0]["action"] = "hold"
	}
	return s.settleFailure(it, flow, st, true, round, l.Reviewed, s.Policy.Revision, failed)
}
