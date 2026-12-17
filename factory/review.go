package factory

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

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
	// Fallback is set when the agent judged as a declared backup in place
	// of InsteadOf, the roster entry it follows (SPEC 22.3 decision 3).
	Fallback  bool   `json:"fallback,omitempty"`
	InsteadOf string `json:"instead_of,omitempty"`
	// Unavailable is the agent's declaration, carried in memory to the
	// runner's transaction for an unavailable attempt's cooldown; it is
	// not recorded.
	Unavailable kernel.Unavailability `json:"-"`
}

// availability is the agent.unavailable cause of a reviewer's failed
// attempt: a program that cannot run is launch, another failure (an exit
// that said nothing) error, a timeout or malformed verdict itself; the
// causes the session reported (quota, busy, rate-limit, expired, auth)
// stand.
func availability(cause string) string {
	switch cause {
	case "exec":
		return kernel.CauseLaunch
	case "launch":
		return "error"
	}
	return cause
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

// WeakeningFindings is what the latest weakening check (a check gate of
// the applied policy whose builtin is weakening) reported for id on
// revision under the applied policy: nil when it reported nothing or did
// not run. Findings make a review station's approval need a second
// reviewer (SPEC 13).
func (s *State) WeakeningFindings(id, revision string) []Finding {
	if s.Policy == nil || revision == "" {
		return nil
	}
	for i := len(s.Events) - 1; i >= 0; i-- {
		e := s.Events[i]
		if e.Subject != id || e.Operation != OpGateResult {
			continue
		}
		var past CheckResult
		if json.Unmarshal([]byte(e.Evidence), &past) != nil || past.Kind != "check" ||
			past.Revision != revision || past.Policy != s.Policy.Revision {
			continue
		}
		if g, ok := s.Policy.Gates[past.Gate]; ok && g.Builtin == "weakening" && g.Kind == "check" {
			return past.Findings
		}
	}
	return nil
}

// SecondApproval is the number of approvals an approval gate needs on a
// revision whose weakening report has findings: one more than the one
// approval that suffices otherwise.
const SecondApproval = 2

// Deferred reports whether a finding of a review vote in round is deferred
// to follow-up work rather than blocking: from round 2, a finding in code
// the rework left unchanged.
func Deferred(round int, f Finding) bool { return round > 1 && f.Scope == "unchanged" }

// Approves reports whether vote a lets the gate pass in round: a verdict
// with no findings, or (from round 2) one whose every finding is deferred,
// as the review panel counts it.
func Approves(round int, a ReviewAttempt) bool {
	switch a.Result {
	case "pass":
		return true
	case "reject":
		return len(a.Findings) > 0 && !slices.ContainsFunc(a.Findings, func(f Finding) bool { return !Deferred(round, f) })
	}
	return false
}

// RecordReviews is a local runner transaction, never a client command.
func (f *Factory) RecordReviews(before *State, id string, results []CheckResult) error {
	return f.recordGates(before, id, results, true)
}

// recordReview records one review gate's result and returns the sequence of
// the gate.result event that carries its verdict: the event it records, or,
// for a reused verdict, the earlier event that recorded it.
func (s *State) recordReview(it *Item, r *CheckResult, now time.Time) (uint64, error) {
	p, ok := s.ReviewPresentation(it.ID)
	if !ok || r.Presented != p.Seq {
		return 0, errChanged
	}
	var judge *ReviewAttempt
	for i := range r.Reviews {
		a := &r.Reviews[i]
		if a.Agent == "" || a.Family == "" || a.Session == "" || !blobName.MatchString(a.Prompt) ||
			!blobName.MatchString(a.Context) || !blobName.MatchString(a.Output) {
			return 0, errors.New("incomplete review evidence")
		}
		if !a.Reused {
			sel := map[string]any{
				"gate": r.Gate, "task": "review", "roster": r.Roster, "candidates": r.Candidates, "excluded": r.Excluded,
				"agent": a.Agent, "family": a.Family, "session": a.Session, "rule": "first legal roster entry, each followed in place by its backups",
			}
			if a.Fallback {
				sel["fallback"], sel["instead_of"] = true, a.InsteadOf
			}
			s.record("satelle", "agent.selected", it.ID, it.Station, mustJSON(sel))
		}
		if a.Result == "wait" {
			// One agent has one quota whether it performs or judges: the
			// reviewer is recorded unavailable, and cools as a performer
			// would (SPEC 22.3 decision 2).
			attempt := *a
			s.recordUnavailable(Unavailable{Agent: a.Agent, Cause: availability(a.Cause), Reset: a.Reset, Output: a.Output,
				Exit: a.Exit, Role: "judge", Session: a.Session, Gate: r.Gate, Attempt: &attempt}, a.Unavailable, now, it.ID, it.Station)
		} else {
			judge = a
			if !a.Reused && (a.Result == "pass" || a.Result == "reject") {
				// A recovering reviewer's verdict proves it available
				// again (SPEC 22.3 decision 5).
				s.recovered(a.Agent, "judge", a.Session, now, it.ID, it.Station)
			}
		}
	}
	if r.Result != "wait" && judge == nil {
		return 0, errors.New("missing reviewer verdict")
	}
	if r.Kind == "approval" && r.Result == "pass" && len(s.WeakeningFindings(it.ID, r.Revision)) > 0 {
		// A weakened, removed or demoted gate never passes on one
		// reviewer's word: two different reviewers, of distinct agents,
		// each approved this revision.
		approvers := map[string]bool{}
		for _, a := range r.Reviews {
			if Approves(r.Round, a) {
				approvers[a.Agent] = true
			}
		}
		if len(approvers) < SecondApproval {
			return 0, fmt.Errorf("gate %s: the weakening report has findings, so the approval needs a second reviewer; %d approved", r.Gate, len(approvers))
		}
	}
	reused := judge != nil
	for _, a := range r.Reviews {
		if (a.Result == "pass" || a.Result == "reject") && !a.Reused {
			reused = false
		}
	}
	switch {
	case reused && r.Result != "wait":
		// Every vote was recorded with its verdict on an earlier run (a
		// sibling gate waited): that event stands; no second verdict.
		seq, ok := s.verdictEvent(it, r, judge)
		if !ok {
			return 0, errors.New("reused verdict has no recorded gate result")
		}
		return seq, nil
	case judge == nil || r.Result == "wait":
		s.record("satelle", OpGateResult, it.ID, it.Station, mustJSON(r))
	default:
		e := s.event(judge.Agent, ledger.KindAgent, OpGateResult, it.ID, it.Station, mustJSON(r))
		e.Session = judge.Session
		s.append(e)
	}
	return s.Sequence, nil
}

// verdictEvent finds the gate.result event that recorded a reused
// verdict: the same gate, presentation, round and gate digest, the same
// result, and the judge's vote in the same reviewer session.
func (s *State) verdictEvent(it *Item, r *CheckResult, judge *ReviewAttempt) (uint64, bool) {
	for i := len(s.Events) - 1; i >= 0; i-- {
		e := s.Events[i]
		if e.Subject != it.ID || e.Station != it.Station || e.Operation != OpGateResult {
			continue
		}
		var past CheckResult
		if json.Unmarshal([]byte(e.Evidence), &past) != nil || past.Gate != r.Gate || past.Presented != r.Presented ||
			past.Round != r.Round || past.GateDigest != r.GateDigest || past.Result != r.Result {
			continue
		}
		for _, a := range past.Reviews {
			if a.Agent == judge.Agent && a.Session == judge.Session && a.Result == judge.Result {
				return uint64(i + 1), true
			}
		}
	}
	return 0, false
}

// FollowUp is one deferred finding a story's passing reviews reported
// since its last return, with every gate and reviewer that reported it:
// two reviewers reporting the same rubric ID at the same location are one
// follow-up.
type FollowUp struct {
	Finding   Finding
	Round     int
	Gates     []string
	Reviewers []string
}

// PendingFollowUps is what id's reviews deferred to follow-up work and
// what its landing raises: each distinct deferred finding (rubric ID and
// location) of a passing review gate recorded since the item's last
// return, in the order first reported. A rejected review's findings
// return with the story instead, and a return discards what earlier
// reviews deferred: the rework is reviewed again.
func (s *State) PendingFollowUps(id string) []FollowUp {
	from := 0
	for i := len(s.Events) - 1; i >= 0; i-- {
		if e := s.Events[i]; e.Subject == id && e.Operation == OpReturn {
			from = i + 1
			break
		}
	}
	var out []FollowUp
	index := map[string]int{}
	for _, e := range s.Events[from:] {
		if e.Subject != id || e.Operation != OpGateResult {
			continue
		}
		var r CheckResult
		if json.Unmarshal([]byte(e.Evidence), &r) != nil || (r.Kind != "judge" && r.Kind != "approval") || r.Result != "pass" {
			continue
		}
		for _, a := range r.Reviews {
			if a.Result != "pass" && a.Result != "reject" {
				continue
			}
			for _, f := range a.Findings {
				if !Deferred(r.Round, f) {
					continue
				}
				key := f.ID + "\x00" + f.Location
				n, ok := index[key]
				if !ok {
					n = len(out)
					index[key] = n
					out = append(out, FollowUp{Finding: f, Round: r.Round})
				}
				if !slices.Contains(out[n].Gates, r.Gate) {
					out[n].Gates = append(out[n].Gates, r.Gate)
				}
				if a.Agent != "" && !slices.Contains(out[n].Reviewers, a.Agent) {
					out[n].Reviewers = append(out[n].Reviewers, a.Agent)
				}
			}
		}
	}
	return out
}

// OpFollowUp records a follow-up story raised for a deferred review finding
// of a story that landed: the parent, the landed revision, the finding, its
// reviewers and the story raised.
const OpFollowUp = "review.follow-up"

// raiseFollowUps raises one story per pending follow-up of it, which landed
// at revision, in the transaction that records the landing. A story that
// never lands (cancelled, or on a workflow that does not land) raises none:
// its findings stay on its gate results.
func (s *State) raiseFollowUps(it *Item, revision string) error {
	for _, fu := range s.PendingFollowUps(it.ID) {
		child, err := s.raiseStory("satelle", reviewFollowUp(s.Policy.Shapes[it.Kind], it, revision, fu), it.Workflow)
		if err != nil {
			return err
		}
		s.record("satelle", OpFollowUp, it.ID, it.Station, mustJSON(map[string]any{
			"story": child.ID, "revision": revision, "finding": fu.Finding, "round": fu.Round,
			"gates": fu.Gates, "reviewers": fu.Reviewers}))
	}
	return nil
}

// Use the applied headings and the same section parser and placement as
// ordinary intake. Parent AC references are text; the child gets its own IDs.
func reviewFollowUp(shape kernel.Shape, it *Item, revision string, fu FollowUp) StoryFile {
	f := fu.Finding
	var body strings.Builder
	for _, section := range shape.Sections {
		if section.Required && kernel.SectionField(section.Heading) != kernel.SectionField(shape.Criteria) {
			fmt.Fprintf(&body, "## %s\n", section.Heading)
			break
		}
	}
	fmt.Fprintf(&body, "As a maintainer, I want the finding %s at %s resolved, which %s reported in review of %s (round %d, gate %s), so that what %s landed at %s carries no deferred finding.\n",
		f.ID, f.Location, strings.Join(fu.Reviewers, " and "), it.ID, fu.Round, strings.Join(fu.Gates, ", "), it.ID, revision)
	if shape.Criteria != "" {
		fmt.Fprintf(&body, "\n## %s\n", shape.Criteria)
	}
	fmt.Fprintf(&body, "1. Given %s at %s (%s, %s), when checked, then resolve %s: %s\n",
		f.Location, revision, it.ID, strings.Join(f.Criteria, ","), f.ID, f.Text)
	text := strings.TrimSpace(body.String())
	return StoryFile{Title: "Follow up " + it.ID + " review: " + f.ID + " at " + f.Location, Origin: "review",
		Workflow: it.Workflow, Member: it.Member, Category: it.Category, Tags: it.Tags,
		Body: text, Sections: parseSections(text)}
}
