package driver

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/kernel"
)

func TestAC4ARecoveryIsNotRaisedWhileTheFactoryIsNotStopped(t *testing.T) {
	control := t.TempDir()
	s := &factory.State{Items: map[string]*factory.Item{"sto_1": {ID: "sto_1", Kind: factory.StoryKind}}}
	_, raised, err := RaiseRecovery(control, s, "sto_1", time.Now())
	if raised || !errors.Is(err, ErrNotStopped) || !strings.Contains(err.Error(), StoppedCondition()) {
		t.Fatalf("AC4: a recovery raised while the factory moves: raised %v, %v", raised, err)
	}
	if _, ok, _ := LoadRecovery(RecoveryRuntime(control), "sto_1"); ok {
		t.Fatal("AC4: a refused recovery left a request")
	}
}

func TestAC1AndAC2OnlyTheOwnerApprovesARecoveryAndOnlyTheMergeAnswersItsMergeRequest(t *testing.T) {
	control := t.TempDir()
	runtime := RecoveryRuntime(control)
	if err := saveRecovery(runtime, factory.Recovery{Story: "sto_1", Request: factory.RecoveryRequest{ID: "rcv_a"}, Merge: &factory.RecoveryRequest{ID: "rcv_b"}}); err != nil {
		t.Fatal(err)
	}
	auth := kernel.Authority{
		"bob":    {Person: true, Roles: []string{factory.OwnerRole}},
		"ann":    {Person: true, Roles: []string{"operator"}},
		"claude": {Roles: []string{factory.OwnerRole}},
	}
	now := time.Date(2026, 12, 19, 9, 0, 0, 0, time.UTC)
	refusals := []struct{ req, actor, answer, want string }{
		{"rcv_a", "ann", "approve", "the owner's act"},
		{"rcv_a", "claude", "approve", "the owner's act"},
		{"rcv_a", "bob", "yes", "answered approve"},
		{"rcv_b", "bob", "approve", "merging it answers it"},
		{"rcv_c", "bob", "approve", "no recovery request rcv_c"},
	}
	for _, c := range refusals {
		if _, err := ApproveRecovery(control, c.req, c.actor, c.answer, auth, now); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("AC1: %s %s by %s: %v, want a refusal naming %q", c.req, c.answer, c.actor, err, c.want)
		}
	}
	if _, err := ApproveRecovery(control, "rcv_a", "bob", "approve", auth, now); err != nil {
		t.Fatal(err)
	}
	rec, _, err := LoadRecovery(runtime, "sto_1")
	if err != nil || rec.Request.Approver != "bob" || rec.Request.ApprovedAt != "2026-12-19T09:00:00Z" {
		t.Fatalf("AC1: the owner's approval is not kept: %+v %v", rec.Request, err)
	}
	if _, err := ApproveRecovery(control, "rcv_a", "bob", "approve", auth, now); err == nil || !strings.Contains(err.Error(), "was approved by bob") {
		t.Fatalf("AC1: a recovery was approved twice: %v", err)
	}
}

func TestAC3TheMergeIsTheFirstCommitOnMainThatHoldsTheRecoveredRevision(t *testing.T) {
	repo := t.TempDir()
	run := func(args ...string) string {
		t.Helper()
		return gitIn(t, repo, args...)
	}
	run("init", "-q", "-b", "main")
	run("commit", "-q", "--allow-empty", "-m", "base")
	base := run("rev-parse", "HEAD")
	run("checkout", "-q", "-b", "recovery/sto_1")
	run("commit", "-q", "--allow-empty", "-m", "recovered")
	recovered := run("rev-parse", "HEAD")
	run("checkout", "-q", "main")
	if _, ok := mergedAt(repo, base, recovered, "main"); ok {
		t.Fatal("AC3: an unmerged recovery is seen as merged")
	}
	run("commit", "-q", "--allow-empty", "-m", "other work")
	run("merge", "-q", "--no-ff", "-m", "merge recovery", "recovery/sto_1")
	merge := run("rev-parse", "HEAD")
	run("commit", "-q", "--allow-empty", "-m", "later")
	if got, ok := mergedAt(repo, base, recovered, "main"); !ok || got != merge {
		t.Fatalf("AC3: the merge is %q (%v), want %s", got, ok, merge)
	}
}

func TestAC1AndAC3ARerunStationReplacesItsEarlierResultsSoAStaleRejectionNeverBlocksTheRecord(t *testing.T) {
	rev := strings.Repeat("1", 40)
	attempt := []factory.ReviewAttempt{{Agent: "gemini", Family: "google", Result: "pass"}}
	rec := factory.Recovery{Revision: rev, Sessions: []factory.RecoverySession{{Agent: "claude", Family: "anthropic"}},
		Checks: []factory.CheckResult{{Gate: "unit", Kind: "check", Result: "pass", Revision: rev}},
		Reviews: []factory.CheckResult{{Gate: "cold-review", Kind: "judge", Result: "reject", Mode: kernel.Enforce, Revision: rev,
			Reviews: []factory.ReviewAttempt{{Agent: "gemini", Family: "google", Result: "reject"}}}}}
	if rec.Passed() {
		t.Fatal("AC1: a rejected recovery passed")
	}
	dropResults(&rec, []string{"cold-review"})
	rec.Reviews = append(rec.Reviews, factory.CheckResult{Gate: "cold-review", Kind: "judge", Result: "pass", Mode: kernel.Enforce, Revision: rev, Reviews: attempt})
	if len(rec.Checks) != 1 || len(rec.Reviews) != 1 || !rec.Passed() {
		t.Fatalf("AC3: the rerun review left the stale rejection beside its pass: checks %+v reviews %+v", rec.Checks, rec.Reviews)
	}
}

func TestAC1ARecoverySessionRunsAsItsAgentUnderTheItemNeverAsTheHostPerson(t *testing.T) {
	env := RecoveryEnv("sto_1", "claude", "sto_1-recovery-1")
	for _, want := range []string{"SATELLE_RECOVERY=sto_1", "SATELLE_ITEM=sto_1", "SATELLE_AGENT=claude", "SATELLE_SESSION=sto_1-recovery-1"} {
		if !slices.Contains(env, want) {
			t.Errorf("AC1: the recovery session's environment %v lacks %s", env, want)
		}
	}
}

func TestAC1OnlyACleanCommitOfASessionThatExitedZeroAndWasNotStoppedGoesToTheGates(t *testing.T) {
	ok := factory.RecoverySession{Exit: 0, Revision: "abc"}
	failed := factory.RecoverySession{Exit: 3, Revision: "abc"}
	killed := factory.RecoverySession{Exit: -1, Revision: "abc"}
	cases := []struct {
		name    string
		s       factory.RecoverySession
		start   error
		stopped error
		clean   bool
		want    bool
	}{
		{"committed", ok, nil, nil, true, true},
		{"failed after committing", failed, nil, nil, true, false},
		{"stopped after committing", ok, nil, context.Canceled, true, false},
		{"killed after committing", killed, nil, context.Canceled, true, false},
		{"not started", ok, errors.New("no launcher"), nil, true, false},
		{"no commit", factory.RecoverySession{}, nil, nil, true, false},
		{"dirty tree", ok, nil, nil, false, false},
	}
	for _, c := range cases {
		if got := sessionCommitted(c.s, c.start, c.stopped, c.clean); got != c.want {
			t.Errorf("AC1: %s: the gates run on it: %v, want %v", c.name, got, c.want)
		}
	}
}
