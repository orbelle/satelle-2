package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

var quickMix = Mix{Work: 900 * time.Millisecond, Renew: 300 * time.Millisecond, Pushes: 2, Observe: 400 * time.Millisecond, Batch: 3, Wait: 1, Sync: 300 * time.Millisecond, DriverRenew: time.Second}

func scratch(t *testing.T) *scratchHub {
	t.Helper()
	h, err := startScratchHub(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { h.Close() })
	return h
}

func quickLoad(h *scratchHub) LoadConfig {
	return LoadConfig{Hub: h.URL, Token: h.Token, Hosts: 2, Sessions: 2, Duration: 3 * time.Second, Member: scratchMember, Workflow: scratchWorkflow, Mix: quickMix, CommandP95: 2 * time.Second}
}

func route(res LoadResult, name string) (RouteReport, bool) {
	for _, r := range res.Routes {
		if r.Route == name {
			return r, true
		}
	}
	return RouteReport{}, false
}

func TestAC1LoadDrivesHostsAndSessionsThatClaimRenewPresentRecordGatesSyncAndLongPollAndReportsEventsPerHourP50P95AndErrors(t *testing.T) {
	h := scratch(t)
	var out bytes.Buffer
	res, err := LoadAndJudge(t.Context(), quickLoad(h), &out)
	if err != nil {
		t.Fatalf("AC1: %v\n%s", err, out.String())
	}
	res.Write(&out)
	for _, name := range []string{
		"POST /v1/command claim", "POST /v1/command renew", "POST /v1/command worktree", "POST /v1/command push",
		"POST /v1/command push.confirm", "POST /v1/command present", "POST /v1/command gate.results",
		"POST /v1/command observe.batch", "POST /v1/command driver.claim", "GET /v1/items", "GET /v1/events wait", "GET /v1/events sync", "PUT /v1/blobs",
	} {
		r, ok := route(res, name)
		if !ok || r.Count == 0 {
			t.Errorf("AC1: the load sent no %s:\n%s", name, out.String())
			continue
		}
		if r.P50 <= 0 || r.P95 < r.P50 {
			t.Errorf("AC1: %s reports p50 %s and p95 %s", name, r.P50, r.P95)
		}
	}
	for _, setup := range []string{"GET /v1/whoami", "GET /v1/snapshot", "POST /v1/command story.new", "POST /v1/command story.confirm", "GET /v1/events"} {
		if _, ok := route(res, setup); ok {
			t.Errorf("AC1: the measured routes include the setup's %s:\n%s", setup, out.String())
		}
	}
	if got := res.Ended.Sub(res.Began); got < quickLoad(h).Duration || got > quickLoad(h).Duration+10*time.Second {
		t.Errorf("AC1: the measured window lasted %s for a %s run", got, quickLoad(h).Duration)
	}
	if res.Presented == 0 || res.Events == 0 || res.PerHour <= 0 {
		t.Errorf("AC1: %d presented, %d events, %.0f events/h:\n%s", res.Presented, res.Events, res.PerHour, out.String())
	}
	if len(res.Failures) != 0 {
		t.Errorf("AC1: a load the scratch hub carries failed: %v\n%s", res.Failures, out.String())
	}
	for _, want := range []string{"events/h", "p50", "p95", "errors", "5xx", "POST /v1/command gate.results", "load: pass"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("AC1: the report does not show %q:\n%s", want, out.String())
		}
	}
}

func TestAC1PerfLoadTakesTheHubAddressTokenHostsSessionsAndDuration(t *testing.T) {
	h := scratch(t)
	token := t.TempDir() + "/token"
	if err := os.WriteFile(token, []byte(h.Token+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	code := LoadMain(t.Context(), []string{"-hub", h.URL, "-token-file", token, "-hosts", "1", "-sessions", "2", "-duration", "2s",
		"-member", scratchMember, "-workflow", scratchWorkflow, "-work", "700ms", "-renew", "300ms", "-observe", "300ms", "-wait", "1"}, &out)
	if code != 0 {
		t.Fatalf("AC1: perf load exited %d:\n%s", code, out.String())
	}
	for _, want := range []string{"1 host(s) x 2 session(s) for 2s against " + h.URL, "events/h", "load: pass"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("AC1: perf load does not print %q:\n%s", want, out.String())
		}
	}
	if code := LoadMain(t.Context(), []string{"-hosts", "2"}, &out); code != 2 {
		t.Errorf("AC1: perf load with no hub exited %d, want 2", code)
	}
}

type fakeFly struct {
	srv     *httptest.Server
	queries []string
	times   []string
	auth    atomic.Value
}

func newFakeFly(t *testing.T, utilisation, steal, balance string) *fakeFly {
	t.Helper()
	f := &fakeFly{}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.auth.Store(r.Header.Get("Authorization"))
		if r.URL.Path != "/prometheus/acme/api/v1/query" {
			http.Error(w, `{"status":"error","error":"no such path"}`, 404)
			return
		}
		q := r.URL.Query().Get("query")
		f.queries = append(f.queries, q)
		f.times = append(f.times, r.URL.Query().Get("time"))
		value := utilisation
		switch {
		case strings.Contains(q, `mode="steal"`):
			value = steal
		case strings.Contains(q, "balance"):
			value = balance
		}
		result := "[]"
		if value != "" {
			result = fmt.Sprintf(`[{"metric":{},"value":[%d,%q]}]`, time.Now().Unix(), value)
		}
		fmt.Fprintf(w, `{"status":"success","data":{"resultType":"vector","result":%s}}`, result)
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeFly) config() *FlyConfig {
	return &FlyConfig{App: "satelle-hub", Org: "acme", Token: "FlyV1 fm2_test", Endpoint: f.srv.URL + "/prometheus/{org}", Baseline: SharedCPUBaseline}
}

func TestAC2LoadReadsTheAppsCPUStealAndQuotaBalanceFromFlysMetrics(t *testing.T) {
	fly := newFakeFly(t, "0.031", "0.004", "1520.5")
	cpu, err := fly.config().Read(t.Context(), time.Now().Add(-10*time.Minute), time.Now())
	if err != nil {
		t.Fatalf("AC2: %v", err)
	}
	if cpu.Utilisation != 0.031 || cpu.Steal != 0.004 || !cpu.HasBalance || cpu.Balance != 1520.5 {
		t.Errorf("AC2: read %+v", cpu)
	}
	if got := fly.auth.Load(); got != "FlyV1 fm2_test" {
		t.Errorf("AC2: Fly was sent authorization %q", got)
	}
	for _, q := range fly.queries {
		if !strings.Contains(q, `app="satelle-hub"`) || !strings.Contains(q, "[600s]") {
			t.Errorf("AC2: the query %q does not read the app over the run", q)
		}
		if strings.Contains(q, "count by") && !strings.Contains(q, "count by (instance, cpu_id) (fly_instance_cpu{") {
			t.Errorf("AC2: the query %q does not count the vCPUs by Fly's cpu_id label", q)
		}
	}
	if !strings.Contains(fly.queries[0], "count by (instance, cpu_id)") {
		t.Errorf("AC2: the utilisation query %q is not divided by the app's vCPUs", fly.queries[0])
	}
	empty := newFakeFly(t, "", "", "")
	if _, err := empty.config().Read(t.Context(), time.Now().Add(-time.Minute), time.Now()); err == nil {
		t.Error("AC2: a run Fly reported no CPU for was read as a measurement")
	}
}

type failingRoute struct {
	op   string
	hits atomic.Int64
}

func failOne(t *testing.T, h *scratchHub, op string) (*httptest.Server, *failingRoute) {
	t.Helper()
	target, err := url.Parse(h.URL)
	if err != nil {
		t.Fatal(err)
	}
	proxy := httputil.NewSingleHostReverseProxy(target)
	f := &failingRoute{op: op}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "POST" && r.URL.Path == "/v1/command" {
			var body bytes.Buffer
			if _, err := body.ReadFrom(r.Body); err != nil {
				t.Error(err)
			}
			var c struct {
				Op string `json:"op"`
			}
			_ = json.Unmarshal(body.Bytes(), &c)
			if c.Op == f.op && f.hits.Add(1) == 1 {
				http.Error(w, `{"error":"injected"}`, http.StatusBadGateway)
				return
			}
			r.Body = io.NopCloser(bytes.NewReader(body.Bytes()))
			r.ContentLength = int64(body.Len())
		}
		proxy.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	return srv, f
}

func failureNaming(res LoadResult, prefix string) string {
	for _, f := range res.Failures {
		if strings.HasPrefix(f, prefix) {
			return f
		}
	}
	return ""
}

func TestAC2LoadFailsWhenMeanCPUExceedsTheBaselineAnyRequestFailsOrACommandP95ExceedsItsBound(t *testing.T) {
	h := scratch(t)
	t.Run("cpu", func(t *testing.T) {
		cfg := quickLoad(h)
		cfg.Fly = newFakeFly(t, "0.2", "0.01", "0").config()
		var out bytes.Buffer
		res, err := LoadAndJudge(t.Context(), cfg, &out)
		if err != nil {
			t.Fatalf("AC2: %v", err)
		}
		f := failureNaming(res, "cpu:")
		if f == "" || !strings.Contains(f, "satelle-hub") || !strings.Contains(f, "20.0%") || !strings.Contains(f, "6.2%") {
			t.Errorf("AC2: a mean utilisation over the baseline failed as %v", res.Failures)
		}
		res.Write(&out)
		if !strings.Contains(out.String(), "steal 1.0%") || !strings.Contains(out.String(), "quota balance 0.0") {
			t.Errorf("AC2: the report does not show the steal and quota balance:\n%s", out.String())
		}
	})
	t.Run("within the baseline", func(t *testing.T) {
		cfg := quickLoad(h)
		fly := newFakeFly(t, "0.05", "0", "")
		cfg.Fly = fly.config()
		res, err := LoadAndJudge(t.Context(), cfg, &bytes.Buffer{})
		if err != nil {
			t.Fatalf("AC2: %v", err)
		}
		if len(res.Failures) != 0 {
			t.Errorf("AC2: a run within the baseline failed: %v", res.Failures)
		}
		for _, at := range fly.times {
			if at != strconv.FormatInt(res.Ended.Unix(), 10) {
				t.Errorf("AC2: Fly was read at %s, not at the measured window's end %d", at, res.Ended.Unix())
			}
		}
	})
	t.Run("5xx", func(t *testing.T) {
		srv, f := failOne(t, h, "present")
		cfg := quickLoad(h)
		cfg.Hub = srv.URL
		res, err := LoadAndJudge(t.Context(), cfg, &bytes.Buffer{})
		if err != nil {
			t.Fatalf("AC2: %v", err)
		}
		if got := failureNaming(res, "5xx:"); f.hits.Load() == 0 || !strings.Contains(got, "POST /v1/command present") {
			t.Errorf("AC2: a 502 on present failed as %v", res.Failures)
		}
	})
	t.Run("p95", func(t *testing.T) {
		cfg := quickLoad(h)
		cfg.CommandP95 = time.Nanosecond
		res, err := LoadAndJudge(t.Context(), cfg, &bytes.Buffer{})
		if err != nil {
			t.Fatalf("AC2: %v", err)
		}
		if got := failureNaming(res, "p95: POST /v1/command claim"); got == "" {
			t.Errorf("AC2: a command p95 over its bound failed as %v", res.Failures)
		}
		if got := failureNaming(res, "p95: GET /v1/events wait"); got != "" {
			t.Errorf("AC2: the long poll, which waits by design, was held to the command bound: %s", got)
		}
	})
}

func TestAC2PerfLoadExitsOneNamingTheFailure(t *testing.T) {
	h := scratch(t)
	dir := t.TempDir()
	if err := os.WriteFile(dir+"/token", []byte(h.Token), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dir+"/fly", []byte("fm2_test"), 0o600); err != nil {
		t.Fatal(err)
	}
	fly := newFakeFly(t, "0.5", "0", "")
	var out bytes.Buffer
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	code := LoadMain(ctx, []string{"-hub", h.URL, "-token-file", dir + "/token", "-hosts", "1", "-sessions", "1", "-duration", "1s",
		"-work", "500ms", "-wait", "1", "-fly-app", "satelle-hub", "-fly-org", "acme", "-fly-token-file", dir + "/fly",
		"-fly-metrics", fly.srv.URL + "/prometheus/{org}", "-fly-settle", "0s"}, &out)
	if code != 1 || !strings.Contains(out.String(), "load: FAIL cpu: satelle-hub used 50.0%") {
		t.Errorf("AC2: perf load exited %d:\n%s", code, out.String())
	}
	if got := fly.auth.Load(); got != "Bearer fm2_test" {
		t.Errorf("AC2: Fly was sent authorization %q", got)
	}
}

func TestAC4TheBaselineAtTwoHostsOfThreeSessionsIsRecordedAndPassed(t *testing.T) {
	run, err := os.ReadFile("testdata/baseline-2x3.txt")
	if err != nil {
		t.Fatalf("AC4: %v", err)
	}
	hosting, err := os.ReadFile("../../docs/HOSTING.md")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"2 host(s) x 3 session(s) for 10m0s", "207 event(s) in 10m0s: 1242 events/h", "load: pass"} {
		if !strings.Contains(string(run), want) {
			t.Errorf("AC4: the recorded baseline does not show %q:\n%s", want, run)
		}
	}
	for _, want := range []string{"#### Baseline", "-hosts 2\n-sessions 3 -duration 10m", "1,242 events\nper hour"} {
		if !strings.Contains(string(hosting), want) {
			t.Errorf("AC4: HOSTING's baseline does not state %q", want)
		}
	}
}
