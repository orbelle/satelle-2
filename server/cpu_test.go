package server_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/orbelle/satelle/v2/hub"
	"github.com/orbelle/satelle/v2/internal/reqtrace"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/server"
	"github.com/orbelle/satelle/v2/server/auth"
	"github.com/orbelle/satelle/v2/server/metrics"
)

type mixed struct {
	e                *env
	bearer, mcpToken string
	session          *http.Cookie
	page             string
}

func newMixed(t *testing.T) mixed {
	t.Helper()
	e, _ := readEnv(t)
	bearer, _ := e.accessToken(bob)
	return mixed{e: e, bearer: bearer, mcpToken: e.readToken(bob.Subject, readFactory), session: e.session(bob), page: "/f/" + readFactory}
}

func (m mixed) requests() map[string]func() *http.Request {
	url := m.e.ts.URL
	call, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": map[string]any{"name": "list_factories", "arguments": map[string]any{}}})
	return map[string]func() *http.Request{
		"GET /v1/snapshot": func() *http.Request {
			r, _ := http.NewRequest("GET", url+"/v1/snapshot", nil)
			r.Header.Set("Authorization", "Bearer "+m.bearer)
			return r
		},
		"POST /mcp list_factories": func() *http.Request {
			r, _ := http.NewRequest("POST", url+auth.MCPResourcePath, bytes.NewReader(call))
			r.Header.Set("Authorization", "Bearer "+m.mcpToken)
			r.Header.Set("Content-Type", "application/json")
			r.Header.Set("Accept", "application/json, text/event-stream")
			return r
		},
		"GET " + m.page: func() *http.Request {
			r, _ := http.NewRequest("GET", url+m.page, nil)
			r.AddCookie(m.session)
			return r
		},
		"GET " + server.HealthzPath: func() *http.Request {
			r, _ := http.NewRequest("GET", url+server.HealthzPath, nil)
			return r
		},
		"GET " + auth.ServerMetadataPath: func() *http.Request {
			r, _ := http.NewRequest("GET", url+auth.ServerMetadataPath, nil)
			return r
		},
	}
}

func send(r *http.Request) (int, error) {
	resp, err := noRedirect.Do(r)
	if err != nil {
		return 0, err
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	return resp.StatusCode, nil
}

func TestEveryRouteLogsOneLineWithItsStatusDurationAndCPUAC2(t *testing.T) {
	m := newMixed(t)
	line := regexp.MustCompile(`INFO request route="([^"]+)" status=(\d+) total=\S+ cpu=\S+ gc_cpu=\S+ `)
	for route, request := range m.requests() {
		before := len(m.e.logs.String())
		status, err := send(request())
		if err != nil || status >= 400 {
			t.Fatalf("AC2: %s: %d %v", route, status, err)
		}
		logged := line.FindAllStringSubmatch(m.e.logs.String()[before:], -1)
		if len(logged) != 1 || logged[0][1] != route || logged[0][2] != strconv.Itoa(status) {
			t.Errorf("AC2: %s logged %q", route, logged)
		}
	}
	before := len(m.e.logs.String())
	if status, _ := send(m.requests()["GET /v1/snapshot"]()); status != 200 {
		t.Fatal(status)
	}
	unknown, _ := http.NewRequest("GET", m.e.ts.URL+"/wp-login.php", nil)
	if status, _ := send(unknown); status != 404 {
		t.Fatalf("AC2: an unknown path answered %d", status)
	}
	if logged := line.FindAllStringSubmatch(m.e.logs.String()[before:], -1); len(logged) != 2 || logged[1][1] != metrics.UnmatchedRoute {
		t.Errorf("AC2: an unknown path is not logged as %q: %q", metrics.UnmatchedRoute, logged)
	}
}

func TestDiagnosticsReportCPUByRouteWithinTheProcessCPUAC3AC4(t *testing.T) {
	m := newMixed(t)
	requests := m.requests()
	_, before, _ := m.e.diagnostics(m.bearer)
	start := metrics.Process().CPUSeconds
	var wg sync.WaitGroup
	errs := make(chan error, 64)
	for range 8 {
		wg.Go(func() {
			for range 25 {
				for route, request := range requests {
					if status, err := send(request()); err != nil || status >= 400 {
						errs <- fmt.Errorf("%s: status %d: %v", route, status, err)
						return
					}
				}
			}
		})
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}
	spent := metrics.Process().CPUSeconds - start
	status, after, body := m.e.diagnostics(m.bearer)
	if status != 200 {
		t.Fatalf("AC3: %d %s", status, body)
	}
	cpu := func(d server.Diagnostics) map[string]metrics.RouteWindow {
		out := map[string]metrics.RouteWindow{}
		for _, r := range d.Requests["last_5m"] {
			out[r.Route] = r
		}
		return out
	}
	was, now := cpu(before), cpu(after)
	var sum float64
	for route := range requests {
		r := now[route]
		if r.Requests-was[route].Requests != 200 || r.CPUSeconds <= was[route].CPUSeconds {
			t.Errorf("AC4: %s: %d requests and %.4fs of CPU over the run", route, r.Requests-was[route].Requests, r.CPUSeconds-was[route].CPUSeconds)
		}
		if sixty := after.Requests["last_60m"]; len(sixty) == 0 {
			t.Errorf("AC3: no routes over the last 60 minutes")
		}
	}
	for route, r := range now {
		sum += r.CPUSeconds - was[route].CPUSeconds
	}
	if spent <= 0 || sum < 0.8*spent || sum > 1.2*spent {
		t.Errorf("AC4: the routes report %.4fs of CPU, the process spent %.4fs", sum, spent)
	}
	for _, span := range []string{"last_5m", "last_60m"} {
		u, ok := after.Usage[span]
		if !ok || u.CPUSeconds <= 0 || u.RequestCPUSeconds <= 0 {
			t.Errorf("AC3: usage %s %+v", span, u)
		}
		for _, o := range reqtrace.Outcomes {
			if _, ok := u.Commands[o]; !ok {
				t.Errorf("AC3: usage %s names no %s commands: %v", span, o, u.Commands)
			}
		}
	}
	if after.Heap.InUseBytes == 0 || after.Process.CPUSeconds <= 0 {
		t.Errorf("AC3: heap %+v, process %+v", after.Heap, after.Process)
	}
	for _, field := range []string{`"cpu_seconds"`, `"gc_cpu_seconds"`, `"in_use_bytes"`, `"commands"`, `"no-op"`} {
		if !strings.Contains(body, field) {
			t.Errorf("AC3: /v1/diagnostics carries no %s", field)
		}
	}
}

func TestCommandsAreCountedByOutcomeAC3(t *testing.T) {
	e := newEnv(t, emptyVolume(t), nil)
	token, _ := e.accessToken(bob)
	client := e.client(token)
	if _, err := client.Init(t.Context(), "press"); err != nil {
		t.Fatal(err)
	}
	if _, err := client.Command(t.Context(), hub.Command{Op: "principal.add", Item: "worker", Grant: &kernel.Principal{Roles: []string{"worker"}}}); err != nil {
		t.Fatal(err)
	}
	if _, err := client.Command(t.Context(), hub.Command{Op: "no.such.op"}); err == nil {
		t.Fatal("an unknown command was run")
	}
	_, d, body := e.diagnostics(token)
	u := d.Usage["last_5m"]
	if u.Commands[reqtrace.Committed] != 1 || u.Commands[reqtrace.Refused] != 1 || u.Commands[reqtrace.Shed] != 0 {
		t.Errorf("AC3: commands by outcome %v\n%s", u.Commands, body)
	}
	if lineWith(e.logs.String(), `route="POST /v1/command" status=200`, "outcome=committed") == "" {
		t.Errorf("AC2, AC3: a committed command's log line names no outcome:\n%s", e.logs.String())
	}
}
