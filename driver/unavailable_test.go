package driver

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/kernel"
)

// AC5: an agent cooling until T is dropped as "unavailable until T
// (cause)" and recorded with T; after T it is eligible again.
func TestSelectDropsACoolingAgentUntilItsReset(t *testing.T) {
	p := pool()
	s := &factory.State{Authority: kernel.Authority{"a": {Roles: []string{"developer"}}, "b": {Roles: []string{"developer"}}}}
	st := kernel.Station{Task: "code", Risk: "medium", Role: "developer", Worktree: true}
	installed := func(argv []string) bool { return argv[0] == "a" || argv[0] == "b" }
	until := "2026-12-17T07:00:00Z"
	cooling := map[string]factory.Unavailable{"b": {Agent: "b", Cause: "quota", Until: until}}
	sel := SelectCooling(p, s, "code", st, nil, installed, cooling)
	var b Candidate
	for _, c := range sel.Candidates {
		if c.Agent == "b" {
			b = c
		}
	}
	if sel.Chosen != "a" || b.Dropped != "unavailable until 2026-12-17T07:00:00Z (quota)" || b.Until != until {
		t.Fatalf("selection: %+v", sel)
	}
	// Both cooling: no choice, a wait until the earliest end.
	cooling["a"] = factory.Unavailable{Agent: "a", Cause: "expired", Until: "2026-12-16T12:00:00Z"}
	sel = SelectCooling(p, s, "code", st, nil, installed, cooling)
	if reset, ok := sel.Unavailable(); sel.Chosen != "" || !ok || reset != "2026-12-16T12:00:00Z" {
		t.Fatalf("all cooling: %+v (%s %v)", sel, reset, ok)
	}
	// Select reads the cooling from the ledger: a record whose cooling has
	// ended leaves the agent eligible.
	ev := func(until time.Time) factory.Event {
		b, _ := json.Marshal(factory.Unavailable{Agent: "b", Cause: "quota", Until: until.UTC().Format(time.RFC3339), Scope: factory.ScopeFactory})
		return factory.Event{Operation: factory.OpUnavailable, Evidence: string(b)}
	}
	s.Events = []factory.Event{{Sequence: 1, Operation: factory.OpSelected, Evidence: `{"chosen":"b"}`}, ev(time.Now().Add(time.Hour))}
	if sel := Select(p, s, "code", st, nil, installed); sel.Chosen != "a" {
		t.Fatalf("b cools: chose %q", sel.Chosen)
	}
	s.Events[1] = ev(time.Now().Add(-time.Minute))
	sel = Select(p, s, "code", st, nil, installed)
	for _, c := range sel.Candidates {
		if (c.Agent == "a" || c.Agent == "b") && c.Dropped != "" {
			t.Fatalf("dropped after its cooling ended: %+v", c)
		}
	}
	if sel.Chosen != "a" { // b was used last
		t.Fatalf("after T: %+v", sel)
	}
}

// AC7: a program that is not found does not start, and the error says it
// cannot run (the session is then an unavailable launch, cause launch).
func TestAProgramNotFoundIsUnrunnable(t *testing.T) {
	_, out, err := start(context.Background(), Plan{Start: []string{"/nonexistent/agent", "-p", "x"}}, t.TempDir(), nil, os.Stderr, noRegister)
	if out != notStarted || !unrunnable(err) {
		t.Fatalf("start: %v %v", out, err)
	}
	if unrunnable(nil) || unrunnable(context.Canceled) {
		t.Fatal("an ordinary error read as unrunnable")
	}
	if code, ok := exitCode(nil); !ok || code != 0 {
		t.Fatalf("a clean exit: %d %v", code, ok)
	}
	if _, ok := exitCode(context.Canceled); ok {
		t.Fatal("an error that is no exit read as one")
	}
}

// endSession writes the session's log and settles its end through the
// driver's abandoner, as supervise does.
func endSession(t *testing.T, d *Driver, id string, epoch uint64, output string, extra map[string]any) {
	t.Helper()
	log := filepath.Join(d.runtime(), "logs", fmt.Sprintf("%s-%d.log", id, epoch))
	if err := os.MkdirAll(filepath.Dir(log), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(log, []byte(output), 0o600); err != nil {
		t.Fatal(err)
	}
	d.abandoner(id, epoch, 1)(factory.LapseEnded, "the session ended without satelle done", extra)
}

func lapseCause(t *testing.T, s *factory.State, id string) string {
	t.Helper()
	for i := len(s.Events) - 1; i >= 0; i-- {
		if e := s.Events[i]; e.Subject == id && e.Operation == factory.OpLapse {
			var ev struct{ Cause string }
			_ = json.Unmarshal([]byte(e.Evidence), &ev)
			return ev.Cause
		}
	}
	return ""
}

func lastUnavailable(s *factory.State) (factory.Unavailable, int) {
	var u factory.Unavailable
	n := 0
	for _, e := range s.Events {
		if x, ok := factory.UnavailableOf(e); ok {
			u, n = x, n+1
		}
	}
	return u, n
}

// AC1, AC3, AC4: how the driver classifies a session's end. Exit 75 with a
// SATELLE-WAIT first line is unavailable (cause and reset from the line,
// the output a blob) and its lapse has cause unavailable; an exit that
// says nothing is an ordinary lapse, dispatched once more then held as
// abandoned; a session that bound and then exits 75 is unavailable too,
// while a bound session's exit 127 is not a launch failure.
func TestTheDriverClassifiesASessionsEnd(t *testing.T) {
	f, id, _ := leasedStory(t)
	d := &Driver{Factory: f, Control: t.TempDir()}
	snap := func() *factory.State {
		s, err := f.Snapshot()
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	claim := func() uint64 {
		it, err := f.Claim("dev", factory.Claim{Item: id})
		if err != nil {
			t.Fatal(err)
		}
		return it.Lease.Epoch
	}
	// AC1: exit 75, SATELLE-WAIT quota with a reset.
	endSession(t, d, id, 1, "SATELLE-WAIT quota 2026-12-17T07:00:00Z\nusage limit reached\n", map[string]any{exitKey: 75})
	s := snap()
	u, n := lastUnavailable(s)
	if n != 1 || u.Agent != "dev" || u.Cause != "quota" || u.Reset != "2026-12-17T07:00:00Z" || u.Exit != 75 || u.Output == "" || u.Role != "performer" ||
		lapseCause(t, s, id) != factory.LapseUnavailable || s.Lapses(id) != 0 || s.Items[id].Hold != nil || len(s.Items[id].Rejections) != 0 {
		t.Fatalf("exit 75: %+v (%d), lapse %q, lapses %d", u, n, lapseCause(t, s, id), s.Lapses(id))
	}
	if out, err := f.Blob(u.Output); err != nil || !strings.HasPrefix(string(out), "SATELLE-WAIT quota") {
		t.Fatalf("output blob: %q %v", out, err)
	}
	// A SATELLE-WAIT first line alone, whatever the exit, is unavailable.
	endSession(t, d, id, claim(), "SATELLE-WAIT expired\n", map[string]any{exitKey: 1})
	if u, n := lastUnavailable(snap()); n != 2 || u.Cause != "expired" || u.Scope != factory.ScopeHost {
		t.Fatalf("wait line: %+v", u)
	}
	// Exit 127 before the session bound: its program could not be run.
	endSession(t, d, id, claim(), "satelle-session: exec: agent: not found\n", map[string]any{exitKey: 127})
	if u, n := lastUnavailable(snap()); n != 3 || u.Cause != kernel.CauseLaunch {
		t.Fatalf("exit 127: %+v", u)
	}
	// AC4: bound and committed, then exit 75: unavailable, and the next
	// session resumes.
	epoch := claim()
	if _, err := f.Bind(id, epoch, "sess-bound"); err != nil {
		t.Fatal(err)
	}
	endSession(t, d, id, epoch, "working...\ncommitted\n", map[string]any{exitKey: 75})
	s = snap()
	if u, n := lastUnavailable(s); n != 4 || u.Cause != "quota" || lapseCause(t, s, id) != factory.LapseUnavailable ||
		situation(s, id, nil) != Resume || s.Lapses(id) != 0 {
		t.Fatalf("bound then 75: %+v, situation %s", u, situation(s, id, nil))
	}
	// A bound session's exit 127 is the work's: an ordinary lapse.
	epoch = claim()
	if _, err := f.Bind(id, epoch, "sess-bound-2"); err != nil {
		t.Fatal(err)
	}
	endSession(t, d, id, epoch, "a test script was not found\n", map[string]any{exitKey: 127})
	if s := snap(); lapseCause(t, s, id) != factory.LapseEnded || s.Lapses(id) != 1 || s.Items[id].Hold != nil {
		t.Fatalf("bound then 127: lapse %q, lapses %d", lapseCause(t, s, id), s.Lapses(id))
	}
	// AC3: exit 1 before binding, output matching no pattern and no
	// SATELLE-WAIT line: an ordinary lapse, the second one held.
	endSession(t, d, id, claim(), "panic: something broke\n", map[string]any{exitKey: 1})
	s = snap()
	if _, n := lastUnavailable(s); n != 4 || lapseCause(t, s, id) != factory.LapseEnded || s.Items[id].Hold == nil || s.Items[id].Hold.Obligation != "abandoned" {
		t.Fatalf("ordinary end: unavailable %d, lapse %q, hold %+v", n, lapseCause(t, s, id), s.Items[id].Hold)
	}
}

// AC7, AC8: with no agent eligible because they cool, the item waits
// (driver.wait cause quota) until the earliest reset; after 6 unavailable
// lapses within 24h and 6h more with none available it holds as
// infrastructure naming the agents that suit it.
func TestTheUnavailableBoundHoldsAsInfrastructure(t *testing.T) {
	f, id, clock := leasedStory(t)
	d := &Driver{Factory: f, Control: t.TempDir()}
	p := &kernel.Process{}
	p.Agents = map[string]kernel.Agent{"dev": {SuitedTo: []string{"code"}, MaxRisk: "high"}, "other": {SuitedTo: []string{"code"}, MaxRisk: "high"}}
	st := kernel.Station{Role: "developer", Task: "code", Worktree: true}
	sel := Selection{Why: "no eligible agent (dev: unavailable until T (quota))", Candidates: []Candidate{{Agent: "dev", Until: "2026-12-17T07:00:00Z"}}}
	settle := func(epoch uint64) {
		if _, err := f.LapseUnavailable(id, epoch, factory.Unavailable{Agent: "dev", Cause: "quota"}, kernel.Unavailability{}, nil); err != nil {
			t.Fatal(err)
		}
	}
	settle(1)
	snap := func() *factory.State {
		s, err := f.Snapshot()
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	step := func(d time.Duration) { clock.Add(d.Milliseconds()) }
	// Under the bound: a quota wait, however long.
	step(10 * time.Hour)
	s := snap()
	d.waitUnavailable(s, p, s.Items[id], st, sel, "2026-12-17T07:00:00Z")
	if it := snap().Items[id]; it.Hold != nil || it.CheckWait == nil || it.CheckWait.Cause != "quota" || it.CheckWait.Reset != "2026-12-17T07:00:00Z" {
		t.Fatalf("under the bound: %+v %+v", it.Hold, it.CheckWait)
	}
	for range factory.UnavailableBound - 1 {
		step(time.Minute)
		it, err := f.Claim("dev", factory.Claim{Item: id})
		if err != nil {
			t.Fatal(err)
		}
		settle(it.Lease.Epoch)
	}
	// At the bound, before 6h: still a wait.
	step(5 * time.Hour)
	s = snap()
	d.waitUnavailable(s, p, s.Items[id], st, sel, "2026-12-17T07:00:00Z")
	if it := snap().Items[id]; it.Hold != nil || it.CheckWait == nil || it.CheckWait.Cause != "quota" {
		t.Fatalf("at the bound: %+v %+v", it.Hold, it.CheckWait)
	}
	// 6h after the bound was reached with none available: held.
	step(time.Hour + time.Minute)
	s = snap()
	d.waitUnavailable(s, p, s.Items[id], st, sel, "2026-12-17T07:00:00Z")
	it := snap().Items[id]
	if it.Hold == nil || it.Hold.Obligation != factory.Infrastructure || !strings.Contains(it.Hold.Evidence, `"agents":["dev","other"]`) ||
		!strings.Contains(it.Hold.Recovery, "satelle unpark") {
		t.Fatalf("past the bound: %+v", it.Hold)
	}
}

// AC8: an item waits for a reset only when every suited agent it could
// use is cooling; a suited agent that is merely busy (at max_parallel)
// makes it an ordinary queued wait, not a quota wait toward the bound.
func TestABusySuitedAgentIsNoUnavailability(t *testing.T) {
	p := pool()
	s := &factory.State{Authority: kernel.Authority{"a": {Roles: []string{"developer"}}, "b": {Roles: []string{"developer"}}, "busy": {Roles: []string{"developer"}}}}
	st := kernel.Station{Task: "code", Risk: "medium", Role: "developer", Worktree: true}
	installed := func(argv []string) bool { return argv[0] == "a" || argv[0] == "b" || argv[0] == "busy" }
	cooling := map[string]factory.Unavailable{
		"a": {Agent: "a", Cause: "quota", Until: "2026-12-17T07:00:00Z"},
		"b": {Agent: "b", Cause: "quota", Until: "2026-12-17T08:00:00Z"},
	}
	sel := SelectCooling(p, s, "code", st, map[string]int{"busy": 1}, installed, cooling)
	if reset, ok := sel.Unavailable(); sel.Chosen != "" || ok || reset != "" {
		t.Fatalf("busy agent: %+v (%s %v)", sel, reset, ok)
	}
	if sel = SelectCooling(p, s, "code", st, nil, installed, cooling); sel.Chosen != "busy" {
		t.Fatalf("busy agent free: %+v", sel)
	}
}

// AC8: the bound, once reached, holds after 6h with none available even
// though the 24h window slides past the streak's first lapses; an agent
// available to the item (a session that binds) or an unpark starts a new
// streak, so one later unavailable lapse waits rather than holds; and
// satelle unpark releases an infrastructure hold.
func TestTheUnavailableBoundRunsFromTheStreak(t *testing.T) {
	f, id, clock := leasedStory(t)
	d := &Driver{Factory: f, Control: t.TempDir()}
	p := &kernel.Process{}
	p.Agents = map[string]kernel.Agent{"dev": {SuitedTo: []string{"code"}, MaxRisk: "high"}}
	st := kernel.Station{Role: "developer", Task: "code", Worktree: true}
	sel := Selection{Why: "no eligible agent (dev: unavailable until T (quota))", Candidates: []Candidate{{Agent: "dev", Until: "2026-12-17T07:00:00Z"}}}
	step := func(d time.Duration) { clock.Add(d.Milliseconds()) }
	snap := func() *factory.State {
		s, err := f.Snapshot()
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	epoch := func() uint64 {
		it := snap().Items[id]
		if it.Lease != nil {
			return it.Lease.Epoch
		}
		c, err := f.Claim("dev", factory.Claim{Item: id})
		if err != nil {
			t.Fatal(err)
		}
		return c.Lease.Epoch
	}
	settle := func() {
		if _, err := f.LapseUnavailable(id, epoch(), factory.Unavailable{Agent: "dev", Cause: "quota"}, kernel.Unavailability{}, nil); err != nil {
			t.Fatal(err)
		}
	}
	wait := func() *factory.Item {
		s := snap()
		d.waitUnavailable(s, p, s.Items[id], st, sel, "2026-12-17T07:00:00Z")
		return snap().Items[id]
	}
	// Six lapses 4h apart (each a 4h cooldown ending and the agent failing
	// again): the bound is reached at the sixth, 20h after the first.
	for i := range factory.UnavailableBound {
		if i > 0 {
			step(4 * time.Hour)
		}
		settle()
	}
	step(5*time.Hour + 59*time.Minute)
	if it := wait(); it.Hold != nil || it.CheckWait == nil || it.CheckWait.Cause != "quota" {
		t.Fatalf("before 6h: %+v %+v", it.Hold, it.CheckWait)
	}
	// 6h after the bound: the window now holds only 5 of the lapses, yet
	// none was available since, so the item holds.
	step(2 * time.Minute)
	if n := len(snap().UnavailableLapses(id, f.Now())); n >= factory.UnavailableBound {
		t.Fatalf("window still holds %d lapses; the test must slide it", n)
	}
	it := wait()
	if it.Hold == nil || it.Hold.Obligation != factory.Infrastructure {
		t.Fatalf("6h after the bound: %+v", it.Hold)
	}
	// satelle unpark releases it, and starts a new streak: one more
	// unavailable lapse, long after, is a wait.
	if err := f.Unpark("bob", id, "dev's quota is restored"); err != nil {
		t.Fatalf("unpark an infrastructure hold: %v", err)
	}
	if it := snap().Items[id]; it.Hold != nil {
		t.Fatalf("unparked: %+v", it.Hold)
	}
	settle()
	step(7 * time.Hour)
	if it := wait(); it.Hold != nil || it.CheckWait == nil {
		t.Fatalf("after unpark: %+v %+v", it.Hold, it.CheckWait)
	}
	// Reach the bound again, then an agent is available: a session binds,
	// works, and exits 75. Its lapse starts a new streak, so 6h later the
	// item still waits for the reset.
	for range factory.UnavailableBound {
		step(time.Minute)
		settle()
	}
	if _, ok := snap().UnavailableBoundReached(id); !ok {
		t.Fatal("bound not reached")
	}
	step(time.Hour)
	e := epoch()
	if _, err := f.Bind(id, e, "s-bound"); err != nil {
		t.Fatal(err)
	}
	settle()
	if _, ok := snap().UnavailableBoundReached(id); ok {
		t.Fatal("bound still reached after a session bound")
	}
	step(7 * time.Hour)
	if it := wait(); it.Hold != nil || it.CheckWait == nil || it.CheckWait.Cause != "quota" {
		t.Fatalf("after a bound session: %+v %+v", it.Hold, it.CheckWait)
	}
}
