package metrics

import (
	"strconv"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/internal/reqtrace"
)

func TestSummaryCountsRoutesStatusesStepsAndCommandsAC1(t *testing.T) {
	at := time.Date(2026, 12, 21, 5, 0, 30, 0, time.UTC)
	m := New(nil, false, 0, 0)
	m.Now = func() time.Time { return at }
	m.started = at.Add(-2 * time.Hour)
	for range 3 {
		m.finish("POST /v1/command", 200, Steps{Total: 40 * time.Millisecond, Load: 8 * time.Millisecond, Commit: 20 * time.Millisecond,
			Postgres: 20 * time.Millisecond, CPU: 3 * time.Millisecond, GC: time.Millisecond, Outcome: reqtrace.Committed})
	}
	m.finish("POST /v1/command", 409, Steps{Total: 2 * time.Second, CPU: time.Millisecond, Outcome: reqtrace.Refused, Refusal: "story.claim 409 fenced"})
	m.finish("POST /v1/command", 503, Steps{Total: time.Millisecond, Outcome: reqtrace.Shed})
	m.finish("POST /v1/command", 200, Steps{Total: time.Millisecond, Outcome: reqtrace.Noop})
	m.finish("GET /v1/snapshot", 404, Steps{Total: time.Millisecond, Held: 30 * time.Second})
	at = at.Add(10 * time.Minute)
	m.finish("GET /v1/snapshot", 200, Steps{Total: time.Millisecond})

	recent, hour := m.Summary(5*time.Minute), m.Summary(time.Hour)
	if len(recent.Routes) != 1 || recent.Routes[0].Route != "GET /v1/snapshot" || recent.Routes[0].Requests != 1 {
		t.Fatalf("AC1: the last 5 minutes hold only the later snapshot: %+v", recent.Routes)
	}
	if recent.Commands[reqtrace.Committed] != 0 || len(recent.Refusals) != 0 {
		t.Errorf("AC1: the last 5 minutes count no command: %+v %+v", recent.Commands, recent.Refusals)
	}
	if len(hour.Routes) != 2 {
		t.Fatalf("AC1: the last hour holds both routes: %+v", hour.Routes)
	}
	command, snapshot := hour.Routes[1], hour.Routes[0]
	if command.Route != "POST /v1/command" || command.Requests != 6 {
		t.Fatalf("AC1: %+v", command)
	}
	for status, want := range map[string]uint64{"200": 4, "409": 1, "503": 1} {
		if command.Statuses[status] != want {
			t.Errorf("AC1: status %s counted %d, want %d: %v", status, command.Statuses[status], want, command.Statuses)
		}
	}
	if snapshot.Statuses["404"] != 1 || snapshot.Statuses["200"] != 1 || snapshot.Statuses["409"] != 0 {
		t.Errorf("AC1: the rest of the statuses are counted by code: %v", snapshot.Statuses)
	}
	for _, step := range SummarySteps {
		if _, ok := command.Steps[step]; !ok {
			t.Errorf("AC1: no step %s in %v", step, command.Steps)
		}
	}
	if q := command.Steps[StepTotal]; q.MedianSeconds != 0.05 || q.P95Seconds != 2 {
		t.Errorf("AC1: total median and p95 %+v", q)
	}
	if q := command.Steps[StepCommit]; q.MedianSeconds != 0 || q.P95Seconds != 0.02 {
		t.Errorf("AC1: commit median and p95 %+v", q)
	}
	if q := snapshot.Steps[StepHeld]; q.P95Seconds != 30 {
		t.Errorf("AC1: held p95 %+v", q)
	}
	if command.CPUSeconds != 0.01 || command.GCCPUSeconds != 0.003 {
		t.Errorf("AC1: CPU %v and GC CPU %v", command.CPUSeconds, command.GCCPUSeconds)
	}
	for outcome, want := range map[string]uint64{reqtrace.Committed: 3, reqtrace.Refused: 1, reqtrace.Shed: 1, reqtrace.Noop: 1, reqtrace.Unavailable: 0} {
		if got, ok := hour.Commands[outcome]; !ok || got != want {
			t.Errorf("AC1: %s commands %d, want %d: %v", outcome, got, want, hour.Commands)
		}
	}
	if hour.Refusals["story.claim 409 fenced"] != 1 || len(hour.Refusals) != 1 {
		t.Errorf("AC1: refusals by reason %v", hour.Refusals)
	}
	if hour.HeapInUseBytes == 0 {
		t.Error("AC1: no heap in use")
	}
}

func TestSummaryProcessCPUSpansTheWindowAC1(t *testing.T) {
	at := time.Now()
	m := New(nil, false, 0, 0)
	m.Now = func() time.Time { return at }
	m.started = at.Add(-time.Minute)
	deadline := time.Now().Add(50 * time.Millisecond)
	for time.Now().Before(deadline) {
	}
	if s := m.Summary(5 * time.Minute); s.ProcessCPUSeconds < 0.04 {
		t.Errorf("AC1: a process younger than the window reports all its CPU: %v", s.ProcessCPUSeconds)
	}
	m.started = at.Add(-2 * time.Hour)
	before := m.Summary(time.Hour).ProcessCPUSeconds
	if before > 0.04 {
		t.Errorf("AC1: an older process reports only the CPU since the window's first reading: %v", before)
	}
}

func TestSummaryRefusalReasonsAreCappedAC1(t *testing.T) {
	at := time.Date(2026, 12, 21, 5, 0, 30, 0, time.UTC)
	m := New(nil, false, 0, 0)
	m.Now = func() time.Time { return at }
	for minute := range 3 {
		for i := range maxRefusals + 10 {
			reason := "story.claim 409 " + strconv.Itoa(minute) + "-" + strconv.Itoa(i)
			m.finish("POST /v1/command", 409, Steps{Total: time.Millisecond, Outcome: reqtrace.Refused, Refusal: reason})
		}
		at = at.Add(time.Minute)
	}
	for i := range m.rolling.slots {
		if n := len(m.rolling.slots[i].refusals); n > maxRefusals+1 {
			t.Errorf("AC1: one minute holds %d refusal reasons, want at most %d and %q", n, maxRefusals, otherRefusal)
		}
	}
	hour := m.Summary(time.Hour)
	if len(hour.Refusals) > maxRefusals+1 || hour.Refusals[otherRefusal] == 0 {
		t.Errorf("AC1: the last hour names %d refusal reasons, want %d and %q", len(hour.Refusals), maxRefusals, otherRefusal)
	}
	var total uint64
	for _, n := range hour.Refusals {
		total += n
	}
	if want := uint64(3 * (maxRefusals + 10)); total != want || hour.Commands[reqtrace.Refused] != want {
		t.Errorf("AC1: %d refusals counted by reason and %d by outcome, want %d", total, hour.Commands[reqtrace.Refused], want)
	}
}
