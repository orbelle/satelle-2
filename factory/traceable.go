package factory

import (
	"encoding/json"
	"maps"
	"slices"
)

type Traceability struct {
	Landings []string `json:",omitempty"`
	Asked    string   `json:",omitempty"`
}

func (s *State) TraceableMains(member string) []string {
	if t, ok := s.Traceable[member]; ok && len(t.Landings) > 0 {
		return slices.Clone(t.Landings)
	}
	return s.scannedTraceableMains(member)
}

func withLanding(landings []string, revision string) []string {
	if revision == "" || slices.Contains(landings, revision) {
		return landings
	}
	return append(landings, revision)
}

func (s *State) recordLanding(member, revision string, train bool) {
	if member == "" || revision == "" {
		return
	}
	landings := s.TraceableMains(member)
	if train {
		landings = nil
	}
	if slices.Contains(landings, revision) {
		return
	}
	t := s.Traceable[member]
	t.Landings = withLanding(landings, revision)
	s.setTraceability(member, t)
}

func (s *State) askedUntraceable(member, main string) bool {
	return s.Traceable[member].Asked == main
}

func (s *State) markAskedUntraceable(member, main string) {
	t := s.Traceable[member]
	t.Landings = s.TraceableMains(member)
	t.Asked = main
	s.setTraceability(member, t)
}

func (s *State) setTraceability(member string, t Traceability) {
	m := make(map[string]Traceability, len(s.Traceable)+1)
	maps.Copy(m, s.Traceable)
	m[member] = t
	s.Traceable = m
}

func (s *State) scannedTraceableMains(member string) []string {
	var landings []string
	held := map[string]string{}
	of := func(id string) bool {
		it := s.Items[id]
		return it != nil && it.Member == member
	}
	for _, e := range s.bodies() {
		switch e.Operation {
		case OpUnpark:
			if main, ok := held[e.Subject]; ok {
				landings = withLanding(landings, main)
				delete(held, e.Subject)
			}
		case OpStoryClose, OpStoryDone, OpStoryCancel:
			if !of(e.Subject) {
				continue
			}
			var ev struct {
				Revision string `json:"revision"`
				LandedAt string `json:"landed_at"`
			}
			if json.Unmarshal([]byte(e.Evidence), &ev) != nil {
				continue
			}
			if e.Operation == OpStoryCancel {
				ev.Revision = ev.LandedAt
			}
			landings = withLanding(landings, ev.Revision)
		case OpTrainStep:
			if !of(e.Subject) {
				continue
			}
			var ev struct {
				Step, Revision, Main, Action, Level string
				Accepted                            bool
			}
			if json.Unmarshal([]byte(e.Evidence), &ev) != nil {
				continue
			}
			switch {
			case ev.Step == StepLanded && ev.Revision != "":
				landings = []string{ev.Revision}
			case ev.Step == StepUntraceable && ev.Accepted:
				landings = withLanding(landings, ev.Main)
			case ev.Step == StepUntraceable && ev.Action == OpHold && ev.Level == "":
				held[e.Subject] = ev.Main
			case ev.Step == StepUntraceable && ev.Action == OpHold:
				delete(held, e.Subject)
			}
		case "request.answered":
			req := s.Items[e.Subject]
			if req == nil || req.Andon == nil || req.Andon.Cause != FailureUntraceable || !of(req.Andon.Item) {
				continue
			}
			var ev struct{ Answer string }
			if json.Unmarshal([]byte(e.Evidence), &ev) == nil && approvedAnswer(ev.Answer) {
				landings = withLanding(landings, req.Andon.Revision)
			}
		}
	}
	return landings
}
