package factory_test

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/kernel"
)

const kaizenRev = "c3c3c3c3c3c3c3c3c3c3c3c3c3c3c3c3c3c3c3c3"

func kaizenLedger(t *testing.T, k *kernel.KaizenSettings, fl *kernel.FlowSettings) *factory.Factory {
	t.Helper()
	f, err := factory.InitOwned(testutil.TempDir(t), "app", factory.Owner{Name: "bob", OSUser: "bob"})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.AddPrincipal("bob", "coder", kernel.Principal{Roles: []string{factory.IntakeRole, factory.OperatorRole}}); err != nil {
		t.Fatal(err)
	}
	flow := kernel.Flow{Name: "delivery", Kind: "story", Prefix: "sto", Version: 1, Start: "unit", Stations: map[string]kernel.Station{
		"unit": {Gates: []string{"unit"}, Next: "done"}, "done": {Terminal: true}}}
	if _, err := f.ApplyPolicy("bob", "", func(kernel.Authority, string) (kernel.Process, string, error) {
		p := kernel.Process{Workflows: map[string]kernel.Flow{"delivery": flow}}
		p.Members = map[string]kernel.Member{"self": {}}
		p.Gates = map[string]kernel.Gate{"unit": {Kind: "check", Builtin: "fields", Fields: []kernel.Check{{Field: "title", Op: "present"}}}}
		p.Kaizen, p.Flow = k, fl
		return p, kaizenRev, nil
	}); err != nil {
		t.Fatal(err)
	}
	return f
}

func kaizenOn(repeat int) *kernel.KaizenSettings {
	return &kernel.KaizenSettings{Skill: "kaizen-review", Roster: "kaizen", Repeat: &repeat, Workflow: "delivery"}
}

func finish(t *testing.T, f *factory.Factory, id string, findings ...string) {
	t.Helper()
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	out, err := f.PutBlob([]byte("unit output"))
	if err != nil {
		t.Fatal(err)
	}
	r := factory.CheckResult{Kind: "check", Gate: "unit", Result: "pass", Policy: kaizenRev, Output: out, GateDigest: factory.BlobDigest([]byte("unit"))}
	for _, id := range findings {
		r.Result = "reject"
		r.Findings = append(r.Findings, factory.Finding{ID: id, Text: "fails"})
	}
	if err := f.RecordChecks(s, id, []factory.CheckResult{r}); err != nil {
		t.Fatal(err)
	}
	if s, _ := f.Snapshot(); !s.Items[id].Done {
		t.Fatalf("%s is not done: %+v", id, s.Items[id])
	}
}

func snap(t *testing.T, f *factory.Factory) *factory.State {
	t.Helper()
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func eventsOf(s *factory.State, op string) []factory.Event {
	var out []factory.Event
	for _, e := range s.Events {
		if e.Operation == op {
			out = append(out, e)
		}
	}
	return out
}

func proposalFor(t *testing.T, f *factory.Factory, id string) factory.ImprovementReply {
	t.Helper()
	rec, err := snap(t, f).ImprovementRecord(id)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range rec.Costs {
		if c.Source == "" {
			evidence := c.Events
			c.Signature, c.Events = "", nil
			return factory.ImprovementReply{Change: true, Proposal: &factory.ImprovementProposal{
				Title: "Stop unit-broken at the source", Change: "Check the broken file before presenting.", Cost: c, Evidence: evidence}}
		}
	}
	t.Fatalf("%s shows no gate cost: %+v", id, rec.Costs)
	return factory.ImprovementReply{}
}

func TestAC1ADoneStoryIsDueOneReviewOfItsOwnRecord(t *testing.T) {
	f := kaizenLedger(t, kaizenOn(2), nil)
	id := raise(t, f, "coder", flowStory(t, "stories/a.md", "a", ""))
	other := raise(t, f, "coder", flowStory(t, "stories/b.md", "b", ""))
	finish(t, f, id, "unit-broken")
	s := snap(t, f)
	due := eventsOf(s, factory.OpImprovementDue)
	if len(due) != 1 || due[0].Subject != id || !strings.Contains(due[0].Evidence, `"skill":"kaizen-review"`) {
		t.Fatalf("AC1: improvement.due %+v", due)
	}
	if got := s.ImprovementsDue(); !slices.Equal(got, []string{id}) {
		t.Fatalf("AC1: due %v", got)
	}
	rec, err := s.ImprovementRecord(id)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range rec.Events {
		if e.Seq == 0 || !slices.ContainsFunc(s.ItemEvents(id), func(x factory.Event) bool { return x.Sequence == e.Seq }) {
			t.Fatalf("AC1: the record holds an event that is not the story's own: %+v", e)
		}
	}
	data, _ := json.Marshal(rec)
	if strings.Contains(string(data), other) {
		t.Fatalf("AC1: the record names another story %s", other)
	}
	want, _ := factory.Cost{Workflow: "delivery", Station: "unit", Gate: "unit", Findings: []string{"unit-broken"}}.Sign()
	if len(rec.Costs) == 0 || rec.Costs[0].Signature != want || len(rec.Costs[0].Events) == 0 {
		t.Fatalf("AC1: costs %+v, want signature %s", rec.Costs, want)
	}
	if len(rec.Stations) == 0 || rec.Stations[0].Station != "unit" || rec.Stations[0].Visits != 1 {
		t.Fatalf("AC1: time per station %+v", rec.Stations)
	}
	out, err := f.RecordImprovement(id, factory.ImprovementReport{Agent: "gemini", Family: "google", Reply: factory.ImprovementReply{}})
	if err != nil || out.Outcome != factory.ImprovementNone {
		t.Fatalf("AC1: nothing to change: %+v %v", out, err)
	}
	s = snap(t, f)
	findings := eventsOf(s, factory.OpImprovementFinding)
	if len(findings) != 1 || findings[0].Subject != id || !strings.Contains(findings[0].Evidence, `"outcome":"none"`) || len(s.ImprovementsDue()) != 0 {
		t.Fatalf("AC1: improvement.finding %+v, due %v", findings, s.ImprovementsDue())
	}
	if _, err := f.RecordImprovement(id, factory.ImprovementReport{}); err == nil {
		t.Fatal("AC1: a second finding was recorded for one done story")
	}
}

func TestAC1AProposalNamesItsSignatureAndEvidence(t *testing.T) {
	f := kaizenLedger(t, kaizenOn(2), nil)
	id := raise(t, f, "coder", flowStory(t, "stories/a.md", "a", ""))
	finish(t, f, id, "unit-broken")
	reply := proposalFor(t, f, id)
	out, err := f.RecordImprovement(id, factory.ImprovementReport{Agent: "gemini", Reply: reply})
	if err != nil {
		t.Fatal(err)
	}
	finding := eventsOf(snap(t, f), factory.OpImprovementFinding)
	var ev struct {
		Outcome  string                      `json:"outcome"`
		Proposal factory.ImprovementProposal `json:"proposal"`
	}
	if len(finding) != 1 || json.Unmarshal([]byte(finding[0].Evidence), &ev) != nil || ev.Outcome != "proposal" ||
		ev.Proposal.Cost.Signature != out.Signature || len(ev.Proposal.Evidence) == 0 {
		t.Fatalf("AC1: finding %+v (%+v)", finding, out)
	}
	bad := factory.ImprovementReply{Change: true, Proposal: &factory.ImprovementProposal{Title: "t", Change: "c",
		Cost: reply.Proposal.Cost, Evidence: []uint64{1}}}
	id2 := raise(t, f, "coder", flowStory(t, "stories/b.md", "b", ""))
	finish(t, f, id2)
	out, err = f.RecordImprovement(id2, factory.ImprovementReport{Agent: "gemini", Reply: bad})
	if err != nil || out.Outcome != factory.ImprovementFailed || !strings.Contains(out.Reason, "not an event of") {
		t.Fatalf("AC1: evidence from outside the record was accepted: %+v %v", out, err)
	}
}

func TestAC1ParsesOnlyTheFindingContract(t *testing.T) {
	for raw, ok := range map[string]bool{
		`{"change": false}`: true,
		"thinking...\n{\"change\": true, \"proposal\": {\"title\": \"t\", \"change\": \"c\", \"signature\": {\"workflow\": \"w\", \"station\": \"s\", \"source\": \"wait\", \"cause\": \"queue\"}, \"evidence\": [3]}}\n": true,
		`APPROVED`:                          false,
		`{"change": true}`:                  false,
		`{"change": false, "proposal": {}}`: false,
		`{"change": false, "extra": 1}`:     false,
	} {
		if _, err := factory.ParseImprovementReply([]byte(raw)); (err == nil) != ok {
			t.Errorf("AC1: %q parsed %v, want %v", raw, err == nil, ok)
		}
	}
}

func TestAC2AFailedWaitingOrRunningReviewLeavesTheStoryDoneAndNothingWaiting(t *testing.T) {
	f := kaizenLedger(t, kaizenOn(2), nil)
	id := raise(t, f, "coder", flowStory(t, "stories/a.md", "a", ""))
	finish(t, f, id)
	next := raise(t, f, "coder", flowStory(t, "stories/b.md", "b", ""))
	s := snap(t, f)
	if it := s.Items[id]; !it.Done || it.Station != "done" || it.Hold != nil || it.CheckWait != nil {
		t.Fatalf("AC2: a story with its review running is not plainly done: %+v", it)
	}
	if it := s.Items[next]; it.Station != "unit" || it.Hold != nil || it.CheckWait != nil {
		t.Fatalf("AC2: a later story waits on the review: %+v", it)
	}
	finish(t, f, next)
	for range 2 {
		if _, err := f.RecordImprovementWait(id, "quota", "gemini: SATELLE-WAIT quota"); err != nil {
			t.Fatal(err)
		}
	}
	if err := f.RecordImprovementFailure(id, factory.ImprovementFailure{Agent: "gemini", Cause: "reply", Reason: "the reply holds no JSON object"}); err != nil {
		t.Fatal(err)
	}
	s = snap(t, f)
	if w := eventsOf(s, factory.OpImprovementWait); len(w) != 1 || w[0].Subject != id {
		t.Fatalf("AC2: the wait was not recorded once on the story: %+v", w)
	}
	if fl := eventsOf(s, factory.OpImprovementFailed); len(fl) != 1 || fl[0].Subject != id || !strings.Contains(fl[0].Evidence, "no JSON object") {
		t.Fatalf("AC2: the failure was not recorded on the story: %+v", fl)
	}
	if it := s.Items[id]; !it.Done || it.Hold != nil || slices.Contains(s.ImprovementsDue(), id) {
		t.Fatalf("AC2: after the failure %+v, due %v", it, s.ImprovementsDue())
	}
}

func TestAC3TheFilterRaisesDropsOrMergesBySignature(t *testing.T) {
	f := kaizenLedger(t, kaizenOn(2), nil)
	a := raise(t, f, "coder", flowStory(t, "stories/a.md", "a", ""))
	finish(t, f, a, "unit-broken")
	out, err := f.RecordImprovement(a, factory.ImprovementReport{Agent: "gemini", Reply: proposalFor(t, f, a)})
	if err != nil || out.Outcome != factory.ImprovementDropped || out.Count != 1 {
		t.Fatalf("AC3: one done story showing the signature: %+v %v", out, err)
	}
	dropped := eventsOf(snap(t, f), factory.OpImprovementDropped)
	if len(dropped) != 1 || !strings.Contains(dropped[0].Evidence, `"count":1`) || !strings.Contains(dropped[0].Evidence, `"repeat":2`) {
		t.Fatalf("AC3: improvement.dropped %+v", dropped)
	}
	b := raise(t, f, "coder", flowStory(t, "stories/b.md", "b", ""))
	finish(t, f, b, "unit-broken")
	out, err = f.RecordImprovement(b, factory.ImprovementReport{Agent: "gemini", Reply: proposalFor(t, f, b)})
	if err != nil || out.Outcome != factory.ImprovementRaised || out.Count != 2 || out.Story == "" {
		t.Fatalf("AC3: two done stories showing the signature: %+v %v", out, err)
	}
	s := snap(t, f)
	raised := s.Items[out.Story]
	if raised == nil || raised.Fields["origin"] != factory.OriginImprovement || strings.TrimSpace(raised.Fields["signature"]) != out.Signature ||
		raised.Category != "process" || !slices.Contains(raised.Tags, "kaizen") || raised.Station != "" || !raised.AwaitsConfirmation() {
		t.Fatalf("AC3: the raised proposal %+v", raised)
	}
	c := raise(t, f, "coder", flowStory(t, "stories/c.md", "c", ""))
	finish(t, f, c, "unit-broken")
	before := len(snap(t, f).Items)
	out, err = f.RecordImprovement(c, factory.ImprovementReport{Agent: "gemini", Reply: proposalFor(t, f, c)})
	if err != nil || out.Outcome != factory.ImprovementMerged || out.Story != raised.ID {
		t.Fatalf("AC3: a proposal matching an open one: %+v %v", out, err)
	}
	s = snap(t, f)
	merged := eventsOf(s, factory.OpImprovementMerged)
	if len(s.Items) != before || len(merged) != 1 || merged[0].Subject != raised.ID || !strings.Contains(merged[0].Evidence, `"from":"`+c+`"`) ||
		!strings.Contains(merged[0].Evidence, `"evidence":[`) {
		t.Fatalf("AC3: merge %+v, items %d -> %d", merged, before, len(s.Items))
	}
}

func TestAC5AtTheOpenLimitAProposalIsDeferredAndAnAgentsImprovementStoryWaitsForAPerson(t *testing.T) {
	f := kaizenLedger(t, kaizenOn(1), &kernel.FlowSettings{OpenLimit: limitOf(1)})
	raise(t, f, "bob", flowStory(t, "stories/open.md", "open", ""))
	done := raise(t, f, "bob", flowStory(t, "stories/done.md", "done", ""))
	finish(t, f, done, "unit-broken")
	before := len(snap(t, f).Items)
	out, err := f.RecordImprovement(done, factory.ImprovementReport{Agent: "gemini", Reply: proposalFor(t, f, done)})
	if err != nil || out.Outcome != factory.ImprovementDeferred {
		t.Fatalf("AC5: a passing proposal at the limit: %+v %v", out, err)
	}
	s := snap(t, f)
	deferred := eventsOf(s, factory.OpImprovementDeferred)
	if len(s.Items) != before || len(deferred) != 1 || !strings.Contains(deferred[0].Evidence, `"limit":1`) {
		t.Fatalf("AC5: deferral %+v, items %d -> %d", deferred, before, len(s.Items))
	}
	st := flowStory(t, "stories/kaizen.md", "an improvement", "")
	st.Origin = factory.OriginImprovement
	id := raise(t, f, "coder", st)
	it := snap(t, f).Items[id]
	if !it.AwaitsConfirmation() || !strings.Contains(it.Unconfirmed.OverLimit, "limit 1") || !strings.Contains(it.Unconfirmed.OverLimit, "open_limit") {
		t.Fatalf("AC5: the agent's improvement story %+v (unconfirmed %+v)", it, it.Unconfirmed)
	}
	plain, err := f.NewStory("coder", flowStory(t, "stories/plain.md", "plain", ""))
	if err != nil || !plain.Item.Unconfirmed.RaisedOverLimit() {
		t.Fatalf("AC5: an agent's plain story at the limit: %v", err)
	}
	p := snap(t, f).Period(time.Time{}, time.Now().Add(time.Hour))
	if p.Raised == 0 || p.Done == 0 {
		t.Fatalf("AC5: the rates are not shown: %+v", p)
	}
}

func TestAC6APersonRaisesAtTheLimitAsWithNoLimit(t *testing.T) {
	f := kaizenLedger(t, kaizenOn(1), &kernel.FlowSettings{OpenLimit: limitOf(1)})
	raise(t, f, "bob", flowStory(t, "stories/open.md", "open", ""))
	st := flowStory(t, "stories/kaizen.md", "an improvement", "")
	st.Origin = factory.OriginImprovement
	plain := raise(t, f, "bob", flowStory(t, "stories/plain.md", "plain", ""))
	id := raise(t, f, "bob", st)
	if _, err := f.ConfirmStory("bob", id); err != nil {
		t.Fatal(err)
	}
	s := snap(t, f)
	for _, x := range []string{plain, id} {
		if it := s.Items[x]; it.Station != "unit" || it.Hold != nil {
			t.Fatalf("AC6: a person's story at the limit %+v", it)
		}
	}
	if len(eventsOf(s, factory.OpFlowDeferred)) != 0 {
		t.Fatal("AC6: a person's story was deferred")
	}
}

func TestAC8WithNoReviewAndNoLimitsNothingRunsDefersOrIsStale(t *testing.T) {
	f := kaizenLedger(t, nil, nil)
	for _, name := range []string{"a", "b", "c"} {
		id := raise(t, f, "coder", flowStory(t, "stories/"+name+".md", name, ""))
		finish(t, f, id, "unit-broken")
	}
	st := flowStory(t, "stories/kaizen.md", "an improvement", "")
	st.Origin = factory.OriginImprovement
	id := raise(t, f, "coder", st)
	s := snap(t, f)
	for _, op := range []string{factory.OpImprovementDue, factory.OpFlowDeferred, factory.OpImprovementDeferred} {
		if n := len(eventsOf(s, op)); n != 0 {
			t.Fatalf("AC8: %d %s events with no review and no limits", n, op)
		}
	}
	if it := s.Items[id]; it.Hold != nil || it.Station != "" || !it.AwaitsConfirmation() {
		t.Fatalf("AC8: an improvement raised by an agent is not unconfirmed: %+v", it)
	}
	if _, err := f.ConfirmStory("bob", id); err != nil {
		t.Fatal(err)
	}
	s = snap(t, f)
	if it := s.Items[id]; it.Hold != nil || it.Station != "unit" || len(s.ImprovementsDue()) != 0 || s.Stale(time.Now().Add(365*24*time.Hour)) != nil {
		t.Fatalf("AC8: %+v, due %v", it, s.ImprovementsDue())
	}
	if s.Policy.Kaizen != nil || s.Policy.FlowWindow != "" || s.Policy.StaleAge != "" || s.Policy.OpenLimit != 0 {
		t.Fatalf("AC8: the applied policy holds a default: %+v", s.Policy)
	}
}
