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
	Tampered bool          `json:"tampered,omitempty"`
	Agent    string        `json:"agent"`
	Family   string        `json:"family"`
	Session  string        `json:"session"`
	Prompt   string        `json:"prompt"`
	Context  string        `json:"context"`
	Output   string        `json:"output"`
	Result   string        `json:"result"`
	Exit     int           `json:"exit"`
	Cause    string        `json:"cause,omitempty"`
	Reset    string        `json:"reset,omitempty"`
	Findings []Finding     `json:"findings,omitempty"`
	Reused   bool          `json:"reused,omitempty"`
	Start    *kernel.Start `json:"start,omitempty"`
	// Fallback is set when the agent judged as a declared backup in place
	// of InsteadOf, the roster entry it follows (SPEC 22.3 decision 3).
	Fallback  bool                `json:"fallback,omitempty"`
	InsteadOf string              `json:"instead_of,omitempty"`
	Risk      *RiskVerdict        `json:"risk,omitempty"`
	Evidence  []CriterionEvidence `json:"evidence,omitempty"`
	// Unavailable is the agent's declaration, carried in memory to the
	// runner's transaction for an unavailable attempt's cooldown; it is
	// not recorded.
	Unavailable kernel.Unavailability `json:"-"`
}

const CauseSize = "size"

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
	events := s.ItemEvents(id)
	for i := len(events) - 1; i >= 0; i-- {
		e := events[i]
		if e.Subject != id || e.Operation != OpPresent {
			continue
		}
		var p Presentation
		if json.Unmarshal([]byte(e.Evidence), &p) != nil || e.Epoch != it.Epoch ||
			p.Policy != s.Policy.Revision || !presentsCurrent(it.Git, p) {
			break
		}
		p.Station, p.By, p.Seq, p.Epoch = e.Station, e.Actor, e.Sequence, e.Epoch
		if st := s.Policy.Workflows[it.Workflow].Stations[it.Station]; st.Worktree || st.PresentsRecords() {
			if current, ok := s.PresentedRevision(id); !ok || current != p {
				break
			}
		}
		return p, true
	}
	return Presentation{}, false
}

func presentsCurrent(g *StoryGit, p Presentation) bool {
	if p.Revision == "" {
		return g.Checkout != "" && p.Base == g.Checkout
	}
	return p.Revision == g.Pushed && p.Base == g.Base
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
	events := s.ItemEvents(id)
	for i := len(events) - 1; i >= 0; i-- {
		e := events[i]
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
	return f.RecordReviewsAt(PreconditionOf(before, id), id, results)
}

func (f *Factory) RecordReviewsAt(pre Precondition, id string, results []CheckResult) error {
	return f.recordGates(pre, id, results, true)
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
		if a.Cause == CauseSize {
			continue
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
	if err := s.legalReviewers(it, r); err != nil {
		return 0, err
	}
	if s.Policy.Gates[r.Gate].Kind == "approval" && r.Result == "pass" && len(s.WeakeningFindings(it.ID, r.Revision)) > 0 {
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
	events := s.ItemEvents(it.ID)
	for i := len(events) - 1; i >= 0; i-- {
		e := events[i]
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
				return e.Sequence, true
			}
		}
	}
	return 0, false
}

type FollowUp struct {
	Finding   Finding  `json:"finding"`
	Round     int      `json:"round"`
	Gates     []string `json:"gates"`
	Reviewers []string `json:"reviewers"`
}

const OpReviewDeferred = "review.deferred"

func deferredFollowUps(results []CheckResult) []FollowUp {
	out := []FollowUp{}
	for _, r := range results {
		if (r.Kind != "judge" && r.Kind != "approval") || r.Result != "pass" {
			continue
		}
		for _, a := range r.Reviews {
			if a.Result != "pass" && a.Result != "reject" {
				continue
			}
			for _, f := range a.Findings {
				if Deferred(r.Round, f) || slices.ContainsFunc(r.Deferred, func(d Finding) bool { return d.ID == f.ID && d.Location == f.Location }) {
					out = mergeFollowUp(out, FollowUp{Finding: f, Round: r.Round, Gates: []string{r.Gate}, Reviewers: []string{a.Agent}})
				}
			}
		}
	}
	return out
}

func mergeFollowUp(list []FollowUp, fu FollowUp) []FollowUp {
	n := slices.IndexFunc(list, func(x FollowUp) bool {
		return x.Finding.ID == fu.Finding.ID && x.Finding.Location == fu.Finding.Location
	})
	if n < 0 {
		list = append(list, FollowUp{Finding: fu.Finding, Round: fu.Round})
		n = len(list) - 1
	}
	for _, g := range fu.Gates {
		if g != "" && !slices.Contains(list[n].Gates, g) {
			list[n].Gates = append(list[n].Gates, g)
		}
	}
	for _, r := range fu.Reviewers {
		if r != "" && !slices.Contains(list[n].Reviewers, r) {
			list[n].Reviewers = append(list[n].Reviewers, r)
		}
	}
	return list
}

func (s *State) PendingFollowUps(id string) []FollowUp {
	var stations []string
	latest := map[string][]FollowUp{}
	for _, e := range s.ItemEvents(id) {
		if e.Subject != id || e.Operation != OpReviewDeferred {
			continue
		}
		var ev struct {
			FollowUps []FollowUp `json:"follow_ups"`
		}
		if json.Unmarshal([]byte(e.Evidence), &ev) != nil {
			continue
		}
		if _, seen := latest[e.Station]; !seen {
			stations = append(stations, e.Station)
		}
		latest[e.Station] = ev.FollowUps
	}
	var out []FollowUp
	for _, station := range stations {
		for _, fu := range latest[station] {
			out = mergeFollowUp(out, fu)
		}
	}
	return out
}

const OpFollowUp = "review.follow-up"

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
		Workflow: it.Workflow, Member: it.Member, Category: it.Category, Tags: it.Tags, FollowUpOf: it.ID,
		Body: text, Sections: parseSections(text)}
}

var ErrIllegalReviewer = errors.New("illegal reviewer")

func (s *State) legalReviewers(it *Item, r *CheckResult) error {
	authors := s.authorFamilies(it)
	gate := s.Policy.Gates[r.Gate]
	for _, a := range r.Reviews {
		if a.Result != "pass" && a.Result != "reject" {
			continue
		}
		declared, pooled := s.Policy.Families[a.Agent]
		switch {
		case !pooled && s.Policy.Families != nil:
			return fmt.Errorf("%w: gate %s: %s is not an agent of the applied pool", ErrIllegalReviewer, r.Gate, a.Agent)
		case pooled && declared != a.Family:
			return fmt.Errorf("%w: gate %s: %s is of family %s in the applied pool, not %s", ErrIllegalReviewer, r.Gate, a.Agent, declared, a.Family)
		case authors[a.Family]:
			return fmt.Errorf("%w: gate %s: %s is of family %s, an author's family of %s", ErrIllegalReviewer, r.Gate, a.Agent, a.Family, it.ID)
		}
		if gate.Kind == "approval" && gate.Role != "" && !s.reviewerHolds(a.Agent, gate.Role) {
			return fmt.Errorf("%w: gate %s: %s does not hold role %s, which the approval needs", ErrIllegalReviewer, r.Gate, a.Agent, gate.Role)
		}
	}
	return nil
}

func (s *State) reviewerHolds(agent, role string) bool {
	for _, name := range []string{agent, "agent:" + agent} {
		if p, ok := s.Authority[name]; ok && !p.Person && slices.Contains(p.Roles, role) {
			return true
		}
	}
	return false
}

func (s *State) authorFamilies(it *Item) map[string]bool {
	families := map[string]bool{}
	flow, _ := s.Policy.Workflow(it.Workflow)
	add := func(agent string) {
		if f := s.Policy.Families[strings.TrimPrefix(agent, "agent:")]; f != "" {
			families[f] = true
		}
	}
	for _, e := range s.ItemEvents(it.ID) {
		if e.Subject != it.ID || e.Operation != OpClaim {
			continue
		}
		add(flow.Stations[e.Station].Agent)
		var claim struct {
			For string `json:"for"`
		}
		switch {
		case json.Unmarshal([]byte(e.Evidence), &claim) == nil && claim.For != "":
			add(claim.For)
		case e.ActorKind == ledger.KindAgent:
			add(e.Actor)
		}
	}
	return families
}
