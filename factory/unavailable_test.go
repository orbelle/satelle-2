package factory

import (
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/kernel"
)

func (x *leaseFixture) lastOf(id, op string) Event {
	x.t.Helper()
	s := x.state()
	for i := len(s.Events) - 1; i >= 0; i-- {
		if e := s.Events[i]; e.Subject == id && e.Operation == op {
			return e
		}
	}
	x.t.Fatalf("no %s for %s", op, id)
	return Event{}
}

// unavailableLapse claims id for claude and settles the lease as
// unavailable with cause and reset.
func (x *leaseFixture) unavailableLapse(id, cause, reset string, decl kernel.Unavailability) Unavailable {
	x.t.Helper()
	it, err := x.f.Claim("claude", Claim{Item: id})
	if err != nil {
		x.t.Fatal(err)
	}
	u, err := x.f.LapseUnavailable(id, it.Lease.Epoch, Unavailable{Agent: "claude", Cause: cause, Reset: reset, Output: BlobDigest([]byte("out")), Exit: 75}, decl, nil)
	if err != nil {
		x.t.Fatal(err)
	}
	return u
}

// AC1: an unavailable launch records agent.unavailable (agent, cause,
// reset, output) and a lapse of cause unavailable; the item's abandonment
// count and rounds are unchanged, so it is never held as abandoned however
// often its agent is unavailable, and its next session resumes (AC4).
func TestAnUnavailableLapseCountsNoAbandonment(t *testing.T) {
	x := driverFixture(t, "fix", 1)
	id := x.ids[0]
	u := x.unavailableLapse(id, kernel.CauseQuota, "2026-12-17T07:00:00Z", kernel.Unavailability{})
	if u.Agent != "claude" || u.Cause != "quota" || u.Reset != "2026-12-17T07:00:00Z" || u.Until != u.Reset || u.Output == "" ||
		u.Role != "performer" || u.Scope != ScopeFactory || u.Host != hostname() || u.Consecutive != 1 {
		t.Fatalf("record: %+v", u)
	}
	var rec Unavailable
	if err := json.Unmarshal([]byte(x.lastOf(id, OpUnavailable).Evidence), &rec); err != nil || rec != u {
		t.Fatalf("recorded %+v (%v), returned %+v", rec, err, u)
	}
	var lapse struct {
		Cause, Agent, Unavailable string
		Lapses                    int
	}
	if err := json.Unmarshal([]byte(x.lastOf(id, OpLapse).Evidence), &lapse); err != nil || lapse.Cause != LapseUnavailable ||
		lapse.Agent != "claude" || lapse.Unavailable != "quota" || lapse.Lapses != 0 {
		t.Fatalf("lapse: %+v %v", lapse, err)
	}
	for range 3 {
		x.unavailableLapse(id, kernel.CauseQuota, "2026-12-17T07:00:00Z", kernel.Unavailability{})
	}
	s := x.state()
	it := s.Items[id]
	if it.Hold != nil || it.Lease != nil || s.Lapses(id) != 0 || len(it.Rejections) != 0 || !s.Interrupted(id) {
		t.Fatalf("after four unavailable lapses: hold %+v lease %+v lapses %d rounds %v interrupted %v", it.Hold, it.Lease, s.Lapses(id), it.Rejections, s.Interrupted(id))
	}
	// An ordinary lapse still counts: dispatched once more, then held.
	c, err := x.f.Claim("claude", Claim{Item: id})
	if err != nil {
		t.Fatal(err)
	}
	if held, err := x.f.Lapse(id, c.Lease.Epoch, LapseEnded, 1, nil); err != nil || held {
		t.Fatalf("first ordinary lapse: %v %v", held, err)
	}
	if _, err := x.f.LapseUnavailable(id, c.Lease.Epoch, Unavailable{Agent: "claude", Cause: "quota"}, kernel.Unavailability{}, nil); !errors.Is(err, ErrFenced) {
		t.Fatalf("a settled lease lapsed again: %v", err)
	}
	if _, err := x.f.Claim("claude", Claim{Item: id}); err != nil {
		t.Fatal(err)
	}
	if _, err := x.f.LapseUnavailable(id, c.Lease.Epoch+1, Unavailable{Agent: "claude", Cause: "verdict"}, kernel.Unavailability{}, nil); err == nil {
		t.Fatal("a cause that does not cool lapsed as unavailable")
	}
}

// AC2: without a reset the agent cools for its cooldown (30m by default),
// doubling at each consecutive unavailable launch up to 4h; its next
// successful launch (a session that bound) resets the doubling.
func TestCoolingDoublesUntilASuccessfulLaunch(t *testing.T) {
	x := driverFixture(t, "fix", 1)
	id := x.ids[0]
	for i, want := range []time.Duration{30 * time.Minute, time.Hour, 2 * time.Hour, 4 * time.Hour, 4 * time.Hour} {
		u := x.unavailableLapse(id, kernel.CauseExpired, "", kernel.Unavailability{})
		if u.Consecutive != i+1 || u.Until != x.clock.Add(want).UTC().Format(time.RFC3339) || u.Scope != ScopeHost {
			t.Fatalf("launch %d: %+v, want cooling %s", i+1, u, want)
		}
		x.clock = x.clock.Add(time.Minute)
	}
	// The next launch binds (a successful launch), then a later one is
	// unavailable again: 30m once more.
	it, err := x.f.Claim("claude", Claim{Item: id})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := x.f.Bind(id, it.Lease.Epoch, "sess-1"); err != nil {
		t.Fatal(err)
	}
	if _, err := x.f.LapseUnavailable(id, it.Lease.Epoch, Unavailable{Agent: "claude", Cause: kernel.CauseQuota}, kernel.Unavailability{Cooldown: "45m"}, nil); err != nil {
		t.Fatal(err)
	}
	u := x.unavailableLapse(id, kernel.CauseQuota, "", kernel.Unavailability{})
	if u.Consecutive != 2 {
		t.Fatalf("the bound session's own unavailable end counts once: %+v", u)
	}
	// A declared cooldown is the base; a reset in the past cools nothing.
	y := driverFixture(t, "fix", 1)
	if u := y.unavailableLapse(y.ids[0], kernel.CauseQuota, "", kernel.Unavailability{Cooldown: "10m"}); u.Until != y.clock.Add(10*time.Minute).UTC().Format(time.RFC3339) || u.Cooldown != "10m0s" {
		t.Fatalf("declared cooldown: %+v", u)
	}
	z := driverFixture(t, "fix", 1)
	z.unavailableLapse(z.ids[0], kernel.CauseQuota, "2000-01-01T00:00:00Z", kernel.Unavailability{})
	if c := z.state().Cooling(hostname(), z.clock); len(c) != 0 {
		t.Fatalf("a past reset cools: %+v", c)
	}
}

// AC2 (reset): a successful launch is also a session that ended without
// being unavailable, or a reviewer's verdict.
func TestASuccessfulLaunchResetsTheDoubling(t *testing.T) {
	x := driverFixture(t, "fix", 1)
	id := x.ids[0]
	x.unavailableLapse(id, kernel.CauseExpired, "", kernel.Unavailability{})
	x.unavailableLapse(id, kernel.CauseExpired, "", kernel.Unavailability{})
	it, err := x.f.Claim("claude", Claim{Item: id})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := x.f.Lapse(id, it.Lease.Epoch, LapseEnded, 5, nil); err != nil {
		t.Fatal(err)
	}
	if u := x.unavailableLapse(id, kernel.CauseExpired, "", kernel.Unavailability{}); u.Consecutive != 1 || u.Until != x.clock.Add(30*time.Minute).UTC().Format(time.RFC3339) {
		t.Fatalf("after an ordinary end: %+v", u)
	}
}

// Design question 14: a quota or rate limit cools the agent on every host;
// an expired sign-in or a launch failure only on the host it happened on.
// AC6: a ledger's earlier judge.unavailable events are read as the same
// state.
func TestCoolingScopeAndLegacyJudgeEvents(t *testing.T) {
	now := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	until := now.Add(time.Hour).Format(time.RFC3339)
	ev := func(op string, v any, host string) Event {
		b, _ := json.Marshal(v)
		return Event{Operation: op, Evidence: string(b), Host: host, At: now.Add(-10 * time.Minute).Format(time.RFC3339Nano)}
	}
	s := &State{Events: []Event{
		ev(OpUnavailable, Unavailable{Agent: "claude", Cause: kernel.CauseQuota, Until: until, Scope: ScopeFactory, Host: "a"}, "a"),
		ev(OpUnavailable, Unavailable{Agent: "agy", Cause: kernel.CauseExpired, Until: until, Scope: ScopeHost, Host: "a"}, "a"),
		ev(OpUnavailable, Unavailable{Agent: "old", Cause: kernel.CauseQuota, Until: now.Add(-time.Minute).Format(time.RFC3339), Scope: ScopeFactory}, "a"),
		ev(OpJudgeUnavailable, ReviewAttempt{Agent: "gemini", Cause: "quota", Reset: until, Result: "wait", Exit: 75}, "a"),
		ev(OpJudgeUnavailable, ReviewAttempt{Agent: "grok", Cause: "exec", Result: "wait", Exit: -1}, "a"),
		ev(OpJudgeUnavailable, ReviewAttempt{Agent: "slow", Cause: "timeout", Result: "wait", Exit: -1}, "a"),
	}}
	onA, onB := s.Cooling("a", now), s.Cooling("b", now)
	for _, want := range []struct {
		agent    string
		a, b     bool
		cause    string
		untilSet bool
	}{
		{"claude", true, true, "quota", true},
		{"agy", true, false, "expired", true},
		{"old", false, false, "", false},
		{"gemini", true, true, "quota", true},
		{"grok", true, false, "launch", true},
		{"slow", false, false, "", false},
	} {
		_, a := onA[want.agent]
		_, b := onB[want.agent]
		if a != want.a || b != want.b || a && onA[want.agent].Cause != want.cause {
			t.Errorf("%s: cooling on a %v (%+v), on b %v", want.agent, a, onA[want.agent], b)
		}
	}
	if got := onA["gemini"].Until; got != until {
		t.Errorf("legacy judge reset: %q", got)
	}
	if got := onA["grok"].Until; got != now.Add(-10*time.Minute+kernel.DefaultCooldown).Format(time.RFC3339) {
		t.Errorf("legacy judge launch failure cools for the default cooldown: %q", got)
	}
}

// AC8: an item's unavailable lapses within 24h are counted; past the bound
// and the wait it holds as infrastructure, naming the agents.
func TestUnavailableLapsesAndTheInfrastructureHold(t *testing.T) {
	x := driverFixture(t, "fix", 1)
	id := x.ids[0]
	first := x.clock
	for range UnavailableBound {
		x.unavailableLapse(id, kernel.CauseQuota, "", kernel.Unavailability{})
		x.clock = x.clock.Add(time.Hour)
	}
	if n := len(x.state().UnavailableLapses(id, x.clock)); n != UnavailableBound {
		t.Fatalf("lapses within the window: %d", n)
	}
	if n := len(x.state().UnavailableLapses(id, first.Add(UnavailableWindow+90*time.Minute))); n != UnavailableBound-2 {
		t.Fatalf("lapses within the window a day later: %d", n)
	}
	for i, want := range []bool{true, false} {
		if wrote, err := x.f.DriverWaitQuota(id, "fix", "claude: unavailable until T (quota)", "2026-12-15T16:00:00Z"); err != nil || wrote != want {
			t.Fatalf("quota wait %d: %v %v", i, wrote, err)
		}
	}
	if w := x.state().Items[id].CheckWait; w == nil || w.Cause != kernel.CauseQuota || w.Reset != "2026-12-15T16:00:00Z" {
		t.Fatalf("wait: %+v", w)
	}
	if wrote, err := x.f.InfrastructureHold(id, "fix", "none available", []string{"claude"}); err != nil || !wrote {
		t.Fatalf("hold: %v %v", wrote, err)
	}
	h := x.state().Items[id].Hold
	var ev struct {
		Cause  string
		Agents []string
	}
	if h == nil || h.Obligation != Infrastructure || json.Unmarshal([]byte(h.Evidence), &ev) != nil || ev.Cause != Infrastructure ||
		len(ev.Agents) != 1 || ev.Agents[0] != "claude" || h.Role != "developer" {
		t.Fatalf("hold: %+v", h)
	}
}
