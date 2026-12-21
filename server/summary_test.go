package server_test

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strconv"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/hub"
	"github.com/orbelle/satelle/v2/internal/reqtrace"
	"github.com/orbelle/satelle/v2/server/metrics"
)

func (e *env) postCommand(token string, c hub.Command) (int, hub.Reply) {
	e.t.Helper()
	body, _ := json.Marshal(c)
	req, _ := http.NewRequest("POST", e.ts.URL+"/v1/command", bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	resp := e.do(req)
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	var rep hub.Reply
	_ = json.Unmarshal(raw, &rep)
	return resp.StatusCode, rep
}

func summaryRoute(t *testing.T, s metrics.Summary, route string) metrics.RouteSummary {
	t.Helper()
	i := slices.IndexFunc(s.Routes, func(r metrics.RouteSummary) bool { return r.Route == route })
	if i < 0 {
		t.Fatalf("no route %s in %+v", route, s.Routes)
	}
	return s.Routes[i]
}

func checkSummary(t *testing.T, where string, raw json.RawMessage, committed, refused, mcpCalls uint64) {
	t.Helper()
	var spans map[string]metrics.Summary
	var fields map[string]struct {
		Routes []map[string]any `json:"routes"`
	}
	if err := json.Unmarshal(raw, &spans); err != nil {
		t.Fatalf("AC3: %s summary %s: %v", where, raw, err)
	}
	if err := json.Unmarshal(raw, &fields); err != nil {
		t.Fatalf("AC3: %s summary %s: %v", where, raw, err)
	}
	for _, span := range []string{"last_5m", "last_60m"} {
		s, ok := spans[span]
		if !ok {
			t.Fatalf("AC3: %s has no %s: %s", where, span, raw)
		}
		if len(fields[span].Routes) != len(s.Routes) || len(s.Routes) == 0 {
			t.Fatalf("AC3: %s %s: routes %s", where, span, raw)
		}
		for _, r := range fields[span].Routes {
			for _, key := range []string{"cpu_seconds", "gc_cpu_seconds"} {
				if _, ok := r[key].(float64); !ok {
					t.Errorf("AC3: %s %s: route %v has no %s", where, span, r["route"], key)
				}
			}
		}
		command := summaryRoute(t, s, "POST /v1/command")
		if command.Statuses["200"] != committed || command.Statuses["409"] != refused || command.Requests != committed+refused {
			t.Errorf("AC3: %s %s: POST /v1/command %+v, want %d 200 and %d 409", where, span, command, committed, refused)
		}
		if s.Commands[reqtrace.Committed] != committed || s.Commands[reqtrace.Refused] != refused || s.Refusals["unknown-op 409"] != refused || len(s.Refusals) != 1 {
			t.Errorf("AC3: %s %s: commands %v, refusals %v", where, span, s.Commands, s.Refusals)
		}
		if m := summaryRoute(t, s, "POST /mcp list_factories"); m.Statuses["200"] != mcpCalls || m.Requests != mcpCalls {
			t.Errorf("AC3: %s %s: POST /mcp list_factories %+v, want %d calls", where, span, m, mcpCalls)
		}
		var cpu float64
		for _, r := range s.Routes {
			cpu += r.CPUSeconds
			for _, step := range metrics.SummarySteps {
				if _, ok := r.Steps[step]; !ok {
					t.Errorf("AC3: %s %s: %s has no step %s", where, span, r.Route, step)
				}
			}
		}
		if cpu <= 0 || s.ProcessCPUSeconds <= 0 || s.HeapInUseBytes == 0 {
			t.Errorf("AC3: %s %s: request CPU %v, process CPU %v, heap %d", where, span, cpu, s.ProcessCPUSeconds, s.HeapInUseBytes)
		}
	}
}

func TestAC1AC2AC3HealthzAndTheMCPStatusToolCountCommandsAndCalls(t *testing.T) {
	e, _ := readEnv(t)
	person, _ := e.accessToken(bob)
	const committed, refused, mcpCalls = 3, 2, 4
	var raised []string
	for i := range committed {
		status, rep := e.postCommand(person, hub.Command{Op: "story.new", Story: &factory.StoryFile{Title: "counted " + strconv.Itoa(i)}})
		if status != 200 || rep.Result == nil {
			t.Fatalf("story.new: %d %+v", status, rep)
		}
		raised = append(raised, rep.Result.ID)
	}
	for range refused {
		if status, rep := e.postCommand(person, hub.Command{Op: "no.such.op"}); status != 409 {
			t.Fatalf("no.such.op: %d %+v", status, rep)
		}
	}
	reader := e.readToken(bob.Subject, readFactory)
	for range mcpCalls {
		e.ok(reader, "list_factories", nil)
	}

	status, h, body := e.healthz()
	if status != 200 {
		t.Fatalf("AC1: /healthz %d %s", status, body)
	}
	var healthz struct {
		Summary json.RawMessage `json:"summary"`
	}
	if err := json.Unmarshal([]byte(body), &healthz); err != nil {
		t.Fatalf("AC1: /healthz %s: %v", body, err)
	}
	if len(h.Summary) != 2 {
		t.Fatalf("AC1: /healthz summary %s", healthz.Summary)
	}
	checkSummary(t, "/healthz", healthz.Summary, committed, refused, mcpCalls)
	noneIn(t, "AC1: /healthz", body, append(raised, person, reader, "bob", bob.Subject, bob.Email, e.data)...)

	v := e.ok(reader, "get_diagnostics", nil)
	raw, err := json.Marshal(v["summary"])
	if err != nil {
		t.Fatalf("AC2: get_diagnostics summary %v: %v", v["summary"], err)
	}
	checkSummary(t, "get_diagnostics", raw, committed, refused, mcpCalls)
}
