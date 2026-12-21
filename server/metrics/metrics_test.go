package metrics

import (
	"bytes"
	"context"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/internal/reqtrace"
)

func TestRouteNamesTheEndpointAC1(t *testing.T) {
	for target, want := range map[string]string{
		"GET /v1/snapshot":                    "GET /v1/snapshot",
		"GET /v1/items/sto_1?at=3":            "GET /v1/items",
		"POST /v1/command":                    "POST /v1/command",
		"GET /v1/events?after=3":              "GET /v1/events",
		"GET /v1/events?after=3&wait=0":       "GET /v1/events",
		"GET /v1/events?after=3&wait=30s":     LongPollRoute,
		"BREW /v1/command":                    "OTHER /v1/command",
		"DELETE /v1/members/ada/roles/worker": "DELETE /v1/members",
	} {
		method, path, _ := strings.Cut(target, " ")
		if got := Route(httptest.NewRequest(method, path, nil)); got != want {
			t.Errorf("AC1: %s is route %q, want %q", target, got, want)
		}
	}
}

func TestLongestStepAC3(t *testing.T) {
	for _, c := range []struct {
		steps Steps
		want  string
	}{
		{Steps{Total: 6 * time.Second, Load: 5 * time.Second, Postgres: 5 * time.Second}, "load"},
		{Steps{Total: 6 * time.Second, Commit: 4 * time.Second}, "commit"},
		{Steps{Total: 6 * time.Second, Postgres: 5 * time.Second, outside: 5 * time.Second}, "postgres"},
		{Steps{Total: 6 * time.Second, Load: time.Second}, "serve"},
		{Steps{Total: 36 * time.Second, Held: 30 * time.Second, Load: 4 * time.Second}, "load"},
	} {
		if got, _ := c.steps.Longest(); got != c.want {
			t.Errorf("AC3: %+v: longest %s, want %s", c.steps, got, c.want)
		}
	}
}

func TestSlowRequestWarnsWithItsLongestStepAC3(t *testing.T) {
	var logs bytes.Buffer
	m := New(log.New(&logs, "", 0), false, 0, 0)
	m.finish("POST /v1/command", 200, Steps{Total: 6 * time.Second, Commit: 5 * time.Second, Postgres: 5 * time.Second, CPU: 40 * time.Millisecond, GC: time.Millisecond, Outcome: reqtrace.Committed})
	m.finish("GET /v1/snapshot", 200, Steps{Total: 2 * time.Second})
	m.finish("GET /v1/snapshot", 200, Steps{Total: 10 * time.Millisecond, CPU: 3 * time.Millisecond})
	m.finish(LongPollRoute, 200, Steps{Total: 30 * time.Second, Held: 30 * time.Second})
	want := "INFO request route=\"POST /v1/command\" status=200 total=6s cpu=40ms gc_cpu=1ms load=0s commit=5s postgres=5s held=0s outcome=committed\n" +
		"WARN slow request route=\"POST /v1/command\" total=6s: the longest step was commit (5s)\n" +
		"INFO request route=\"GET /v1/snapshot\" status=200 total=2s cpu=0s gc_cpu=0s load=0s commit=0s postgres=0s held=0s\n" +
		"INFO request route=\"GET /v1/snapshot\" status=200 total=10ms cpu=3ms gc_cpu=0s load=0s commit=0s postgres=0s held=0s\n" +
		"INFO request route=\"GET /v1/events?wait\" status=200 total=30s cpu=0s gc_cpu=0s load=0s commit=0s postgres=0s held=30s\n"
	if logs.String() != want {
		t.Errorf("AC1, AC3: logged\n%s\nwant\n%s", logs.String(), want)
	}
}

func TestExpositionAC2(t *testing.T) {
	m := New(nil, false, 0, 0)
	m.finish("GET /v1/snapshot", 200, Steps{Total: 30 * time.Millisecond})
	m.finish("GET /v1/snapshot", 200, Steps{Total: 2 * time.Second})
	m.ObserveLoad(20 * time.Millisecond)
	m.ObserveCommit(3 * time.Second)
	m.SetStateBytes(4096)
	m.polls.Add(2)
	var out bytes.Buffer
	m.Write(&out)
	for _, want := range []string{
		`satelle_request_duration_seconds_bucket{route="GET /v1/snapshot",le="0.025"} 0`,
		`satelle_request_duration_seconds_bucket{route="GET /v1/snapshot",le="0.05"} 1`,
		`satelle_request_duration_seconds_bucket{route="GET /v1/snapshot",le="2.5"} 2`,
		`satelle_request_duration_seconds_bucket{route="GET /v1/snapshot",le="+Inf"} 2`,
		`satelle_request_duration_seconds_sum{route="GET /v1/snapshot"} 2.03`,
		`satelle_request_duration_seconds_count{route="GET /v1/snapshot"} 2`,
		`satelle_ledger_load_duration_seconds_bucket{le="0.025"} 1`,
		`satelle_ledger_commit_duration_seconds_bucket{le="2.5"} 0`,
		`satelle_ledger_commit_duration_seconds_bucket{le="5"} 1`,
		"satelle_ledger_state_bytes 4096",
		"satelle_long_polls_open 2",
		"# TYPE satelle_go_heap_bytes gauge",
		"# TYPE satelle_go_gc_pause_seconds histogram",
		`satelle_go_gc_pause_seconds_bucket{le="+Inf"}`,
	} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("AC2: no %q in\n%s", want, out.String())
		}
	}
}

func TestRouteLabelsAreBounded(t *testing.T) {
	m := New(nil, false, 0, 0)
	for i := range maxRoutes + 10 {
		m.finish("GET /v1/x"+strings.Repeat("y", i), 404, Steps{})
	}
	if len(m.routes) != maxRoutes+1 {
		t.Errorf("%d route labels, want %d and %q", len(m.routes), maxRoutes, otherRoute)
	}
}

func TestMetricsAddressIsPrivateAC2(t *testing.T) {
	_, v4, _ := net.ParseCIDR("172.19.0.10/24")
	_, v6, _ := net.ParseCIDR("fdaa:0:1::2/64")
	_, public, _ := net.ParseCIDR("203.0.113.5/24")
	ifaces := []net.Addr{
		&net.IPNet{IP: net.ParseIP("172.19.0.10"), Mask: v4.Mask},
		&net.IPNet{IP: net.ParseIP("fdaa:0:1::2"), Mask: v6.Mask},
		&net.IPNet{IP: net.ParseIP("203.0.113.5"), Mask: public.Mask},
		&net.IPNet{IP: net.ParseIP("127.0.0.1"), Mask: net.CIDRMask(8, 32)},
	}
	lookup := func(host string) ([]net.IP, error) {
		if host == "fly-local-6pn" {
			return []net.IP{net.ParseIP("fdaa:0:1::2")}, nil
		}
		return []net.IP{net.ParseIP("203.0.113.5")}, nil
	}
	got, err := addresses("private:9091", ifaces, lookup)
	if err != nil || strings.Join(got, " ") != "172.19.0.10:9091 [fdaa:0:1::2]:9091" {
		t.Errorf("AC2: private:9091 is %v %v", got, err)
	}
	if got, err := addresses("fly-local-6pn:9091", ifaces, lookup); err != nil || len(got) != 1 || got[0] != "[fdaa:0:1::2]:9091" {
		t.Errorf("AC2: fly-local-6pn:9091 is %v %v", got, err)
	}
	if got, err := addresses("127.0.0.1:9091", ifaces, lookup); err != nil || got[0] != "127.0.0.1:9091" {
		t.Errorf("AC2: loopback is %v %v", got, err)
	}
	for _, refused := range []string{"0.0.0.0:9091", "[::]:9091", "203.0.113.5:9091", "public.example:9091", "9091"} {
		if got, err := addresses(refused, ifaces, lookup); err == nil {
			t.Errorf("AC2: %s serves /metrics on %v", refused, got)
		}
	}
	if _, err := addresses("private:9091", ifaces[2:3], lookup); err == nil {
		t.Error("AC2: private with no private address")
	}
}

func TestServeOnPrivateAddressAC2(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	ln.Close()
	m := New(nil, false, 0, 0)
	m.SetStateBytes(7)
	ctx, cancel := context.WithCancel(t.Context())
	var announced bytes.Buffer
	stop, err := Serve(ctx, addr, m.Handler(), &announced)
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	if !strings.Contains(announced.String(), "metrics listening on "+addr) {
		t.Errorf("AC2: %q", announced.String())
	}
	resp, err := http.Get("http://" + addr + "/metrics")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 || !strings.Contains(string(body), "satelle_ledger_state_bytes 7\n") || !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/plain; version=0.0.4") {
		t.Errorf("AC2: GET /metrics: %s %s\n%s", resp.Status, resp.Header.Get("Content-Type"), body)
	}
	cancel()
	deadline := time.Now().Add(5 * time.Second)
	for {
		if _, err := http.Get("http://" + addr + "/metrics"); err != nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the metrics listener outlived its context")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if _, err := Serve(t.Context(), "203.0.113.5:9091", m.Handler(), io.Discard); err == nil {
		t.Error("AC2: a public metrics address was served")
	}
}

func TestPanickingRequestEndsItsTraceAC1(t *testing.T) {
	var logs bytes.Buffer
	m := New(log.New(&logs, "", 0), true, time.Second, 5*time.Second)
	before := reqtrace.Open()
	handler := m.Requests(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { panic(http.ErrAbortHandler) }))
	func() {
		defer func() { _ = recover() }()
		handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("POST", "/v1/command", nil))
	}()
	if open := reqtrace.Open(); open != before {
		t.Errorf("AC1: %d traces open after a panicking request, want %d", open, before)
	}
}

func TestAuditMismatchesAreACounterByFactory(t *testing.T) {
	m := New(log.New(io.Discard, "", 0), false, 0, 0)
	m.AddAuditMismatches("hub_a", AuditCommit, 1)
	m.AddAuditMismatches("hub_b", AuditCommit, 2)
	m.AddAuditMismatches("hub_a", AuditCommit, 1)
	m.AddAuditMismatches("hub_b", AuditCommit, 0)
	m.AddAuditMismatches("hub_a", AuditNoop, 1)
	var b bytes.Buffer
	m.Write(&b)
	out := b.String()
	for _, want := range []string{
		"# TYPE satelle_ledger_audit_mismatches_total counter",
		`satelle_ledger_audit_mismatches_total{factory="hub_a",kind="commit"} 2`,
		`satelle_ledger_audit_mismatches_total{factory="hub_a",kind="noop"} 1`,
		`satelle_ledger_audit_mismatches_total{factory="hub_b",kind="commit"} 2`,
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("the metrics lack %q:\n%s", want, out)
		}
	}
}
