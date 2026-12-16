package driver

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/policy"
)

// probeCount reads how many times a counting probe ran.
func probeCount(t *testing.T, file string) int {
	t.Helper()
	b, err := os.ReadFile(file)
	if os.IsNotExist(err) {
		return 0
	}
	if err != nil {
		t.Fatal(err)
	}
	return strings.Count(string(b), "ran\n")
}

// countingProbe is a probe that notes each run in file, prints output and
// exits with exit.
func countingProbe(file, output string, exit int) []string {
	return []string{"sh", "-c", `echo ran >> "$0"; printf '%s\n' "$1"; exit "$2"`, file, output, strconv.Itoa(exit)}
}

func recoveredEvents(s *factory.State, agent string) []factory.Recovered {
	var out []factory.Recovered
	for _, e := range s.Events {
		if e.Operation != factory.OpRecovered {
			continue
		}
		var r factory.Recovered
		if json.Unmarshal([]byte(e.Evidence), &r) == nil && r.Agent == agent {
			out = append(out, r)
		}
	}
	return out
}

// geminiPolicy is a policy whose code station is pinned to gemini, which
// declares probe and backup gemini-grok.
func geminiPolicy(probe []string) *policy.Policy {
	pol := &policy.Policy{}
	pol.Agents = map[string]kernel.Agent{
		"gemini": {Family: "google", Launch: []string{"agy"}, Backup: []string{"gemini-grok"}, Probe: probe,
			Unavailable: kernel.Unavailability{Output: []string{"(?i)session (has )?expired"}}},
		"gemini-grok": {Family: "google", Launch: []string{"grok"}},
	}
	return pol
}

func snapshot(t *testing.T, f *factory.Factory) *factory.State {
	t.Helper()
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// AC1: gemini cooling until T with a probe. Before T the probe does not
// run and the backup stands in; once T passes and the station wants
// gemini, the driver runs the probe once, records agent.recovered (the
// probe's output a blob named by the event) and selects gemini.
func TestARecoveredProbeReturnsToThePrimary(t *testing.T) {
	f, id, clock := leasedStory(t)
	for _, name := range []string{"gemini", "gemini-grok"} {
		if err := f.AddPrincipal("bob", name, kernel.Principal{Roles: []string{"developer"}}); err != nil {
			t.Fatal(err)
		}
	}
	count := filepath.Join(t.TempDir(), "count")
	pol := geminiPolicy(countingProbe(count, "ok", 0))
	d := &Driver{Factory: f, Control: t.TempDir()}
	u, err := f.RecordUnavailable(id, "code", factory.Unavailable{Agent: "gemini", Cause: kernel.CauseQuota, Role: "judge"}, kernel.Unavailability{})
	if err != nil {
		t.Fatal(err)
	}
	st := kernel.Station{Agent: "gemini", Role: "developer", Worktree: true}
	host, _ := os.Hostname()
	selectNow := func() Selection {
		s := snapshot(t, f)
		return SelectItem(&pol.Process, s, s.Items[id], st, nil, everything, s.Cooling(host, f.Now()))
	}
	if d.recoverAgents(t.Context(), pol, snapshot(t, f), snapshot(t, f).Items[id], wantedAgents(&pol.Process, st)) || probeCount(t, count) != 0 {
		t.Fatal("a probe ran while gemini still cooled")
	}
	if sel := selectNow(); sel.Chosen != "gemini-grok" || sel.InsteadOf != "gemini" {
		t.Fatalf("cooling: %+v", sel)
	}
	until, _ := time.Parse(time.RFC3339, u.Until)
	clock.Store(until.Add(time.Second).UnixMilli())
	s := snapshot(t, f)
	if _, ok := s.Recovering(host, f.Now())["gemini"]; !ok {
		t.Fatal("gemini is not recovering once T passed")
	}
	if !d.recoverAgents(t.Context(), pol, s, s.Items[id], wantedAgents(&pol.Process, st)) {
		t.Fatal("the probe recorded nothing")
	}
	s = snapshot(t, f)
	rs := recoveredEvents(s, "gemini")
	if probeCount(t, count) != 1 || len(rs) != 1 || rs[0].By != factory.RecoveredByProbe || rs[0].Exit != 0 ||
		rs[0].Cause != kernel.CauseQuota || rs[0].Until != u.Until || len(rs[0].Probe) == 0 {
		t.Fatalf("probe runs %d, recovered %+v", probeCount(t, count), rs)
	}
	if out, err := f.Blob(rs[0].Output); err != nil || string(out) != "ok\n" {
		t.Fatalf("the probe's output blob: %q %v", out, err)
	}
	if sel := selectNow(); sel.Chosen != "gemini" || sel.Fallback {
		t.Fatalf("after recovery: %+v", sel)
	}
	// AC4: recovered, it is probed no more.
	if d.recoverAgents(t.Context(), pol, s, s.Items[id], []string{"gemini"}) || probeCount(t, count) != 1 {
		t.Fatalf("a recovered agent was probed again (%d runs)", probeCount(t, count))
	}
}

// AC1, AC4: a probe that exits non-zero records agent.unavailable (role
// probe, the cause from its output as 01 reads it, its output a blob) and
// gemini cools again with its cooldown doubled; within that cooling no
// probe runs, and once it passes the next period gets one probe.
func TestAFailedProbeCoolsTheAgentAgainDoubled(t *testing.T) {
	f, id, clock := leasedStory(t)
	count := filepath.Join(t.TempDir(), "count")
	pol := geminiPolicy(countingProbe(count, "Your session has expired", 1))
	d := &Driver{Factory: f, Control: t.TempDir()}
	first, err := f.RecordUnavailable(id, "code", factory.Unavailable{Agent: "gemini", Cause: kernel.CauseQuota}, kernel.Unavailability{})
	if err != nil {
		t.Fatal(err)
	}
	if first.Cooldown != "30m0s" {
		t.Fatalf("first cooling: %+v", first)
	}
	until, _ := time.Parse(time.RFC3339, first.Until)
	clock.Store(until.Add(time.Second).UnixMilli())
	s := snapshot(t, f)
	if !d.recoverAgents(t.Context(), pol, s, s.Items[id], []string{"gemini", "gemini-grok"}) {
		t.Fatal("the failed probe recorded nothing")
	}
	s = snapshot(t, f)
	u, n := lastUnavailable(s)
	if n != 2 || u.Role != factory.ProbeRole || u.Cause != kernel.CauseExpired || u.Exit != 1 || u.Consecutive != 2 || u.Cooldown != "1h0m0s" {
		t.Fatalf("probe unavailable: %+v (%d)", u, n)
	}
	if out, err := f.Blob(u.Output); err != nil || !strings.Contains(string(out), "session has expired") {
		t.Fatalf("the probe's output blob: %q %v", out, err)
	}
	if len(recoveredEvents(s, "gemini")) != 0 || probeCount(t, count) != 1 {
		t.Fatal("a failed probe recovered the agent")
	}
	host, _ := os.Hostname()
	if c := s.Cooling(host, f.Now())["gemini"]; c.Until != u.Until {
		t.Fatalf("gemini does not cool again: %+v", c)
	}
	// Within the new cooling no probe runs, however often a station asks.
	for range 3 {
		d.recoverAgents(t.Context(), pol, s, s.Items[id], []string{"gemini"})
	}
	if probeCount(t, count) != 1 {
		t.Fatalf("probe ran %d times in one cooling period", probeCount(t, count))
	}
	// The next period: one more probe, which fails again (120m).
	again, _ := time.Parse(time.RFC3339, u.Until)
	clock.Store(again.Add(time.Second).UnixMilli())
	s = snapshot(t, f)
	d.recoverAgents(t.Context(), pol, s, s.Items[id], []string{"gemini"})
	if u, n := lastUnavailable(snapshot(t, f)); probeCount(t, count) != 2 || n != 3 || u.Cooldown != "2h0m0s" {
		t.Fatalf("second period: %d runs, %+v", probeCount(t, count), u)
	}
}

// AC4: a probe runs no more than once per cooling period per agent, even
// when two stations ask for the agent at once (a sweep and a review).
func TestAProbeRunsOncePerCoolingPeriod(t *testing.T) {
	f, id, clock := leasedStory(t)
	count := filepath.Join(t.TempDir(), "count")
	probe := []string{"sh", "-c", `echo ran >> "$0"; sleep 0.3; exit 0`, count}
	pol := geminiPolicy(probe)
	d := &Driver{Factory: f, Control: t.TempDir()}
	u, err := f.RecordUnavailable(id, "code", factory.Unavailable{Agent: "gemini", Cause: kernel.CauseQuota}, kernel.Unavailability{})
	if err != nil {
		t.Fatal(err)
	}
	until, _ := time.Parse(time.RFC3339, u.Until)
	clock.Store(until.Add(time.Second).UnixMilli())
	s := snapshot(t, f)
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() { d.recoverAgents(t.Context(), pol, s, s.Items[id], []string{"gemini"}) })
	}
	wg.Wait()
	if n := probeCount(t, count); n != 1 || len(recoveredEvents(snapshot(t, f), "gemini")) != 1 {
		t.Fatalf("%d probe runs, %d recoveries", n, len(recoveredEvents(snapshot(t, f), "gemini")))
	}
}

// AC1: the cause of a failed probe is read as a launch's end is (01): a
// SATELLE-WAIT first line, exit 75, a program that cannot run, the
// agent's output patterns, else the cause it cooled under.
func TestAFailedProbesCause(t *testing.T) {
	a := kernel.Agent{Unavailable: kernel.Unavailability{Output: []string{"(?i)rate.?limit"}}}
	cooled := factory.Unavailable{Cause: kernel.CauseExpired}
	for _, c := range []struct {
		o            ProbeOutcome
		cause, reset string
	}{
		{ProbeOutcome{Output: []byte("SATELLE-WAIT quota 2026-12-17T07:00:00Z\n"), Exit: 1}, kernel.CauseQuota, "2026-12-17T07:00:00Z"},
		{ProbeOutcome{Exit: 75}, kernel.CauseQuota, ""},
		{RunProbe(t.Context(), []string{"/nonexistent/agy"}, t.TempDir(), time.Second), kernel.CauseLaunch, ""},
		{ProbeOutcome{Output: []byte("429 rate limit"), Exit: 1}, kernel.CauseRateLimit, ""},
		{ProbeOutcome{Output: []byte("something else"), Exit: 2}, kernel.CauseExpired, ""},
		{ProbeOutcome{Exit: -1, TimedOut: true}, kernel.CauseExpired, ""},
	} {
		if cause, reset, why := probeCause(c.o, a, cooled, time.Second); cause != c.cause || reset != c.reset || why == "" {
			t.Errorf("%+v: %q %q %q", c.o, cause, reset, why)
		}
	}
	// A probe that outlives its timeout is stopped with its group.
	start := time.Now()
	o := RunProbe(t.Context(), []string{"sh", "-c", "sleep 30"}, t.TempDir(), 100*time.Millisecond)
	if !o.TimedOut || time.Since(start) > 10*time.Second {
		t.Fatalf("timeout: %+v", o)
	}
}

// AC3: a station whose primary has recovered while a backup's session is
// still running there: the probe and the recovery leave that session's
// lease as it was (it is not stopped, and finishes its station), and the
// next station or round selects the primary first.
func TestARunningBackupSessionIsNotInterrupted(t *testing.T) {
	f, id, clock := leasedStory(t)
	for _, name := range []string{"claude", "claude-api"} {
		if err := f.AddPrincipal("bob", name, kernel.Principal{Roles: []string{"developer"}}); err != nil {
			t.Fatal(err)
		}
	}
	pol := &policy.Policy{}
	pol.Agents = map[string]kernel.Agent{
		"claude":     {Family: "anthropic", Launch: []string{"claude"}, Backup: []string{"claude-api"}, Probe: []string{"true"}},
		"claude-api": {Family: "anthropic", Launch: []string{"claude-api"}, Spend: kernel.SpendPaid},
	}
	u, err := f.RecordUnavailable(id, "code", factory.Unavailable{Agent: "claude", Cause: kernel.CauseQuota}, kernel.Unavailability{})
	if err != nil {
		t.Fatal(err)
	}
	// The backup's session runs at the station (the lease leasedStory took
	// stands for it).
	before := *snapshot(t, f).Items[id].Lease
	until, _ := time.Parse(time.RFC3339, u.Until)
	clock.Store(until.Add(time.Second).UnixMilli())
	d := &Driver{Factory: f, Control: t.TempDir()}
	s := snapshot(t, f)
	st := kernel.Station{Agent: "claude", Role: "developer", Worktree: true}
	if !d.recoverAgents(t.Context(), pol, s, s.Items[id], wantedAgents(&pol.Process, st)) {
		t.Fatal("claude did not recover")
	}
	s = snapshot(t, f)
	if l := s.Items[id].Lease; l == nil || l.Epoch != before.Epoch || l.Owner != before.Owner || l.Session != before.Session {
		t.Fatalf("the running session's lease changed: %+v, was %+v", l, before)
	}
	host, _ := os.Hostname()
	if sel := SelectItem(&pol.Process, s, s.Items[id], st, nil, everything, s.Cooling(host, f.Now())); sel.Chosen != "claude" || sel.Fallback {
		t.Fatalf("the next selection: %+v", sel)
	}
}

// wantedAgents lists a performed station's agents with their backups and
// a judged station's roster entries with theirs.
func TestWantedAgents(t *testing.T) {
	p := &kernel.Process{}
	p.Agents = map[string]kernel.Agent{
		"claude": {SuitedTo: []string{"code"}, MaxRisk: "high", Backup: []string{"claude-api"}},
		"gemini": {Backup: []string{"gemini-grok"}},
	}
	p.Rosters = map[string][]string{"code-review": {"gemini"}}
	p.Gates = map[string]kernel.Gate{"review": {Kind: "judge", Roster: "code-review"}}
	got := wantedAgents(p, kernel.Station{Agent: "claude", Worktree: true})
	if strings.Join(got, ",") != "claude,claude-api" {
		t.Fatalf("performed: %v", got)
	}
	if got := wantedAgents(p, kernel.Station{Gates: []string{"review"}}); strings.Join(got, ",") != "gemini,gemini-grok" {
		t.Fatalf("judged: %v", got)
	}
}
