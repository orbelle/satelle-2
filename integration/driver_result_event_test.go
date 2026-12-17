package integration

import (
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
)

// S20: a review rejection's failed obligation cites the gate.result event
// that recorded the rejection, whether the verdict was given on this run or
// reused from an earlier one.

type citedFailure struct {
	Gate        string `json:"gate"`
	ResultEvent uint64 `json:"result_event"`
}

// firstReturn is the result_event the first return's review obligation cites.
func firstReturn(t *testing.T, s *factory.State, id, log string) uint64 {
	t.Helper()
	type ret struct {
		Failed []citedFailure `json:"failed"`
	}
	returns := evidenceOf[ret](t, s, factory.OpReturn, id)
	if len(returns) == 0 || len(returns[0].Failed) != 1 || returns[0].Failed[0].Gate != "review" {
		t.Fatalf("returns: %+v\n%s", returns, log)
	}
	return returns[0].Failed[0].ResultEvent
}

// rejection is the one review=reject gate.result of id, with its sequence.
func rejection(t *testing.T, s *factory.State, id string) (factory.Event, factory.CheckResult) {
	t.Helper()
	var found []factory.Event
	var results []factory.CheckResult
	for _, e := range s.Events {
		if e.Subject != id || e.Operation != factory.OpGateResult {
			continue
		}
		var r factory.CheckResult
		if err := json.Unmarshal([]byte(e.Evidence), &r); err != nil {
			t.Fatal(err)
		}
		if r.Gate == "review" && r.Result == "reject" {
			found, results = append(found, e), append(results, r)
		}
	}
	if len(found) != 1 {
		t.Fatalf("review rejections recorded: %d", len(found))
	}
	return found[0], results[0]
}

// AC3: the cited sequence resolves in the ledger to a gate.result for the
// same gate, the same presentation and the same reviewer session as the
// rejection (the session the fake reviewer was launched with).
func assertCitesRejection(t *testing.T, x *driverFixture, s *factory.State, id string, cited uint64) {
	t.Helper()
	want, rejected := rejection(t, s, id)
	if cited == 0 || cited > uint64(len(s.Events)) {
		t.Fatalf("result_event %d is not in the ledger (%d events)", cited, len(s.Events))
	}
	e := s.Events[cited-1]
	if e.Sequence != cited || e.Operation != factory.OpGateResult || e.Subject != id {
		t.Fatalf("result_event %d resolves to %s %s", cited, e.Operation, e.Subject)
	}
	var got factory.CheckResult
	if err := json.Unmarshal([]byte(e.Evidence), &got); err != nil {
		t.Fatal(err)
	}
	if got.Gate != "review" || got.Result != "reject" || got.Presented != rejected.Presented || got.Presented == 0 {
		t.Fatalf("result_event %d: gate %s result %s presented %d; rejection presented %d",
			cited, got.Gate, got.Result, got.Presented, rejected.Presented)
	}
	calls := reviewCalls(x, id) // agent session pairs, in launch order
	if len(calls) < 2 {
		t.Fatalf("reviewer launches: %v", calls)
	}
	session := calls[1] // the first launch rejected
	if e.Session != session || want.Session != session || len(got.Reviews) != 1 || got.Reviews[0].Session != session {
		t.Fatalf("result_event %d session %q (reviews %+v); rejecting session %q", cited, e.Session, got.Reviews, session)
	}
	if cited != want.Sequence {
		t.Fatalf("result_event %d, rejection recorded at %d", cited, want.Sequence)
	}
}

// AC1, AC3: a review that rejects on a fresh run cites the gate.result
// recorded for it in the same transaction.
func TestAFreshRejectionCitesItsOwnResultEvent(t *testing.T) {
	t.Parallel()
	x := driverRepo(t, false)
	x.setReviewers(t, 1) // the fake reviewer answers by launch order: one gate at a time
	id := x.story(t, "rejected fresh", "")
	writeFile(t, filepath.Join(x.agentDir, "review-"+id), "reject-once")
	s, log := x.until(t, 12, func(s *factory.State) bool {
		return len(evidenceOf[struct{}](t, s, factory.OpReturn, id)) > 0
	}, "--tick", "100ms")
	cited := firstReturn(t, s, id, log)
	assertCitesRejection(t, x, s, id, cited)
	// Same transaction: the rejection follows the presentation it judged,
	// with no other run of the station between them.
	if _, r := rejection(t, s, id); r.Round != 1 {
		t.Fatalf("round %d", r.Round)
	}
}

// AC2, AC3: a rejection recorded while the sibling approval waited is
// reused once the approval passes; the return cites the original
// rejection's gate.result, not the ledger head (the approval's).
func TestAReusedRejectionCitesTheOriginalVerdict(t *testing.T) {
	t.Parallel()
	x := driverRepo(t, false)
	x.setReviewers(t, 1) // the fake reviewer answers by launch order: one gate at a time
	id := x.story(t, "rejected then reused", "")
	writeFile(t, filepath.Join(x.agentDir, "review-"+id), "reject-wait-once")
	s, log := x.until(t, 12, func(s *factory.State) bool {
		return len(evidenceOf[struct{}](t, s, factory.OpReturn, id)) > 0
	}, "--tick", "100ms")
	verdicts := map[string]int{}
	approved := uint64(0)
	for _, e := range s.Events {
		if e.Subject != id || e.Operation != factory.OpGateResult || e.Station != "approval" {
			continue
		}
		var r factory.CheckResult
		if err := json.Unmarshal([]byte(e.Evidence), &r); err != nil {
			t.Fatal(err)
		}
		verdicts[r.Gate+"="+r.Result]++
		if r.Gate == "approve" && r.Result == "pass" {
			approved = e.Sequence
		}
	}
	// The rejection was reused: one review verdict, given before the wait.
	if verdicts["review=reject"] != 1 || verdicts["approve=wait"] != 1 || verdicts["approve=pass"] != 1 {
		t.Fatalf("verdicts: %v\n%s", verdicts, log)
	}
	cited := firstReturn(t, s, id, log)
	if cited == approved {
		t.Fatalf("result_event %d is the approval's verdict, not the rejection", cited)
	}
	assertCitesRejection(t, x, s, id, cited)
	if want, _ := rejection(t, s, id); want.Sequence >= approved {
		t.Fatalf("the rejection %d was not recorded before the approval passed (%d)", want.Sequence, approved)
	}
}
