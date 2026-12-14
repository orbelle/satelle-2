package factory

import (
	"errors"
	"testing"
)

func TestRetestWithdrawsPriorVerdictBeforeRunnerStarts(t *testing.T) {
	for _, op := range []string{"integrate", "validate"} {
		t.Run(op, func(t *testing.T) {
			f, runner, candidate := deliveryTestReady(t)
			called := false
			runner.run = func(RunInput) (RunResult, error) {
				called = true
				if _, err := f.Do("publisher", Command{Op: "release", ID: candidate.ID}); err == nil {
					t.Fatal("published previous verdict during retest")
				}
				return RunResult{}, errors.New("unavailable")
			}
			actor, c := "tester", Command{Op: op, ID: candidate.ID}
			if op == "validate" {
				actor, c.ID, c.Revision = "evaluator", "original", candidate.ID
			}
			if _, err := f.Do(actor, c); err == nil || !called {
				t.Fatalf("expected unsuccessful rerun, got %v", err)
			}
			if _, err := f.Do("publisher", Command{Op: "release", ID: candidate.ID}); err == nil {
				t.Fatal("old verdict survived failure")
			}
		})
	}
}

func TestReworkAndDeliveryAuthority(t *testing.T) {
	f, _, candidate := deliveryTestReady(t)
	if _, err := f.Do("publisher", Command{Op: "dispatch", ID: "original"}); !errors.Is(err, ErrIdle) {
		t.Fatal("unattended release without opt-in")
	}
	deliveryTestDo(t, f, "publisher", Command{Op: "release", ID: candidate.ID})
	deliveryTestDo(t, f, "evaluator", Command{Op: "close", ID: "original"})
	c := Command{Op: "rework", ID: "story", Revision: candidate.Revisions["story"], Evidence: "observed a regression"}
	if _, err := f.Do("worker", c); err == nil {
		t.Fatal("worker withdrew someone else's approval")
	}
	deliveryTestDo(t, f, "evaluator", c)
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	if s.Items["story"].Station != "code" || s.Goals["original"].Closed || s.Candidates[candidate.ID].Integration != nil {
		t.Fatalf("stale report after rework: %+v", s.Goals["original"])
	}
}
