package tui

import (
	"context"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/frame"
)

func phasesFixture(visits int) *factory.Phases {
	return &factory.Phases{From: "2026-12-11T12:00:00Z", To: "2026-12-18T12:00:00Z", Window: "7d", Done: 2,
		Lead:   factory.Spread{Count: 2, MedianMinutes: 110, P90Minutes: 150, TotalMinutes: 220},
		Rounds: factory.CountSpread{Count: 2, Median: 1.5, P90: 2},
		Totals: map[string]float64{factory.PhaseSlotWait: 70, factory.PhaseAgent: 80},
		Stations: []factory.PhaseStation{
			{Workflow: "delivery", Station: "code", Kind: factory.StationPerformer, Visits: 4, WaitLabel: "waiting for a slot", WorkLabel: "agent",
				Wait: factory.Spread{Count: 4, MedianMinutes: 20, P90Minutes: 30, TotalMinutes: 80}, Work: factory.Spread{Count: 4, MedianMinutes: 25, P90Minutes: 30, TotalMinutes: 100}},
			{Workflow: "delivery", Station: "unit", Kind: factory.StationGate, Visits: visits, WaitLabel: "waiting for the gate", WorkLabel: "gate",
				Wait: factory.Spread{Count: visits, MedianMinutes: 6, P90Minutes: 29, TotalMinutes: 42}, Work: factory.Spread{Count: visits, MedianMinutes: 1, P90Minutes: 2, TotalMinutes: 5}},
		},
		Slowest: []factory.StoryPhases{{ID: "sto_b", LeadMinutes: 150, Rounds: 2, Phases: map[string]float64{factory.PhaseAgent: 50}}},
		Returns: []factory.ReturnReason{{Gate: "unit", Finding: "unit:test", Count: 2}}}
}

func TestAC5TheFlowViewShowsTheSamePerStationFigures(t *testing.T) {
	f := fixture()
	f.Phases = phasesFixture(4)
	v := View{}
	for _, want := range []string{"Activity [Approvals] Flow", "Activity Approvals [Flow]", "[Activity] Approvals Flow"} {
		v.key(f, '\t')
		if got := Render(f, v, 200, 0); !slices.Contains(got, want) {
			t.Fatalf("AC5: Tab gives %q, want %q", got[:min(len(got), 5)], want)
		}
	}
	v.key(f, '\t')
	v.key(f, '\t')
	got := Render(f, v, 200, 0)
	for _, line := range frame.PhaseLines(*f.Phases) {
		if !slices.Contains(got, line) {
			t.Fatalf("AC5: the flow view lacks %q:\n%s", line, strings.Join(got, "\n"))
		}
	}
	if !slices.Contains(got, "  delivery/code (performer, 4 visits): waiting for a slot median 20 p90 30 total 80 min; agent median 25 p90 30 total 100 min") {
		t.Fatalf("AC5: the code station row:\n%s", strings.Join(got, "\n"))
	}
	f.Phases = nil
	if got := Render(f, v, 200, 0); !slices.Contains(got, "No flow figures in this frame") {
		t.Fatalf("AC5: a frame without figures:\n%s", strings.Join(got, "\n"))
	}
}

type lockedWriter struct {
	mu sync.Mutex
	b  strings.Builder
}

func (w *lockedWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.b.Write(p)
}

func (w *lockedWriter) String() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.b.String()
}

func TestAC5TheFlowViewIsRefreshedOnChange(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	var mu sync.Mutex
	visits := 4
	read := func(bool) (frame.Frame, error) {
		mu.Lock()
		defer mu.Unlock()
		f := fixture()
		f.Phases = phasesFixture(visits)
		return f, nil
	}
	input, changed := make(chan byte), make(chan struct{})
	out := &lockedWriter{}
	done := make(chan error, 1)
	go func() {
		done <- loop(ctx, read, Options{}, false, signals{input: input, changed: changed}, out, func() (int, int) { return 200, 60 })
	}()
	waitFor := func(want string) {
		t.Helper()
		for !strings.Contains(out.String(), want) {
			select {
			case <-ctx.Done():
				t.Fatalf("AC5: never drew %q:\n%s", want, out.String())
			case <-time.After(5 * time.Millisecond):
			}
		}
	}
	waitFor("[Activity] Approvals Flow")
	input <- '\t'
	input <- '\t'
	waitFor("delivery/unit (gate, 4 visits)")
	mu.Lock()
	visits = 5
	mu.Unlock()
	changed <- struct{}{}
	waitFor("delivery/unit (gate, 5 visits)")
	input <- 'q'
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestAC4TheActivityViewShowsFlowLimitEventsAtTheTop(t *testing.T) {
	f := fixture()
	f.FlowLimits = []factory.FlowBreach{
		{Item: "sto_00000001", Limit: factory.LimitWait, Station: "code", Measured: "3h10m", Allowed: "2h", At: "2026-12-18T10:00:00Z"},
		{Item: "sto_1a2b3c4d", Limit: factory.LimitRounds, Station: "code", Measured: "6 rounds", Allowed: "5 rounds"},
	}
	got := Render(f, View{}, 200, 0)
	at := slices.Index(got, "Over flow limits (2)")
	if at < 0 || got[at+1] != "  sto_00000001 passed its wait at code limit: 3h10m against 2h (recorded 2026-12-18T10:00:00Z)" ||
		got[at+2] != "  sto_1a2b3c4d passed its rounds at code limit: 6 rounds against 5 rounds" {
		t.Fatalf("AC4: activity:\n%s", strings.Join(got, "\n"))
	}
	for i, line := range got {
		if strings.Contains(line, "Lease holder") && i < at {
			t.Fatalf("AC4: a story row precedes the flow limits:\n%s", strings.Join(got, "\n"))
		}
	}
	for i := range 7 {
		f.FlowLimits = append(f.FlowLimits, factory.FlowBreach{Item: "sto_x" + string(rune('a'+i)), Limit: factory.LimitLeadTime, Measured: "9h", Allowed: "8h"})
	}
	if got := Render(f, View{}, 200, 0); !slices.Contains(got, "  +4 more (satelle status --json, flow_limits)") {
		t.Fatalf("AC4: nine limit events:\n%s", strings.Join(got, "\n"))
	}
	f.FlowLimits = nil
	if got := Render(f, View{}, 200, 0); slices.ContainsFunc(got, func(l string) bool { return strings.HasPrefix(l, "Over flow limits") }) {
		t.Fatal("AC4: a flow limits section with none recorded")
	}
}
