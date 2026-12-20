package web

import (
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/frame"
	"github.com/orbelle/satelle/v2/internal/testutil"
)

func workersFrame(t *testing.T) (frame.Frame, time.Time) {
	t.Helper()
	f, err := factory.InitOwned(testutil.TempDir(t), "my-repo", factory.Owner{Name: "bob", OSUser: "bob"})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 20, 9, 0, 0, 0, time.UTC)
	f.Clock = func() time.Time { return now }
	primary := &factory.DriverStatus{Build: "release", Agents: []factory.ReportedAgent{{Agent: "claude", Availability: "available"},
		{Agent: "gemini", Availability: "available"}, {Agent: "qwen", Availability: "available"}}}
	if _, err := f.ClaimDriver("satelle", factory.DriverClaim{Host: "home", Version: "2.1.0", Report: primary}); err != nil {
		t.Fatal(err)
	}
	limit := 2
	reports := map[string][]factory.ReportedAgent{
		"home": {{Agent: "claude", Availability: "available"}, {Agent: "gemini", Availability: "available"},
			{Agent: "pi", Availability: "available"}},
		"nuc": {{Agent: "claude", Availability: "available"},
			{Agent: "gemini", Availability: "cooling", Until: "2026-12-20T10:00:00Z", Cause: "signed out"},
			{Agent: "pi", Availability: "missing", Cause: "not installed (pi not found)"},
			{Agent: "qwen", Availability: "cooling", Until: "2026-12-20T11:00:00Z", Cause: "quota"}},
	}
	for _, host := range []string{"home", "nuc"} {
		if err := f.ReportDriver("satelle", factory.DriverClaim{Host: host, MaxParallel: &limit, HostAgents: reports[host]}); err != nil {
			t.Fatal(err)
		}
	}
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	return frame.Build(s, frame.Settings{Now: now}), now
}

func agentRow(t *testing.T, agents, agent string) string {
	t.Helper()
	m := regexp.MustCompile(`(?s)<tr[^>]*><td class="name">` + agent + `</td>.*?</tr>`).FindString(agents)
	if m == "" {
		t.Fatalf("no row for %s:\n%s", agent, agents)
	}
	return m
}

func TestAC1EachAgentRowShowsItsAvailabilityOnEachJoinedWorkerNamingIt(t *testing.T) {
	fr, now := workersFrame(t)
	if len(fr.Workers) != 2 || fr.Workers[0].Host != "home" || fr.Workers[1].Host != "nuc" {
		t.Fatalf("AC1: status --json carries workers %+v", fr.Workers)
	}
	agents := panel(t, renderFactory(t, FactoryOf("home", fr, now)), "agents")
	for agent, want := range map[string][]string{
		"claude": {`<span class="host">home</span>: <span class="tone-running">available</span>`, `<span class="host">nuc</span>: <span class="tone-running">available</span>`},
		"gemini": {`<span class="host">home</span>: <span class="tone-running">available</span>`,
			`<span class="host">nuc</span>: <span class="tone-held">cooling</span> (until 2026-12-20T10:00:00Z (signed out))`},
		"pi":   {`<span class="host">nuc</span>: <span class="tone-held">missing</span> (not installed (pi not found))`},
		"qwen": {`<span class="host">home</span>: <span class="tone-held">missing</span> (not in this worker&#39;s report)`},
	} {
		row := agentRow(t, agents, agent)
		for _, w := range want {
			if !strings.Contains(row, w) {
				t.Errorf("AC1: %s's row lacks %q:\n%s", agent, w, row)
			}
		}
	}
	if !strings.Contains(agents, "on each worker as it reported them (home, nuc)") {
		t.Errorf("AC1: the panel does not say whose reports the workers column shows:\n%s", agents)
	}
}

func TestAC2AnAgentEveryReportingWorkerReportsAvailableIsGreen(t *testing.T) {
	fr, now := workersFrame(t)
	row := agentRow(t, panel(t, renderFactory(t, FactoryOf("home", fr, now)), "agents"), "claude")
	if !strings.HasPrefix(row, `<tr class="rollup rollup-green">`) {
		t.Errorf("AC2: claude, available on home and nuc, is not green:\n%s", row)
	}
}

func TestAC3AnAgentSomeWorkersReportUnavailableOrMissingIsYellowNamingThemAndTheirReasons(t *testing.T) {
	fr, now := workersFrame(t)
	agents := panel(t, renderFactory(t, FactoryOf("home", fr, now)), "agents")
	for agent, reason := range map[string]string{
		"gemini": "unavailable on nuc cooling (until 2026-12-20T10:00:00Z (signed out))",
		"pi":     "unavailable on nuc missing (not installed (pi not found))",
	} {
		row := agentRow(t, agents, agent)
		if !strings.HasPrefix(row, `<tr class="rollup rollup-yellow">`) {
			t.Errorf("AC3: %s, down on one of two workers, is not yellow:\n%s", agent, row)
		}
		if !strings.Contains(row, "available on 1 of 2 reporting workers; "+reason) {
			t.Errorf("AC3: %s's row does not name the worker and reason %q:\n%s", agent, reason, row)
		}
	}
}

func TestAC4AnAgentNoReportingWorkerReportsAvailableIsRed(t *testing.T) {
	fr, now := workersFrame(t)
	row := agentRow(t, panel(t, renderFactory(t, FactoryOf("home", fr, now)), "agents"), "qwen")
	if !strings.HasPrefix(row, `<tr class="rollup rollup-red">`) {
		t.Errorf("AC4: qwen, missing on home and cooling on nuc, is not red:\n%s", row)
	}
}

func TestAC5EachColourIsAlsoStatedInWords(t *testing.T) {
	fr, now := workersFrame(t)
	agents := panel(t, renderFactory(t, FactoryOf("home", fr, now)), "agents")
	for agent, words := range map[string]string{
		"claude": "green: available on every reporting worker (2 of 2)",
		"gemini": "yellow: available on 1 of 2 reporting workers",
		"qwen":   "red: available on no reporting worker (0 of 2)",
	} {
		if row := agentRow(t, agents, agent); !strings.Contains(row, words) {
			t.Errorf("AC5: %s's row does not state its colour in words %q:\n%s", agent, words, row)
		}
	}
}
