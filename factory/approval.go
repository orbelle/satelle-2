package factory

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/orbelle/satelle/v2/kernel"
)

const (
	OpApprovalRecorded = "approval.recorded"

	FailureMissing     = "missing"
	FailureStale       = "stale"
	FailureFailed      = "failed"
	FailureSkipped     = "skipped-station"
	FailureGarbled     = "garbled-rating"
	FailureUntraceable = "untraceable-change"

	ResumeProcess = "process"
)

type CriterionEvidence struct {
	ID       string `json:"id"`
	Evidence string `json:"evidence"`
}

type FollowedGate struct {
	Station    string      `json:"station"`
	Gate       string      `json:"gate"`
	Kind       string      `json:"kind,omitempty"`
	Result     string      `json:"result"`
	Mode       kernel.Mode `json:"mode,omitempty"`
	Revision   string      `json:"revision"`
	Policy     string      `json:"policy"`
	GateDigest string      `json:"gate_digest,omitempty"`
	Event      uint64      `json:"event,omitempty"`
}

type ProcessFailure struct {
	Cause   string   `json:"cause"`
	Station string   `json:"station,omitempty"`
	Gate    string   `json:"gate,omitempty"`
	Commits []string `json:"commits,omitempty"`
	Detail  string   `json:"detail,omitempty"`
}

func (p ProcessFailure) String() string {
	var b strings.Builder
	b.WriteString(p.Cause)
	if p.Station != "" {
		b.WriteString(" at " + p.Station)
	}
	if p.Gate != "" {
		b.WriteString(" gate " + p.Gate)
	}
	if len(p.Commits) > 0 {
		b.WriteString(" commits " + strings.Join(p.Commits, ", "))
	}
	if p.Detail != "" {
		b.WriteString(": " + p.Detail)
	}
	return b.String()
}

type ApprovalRecord struct {
	Gate             string              `json:"gate"`
	Workflow         string              `json:"workflow"`
	Station          string              `json:"station"`
	Revision         string              `json:"revision"`
	Base             string              `json:"base"`
	Policy           string              `json:"policy"`
	Approver         string              `json:"approver"`
	Family           string              `json:"family"`
	Session          string              `json:"session,omitempty"`
	Criteria         []CriterionEvidence `json:"criteria,omitempty"`
	Level            string              `json:"level,omitempty"`
	Action           string              `json:"action,omitempty"`
	WorkflowFollowed []FollowedGate      `json:"workflow_followed"`
	ProcessFailures  []ProcessFailure    `json:"process_failures,omitempty"`
	Refused          string              `json:"refused,omitempty"`
	Sequence         uint64              `json:"-"`
}

func (s *State) Approvals(id string) []ApprovalRecord {
	var out []ApprovalRecord
	for _, e := range s.ItemEvents(id) {
		if e.Operation != OpApprovalRecorded || e.Subject != id {
			continue
		}
		var a ApprovalRecord
		if json.Unmarshal([]byte(e.Evidence), &a) == nil {
			a.Sequence = e.Sequence
			out = append(out, a)
		}
	}
	return out
}

func (s *State) LastApproval(id string) (ApprovalRecord, bool) {
	all := s.Approvals(id)
	if len(all) == 0 {
		return ApprovalRecord{}, false
	}
	return all[len(all)-1], true
}

func ApprovalLines(as []ApprovalRecord) []string {
	var out []string
	for _, a := range as {
		head := fmt.Sprintf("approval %s at %s: revision %.12s, level %s, action %s, approver %s (family %s), policy %.12s",
			a.Gate, a.Station, a.Revision, orNone(a.Level), orNone(a.Action), a.Approver, a.Family, a.Policy)
		if a.Refused != "" {
			head += ", refused: " + a.Refused
		}
		out = append(out, head)
		for _, c := range a.Criteria {
			out = append(out, fmt.Sprintf("  %s %s", c.ID, c.Evidence))
		}
		for _, g := range a.WorkflowFollowed {
			out = append(out, fmt.Sprintf("  followed %s/%s %s (%s, revision %.12s, policy %.12s, digest %s)",
				g.Station, g.Gate, g.Result, cmpOr(string(g.Mode), "-"), g.Revision, g.Policy, cmpOr(g.GateDigest, "-")))
		}
		for _, f := range a.ProcessFailures {
			out = append(out, "  process failure: "+f.String())
		}
	}
	return out
}

func approvalVote(results []CheckResult) (*CheckResult, *ReviewAttempt) {
	for i := range results {
		r := &results[i]
		if r.Kind != "approval" || r.Result != "pass" {
			continue
		}
		for j := range r.Reviews {
			if Approves(r.Round, r.Reviews[j]) {
				return r, &r.Reviews[j]
			}
		}
	}
	return nil, nil
}

func (s *State) workflowFollowed(it *Item, flow kernel.Flow, results []CheckResult, approval CheckResult) ([]FollowedGate, []ProcessFailure) {
	route := Route(flow)
	at := slices.Index(route, it.Station)
	if at < 0 {
		return nil, []ProcessFailure{{Cause: FailureSkipped, Station: it.Station, Detail: "the station is not on the workflow's route"}}
	}
	start := -1
	for i := at - 1; i >= 0; i-- {
		if flow.Stations[route[i]].Worktree {
			start = i
			break
		}
	}
	var followed []FollowedGate
	var failures []ProcessFailure
	if start >= 0 {
		followed, failures = s.followedPath(it, flow, route[start:at], approval)
	}
	for _, r := range results {
		followed = append(followed, FollowedGate{Station: it.Station, Gate: r.Gate, Kind: r.Kind, Result: r.Result, Mode: r.Mode,
			Revision: r.Revision, Policy: r.Policy, GateDigest: r.GateDigest})
	}
	return followed, failures
}

type presentEvidence struct {
	Revision  string `json:"revision"`
	Policy    string `json:"policy"`
	Rebase    bool   `json:"rebase"`
	Reconcile bool   `json:"reconcile"`
	Previous  string `json:"previous"`
}

func (s *State) followedPath(it *Item, flow kernel.Flow, path []string, approval CheckResult) ([]FollowedGate, []ProcessFailure) {
	events := s.ItemEvents(it.ID)
	worktree := path[0]
	anchor := -1
	for i := len(events) - 1; i >= 0; i-- {
		e := events[i]
		if e.Subject != it.ID || e.Operation != OpPresent || e.Station != worktree {
			continue
		}
		var p presentEvidence
		if json.Unmarshal([]byte(e.Evidence), &p) == nil && !p.Rebase && !p.Reconcile {
			anchor = i
			break
		}
	}
	var failures []ProcessFailure
	if anchor < 0 {
		failures = append(failures, ProcessFailure{Cause: FailureSkipped, Station: worktree, Detail: "no presentation at the worktree station"})
	}
	policies := map[string]bool{s.Policy.Revision: true}
	for i := len(events) - 1; i > anchor; i-- {
		var p presentEvidence
		var back struct{ Cause, Policy, Previous string }
		switch e := events[i]; e.Operation {
		case OpPresent:
			if json.Unmarshal([]byte(e.Evidence), &p) == nil && p.Reconcile && policies[p.Policy] {
				policies[p.Previous] = true
			}
		case OpReturn:
			if json.Unmarshal([]byte(e.Evidence), &back) == nil && back.Cause == CausePolicy && policies[back.Policy] {
				policies[back.Previous] = true
			}
		}
	}
	revision := approval.Revision
	expected := map[string]string{}
	for i := len(path) - 1; i >= 0; i-- {
		expected[path[i]] = revision
		for j := len(events) - 1; j > anchor; j-- {
			e := events[j]
			if e.Operation != OpRebase || e.Station != path[i] {
				continue
			}
			var rb struct{ From, Revision string }
			if json.Unmarshal([]byte(e.Evidence), &rb) == nil && rb.Revision == revision {
				revision = rb.From
			}
		}
	}
	var followed []FollowedGate
	for _, station := range path {
		st := flow.Stations[station]
		latest := map[string]Event{}
		fresh := false
		for i, e := range events {
			if e.Operation != OpGateResult || e.Station != station || !slices.Contains(st.Gates, gateOf(e)) {
				continue
			}
			latest[gateOf(e)] = e
			if i > anchor {
				fresh = true
			}
		}
		if len(st.Gates) == 0 {
			if st.Action == "rebase" && !s.rebasedAfter(events, anchor, station) {
				failures = append(failures, ProcessFailure{Cause: FailureSkipped, Station: station, Detail: "no update of the story branch recorded"})
			}
			continue
		}
		if anchor >= 0 && !fresh {
			failures = append(failures, ProcessFailure{Cause: FailureSkipped, Station: station,
				Detail: "no gate result after the presentation: the item was moved past it, not by its gates"})
			continue
		}
		for _, gate := range st.Gates {
			e, ok := latest[gate]
			if !ok {
				failures = append(failures, ProcessFailure{Cause: FailureMissing, Station: station, Gate: gate, Detail: "no result is recorded"})
				continue
			}
			var r CheckResult
			_ = json.Unmarshal([]byte(e.Evidence), &r)
			followed = append(followed, FollowedGate{Station: station, Gate: gate, Kind: r.Kind, Result: r.Result, Mode: r.Mode,
				Revision: r.Revision, Policy: r.Policy, GateDigest: r.GateDigest, Event: e.Sequence})
			want := approval.Digests[station+"/"+gate]
			switch {
			case r.Revision != expected[station]:
				failures = append(failures, ProcessFailure{Cause: FailureStale, Station: station, Gate: gate,
					Detail: fmt.Sprintf("recorded for revision %.12s, not %.12s", r.Revision, expected[station])})
			case !policies[r.Policy]:
				failures = append(failures, ProcessFailure{Cause: FailureStale, Station: station, Gate: gate,
					Detail: fmt.Sprintf("recorded under policy %.12s, not the applied %.12s", r.Policy, s.Policy.Revision)})
			case want != "" && r.GateDigest != want:
				failures = append(failures, ProcessFailure{Cause: FailureStale, Station: station, Gate: gate,
					Detail: fmt.Sprintf("recorded for gate digest %s, not %s", r.GateDigest, want)})
			case r.Result == "reject" && r.Mode == kernel.Enforce:
				failures = append(failures, ProcessFailure{Cause: FailureFailed, Station: station, Gate: gate, Detail: "an enforce-mode reject stands"})
			case r.Result != "pass" && r.Result != "reject":
				failures = append(failures, ProcessFailure{Cause: FailureMissing, Station: station, Gate: gate, Detail: "the last result is " + r.Result})
			}
		}
	}
	return followed, failures
}

func (s *State) rebasedAfter(events []Event, anchor int, station string) bool {
	for i := len(events) - 1; i > anchor; i-- {
		if events[i].Operation == OpRebase && events[i].Station == station {
			return true
		}
	}
	return false
}

func gateOf(e Event) string {
	var r struct {
		Gate string `json:"gate"`
	}
	_ = json.Unmarshal([]byte(e.Evidence), &r)
	return r.Gate
}

func highestLevel(flow kernel.Flow, results []CheckResult) string {
	for _, r := range results {
		for _, a := range r.Reviews {
			if a.Risk != nil && a.Risk.Highest != "" {
				if _, ok := flow.Level(a.Risk.Highest); ok {
					return a.Risk.Highest
				}
			}
		}
	}
	names := slices.Sorted(maps.Keys(flow.Risk.Levels))
	for _, n := range names {
		if flow.Risk.Levels[n].AtApproval == kernel.AtApprovalAndon {
			return n
		}
	}
	if len(names) == 0 {
		return ""
	}
	return names[len(names)-1]
}

func (s *State) approvalFailures(it *Item, flow kernel.Flow, results []CheckResult) (*ApprovalRecord, bool) {
	r, vote := approvalVote(results)
	if r == nil {
		return nil, false
	}
	rec := &ApprovalRecord{Gate: r.Gate, Workflow: it.Workflow, Station: it.Station, Revision: r.Revision, Base: r.Base, Policy: r.Policy,
		Approver: vote.Agent, Family: vote.Family, Session: vote.Session, Criteria: vote.Evidence}
	rec.WorkflowFollowed, rec.ProcessFailures = s.workflowFollowed(it, flow, results, *r)
	if rv, _ := approvalRisk(results); rv != nil && rv.Risk.Defect != "" {
		rec.ProcessFailures = append(rec.ProcessFailures, ProcessFailure{Cause: FailureGarbled, Gate: r.Gate, Detail: rv.Risk.Defect})
	}
	return rec, len(rec.ProcessFailures) > 0
}

func failureText(fs []ProcessFailure) string {
	parts := make([]string, len(fs))
	for i, f := range fs {
		parts[i] = f.String()
	}
	return strings.Join(parts, "; ")
}

func (s *State) recordApproval(it *Item, rec *ApprovalRecord) {
	s.record("satelle", OpApprovalRecorded, it.ID, it.Station, mustJSON(rec))
	rec.Sequence = s.Sequence
}

func (s *State) refuseApproval(it *Item, st kernel.Station, rec *ApprovalRecord) {
	rec.Refused = "process failure with no [risk.levels] declared: " + failureText(rec.ProcessFailures)
	s.recordApproval(it, rec)
	it.Revision, it.ApprovedBy, it.CheckWait = "", "", nil
	if it.Git != nil {
		it.Git.Presented = nil
	}
	evidence := mustJSON(map[string]any{"cause": ResumeProcess, "revision": rec.Revision, "policy": rec.Policy,
		"gate": rec.Gate, "process_failures": rec.ProcessFailures, "approval_event": rec.Sequence})
	it.Hold = &Hold{Station: it.Station, Obligation: rec.Gate, Evidence: evidence, Role: st.Role}
	it.Hold.Recovery = resumeRecovery(it.ID, ResumeProcess)
	s.record("satelle", OpHold, it.ID, it.Station, evidence)
}

func (s *State) storyFlowOf(candidate *Item) kernel.Flow {
	if candidate.Train != nil {
		for _, id := range candidate.Train.Stories {
			if story := s.Items[id]; story != nil {
				if flow, ok := s.Policy.Workflow(story.Workflow); ok {
					return flow
				}
			}
		}
	}
	flow, _ := s.Policy.Workflow(candidate.Workflow)
	if len(flow.Risk.Levels) == 0 {
		if def, ok := s.Policy.Workflow(s.Policy.Members[candidate.Member]); ok {
			return def
		}
	}
	return flow
}

func (s *State) trainUntraceable(it *Item, st kernel.Station, step TrainStep, record func(map[string]any)) error {
	if st.Action != "merge" {
		return fmt.Errorf("station %s does not merge", it.Station)
	}
	if len(step.Commits) == 0 || step.Base == "" {
		return errors.New("an untraceable change names main and its commits")
	}
	failure := ProcessFailure{Cause: FailureUntraceable, Station: it.Station, Commits: step.Commits,
		Detail: fmt.Sprintf("main %.12s holds commits no recorded landing produced (last traceable %.12s)", step.Base, step.Revision)}
	evidence := map[string]any{"main": step.Base, "baseline": step.Revision, "commits": step.Commits, "process_failure": failure}
	asked := s.askedUntraceable(it.Member, step.Base)
	flow := s.storyFlowOf(it)
	if level := highestLevel(flow, nil); level != "" {
		l, _ := flow.Level(level)
		evidence["level"] = level
		if l.AtApproval != kernel.AtApprovalAndon {
			evidence["action"], evidence["accepted"] = ActionProceed, true
			record(evidence)
			s.recordLanding(it.Member, step.Base, false)
			return nil
		}
		if !asked {
			pol, ok := s.Policy.Requests.Policies[l.Request]
			if !ok || pol.Mode != "approval" {
				return fmt.Errorf("risk level %s names request policy %q, which is not a declared policy of mode approval", level, l.Request)
			}
			id, err := s.newID(s.Prefix(RequestKind))
			if err != nil {
				return err
			}
			evidence["action"], evidence["request"] = ActionAndon, id
			record(evidence)
			why := fmt.Sprintf("process failure: %s; the highest declared level %s applies, whose at_approval is andon", failure.String(), level)
			s.askUntraceable(id, it, step, l.Request, pol.Mode, pol.Role, level, "answering approved accepts them", why)
			it.CheckWait = &CheckWait{Gate: "andon", Cause: id, Revision: step.Base, Policy: s.Policy.Revision}
			return nil
		}
		if req := s.openUntraceableRequest(it.Member, step.Base); req != nil {
			evidence["action"], evidence["request"] = ActionAndon, req.ID
			record(evidence)
			a := *req.Andon
			a.Item = it.ID
			req.Andon = &a
			s.touch(req.ID)
			it.CheckWait = &CheckWait{Gate: "andon", Cause: req.ID, Revision: step.Base, Policy: s.Policy.Revision}
			return nil
		}
		evidence["action"] = OpHold
		record(evidence)
		step.Why = fmt.Sprintf("process failure: %s; the highest declared level %s applies, whose at_approval is andon, and the request for main %s was answered without approval; only an approved request of policy %s or a recorded landing reaching main accepts it", failure.String(), level, short(step.Base), l.Request)
		return s.trainHold(it, ResumeProcess, step)
	}
	accept := "satelle unpark " + it.ID
	id := ""
	if !asked {
		var err error
		if id, err = s.newID(s.Prefix(RequestKind)); err != nil {
			return err
		}
		evidence["request"] = id
	}
	evidence["action"] = OpHold
	record(evidence)
	step.Why = "process failure: " + failure.String() + "; " + accept + " accepts main " + short(step.Base)
	if id != "" {
		s.askUntraceable(id, it, step, "", "approval", OwnerRole, "", accept+" accepts them", step.Why)
		step.Why += "; request " + id + " asks the owner"
	}
	it.Train.Untraceable = step.Base
	return s.trainHold(it, ResumeProcess, step)
}

func (s *State) openUntraceableRequest(member, main string) *Item {
	var open *Item
	for _, req := range s.Items {
		a := req.Andon
		if req.Kind != RequestKind || a == nil || req.Done || a.Status == "answered" || a.Cause != FailureUntraceable || a.Revision != main {
			continue
		}
		if c := s.Items[a.Item]; c == nil || c.Member != member {
			continue
		}
		if open == nil || req.ID < open.ID {
			open = req
		}
	}
	return open
}

func (s *State) askUntraceable(id string, it *Item, step TrainStep, policy, mode, role, level, act, why string) {
	question := fmt.Sprintf("Accept main %.12s of member %s, which holds %d commit(s) no recorded landing produced (%s), before %s lands? %s.",
		step.Base, it.Member, len(step.Commits), strings.Join(step.Commits, ", "), it.ID, act)
	s.Items[id] = &Item{ID: id, Kind: RequestKind, Fields: map[string]string{"title": question}, Andon: &Andon{
		Policy: policy, Mode: mode, Role: role, Kind: "approval", Question: question, Why: why,
		Item: it.ID, Asker: "satelle", Status: "forwarded", Verdict: "forward", Screener: "unscreened", Unscreened: true,
		Revision: step.Base, Station: it.Station, Risk: level, Cause: FailureUntraceable,
	}}
	s.record("satelle", "request.new", id, "", mustJSON(map[string]any{
		"policy": policy, "mode": mode, "kind": "approval", "question": question, "why_unsettled": why,
		"item": it.ID, "asker": "satelle", "revision": step.Base, "station": it.Station, "risk": level, "cause": FailureUntraceable,
		"member": it.Member, "commits": step.Commits,
	}))
	s.record("satelle", "request.screened", id, "", mustJSON(map[string]any{"verdict": "forward", "screener": "unscreened", "unscreened": true, "family": ""}))
	s.markAskedUntraceable(it.Member, step.Base)
	s.touch(it.ID)
}

const OpPullRequest = "pr.recorded"

type PullRequest struct {
	Action    string `json:"action"`
	Revision  string `json:"revision"`
	Branch    string `json:"branch,omitempty"`
	Candidate string `json:"candidate,omitempty"`
	Landed    string `json:"landed,omitempty"`
	Approval  uint64 `json:"approval,omitempty"`
	Body      string `json:"body,omitempty"`
	Output    string `json:"output,omitempty"`
	Exit      int    `json:"exit"`
}

func (f *Factory) RecordPullRequest(id string, pr PullRequest) error {
	for _, b := range []string{pr.Body, pr.Output} {
		if b != "" && !blobName.MatchString(b) {
			return fmt.Errorf("evidence %q is not a blob digest", b)
		}
	}
	return f.update(func(s *State) error {
		it := s.Items[id]
		if it == nil || it.Kind != StoryKind {
			return fmt.Errorf("no story %s", id)
		}
		s.record("satelle", OpPullRequest, id, it.Station, mustJSON(pr))
		return nil
	})
}

func (s *State) PullRequests(id string) []PullRequest {
	var out []PullRequest
	for _, e := range s.ItemEvents(id) {
		var pr PullRequest
		if e.Operation == OpPullRequest && e.Subject == id && json.Unmarshal([]byte(e.Evidence), &pr) == nil {
			out = append(out, pr)
		}
	}
	return out
}

func (s *State) PullRequestsDue() []string {
	var out []string
	for _, r := range s.IndexByOperation(OpApprovalRecorded) {
		if !slices.Contains(out, r.Item) {
			if _, due := s.PullRequestDue(r.Item); due {
				out = append(out, r.Item)
			}
		}
	}
	slices.Sort(out)
	return out
}

func (s *State) PullRequestDue(id string) (ApprovalRecord, bool) {
	it := s.Items[id]
	if it == nil || it.Kind != StoryKind || it.Cancelled || it.Station == "" || it.Git == nil || it.Git.Branch == "" {
		return ApprovalRecord{}, false
	}
	rec, ok := s.LastApproval(id)
	if !ok || rec.Refused != "" || it.Station == rec.Station || it.Revision != rec.Revision {
		return ApprovalRecord{}, false
	}
	for _, e := range s.ItemEvents(id) {
		if e.Sequence <= rec.Sequence || e.Subject != id {
			continue
		}
		var landed struct{ Candidate string }
		switch {
		case e.Operation == OpPullRequest:
			return ApprovalRecord{}, false
		case e.Operation == OpAdvance && json.Unmarshal([]byte(e.Evidence), &landed) == nil && landed.Candidate != "":
			return ApprovalRecord{}, false
		}
	}
	return rec, true
}

func ApprovalBody(it *Item, rec ApprovalRecord) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# %s: %s\n\n", it.ID, it.Fields["title"])
	fmt.Fprintf(&b, "This pull request is a record. The approval is the %s gate's ledger record (event %d): approved by %s (family %s) on revision %s under policy %s. No forge review is requested or read.\n\n",
		rec.Gate, rec.Sequence, rec.Approver, rec.Family, rec.Revision, rec.Policy)
	fmt.Fprintf(&b, "Level: %s, action %s\n\n", orNone(rec.Level), orNone(rec.Action))
	if body := it.Fields["body"]; body != "" {
		fmt.Fprintf(&b, "## Story\n\n%s\n\n", strings.TrimSpace(body))
	}
	b.WriteString("## Acceptance criteria and evidence\n\n")
	for _, c := range rec.Criteria {
		text := ""
		for _, crit := range it.Criteria {
			if crit.ID == c.ID {
				text = crit.Text
			}
		}
		fmt.Fprintf(&b, "- %s: %s\n  Evidence: %s\n", c.ID, text, c.Evidence)
	}
	b.WriteString("\n## workflow_followed\n\n")
	for _, g := range rec.WorkflowFollowed {
		fmt.Fprintf(&b, "- %s/%s %s on %s, policy %s, digest %s\n", g.Station, g.Gate, g.Result, g.Revision, g.Policy, cmpOr(g.GateDigest, "-"))
	}
	if len(rec.ProcessFailures) > 0 {
		b.WriteString("\n## Process failures\n\n")
		for _, f := range rec.ProcessFailures {
			fmt.Fprintf(&b, "- %s\n", f.String())
		}
	}
	return b.String()
}
