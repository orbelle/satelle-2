package factory

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/kernel"
)

func recoveries(s *State, agent string) []Recovered {
	var out []Recovered
	for _, e := range s.Events {
		var r Recovered
		if e.Operation == OpRecovered && json.Unmarshal([]byte(e.Evidence), &r) == nil && r.Agent == agent {
			out = append(out, r)
		}
	}
	return out
}

// AC2: an agent without a probe whose cooling passed is recovering, and
// its next real launch is the test: the session binding records
// agent.recovered (by launch), after which it is recovering no more. A
// host-scoped cooling is recovering only on its host.
func TestANextRealLaunchIsTheTestWithoutAProbe(t *testing.T) {
	x := driverFixture(t, "fix", 1)
	id := x.ids[0]
	u := x.unavailableLapse(id, kernel.CauseExpired, "", kernel.Unavailability{})
	if r := x.state().Recovering(hostname(), x.clock); len(r) != 0 {
		t.Fatalf("recovering while still cooling: %+v", r)
	}
	x.clock = x.clock.Add(31 * time.Minute)
	s := x.state()
	if r := s.Recovering(hostname(), x.clock); r["claude"].Until != u.Until {
		t.Fatalf("not recovering once the cooling passed: %+v", r)
	}
	if r := s.Recovering("another-host", x.clock); len(r) != 0 {
		t.Fatalf("a host-scoped cooling recovers on another host: %+v", r)
	}
	it, err := x.f.Claim("claude", Claim{Item: id})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := x.f.Bind(id, it.Lease.Epoch, "sess-test"); err != nil {
		t.Fatal(err)
	}
	s = x.state()
	rs := recoveries(s, "claude")
	if len(rs) != 1 || rs[0].By != RecoveredByLaunch || rs[0].Session != "sess-test" || rs[0].Role != "performer" ||
		rs[0].Cause != kernel.CauseExpired || rs[0].Until != u.Until || rs[0].Host != hostname() {
		t.Fatalf("recovered: %+v", rs)
	}
	if r := s.Recovering(hostname(), x.clock); len(r) != 0 {
		t.Fatalf("still recovering after its launch: %+v", r)
	}
	// Binding again from the same session records nothing more.
	if _, err := x.f.Bind(id, it.Lease.Epoch, "sess-test"); err != nil || len(recoveries(x.state(), "claude")) != 1 {
		t.Fatalf("rebind: %v, %d recoveries", err, len(recoveries(x.state(), "claude")))
	}
	// A bind of an agent that is not recovering records none.
	if n := len(recoveries(x.state(), "dev")); n != 0 {
		t.Fatalf("recoveries of an agent that never cooled: %d", n)
	}
}

// AC1: agent.recovered by a probe ends the doubling, and is recorded only
// while the agent is recovering; a probe's unavailable record cools the
// agent again, doubled, and is refused once the agent is not recovering.
func TestAProbesOutcomeIsRecordedOnlyWhileRecovering(t *testing.T) {
	x := driverFixture(t, "fix", 1)
	id := x.ids[0]
	if wrote, err := x.f.RecordRecovered(id, "fix", Recovered{Agent: "claude"}); err != nil || wrote {
		t.Fatalf("recovered an agent that never cooled: %v %v", wrote, err)
	}
	first := x.unavailableLapse(id, kernel.CauseQuota, "", kernel.Unavailability{})
	if wrote, err := x.f.RecordRecovered(id, "fix", Recovered{Agent: "claude"}); err != nil || wrote {
		t.Fatalf("recovered while cooling: %v %v", wrote, err)
	}
	if _, wrote, err := x.f.RecordProbeUnavailable(id, "fix", Unavailable{Agent: "claude", Cause: kernel.CauseQuota}, kernel.Unavailability{}); err != nil || wrote {
		t.Fatalf("probe recorded while cooling: %v %v", wrote, err)
	}
	until, _ := time.Parse(time.RFC3339, first.Until)
	x.clock = until.Add(time.Second)
	u, wrote, err := x.f.RecordProbeUnavailable(id, "fix", Unavailable{Agent: "claude", Cause: kernel.CauseQuota, Output: BlobDigest([]byte("x"))}, kernel.Unavailability{})
	if err != nil || !wrote || u.Role != ProbeRole || u.Consecutive != 2 || u.Cooldown != "1h0m0s" {
		t.Fatalf("probe unavailable: %+v %v %v", u, wrote, err)
	}
	until, _ = time.Parse(time.RFC3339, u.Until)
	x.clock = until.Add(time.Second)
	if wrote, err := x.f.RecordRecovered(id, "fix", Recovered{Agent: "claude", Exit: 0, Probe: []string{"agy", "-p", "Answer ok."}}); err != nil || !wrote {
		t.Fatalf("recovered: %v %v", wrote, err)
	}
	if wrote, _ := x.f.RecordRecovered(id, "fix", Recovered{Agent: "claude"}); wrote {
		t.Fatal("recovered twice")
	}
	rs := recoveries(x.state(), "claude")
	if len(rs) != 1 || rs[0].By != RecoveredByProbe || rs[0].Until != u.Until {
		t.Fatalf("recovered: %+v", rs)
	}
	// The doubling is reset: the next unavailable launch cools 30m.
	if next := x.unavailableLapse(id, kernel.CauseQuota, "", kernel.Unavailability{}); next.Consecutive != 1 || next.Cooldown != "30m0s" {
		t.Fatalf("after recovery: %+v", next)
	}
}

// AC2: a recovering reviewer without a probe is tested by its next real
// review: its verdict records agent.recovered (by launch, role judge).
func TestARecoveringReviewersVerdictRecordsRecovered(t *testing.T) {
	f := ownedLedger(t)
	clock := time.Date(2026, 12, 17, 9, 0, 0, 0, time.UTC)
	f.Clock = func() time.Time { return clock }
	for name, role := range map[string]string{"claude": "developer", "gemini": "reviewer"} {
		if err := f.AddPrincipal("bob", name, kernel.Principal{Roles: []string{role}}); err != nil {
			t.Fatal(err)
		}
	}
	flow := kernel.Flow{
		Name: "delivery", Kind: StoryKind, Prefix: "sto", Version: 1, Start: "code",
		Stations: map[string]kernel.Station{
			"code":     {Role: "developer", Agent: "claude", Worktree: true, Scope: kernel.Scope{Write: []string{"**"}}, Next: "approval"},
			"approval": {Gates: []string{"approve"}, Failure: "code", Rounds: 2, Next: "done"},
			"done":     {Terminal: true},
		},
	}
	p := process(flow)
	p.Gates = map[string]kernel.Gate{"approve": {Kind: "approval", Role: "reviewer"}}
	if _, err := f.ApplyPolicy("bob", "", source(p, revA, nil)); err != nil {
		t.Fatal(err)
	}
	sum, err := f.PutBlob([]byte("APPROVED"))
	if err != nil {
		t.Fatal(err)
	}
	story, err := raiseConfirmed(f, "bob", StoryFile{Title: "reviewed"})
	if err != nil {
		t.Fatal(err)
	}
	u, err := f.RecordUnavailable(story.ID, "approval", Unavailable{Agent: "gemini", Cause: kernel.CauseQuota, Role: "judge"}, kernel.Unavailability{})
	if err != nil {
		t.Fatal(err)
	}
	base, rev := strings.Repeat("1", 40), strings.Repeat("2", 40)
	claimed, err := f.Claim("claude", Claim{Item: story.ID})
	if err != nil {
		t.Fatal(err)
	}
	epoch := claimed.Lease.Epoch
	if err := f.RecordWorktree("claude", story.ID, epoch, "story/"+story.ID, base); err != nil {
		t.Fatal(err)
	}
	if err := f.Push("claude", story.ID, epoch, "", rev); err != nil {
		t.Fatal(err)
	}
	if err := f.PushConfirmed("claude", story.ID, epoch, rev); err != nil {
		t.Fatal(err)
	}
	pres, err := f.Present("claude", story.ID, epoch, rev)
	if err != nil {
		t.Fatal(err)
	}
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	if err := f.AdvanceUngated(s, story.ID); err != nil {
		t.Fatal(err)
	}
	until, _ := time.Parse(time.RFC3339, u.Until)
	clock = until.Add(time.Minute)
	if s, err = f.Snapshot(); err != nil {
		t.Fatal(err)
	}
	if _, ok := s.Recovering(hostname(), clock)["gemini"]; !ok {
		t.Fatal("gemini is not recovering")
	}
	res := []CheckResult{{
		Gate: "approve", Kind: "approval", Mode: kernel.Enforce, Result: "pass",
		Revision: rev, Base: base, Policy: revA, GateDigest: sum, Output: sum, Presented: pres.Seq,
		Reviews: []ReviewAttempt{{Agent: "gemini", Family: "google", Session: "rv-1", Prompt: sum, Context: sum, Output: sum, Result: "pass"}},
	}}
	if err := f.RecordReviews(s, story.ID, res); err != nil {
		t.Fatal(err)
	}
	if s, err = f.Snapshot(); err != nil {
		t.Fatal(err)
	}
	rs := recoveries(s, "gemini")
	if len(rs) != 1 || rs[0].By != RecoveredByLaunch || rs[0].Role != "judge" || rs[0].Session != "rv-1" {
		t.Fatalf("recovered: %+v", rs)
	}
	if _, ok := s.Recovering(hostname(), clock)["gemini"]; ok {
		t.Fatal("gemini still recovering after its verdict")
	}
}

// AC2: a recovering performer without a probe whose harness never binds is
// tested by its presentation: satelle done records agent.recovered (by
// launch, role performer) before the presentation.
func TestARecoveringPerformersPresentationRecordsRecovered(t *testing.T) {
	x := driverFixture(t, "fix", 1)
	id := x.ids[0]
	u := x.unavailableLapse(id, kernel.CauseQuota, "", kernel.Unavailability{})
	until, _ := time.Parse(time.RFC3339, u.Until)
	x.clock = until.Add(time.Minute)
	it, err := x.f.Claim("claude", Claim{Item: id})
	if err != nil {
		t.Fatal(err)
	}
	epoch := it.Lease.Epoch
	if err := x.f.RecordWorktree("claude", id, epoch, "story/"+id, polA); err != nil {
		t.Fatal(err)
	}
	if err := x.f.Push("claude", id, epoch, "", tipB); err != nil {
		t.Fatal(err)
	}
	if err := x.f.PushConfirmed("claude", id, epoch, tipB); err != nil {
		t.Fatal(err)
	}
	if _, ok := x.state().Recovering(hostname(), x.clock)["claude"]; !ok {
		t.Fatal("claude is not recovering before it presents")
	}
	if _, err := x.f.Present("claude", id, epoch, tipB); err != nil {
		t.Fatal(err)
	}
	s := x.state()
	rs := recoveries(s, "claude")
	if len(rs) != 1 || rs[0].By != RecoveredByLaunch || rs[0].Role != "performer" || rs[0].Until != u.Until {
		t.Fatalf("recovered: %+v", rs)
	}
	if _, ok := s.Recovering(hostname(), x.clock)["claude"]; ok {
		t.Fatal("claude still recovering after it presented")
	}
	ops := x.ops(id)
	if i, j := slices.Index(ops, OpRecovered), slices.Index(ops, OpPresent); i < 0 || j < i {
		t.Fatalf("ops: %v", ops)
	}
}

func unavailableEvent(seq uint64, u Unavailable) Event {
	return Event{Sequence: seq, Operation: OpUnavailable, Evidence: mustJSON(u)}
}

// AC1, AC4: an agent is recovering only once its longest cooling has
// passed, as Cooling reads it: a shorter record after a longer one does
// not make it recovering, so it is not probed while it still cools.
func TestRecoveringWaitsForTheLongestCooling(t *testing.T) {
	now := time.Date(2026, 12, 17, 9, 30, 0, 0, time.UTC)
	s := &State{Events: []Event{
		unavailableEvent(1, Unavailable{Agent: "gemini", Cause: kernel.CauseQuota, Scope: ScopeFactory, Until: "2026-12-17T10:00:00Z"}),
		unavailableEvent(2, Unavailable{Agent: "gemini", Cause: kernel.CauseRateLimit, Scope: ScopeFactory, Until: "2026-12-17T09:10:00Z"}),
	}}
	if _, cooling := s.Cooling("h1", now)["gemini"]; !cooling {
		t.Fatal("gemini is not cooling")
	}
	if r := s.Recovering("h1", now); len(r) != 0 {
		t.Fatalf("recovering while still cooling: %+v", r)
	}
	later := time.Date(2026, 12, 17, 10, 1, 0, 0, time.UTC)
	if r := s.Recovering("h1", later); r["gemini"].Until != "2026-12-17T10:00:00Z" {
		t.Fatalf("after the longest cooling: %+v", r)
	}
}

// AC1, AC4: a host-scoped cooling is ended only by agent.recovered recorded
// on its host; one recorded on another host leaves it recovering here.
func TestAHostScopedCoolingIsEndedOnlyOnItsHost(t *testing.T) {
	now := time.Date(2026, 12, 17, 11, 0, 0, 0, time.UTC)
	cooled := Unavailable{Agent: "gemini", Cause: kernel.CauseExpired, Scope: ScopeHost, Host: "h1", Until: "2026-12-17T10:00:00Z"}
	elsewhere := Event{Sequence: 2, Operation: OpRecovered, Host: "h2", Evidence: mustJSON(Recovered{Agent: "gemini", By: RecoveredByLaunch, Host: "h2"})}
	s := &State{Events: []Event{unavailableEvent(1, cooled), elsewhere}}
	if _, ok := s.Recovering("h1", now)["gemini"]; !ok {
		t.Fatal("another host's recovery ended a host-scoped cooling")
	}
	here := Event{Sequence: 3, Operation: OpRecovered, Host: "h1", Evidence: mustJSON(Recovered{Agent: "gemini", By: RecoveredByProbe, Host: "h1"})}
	s.Events = append(s.Events, here)
	if r := s.Recovering("h1", now); len(r) != 0 {
		t.Fatalf("still recovering after its host's recovery: %+v", r)
	}
	factoryWide := &State{Events: []Event{
		unavailableEvent(1, Unavailable{Agent: "gemini", Cause: kernel.CauseQuota, Scope: ScopeFactory, Host: "h1", Until: "2026-12-17T10:00:00Z"}),
		elsewhere,
	}}
	if r := factoryWide.Recovering("h1", now); len(r) != 0 {
		t.Fatalf("a factory-wide cooling not ended by another host's recovery: %+v", r)
	}
}

// AC2: only agent.recovered ends a recovery: a session that binds, ends or
// presents while the agent still cools records none, and leaves it
// recovering once that cooling passes.
func TestOnlyRecoveredEndsARecovery(t *testing.T) {
	now := time.Date(2026, 12, 17, 11, 0, 0, 0, time.UTC)
	s := &State{Events: []Event{
		unavailableEvent(1, Unavailable{Agent: "claude", Cause: kernel.CauseQuota, Scope: ScopeFactory, Until: "2026-12-17T10:00:00Z"}),
		{Sequence: 2, Operation: OpBind, Evidence: mustJSON(map[string]any{"holder": "agent:claude", "session": "s1"})},
		{Sequence: 3, Operation: OpPresent, Actor: "agent:claude"},
		{Sequence: 4, Operation: OpLapse, Evidence: mustJSON(map[string]any{"holder": "agent:claude", "cause": LapseEnded})},
	}}
	if _, ok := s.Recovering(hostname(), now)["claude"]; !ok {
		t.Fatal("a bind, presentation or lapse ended the recovery without agent.recovered")
	}
}
