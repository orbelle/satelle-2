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
	if b := s.scannedTraceableMain(member); b != "" {
		return []string{b}
	}
	return nil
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
	t.Landings = append(landings, revision)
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

func (s *State) scannedTraceableMain(member string) string {
	baseline := ""
	held := map[string]string{}
	for _, e := range s.bodies() {
		switch e.Operation {
		case OpUnpark:
			if main, ok := held[e.Subject]; ok {
				baseline = main
				delete(held, e.Subject)
			}
		case OpTrainStep:
			c := s.Items[e.Subject]
			if c == nil || c.Member != member {
				continue
			}
			var ev struct {
				Step, Revision, Main, Action string
				Accepted                     bool
			}
			if json.Unmarshal([]byte(e.Evidence), &ev) != nil {
				continue
			}
			switch {
			case ev.Step == StepLanded && ev.Revision != "":
				baseline = ev.Revision
			case ev.Step == StepUntraceable && ev.Accepted:
				baseline = ev.Main
			case ev.Step == StepUntraceable && ev.Action == OpHold:
				held[e.Subject] = ev.Main
			}
		case "request.answered":
			req := s.Items[e.Subject]
			if req == nil || req.Andon == nil || req.Andon.Cause != FailureUntraceable {
				continue
			}
			var ev struct{ Answer string }
			if json.Unmarshal([]byte(e.Evidence), &ev) == nil && approvedAnswer(ev.Answer) {
				if c := s.Items[req.Andon.Item]; c != nil && c.Member == member {
					baseline = req.Andon.Revision
				}
			}
		}
	}
	return baseline
}
