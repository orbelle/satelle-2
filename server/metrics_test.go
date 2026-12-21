package server_test

import (
	"context"
	"net/http/httptest"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/orbelle/satelle/v2/hub"
	"github.com/orbelle/satelle/v2/internal/pgtest"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/server"
)

func scrape(t *testing.T, srv *server.Server) string {
	t.Helper()
	rec := httptest.NewRecorder()
	srv.Metrics.Handler().ServeHTTP(rec, httptest.NewRequest("GET", "/metrics", nil))
	if rec.Code != 200 {
		t.Fatalf("GET /metrics: %d", rec.Code)
	}
	return rec.Body.String()
}

func sample(t *testing.T, metrics, series string) float64 {
	t.Helper()
	for line := range strings.SplitSeq(metrics, "\n") {
		if rest, ok := strings.CutPrefix(line, series+" "); ok {
			v, err := strconv.ParseFloat(rest, 64)
			if err != nil {
				t.Fatalf("%s: %v", line, err)
			}
			return v
		}
	}
	t.Fatalf("no sample %s in:\n%s", series, metrics)
	return 0
}

func duration(t *testing.T, line, field string) time.Duration {
	t.Helper()
	m := regexp.MustCompile(`\b` + field + `=(\S+)`).FindStringSubmatch(line)
	if m == nil {
		t.Fatalf("no %s in %q", field, line)
	}
	d, err := time.ParseDuration(strings.TrimSuffix(m[1], ":"))
	if err != nil {
		t.Fatalf("%s in %q: %v", field, line, err)
	}
	return d
}

func lineWith(logs string, parts ...string) string {
	for line := range strings.SplitSeq(logs, "\n") {
		found := true
		for _, p := range parts {
			found = found && strings.Contains(line, p)
		}
		if found {
			return line
		}
	}
	return ""
}

func TestSlowedRequestIsMeasuredAC1AC2AC3AC4(t *testing.T) {
	u := pgtest.Schema(t)
	e := newEnv(t, emptyVolume(t), withDatabase(u, func(c *server.Config) {
		c.LogLevel = "debug"
		c.SlowRequest, c.WarnRequest = 200*time.Millisecond, 400*time.Millisecond
	}))
	t.Cleanup(func() { e.srv.Close() })
	token, _ := e.accessToken(bob)
	client := e.client(token)
	if _, err := client.Init(t.Context(), "press"); err != nil {
		t.Fatal(err)
	}
	id := e.srv.Ledger.ID()
	snap, err := client.Snapshot(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if line := lineWith(e.logs.String(), `INFO request route="GET /v1/snapshot" status=200 total=`); line == "" {
		t.Fatalf("AC1: a fast request is not logged:\n%s", e.logs.String())
	} else {
		for _, field := range []string{"total", "cpu", "gc_cpu", "load", "commit", "postgres", "held"} {
			duration(t, line, field)
		}
	}

	polling := make(chan error, 1)
	go func() {
		_, err := client.Events(context.Background(), snap.Position.Head.Seq, 20)
		polling <- err
	}()
	waitFor(t, func() bool { return sample(t, scrape(t, e.srv), "satelle_long_polls_open") == 1 })

	c := context.Background()
	conn, err := pgx.Connect(c, u)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(c)
	tx, err := conn.Begin(c)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(c, `SELECT seq FROM hub_heads WHERE factory = $1 FOR UPDATE`, id); err != nil {
		t.Fatal(err)
	}
	const slowed = 700 * time.Millisecond
	done := make(chan error, 1)
	go func() {
		_, err := client.Command(context.Background(), hub.Command{Op: "principal.add", Item: "worker", Grant: &kernel.Principal{Roles: []string{"worker"}}})
		done <- err
	}()
	waitFor(t, func() bool {
		var waiting int
		query(t, u, `SELECT count(*) FROM pg_stat_activity WHERE wait_event_type = 'Lock' AND query LIKE '%hub_heads%FOR UPDATE%'`, &waiting)
		return waiting > 0
	})
	time.Sleep(slowed)
	if err := tx.Rollback(c); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatalf("the slowed command: %v", err)
	}
	if err := <-polling; err != nil {
		t.Fatalf("the long poll: %v", err)
	}

	logs := e.logs.String()
	info := lineWith(logs, `INFO request route="POST /v1/command" status=200 total=`)
	if info == "" {
		t.Fatalf("AC1: the slowed command is not logged at info:\n%s", logs)
	}
	if total := duration(t, info, "total"); total < slowed {
		t.Errorf("AC1: total %s, slowed by %s: %q", total, slowed, info)
	}
	if commit := duration(t, info, "commit"); commit < slowed {
		t.Errorf("AC1: commit %s, the commit waited %s on the head row: %q", commit, slowed, info)
	}
	if pg := duration(t, info, "postgres"); pg < slowed {
		t.Errorf("AC1: postgres %s, the commit waited %s on Postgres: %q", pg, slowed, info)
	}
	duration(t, info, "load")
	if warn := lineWith(logs, `WARN slow request route="POST /v1/command"`); !strings.Contains(warn, "the longest step was commit") {
		t.Errorf("AC3: no warning naming the route and the commit as its longest step:\n%s", logs)
	}
	poll := lineWith(logs, `route="GET /v1/events?wait" status=200`)
	if poll == "" || duration(t, poll, "held") <= 0 {
		t.Errorf("AC1: the long poll's hold is not reported: %q", poll)
	}
	if lineWith(logs, `WARN slow request route="GET /v1/events?wait"`) != "" {
		t.Errorf("a long poll's hold is warned as slow:\n%s", logs)
	}

	metrics := scrape(t, e.srv)
	if n := sample(t, metrics, `satelle_request_duration_seconds_count{route="POST /v1/command"}`); n < 1 {
		t.Errorf("AC2: %v commands counted", n)
	}
	if n := sample(t, metrics, `satelle_request_duration_seconds_bucket{route="POST /v1/command",le="0.5"}`); n != 0 {
		t.Errorf("AC2: the slowed command in the 0.5s bucket: %v", n)
	}
	if sum := sample(t, metrics, `satelle_request_duration_seconds_sum{route="POST /v1/command"}`); sum < slowed.Seconds() {
		t.Errorf("AC2: command latency sum %v", sum)
	}
	if n := sample(t, metrics, `satelle_request_duration_seconds_count{route="GET /v1/events?wait"}`); n != 1 {
		t.Errorf("AC2: %v long polls counted", n)
	}
	if n := sample(t, metrics, "satelle_ledger_load_duration_seconds_count"); n < 1 {
		t.Errorf("AC2: %v state loads", n)
	}
	if sum := sample(t, metrics, "satelle_ledger_commit_duration_seconds_sum"); sum < slowed.Seconds() {
		t.Errorf("AC2: commit time sum %v", sum)
	}
	if n := sample(t, metrics, "satelle_ledger_state_bytes"); n <= 0 {
		t.Errorf("AC2: state size %v", n)
	}
	if n := sample(t, metrics, "satelle_go_heap_bytes"); n <= 0 {
		t.Errorf("AC2: heap %v", n)
	}
	sample(t, metrics, `satelle_go_gc_pause_seconds_bucket{le="+Inf"}`)
	sample(t, metrics, "satelle_go_gc_pause_seconds_count")
	if n := sample(t, metrics, "satelle_long_polls_open"); n != 0 {
		t.Errorf("AC2: %v long polls open after they ended", n)
	}
	for _, typ := range []string{
		"# TYPE satelle_request_duration_seconds histogram",
		"# TYPE satelle_ledger_load_duration_seconds histogram",
		"# TYPE satelle_ledger_commit_duration_seconds histogram",
		"# TYPE satelle_go_gc_pause_seconds histogram",
	} {
		if !strings.Contains(metrics, typ) {
			t.Errorf("AC2: no %q", typ)
		}
	}
}

func TestEveryRequestLogsAtInfoAC2(t *testing.T) {
	e := newEnv(t, volume(t), nil)
	token, _ := e.accessToken(bob)
	if code, _ := e.bearer("/v1/snapshot", token); code != 200 {
		t.Fatalf("snapshot: %d", code)
	}
	if lineWith(e.logs.String(), `INFO request route="GET /v1/snapshot" status=200 total=`, " cpu=") == "" {
		t.Errorf("AC2: a fast request is not logged at info level with its CPU:\n%s", e.logs.String())
	}
	if e.srv.Metrics.Slow != time.Second || e.srv.Metrics.Warn != 5*time.Second {
		t.Errorf("AC1, AC3: thresholds %s and %s, want 1s and 5s", e.srv.Metrics.Slow, e.srv.Metrics.Warn)
	}
	if resp, _ := e.get(server.InfoPath, nil); resp.StatusCode != 200 {
		t.Fatalf("info: %s", resp.Status)
	}
	metrics := scrape(t, e.srv)
	if n := sample(t, metrics, `satelle_request_duration_seconds_count{route="GET /v1/snapshot"}`); n != 1 {
		t.Errorf("AC2: %v snapshots counted", n)
	}
	if n := sample(t, metrics, `satelle_request_duration_seconds_count{route="GET /v1/info"}`); n != 1 {
		t.Errorf("AC1, AC2: %v info requests counted", n)
	}
	resp, body := e.get("/metrics", nil)
	if resp.StatusCode == 200 || strings.Contains(body, "satelle_request_duration_seconds") {
		t.Errorf("AC2: /metrics served on the public handler: %s", resp.Status)
	}
	if _, err := e.start(func(c *server.Config) { c.LogLevel = "verbose" }); err == nil || !strings.Contains(err.Error(), server.LogLevelSetting) {
		t.Errorf("an unknown log level is accepted: %v", err)
	}
}

func waitFor(t *testing.T, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatal("timed out")
		}
		time.Sleep(10 * time.Millisecond)
	}
}
