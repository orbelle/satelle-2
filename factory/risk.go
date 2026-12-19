package factory

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/ledger"
)

const (
	OpRiskAssessed = "risk.assessed"

	ActionProceed  = "proceed"
	ActionReturn   = "return"
	ActionAndon    = "andon"
	ActionRejected = "rejected"

	WorkflowFailure = "workflow"
	CauseAssessment = "assessment"
)

type RiskFactor struct {
	Name   string `json:"name"`
	Level  string `json:"level"`
	Reason string `json:"reason"`
}

type RiskVerdict struct {
	Level   string       `json:"level"`
	Reason  string       `json:"reason,omitempty"`
	Factors []RiskFactor `json:"factors,omitempty"`
	Defect  string       `json:"defect,omitempty"`
	Rank    int          `json:"rank,omitempty"`
	Highest string       `json:"highest,omitempty"`
}

type Assessment struct {
	Moment        string       `json:"moment"`
	Gate          string       `json:"gate,omitempty"`
	Workflow      string       `json:"workflow,omitempty"`
	Station       string       `json:"station,omitempty"`
	Level         string       `json:"level"`
	Reason        string       `json:"reason,omitempty"`
	Factors       []RiskFactor `json:"factors,omitempty"`
	Findings      []string     `json:"findings,omitempty"`
	Defect        string       `json:"defect,omitempty"`
	Failure       string       `json:"failure,omitempty"`
	Judge         string       `json:"judge"`
	Family        string       `json:"family"`
	Session       string       `json:"session,omitempty"`
	Prompt        string       `json:"prompt,omitempty"`
	Context       string       `json:"context,omitempty"`
	Output        string       `json:"output,omitempty"`
	Policy        string       `json:"policy"`
	Base          string       `json:"base,omitempty"`
	Revision      string       `json:"revision,omitempty"`
	InboxRevision int          `json:"inbox_revision,omitempty"`
	Digest        string       `json:"sha256,omitempty"`
	Mode          kernel.Mode  `json:"mode,omitempty"`
	Action        string       `json:"action,omitempty"`
	Selection     string       `json:"selection,omitempty"`
	Sequence      uint64       `json:"-"`
}

type ItemRisk struct {
	Moment    string `json:",omitempty"`
	Level     string `json:",omitempty"`
	Selection string `json:",omitempty"`
	Workflow  string `json:",omitempty"`
	Digest    string `json:",omitempty"`
	Revision  int    `json:",omitempty"`
	Action    string `json:",omitempty"`
}

type Assessing struct {
	Workflow string
	Gate     string
	Revision int
	Digest   string
}

func (s *State) Assessments(id string) []Assessment {
	var out []Assessment
	for _, e := range s.ItemEvents(id) {
		if e.Operation != OpRiskAssessed {
			continue
		}
		var a Assessment
		if json.Unmarshal([]byte(e.Evidence), &a) == nil {
			a.Sequence = e.Sequence
			out = append(out, a)
		}
	}
	return out
}

func AssessmentLines(as []Assessment) []string {
	var out []string
	for _, a := range as {
		head := fmt.Sprintf("risk at %s: %s, action %s (judge %s, family %s, policy %.12s", a.Moment, a.Level, orNone(a.Action), a.Judge, a.Family, a.Policy)
		if a.Base != "" {
			head += fmt.Sprintf(", base %.12s", a.Base)
		}
		if a.Revision != "" {
			head += fmt.Sprintf(", revision %.12s", a.Revision)
		}
		head += ")"
		if a.Reason != "" {
			head += ": " + a.Reason
		}
		out = append(out, head)
		if a.Defect != "" {
			out = append(out, fmt.Sprintf("  %s failure: %s", a.Failure, a.Defect))
		}
		for _, f := range a.Factors {
			out = append(out, fmt.Sprintf("  factor %s %s: %s", f.Name, f.Level, f.Reason))
		}
		for _, f := range a.Findings {
			out = append(out, "  finding: "+f)
		}
	}
	return out
}

func orNone(s string) string {
	if s == "" {
		return "none"
	}
	return s
}

func (p *AppliedPolicy) assessGate(workflow string) (string, kernel.Gate, bool) {
	if p == nil {
		return "", kernel.Gate{}, false
	}
	flow := p.Workflows[workflow]
	for _, name := range flow.Stations[flow.Start].Gates {
		if g := p.Gates[name]; g.Kind == kernel.AssessKind {
			return name, g, true
		}
	}
	return "", kernel.Gate{}, false
}

func (it *Item) assessedNow(workflow string) bool {
	a := it.Assessed
	return a != nil && a.Moment == kernel.MomentRaise && a.Workflow == workflow && a.Digest == it.SourceDigest && a.Revision == it.InboxRevision()
}

func (it *Item) returnedUnrevised(workflow string) bool {
	r := it.Returned
	return it.assessedNow(workflow) && it.Assessed.Action == ActionReturn && r != nil && r.Mode == string(kernel.Enforce) &&
		r.Workflow == workflow && r.Revision == it.InboxRevision() && r.Digest == it.SourceDigest
}

func (s *State) awaitAssessment(it *Item, workflow string) bool {
	gate, _, ok := s.Policy.assessGate(workflow)
	if !ok || it.assessedNow(workflow) {
		it.Assessing = nil
		return false
	}
	want := &Assessing{Workflow: workflow, Gate: gate, Revision: it.InboxRevision(), Digest: it.SourceDigest}
	if it.Assessing == nil || *it.Assessing != *want {
		it.Assessing, it.CheckWait = want, nil
	}
	return true
}

func (it *Item) AwaitsAssessment() bool {
	return it.InInbox() && it.Assessing != nil && it.Hold == nil
}

func (s *State) Raiser(id string) string {
	for _, e := range s.ItemEvents(id) {
		if e.Operation == "story.new" {
			if e.ActorKind == ledger.KindAgent {
				return strings.TrimPrefix(e.Actor, "agent:")
			}
			return ""
		}
	}
	return ""
}

func (f *Factory) RecordAssessment(before *State, id string, a Assessment, attempts []ReviewAttempt) error {
	err := f.update(func(s *State) error {
		it := s.Items[id]
		if it == nil || !it.AwaitsAssessment() || before.Policy == nil || s.Policy == nil ||
			s.Policy.Revision != before.Policy.Revision || s.Policy.Revision != a.Policy || !SameItem(it, before.Items[id]) {
			return errChanged
		}
		pending := *it.Assessing
		if a.Digest != pending.Digest || a.InboxRevision != pending.Revision || a.Workflow != pending.Workflow || a.Gate != pending.Gate ||
			pending.Digest != it.SourceDigest || pending.Revision != it.InboxRevision() {
			return errChanged
		}
		now := f.now()
		var judge *ReviewAttempt
		var wait *ReviewAttempt
		for i := range attempts {
			at := &attempts[i]
			if at.Agent == "" || at.Family == "" || at.Session == "" || !blobName.MatchString(at.Output) {
				return errors.New("incomplete assessment evidence")
			}
			sel := map[string]any{"gate": a.Gate, "task": "assess", "agent": at.Agent, "family": at.Family, "session": at.Session,
				"rule": "first legal roster entry, each followed in place by its backups"}
			if at.Fallback {
				sel["fallback"], sel["instead_of"] = true, at.InsteadOf
			}
			s.record("satelle", "agent.selected", id, "", mustJSON(sel))
			if at.Result == "wait" {
				attempt := *at
				s.recordUnavailable(Unavailable{Agent: at.Agent, Cause: availability(at.Cause), Reset: at.Reset, Output: at.Output,
					Exit: at.Exit, Role: "judge", Session: at.Session, Gate: a.Gate, Attempt: &attempt}, at.Unavailable, now, id, "")
				wait = at
				continue
			}
			judge = at
			s.recovered(at.Agent, "judge", at.Session, now, id, "")
		}
		if a.Level == "" || judge == nil {
			w := &CheckWait{Gate: a.Gate, Cause: "quota", Policy: a.Policy, Base: a.Base}
			if wait != nil {
				w.Cause, w.Reset = wait.Cause, wait.Reset
			}
			if c := it.CheckWait; c != nil && c.Gate == w.Gate && c.Policy == w.Policy {
				w.Since = c.Since
			}
			if w.Since.IsZero() {
				w.Since = now
			}
			if len(attempts) == 0 && sameWait(it.CheckWait, w) {
				return errUnchanged
			}
			it.CheckWait = w
			return nil
		}
		flow := s.Policy.Workflows[pending.Workflow]
		st := flow.Stations[flow.Start]
		level, declared := flow.Level(a.Level)
		a.Action = ActionProceed
		if declared && level.AtRaise == kernel.AtRaiseReturn {
			a.Action = ActionReturn
		}
		a.Selection = level.Selection
		a.Mode = kernel.EffectiveMode(kernel.Mode(s.Policy.Mode), flow.Mode, st.Mode, s.Policy.Gates[a.Gate].Mode)
		a.Judge, a.Family, a.Session = judge.Agent, judge.Family, judge.Session
		if a.Defect != "" {
			a.Failure = WorkflowFailure
		}
		e := s.event(judge.Agent, ledger.KindAgent, OpRiskAssessed, id, "", mustJSON(a))
		e.Session = judge.Session
		s.append(e)
		it.Assessing, it.CheckWait = nil, nil
		it.Assessed = &ItemRisk{Moment: kernel.MomentRaise, Level: a.Level, Selection: a.Selection, Workflow: pending.Workflow,
			Digest: it.SourceDigest, Revision: it.InboxRevision(), Action: a.Action}
		if a.Action == ActionReturn {
			s.returnInbox("satelle", it, pending.Workflow, assessmentFindings(a, it.SourceDigest))
			return nil
		}
		it.Returned = nil
		s.place("satelle", it, pending.Workflow)
		return nil
	})
	if errors.Is(err, errUnchanged) {
		return nil
	}
	return err
}

func assessmentFindings(a Assessment, sum string) []InboxFinding {
	mode := string(a.Mode)
	head := fmt.Sprintf("risk %s at raise", a.Level)
	if a.Reason != "" {
		head += ": " + a.Reason
	}
	out := []InboxFinding{{Gate: a.Gate, Text: head, Digest: sum, Mode: mode}}
	if a.Defect != "" {
		out = append(out, InboxFinding{Gate: a.Gate, Text: "workflow failure: " + a.Defect, Digest: sum, Mode: mode})
	}
	for _, f := range a.Factors {
		out = append(out, InboxFinding{Gate: a.Gate, Text: fmt.Sprintf("factor %s %s: %s", f.Name, f.Level, f.Reason), Digest: sum, Mode: mode})
	}
	for _, f := range a.Findings {
		out = append(out, InboxFinding{Gate: a.Gate, Text: f, Digest: sum, Mode: mode})
	}
	return out
}

func AssessedOutput(it *Item) ([]byte, bool) {
	if it == nil || it.Assessed == nil {
		return []byte("no risk assessment is recorded"), false
	}
	return fmt.Appendf(nil, "risk %s at %s", it.Assessed.Level, it.Assessed.Moment), true
}

func approvalRisk(results []CheckResult) (*ReviewAttempt, *CheckResult) {
	var vote *ReviewAttempt
	var gate *CheckResult
	for i := range results {
		r := &results[i]
		if r.Kind != "approval" {
			continue
		}
		for j := range r.Reviews {
			a := &r.Reviews[j]
			if a.Risk == nil || a.Result != "pass" && a.Result != "reject" {
				continue
			}
			if vote == nil || a.Risk.Rank > vote.Risk.Rank || a.Risk.Rank == vote.Risk.Rank && a.Risk.Defect != "" && vote.Risk.Defect == "" {
				vote, gate = a, r
			}
		}
	}
	return vote, gate
}

func (s *State) approvalRecorded(id string, a Assessment) bool {
	for _, prior := range s.Assessments(id) {
		if prior.Moment == kernel.MomentApproval && prior.Gate == a.Gate && prior.Station == a.Station &&
			prior.Revision == a.Revision && prior.Policy == a.Policy && prior.Session == a.Session {
			return true
		}
	}
	return false
}

func (s *State) recordApprovalRisk(it *Item, flow kernel.Flow, results []CheckResult, refused bool, forced string, rec *ApprovalRecord) string {
	vote, r := approvalRisk(results)
	if forced != "" && rec != nil {
		r, vote = approvalVote(results)
		risk := RiskVerdict{Level: forced, Defect: "process failure: " + failureText(rec.ProcessFailures)}
		if v, _ := approvalRisk(results); v != nil && v.Risk != nil {
			risk.Reason, risk.Factors = v.Risk.Reason, v.Risk.Factors
		}
		copied := *vote
		copied.Risk = &risk
		vote = &copied
	}
	if vote == nil {
		return ""
	}
	level, declared := flow.Level(vote.Risk.Level)
	action := ActionProceed
	switch {
	case refused || r.Result != "pass":
		action = ActionRejected
	case declared && level.AtApproval == kernel.AtApprovalAndon:
		action = ActionAndon
	}
	it.Assessed = &ItemRisk{Moment: kernel.MomentApproval, Level: vote.Risk.Level, Selection: level.Selection, Workflow: it.Workflow, Action: action}
	a := Assessment{Moment: kernel.MomentApproval, Gate: r.Gate, Workflow: it.Workflow, Station: it.Station, Level: vote.Risk.Level,
		Reason: vote.Risk.Reason, Factors: vote.Risk.Factors, Defect: vote.Risk.Defect, Judge: vote.Agent, Family: vote.Family,
		Session: vote.Session, Prompt: vote.Prompt, Context: vote.Context, Output: vote.Output, Policy: r.Policy, Base: r.Base,
		Revision: r.Revision, Mode: r.Mode, Action: action, Selection: level.Selection}
	if s.approvalRecorded(it.ID, a) {
		return action
	}
	if a.Defect != "" {
		a.Failure = WorkflowFailure
	}
	if forced != "" {
		a.Failure = ResumeProcess
	}
	for _, f := range r.Findings {
		a.Findings = append(a.Findings, f.Text)
	}
	e := s.event(vote.Agent, ledger.KindAgent, OpRiskAssessed, it.ID, it.Station, mustJSON(a))
	e.Session = vote.Session
	s.append(e)
	return action
}

func (s *State) openRiskAndon(it *Item, flow kernel.Flow, revision, policy, approver string, rec *ApprovalRecord) error {
	level, _ := flow.Level(it.Assessed.Level)
	pol, ok := s.Policy.Requests.Policies[level.Request]
	if !ok || pol.Mode != "approval" {
		return fmt.Errorf("risk level %s names request policy %q, which is not a declared policy of mode approval", it.Assessed.Level, level.Request)
	}
	id, err := s.newID(s.Prefix(RequestKind))
	if err != nil {
		return err
	}
	question := fmt.Sprintf("Approve %s at revision %.12s, assessed %s at approval by %s?", it.ID, revision, it.Assessed.Level, approver)
	why := fmt.Sprintf("workflow %s declares at_approval = \"andon\" for risk level %s", it.Workflow, it.Assessed.Level)
	if rec != nil && len(rec.ProcessFailures) > 0 {
		question = fmt.Sprintf("Approve %s at revision %.12s after a process failure (%s), rated %s by %s?", it.ID, revision,
			failureText(rec.ProcessFailures), it.Assessed.Level, approver)
		why = fmt.Sprintf("process failure: %s; the highest declared level %s applies, whose at_approval is andon", failureText(rec.ProcessFailures), it.Assessed.Level)
	}
	s.Items[id] = &Item{ID: id, Kind: RequestKind, Fields: map[string]string{"title": question}, Andon: &Andon{
		Policy: level.Request, Mode: pol.Mode, Role: pol.Role, Kind: "approval", Question: question, Why: why,
		Item: it.ID, Asker: "satelle", Status: "forwarded", Verdict: "forward", Screener: "unscreened", Unscreened: true,
		Revision: revision, Station: it.Station, Risk: it.Assessed.Level,
	}}
	s.record("satelle", "request.new", id, "", mustJSON(map[string]any{
		"policy": level.Request, "mode": pol.Mode, "kind": "approval", "question": question, "why_unsettled": why,
		"item": it.ID, "asker": "satelle", "revision": revision, "station": it.Station, "risk": it.Assessed.Level, "approver": approver,
	}))
	s.record("satelle", "request.screened", id, "", mustJSON(map[string]any{"verdict": "forward", "screener": "unscreened", "unscreened": true, "family": ""}))
	s.touch(it.ID)
	it.Revision, it.ApprovedBy = revision, approver
	it.CheckWait = &CheckWait{Gate: "andon", Cause: id, Revision: revision, Policy: policy}
	return nil
}

func (s *State) answerRiskAndon(actor string, req *Item, answer string) error {
	a := req.Andon
	it := s.Items[a.Item]
	if a.Cause == FailureUntraceable {
		if it != nil && approvedAnswer(answer) {
			s.recordEpoch(actor, OpTrainStep, it.ID, it.Station, it.Epoch, mustJSON(map[string]any{
				"step": StepUntraceable, "main": a.Revision, "accepted": true, "request": req.ID, "answer": answer}))
			return nil
		}
		if it == nil || !active(it) || it.Hold != nil || approvedAnswer(answer) {
			return nil
		}
		return s.trainHold(it, ResumeProcess, TrainStep{Why: fmt.Sprintf("%s answered %s: %s", actor, req.ID, answer)})
	}
	if it == nil || !active(it) || it.Station != a.Station || it.Revision != a.Revision || it.Hold != nil {
		return nil
	}
	flow := s.Policy.Workflows[it.Workflow]
	if approvedAnswer(answer) {
		return s.advance(it, flow, a.Revision, s.Policy.Revision)
	}
	st := flow.Stations[it.Station]
	round := it.Rejections[it.Station] + 1
	if it.Rejections == nil {
		it.Rejections = map[string]int{}
	}
	it.Rejections[it.Station] = round
	finding := Finding{ID: "andon", Text: fmt.Sprintf("%s answered %s: %s", actor, req.ID, answer)}
	failed := []map[string]any{{"gate": "andon", "obligation": "andon", "kind": "approval", "request": req.ID,
		"revision": a.Revision, "findings": []Finding{finding}, "mode": kernel.Enforce}}
	return s.settleFailure(it, flow, st, true, round, a.Revision, s.Policy.Revision, failed)
}
