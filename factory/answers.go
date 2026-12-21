package factory

import (
	"cmp"
	"encoding/json"
	"fmt"
	"strings"
)

type Answer struct {
	Sequence     uint64 `json:"seq"`
	At           string `json:"at"`
	By           string `json:"by"`
	Text         string `json:"text"`
	Hold         string `json:"hold"`
	Station      string `json:"station"`
	Cause        string `json:"cause,omitempty"`
	HoldSequence uint64 `json:"hold_seq,omitempty"`
	HoldAt       string `json:"hold_at,omitempty"`
}

func (a Answer) HoldLine() string {
	line := fmt.Sprintf("%s at %s", cmp.Or(a.Hold, "-"), cmp.Or(a.Station, "-"))
	if a.Cause != "" {
		line += " (" + a.Cause + ")"
	}
	if a.HoldSequence != 0 {
		line += fmt.Sprintf(", held #%d", a.HoldSequence)
		if a.HoldAt != "" {
			line += " " + a.HoldAt
		}
	}
	return line
}

func (a Answer) Line() string {
	return fmt.Sprintf("#%d %s by %s to hold %s: %s", a.Sequence, cmp.Or(a.At, "-"), cmp.Or(a.By, "-"), a.HoldLine(), a.Text)
}

func (s *State) Answers(id string) []Answer {
	var out []Answer
	var held *Event
	for _, e := range s.ItemEvents(id) {
		switch e.Operation {
		case OpHold:
			held = &e
		case OpResume:
			var ev struct {
				Hold, Cause, Station, Person, Why string
			}
			if json.Unmarshal([]byte(e.Evidence), &ev) != nil || strings.TrimSpace(ev.Why) == "" {
				continue
			}
			a := Answer{Sequence: e.Sequence, At: e.At, By: cmp.Or(ev.Person, e.Actor), Text: strings.TrimSpace(ev.Why),
				Hold: ev.Hold, Station: cmp.Or(ev.Station, e.Station), Cause: ev.Cause}
			if held != nil {
				a.HoldSequence, a.HoldAt = held.Sequence, held.At
			}
			out = append(out, a)
			held = nil
		}
	}
	return out
}
