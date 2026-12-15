package factory

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/ledger"
)

// ReviewAttempt names the exact inputs and raw output of one cold session.
// Keep invalid replies and unavailable agents alongside the final verdict.
type ReviewAttempt struct {
	Tampered bool      `json:"tampered,omitempty"`
	Agent    string    `json:"agent"`
	Family   string    `json:"family"`
	Session  string    `json:"session"`
	Prompt   string    `json:"prompt"`
	Context  string    `json:"context"`
	Output   string    `json:"output"`
	Result   string    `json:"result"`
	Exit     int       `json:"exit"`
	Cause    string    `json:"cause,omitempty"`
	Reset    string    `json:"reset,omitempty"`
	Findings []Finding `json:"findings,omitempty"`
	Reused   bool      `json:"reused,omitempty"`
}

// ReviewPresentation carries the last presentation through intervening check
// stations. Their advance consumes Git.Presented, not the immutable event.
// Neither a push alone nor a presentation before a new lease is sufficient.
func (s *State) ReviewPresentation(id string) (Presentation, bool) {
	it := s.Items[id]
	if it == nil || it.Git == nil || it.Git.Pending != "" || s.Policy == nil || !active(it) {
		return Presentation{}, false
	}
	for i := len(s.Events) - 1; i >= 0; i-- {
		e := s.Events[i]
		if e.Subject != id || e.Operation != OpPresent {
			continue
		}
		var p Presentation
		if json.Unmarshal([]byte(e.Evidence), &p) != nil || e.Epoch != it.Epoch ||
			p.Policy != s.Policy.Revision || p.Revision != it.Git.Pushed || p.Base != it.Git.Base {
			break
		}
		p.Station, p.By, p.Seq, p.Epoch = e.Station, e.Actor, e.Sequence, e.Epoch
		if s.Policy.Workflows[it.Workflow].Stations[it.Station].Worktree {
			if current, ok := s.PresentedRevision(id); !ok || current != p {
				break
			}
		}
		return p, true
	}
	return Presentation{}, false
}

// RecordReviews is a local runner transaction, never a client command.
func (f *Factory) RecordReviews(before *State, id string, results []CheckResult) error {
	return f.recordGates(before, id, results, true)
}

func (s *State) recordReview(it *Item, r *CheckResult, final bool) error {
	p, ok := s.ReviewPresentation(it.ID)
	if !ok || r.Presented != p.Seq {
		return errChanged
	}
	var judge *ReviewAttempt
	for i := range r.Reviews {
		a := &r.Reviews[i]
		if a.Agent == "" || a.Family == "" || a.Session == "" || !blobName.MatchString(a.Prompt) ||
			!blobName.MatchString(a.Context) || !blobName.MatchString(a.Output) {
			return errors.New("incomplete review evidence")
		}
		if !a.Reused {
			s.record("satelle", "agent.selected", it.ID, it.Station, mustJSON(map[string]any{
				"gate": r.Gate, "task": "review", "roster": r.Roster, "candidates": r.Candidates, "excluded": r.Excluded,
				"agent": a.Agent, "family": a.Family, "session": a.Session, "rule": "first legal roster entry",
			}))
		}
		if a.Result == "wait" {
			s.record("satelle", "judge.unavailable", it.ID, it.Station, mustJSON(a))
		} else {
			judge = a
		}
	}
	if r.Result != "wait" && judge == nil {
		return errors.New("missing reviewer verdict")
	}
	if final && len(r.Deferred) > 0 {
		st := reviewFollowUp(s.Policy.Shapes[it.Kind], it, r)
		child, err := s.raiseStory("satelle", st, it.Workflow)
		if err != nil {
			return err
		}
		r.FollowUp = child.ID
	}
	if judge == nil || r.Result == "wait" {
		s.record("satelle", OpGateResult, it.ID, it.Station, mustJSON(r))
	} else {
		e := s.event(judge.Agent, ledger.KindAgent, OpGateResult, it.ID, it.Station, mustJSON(r))
		e.Session = judge.Session
		s.append(e)
	}
	return nil
}

// Use the applied headings and the same section parser and placement as
// ordinary intake. Parent AC references are text; the child gets its own IDs.
func reviewFollowUp(shape kernel.Shape, it *Item, r *CheckResult) StoryFile {
	var body strings.Builder
	for _, section := range shape.Sections {
		if section.Required && kernel.SectionField(section.Heading) != kernel.SectionField(shape.Criteria) {
			fmt.Fprintf(&body, "## %s\n", section.Heading)
			break
		}
	}
	fmt.Fprintf(&body, "As a maintainer, I want to address unchanged findings from %s at %s (round %d), so that they are resolved independently.\n",
		it.ID, r.Revision, r.Round)
	if shape.Criteria != "" {
		fmt.Fprintf(&body, "\n## %s\n", shape.Criteria)
	}
	for i, f := range r.Deferred {
		fmt.Fprintf(&body, "%d. Given %s (%s, %s), when checked, then resolve %s: %s\n",
			i+1, f.Location, it.ID, strings.Join(f.Criteria, ","), f.ID, f.Text)
	}
	text := strings.TrimSpace(body.String())
	return StoryFile{Title: "Follow up " + it.ID + " review: " + r.Gate, Origin: "review",
		Workflow: it.Workflow, Member: it.Member, Category: it.Category, Tags: it.Tags,
		Body: text, Sections: parseSections(text)}
}

func (s *State) rejectReview(it *Item, flow kernel.Flow, r *CheckResult, round int) error {
	st := flow.Stations[it.Station]
	if r.Result == "reject" && st.Failure != "" && round < st.Rounds {
		next, err := kernel.NextStation(it.Workflow, flow, it.Station, kernel.RouteFailure)
		if err != nil {
			return err
		}
		s.record("satelle", "item.return", it.ID, it.Station, mustJSON(map[string]any{
			"return": next, "gate": r.Gate, "round": round, "revision": r.Revision, "findings": r.Findings}))
		it.Git.Presented = nil
		it.Station = next
		return nil
	}
	cause := "rounds"
	if r.Result == "wait" {
		cause = "infrastructure"
	}
	it.Hold = &Hold{Station: it.Station, Obligation: r.Gate, Evidence: r.Output,
		Role: st.Role, Recovery: cause}
	s.record("satelle", "hold", it.ID, it.Station, mustJSON(it.Hold))
	return nil
}
