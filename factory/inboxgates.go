package factory

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/orbelle/satelle/v2/kernel"
)

const (
	OpInboxReturn = "story.return"
	OpWouldHold   = "would_hold"
	InboxRounds   = "inbox-rounds"
)

const (
	InboxSubmitted = "submitted"
	InboxReturned  = "returned"
	InboxHeld      = "held"
	InboxAssessing = "assessing"
)

type InboxReturn struct {
	Revision          int
	Digest            string
	Workflow, Station string
	Mode              string
	Round, Rounds     int
	Findings          []InboxFinding
}

type InboxFinding struct {
	Gate      string `json:"gate"`
	Text      string `json:"text"`
	Criterion int    `json:"criterion,omitempty"`
	Digest    string `json:"sha256"`
	Mode      string `json:"mode"`
}

func (it *Item) HeldInInbox() bool {
	return it.InInbox() && it.Hold != nil && it.Hold.Obligation == InboxRounds
}

func (it *Item) InboxState() string {
	switch {
	case !it.InInbox():
		return ""
	case it.Unconfirmed != nil:
		return InboxUnconfirmed
	case it.ParkedInInbox():
		return Parked
	case it.HeldInInbox():
		return InboxHeld
	case it.Assessing != nil:
		return InboxAssessing
	case it.Returned != nil:
		return InboxReturned
	}
	return InboxSubmitted
}

func FieldsOnlyStart(flow kernel.Flow, at string) bool {
	st := flow.Stations[at]
	return at == flow.Start && !st.Performed() && !st.Worktree && st.Action == "" && st.Wait == "" && len(st.Outputs) == 0 && len(st.Gates) > 0
}

var quotedCriterion = regexp.MustCompile(`"AC([0-9]+)"`)

func (s *State) startFindings(it *Item, flow kernel.Flow) ([]InboxFinding, bool) {
	if s.Policy == nil || s.Policy.Gates == nil || !FieldsOnlyStart(flow, flow.Start) {
		return nil, false
	}
	st := flow.Stations[flow.Start]
	if st.Command != "" || st.Next == "" {
		return nil, false
	}
	probe := *it
	probe.Criteria = Criteria(s.Policy.Shapes[it.Kind], it.Fields)
	values := probe.FieldValues()
	var out []InboxFinding
	for _, name := range st.Gates {
		g := s.Policy.Gates[name]
		if g.Kind == kernel.AssessKind {
			continue
		}
		if g.Builtin != "fields" || g.Kind != "check" {
			return nil, false
		}
		checks := append([]kernel.Check(nil), g.Fields...)
		if g.Shape {
			sh, ok := s.Policy.Shapes[it.Kind]
			if !ok {
				return nil, false
			}
			checks = append(checks, sh.Checks(values)...)
		}
		mode := string(kernel.EffectiveMode(kernel.Mode(s.Policy.Mode), flow.Mode, st.Mode, g.Mode))
		for _, ch := range checks {
			err := kernel.CheckFields([]kernel.Check{ch}, values)
			if err == nil {
				continue
			}
			f := InboxFinding{Gate: name, Text: checkMessage(err), Digest: it.SourceDigest, Mode: mode}
			if kernel.IsCriterionID(ch.Field) {
				f.Criterion, _ = strconv.Atoi(strings.TrimPrefix(ch.Field, "AC"))
			}
			out = append(out, f)
		}
	}
	return out, true
}

func checkMessage(err error) string {
	text := err.Error()
	var ds kernel.Diagnostics
	if errors.As(err, &ds) && len(ds) > 0 {
		var parts []string
		for _, d := range ds {
			parts = append(parts, d.Message)
		}
		text = strings.Join(parts, "; ")
	}
	return quotedCriterion.ReplaceAllString(text, "criterion $1")
}

func (s *State) submitInbox(actor string, it *Item, workflow string) bool {
	if it.Unconfirmed != nil {
		return false
	}
	flow := s.Policy.Workflows[workflow]
	findings, gated := s.startFindings(it, flow)
	if !gated || len(findings) == 0 {
		if it.returnedUnrevised(workflow) || s.awaitAssessment(it, workflow) {
			return false
		}
		it.Returned = nil
		s.place(actor, it, workflow)
		return true
	}
	return s.returnInbox(actor, it, workflow, findings)
}

func (s *State) placeAssessed(actor string, it *Item, workflow string) bool {
	if s.awaitAssessment(it, workflow) {
		return false
	}
	s.place(actor, it, workflow)
	return true
}

func (s *State) returnInbox(actor string, it *Item, workflow string, findings []InboxFinding) bool {
	flow := s.Policy.Workflows[workflow]
	st := flow.Stations[flow.Start]
	round := 1
	if it.Returned != nil {
		round = it.Returned.Round + 1
	}
	enforced := false
	for _, f := range findings {
		if f.Mode == string(kernel.Enforce) {
			enforced = true
		}
	}
	mode := string(kernel.Observe)
	if enforced {
		mode = string(kernel.Enforce)
	}
	it.Returned = &InboxReturn{Revision: it.InboxRevision(), Digest: it.SourceDigest, Workflow: workflow, Station: flow.Start,
		Mode: mode, Round: round, Rounds: st.Rounds, Findings: findings}
	spent := round >= st.Rounds
	evidence := map[string]any{"workflow": workflow, "station": flow.Start, "revision": it.InboxRevision(), "sha256": it.SourceDigest,
		"round": round, "rounds": st.Rounds, "findings": findings, "policy": s.Policy.Revision}
	if !enforced {
		evidence["gate"] = findings[0].Gate
		evidence["action"], evidence["applied_mode"] = map[bool]string{true: "hold", false: "return"}[spent], kernel.Observe
		s.record("satelle", OpWouldRefuse, it.ID, "", mustJSON(evidence))
		if spent {
			s.record("satelle", OpWouldHold, it.ID, "", mustJSON(map[string]any{"cause": ResumeRounds, "round": round, "rounds": st.Rounds,
				"revision": it.InboxRevision(), "sha256": it.SourceDigest, "applied_mode": kernel.Observe}))
		}
		return s.placeAssessed(actor, it, workflow)
	}
	if it.Assessing != nil {
		it.Assessing, it.CheckWait = nil, nil
	}
	s.record("satelle", OpInboxReturn, it.ID, "", mustJSON(evidence))
	if spent {
		held := map[string]any{"cause": ResumeRounds, "round": round, "rounds": st.Rounds, "revision": it.InboxRevision(),
			"sha256": it.SourceDigest, "workflow": workflow, "station": flow.Start}
		it.Hold = &Hold{Obligation: InboxRounds, Evidence: mustJSON(held),
			Recovery: fmt.Sprintf("satelle resume %s --why REASON (role orchestrator, or a person with role operator or owner) grants one more set of rounds; or the owner cancels it", it.ID)}
		s.record("satelle", OpHold, it.ID, "", it.Hold.Evidence)
	}
	return false
}

var resumeInboxRoles = []string{"operator", "owner"}

func (s *State) resumeInbox(actor string, it *Item, why string) error {
	p, ok := s.Authority[actor]
	orchestrated := s.orchestrates(actor, "resume", it.ID, false)
	switch {
	case orchestrated == nil:
	case ok && p.Person && hasAnyRole(p.Roles, resumeInboxRoles):
	case actor == "" || !ok:
		return fmt.Errorf("%w: principal %q is not declared; resuming a story held in the inbox needs role orchestrator or a person with role operator or owner", ErrResume, actor)
	case slices.Contains(p.Roles, OrchestratorRole):
		return fmt.Errorf("%w: %w", ErrResume, orchestrated)
	case !p.Person:
		return fmt.Errorf("%w: principal %q is not a person and lacks role orchestrator; resuming a story held in the inbox needs role orchestrator or a person with role operator or owner", ErrResume, actor)
	default:
		return fmt.Errorf("%w: principal %q lacks role orchestrator, operator or owner, which resuming a story held in the inbox needs", ErrResume, actor)
	}
	ev := map[string]any{"hold": it.Hold.Obligation, "cause": ResumeRounds, "person": actor, "why": why, "evidence": it.Hold.Evidence, "inbox": true}
	if s.Policy != nil {
		ev["policy"] = s.Policy.Revision
	}
	it.Hold = nil
	if it.Returned != nil {
		ev["round"] = it.Returned.Round
		it.Returned.Round = 0
	}
	s.record(actor, OpResume, it.ID, "", mustJSON(ev))
	return nil
}

func hasAnyRole(have, want []string) bool {
	for _, r := range want {
		for _, h := range have {
			if h == r {
				return true
			}
		}
	}
	return false
}

func InboxFindingLines(ret *InboxReturn) []string {
	if ret == nil {
		return nil
	}
	var out []string
	for _, f := range ret.Findings {
		where := ""
		if f.Criterion > 0 {
			where = fmt.Sprintf("criterion %d: ", f.Criterion)
		}
		out = append(out, fmt.Sprintf("%s: %s%s (sha256 %.12s)", f.Gate, where, f.Text, f.Digest))
	}
	return out
}

func (it *Item) observedAtSubmission(round int) bool {
	r := it.Returned
	return round == 1 && r != nil && r.Mode == string(kernel.Observe) && r.Station == it.Station && r.Workflow == it.Workflow && len(it.Completed) == 0
}
