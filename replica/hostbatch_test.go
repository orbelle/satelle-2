package replica

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/hub"
)

type batchProxy struct {
	next    http.Handler
	mu      sync.Mutex
	ops     []string
	batches []hub.Command
	down    bool
	lose    bool
}

func (p *batchProxy) set(down, lose bool) {
	p.mu.Lock()
	p.down, p.lose = down, lose
	p.mu.Unlock()
}

func (p *batchProxy) commands() ([]string, []hub.Command) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.Clone(p.ops), slices.Clone(p.batches)
}

func (p *batchProxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	p.mu.Lock()
	down, lose := p.down, p.lose
	p.mu.Unlock()
	if down {
		http.Error(w, "hub down", http.StatusBadGateway)
		return
	}
	if r.Method != "POST" || r.URL.Path != "/v1/command" {
		p.next.ServeHTTP(w, r)
		return
	}
	body, _ := io.ReadAll(r.Body)
	r.Body = io.NopCloser(bytes.NewReader(body))
	var c hub.Command
	_ = json.Unmarshal(body, &c)
	p.mu.Lock()
	p.ops = append(p.ops, c.Op)
	if c.Op == hub.OpHostBatch || c.Op == hub.OpObserveBatch {
		p.batches = append(p.batches, c)
	}
	p.mu.Unlock()
	if lose {
		p.next.ServeHTTP(httptest.NewRecorder(), r)
		http.Error(w, "the answer was lost", http.StatusBadGateway)
		return
	}
	p.next.ServeHTTP(w, r)
}

func batchedDriver(t *testing.T) (*drivenLedger, *batchProxy, *Store, factory.DriverLease) {
	t.Helper()
	x := newDrivenLedger(t)
	p := &batchProxy{next: hub.NewHandler(x.f)}
	srv := httptest.NewServer(p)
	t.Cleanup(srv.Close)
	d := join(t, x.f, srv.URL, "driver")
	check(t, d.Sync(t.Context(), false))
	lease, err := d.ClaimDriver("", factory.DriverClaim{Host: "machine-a"})
	check(t, err)
	return x, p, d, lease
}

func hostReport(limit int) factory.DriverClaim {
	return factory.DriverClaim{Host: "machine-a", MaxParallel: &limit, Ready: true}
}

func reportEvents(t *testing.T, x *drivenLedger) []map[string]any {
	t.Helper()
	s, err := x.f.Snapshot()
	check(t, err)
	var out []map[string]any
	for _, e := range s.Events {
		if e.Operation == factory.OpDriverReport {
			var ev map[string]any
			check(t, json.Unmarshal([]byte(e.Evidence), &ev))
			out = append(out, ev)
		}
	}
	return out
}

func refusals(t *testing.T, x *drivenLedger) []string {
	t.Helper()
	s, err := x.f.Snapshot()
	check(t, err)
	var out []string
	for _, e := range s.Events {
		if e.Operation == factory.OpWouldRefuse {
			var ev map[string]any
			check(t, json.Unmarshal([]byte(e.Evidence), &ev))
			why, _ := ev["why"].(string)
			out = append(out, why)
		}
	}
	return out
}

func TestAC1AHostSendsOneBatchPerIntervalHoldingEveryReportAndObservationInOrder(t *testing.T) {
	x, p, d, _ := batchedDriver(t)
	d.SetBatchEvery(time.Hour)
	check(t, d.ReportDriver("", hostReport(1)))
	_, err := d.Observe(factory.OpWouldRefuse, x.id, map[string]string{"why": "first"}, false)
	check(t, err)
	check(t, d.Sync(t.Context(), false))
	_, batches := p.commands()
	if len(batches) != 1 || batches[0].Op != hub.OpHostBatch || len(batches[0].Batch) != 2 {
		t.Fatalf("AC1: the first interval's batches: %+v", batches)
	}
	check(t, d.ReportDriver("", hostReport(2)))
	for _, why := range []string{"second", "third"} {
		_, err := d.Observe(factory.OpWouldRefuse, x.id, map[string]string{"why": why}, false)
		check(t, err)
	}
	check(t, d.ReportDriver("", hostReport(3)))
	for range 3 {
		check(t, d.Sync(t.Context(), false))
	}
	if _, batches := p.commands(); len(batches) != 1 {
		t.Fatalf("AC1: %d batch commands within one interval, want 1", len(batches))
	}
	if got := refusals(t, x); !slices.Equal(got, []string{"first"}) {
		t.Fatalf("AC1: the hub applied %q before the interval ended", got)
	}
	d.SetBatchEvery(time.Nanosecond)
	check(t, d.Sync(t.Context(), false))
	ops, batches := p.commands()
	if len(batches) != 2 {
		t.Fatalf("AC1: %d batch commands after the second interval, want 2: %q", len(batches), ops)
	}
	second := batches[1]
	if second.Op != hub.OpHostBatch || len(second.Batch) != 4 {
		t.Fatalf("AC1: the second interval's batch: %+v", second)
	}
	order := []string{"report 2", "second", "third", "report 3"}
	for i, e := range second.Batch {
		got := ""
		if e.Report != nil {
			got = "report " + string(rune('0'+*e.Report.MaxParallel))
		} else {
			var ev map[string]string
			check(t, json.Unmarshal(e.Observation.Evidence, &ev))
			got = ev["why"]
		}
		if got != order[i] {
			t.Fatalf("AC1: batch entry %d is %q, want %q", i+1, got, order[i])
		}
	}
	if got := refusals(t, x); !slices.Equal(got, []string{"first", "second", "third"}) {
		t.Fatalf("AC1: the hub applied the observations %q", got)
	}
	reports := reportEvents(t, x)
	var limits []float64
	for _, r := range reports {
		limits = append(limits, r["max_parallel"].(float64))
	}
	if !slices.Equal(limits, []float64{1, 2, 3}) {
		t.Fatalf("AC1: the hub applied the reports %v, want 1, 2, 3 in order", limits)
	}
	s, err := x.f.Snapshot()
	check(t, err)
	if r := s.Drivers["machine-a"]; r == nil || r.MaxParallel != 3 {
		t.Fatalf("AC1: the host's report at the hub: %+v", r)
	}
	if d.remote.hasOutbox() {
		t.Fatal("AC1: the outbox still holds what the hub applied")
	}
}

func TestAC1AnUnchangedReportWithinTheReportIntervalIsNotBufferedTwice(t *testing.T) {
	_, _, d, _ := batchedDriver(t)
	d.SetBatchEvery(time.Hour)
	for range 5 {
		check(t, d.ReportDriver("", hostReport(1)))
	}
	b, err := d.remote.outbox()
	check(t, err)
	if n := bytes.Count(b, []byte("\n")); n != 1 {
		t.Fatalf("AC1: an unchanged report sent 5 times holds %d outbox entries, want 1", n)
	}
	pressed := func(avg, limit float64) factory.DriverClaim {
		c := hostReport(1)
		c.Admission = &factory.HostAdmission{Pressure: []factory.HostPressure{{Resource: "cpu", Avg60: avg, Limit: limit}}}
		return c
	}
	for _, avg := range []float64{10, 20, 30, 40} {
		check(t, d.ReportDriver("", pressed(avg, 80)))
	}
	check(t, d.ReportDriver("", pressed(50, 90)))
	b, err = d.remote.outbox()
	check(t, err)
	if n := bytes.Count(b, []byte("\n")); n != 3 {
		t.Fatalf("AC1: reports differing only in their pressure averages, then one changing a pressure limit, hold %d outbox entries, want 3", n)
	}
	if err := d.ReportDriver("", factory.DriverClaim{Host: "machine-a"}); err == nil {
		t.Fatal("AC1: a report naming no max_parallel was buffered")
	}
}

func TestAC2ABatchTheHubDidNotAnswerIsKeptOnDiskAndSentOnceWhenItAnswers(t *testing.T) {
	x, p, d, _ := batchedDriver(t)
	d.SetBatchEvery(time.Nanosecond)
	check(t, d.ReportDriver("", hostReport(4)))
	_, err := d.Observe(factory.OpWouldRefuse, x.id, map[string]string{"why": "held"}, false)
	check(t, err)
	p.set(true, false)
	if err := d.Sync(t.Context(), false); err == nil {
		t.Fatal("AC2: a flush to an unreachable hub succeeded")
	}
	reopened, err := Open(d.remote.dir)
	check(t, err)
	reopened.SetBatchEvery(time.Nanosecond)
	if !reopened.remote.hasOutbox() {
		t.Fatal("AC2: the batch was not kept on disk while the hub was unreachable")
	}
	p.set(false, true)
	if err := reopened.Sync(t.Context(), false); err == nil {
		t.Fatal("AC2: a flush whose answer was lost succeeded")
	}
	if !reopened.remote.hasOutbox() {
		t.Fatal("AC2: the batch was dropped though its answer was lost")
	}
	p.set(false, false)
	check(t, reopened.Sync(t.Context(), false))
	if reopened.remote.hasOutbox() {
		t.Fatal("AC2: the batch was not sent when the hub answered")
	}
	if got := refusals(t, x); !slices.Equal(got, []string{"held"}) {
		t.Fatalf("AC2: the hub holds the observations %q, want one", got)
	}
	if got := reportEvents(t, x); len(got) != 1 || got[0]["max_parallel"].(float64) != 4 {
		t.Fatalf("AC2: the hub holds the reports %v, want one", got)
	}
	_, batches := p.commands()
	if len(batches) < 2 {
		t.Fatalf("AC2: %d batches reached the hub, want the lost one and its resend", len(batches))
	}
}

func TestAC3ARenewalFencedOnAnEpochIsSentAtOnceWhileTheBatchWaits(t *testing.T) {
	x, p, d, lease := batchedDriver(t)
	d.SetBatchEvery(time.Hour)
	check(t, d.ReportDriver("", hostReport(1)))
	check(t, d.Sync(t.Context(), false))
	_, err := d.Observe(factory.OpWouldRefuse, x.id, map[string]string{"why": "waiting"}, false)
	check(t, err)
	before, _ := p.commands()
	if _, err := d.RenewDriver("", factory.DriverClaim{Host: "machine-a", Epoch: lease.Epoch}); err != nil {
		t.Fatalf("AC3: the renewal: %v", err)
	}
	after, _ := p.commands()
	if sent := after[len(before):]; !slices.Equal(sent, []string{factory.OpDriverRenew}) {
		t.Fatalf("AC3: the renewal sent %q, want the renewal alone", sent)
	}
	if !d.remote.hasOutbox() {
		t.Fatal("AC3: the renewal flushed the batch before its interval ended")
	}
}

func TestAC1AHubWithoutHostBatchIsSentEachEntryInOrder(t *testing.T) {
	x := newDrivenLedger(t)
	next := hub.NewHandler(x.f)
	var mu sync.Mutex
	var ops []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "POST" && r.URL.Path == "/v1/command" {
			body, _ := io.ReadAll(r.Body)
			r.Body = io.NopCloser(bytes.NewReader(body))
			var c hub.Command
			_ = json.Unmarshal(body, &c)
			mu.Lock()
			ops = append(ops, c.Op)
			mu.Unlock()
			if c.Op == hub.OpHostBatch {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(409)
				_ = json.NewEncoder(w).Encode(map[string]any{"protocol": hub.Protocol, "commands": 7, "error": `operation "host.batch" not allowed at the hub`})
				return
			}
		}
		next.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	d := join(t, x.f, srv.URL, "driver")
	check(t, d.Sync(t.Context(), false))
	_, err := d.ClaimDriver("", factory.DriverClaim{Host: "machine-a"})
	check(t, err)
	d.SetBatchEvery(time.Nanosecond)
	check(t, d.ReportDriver("", hostReport(2)))
	_, err = d.Observe(factory.OpWouldRefuse, x.id, map[string]string{"why": "old hub"}, false)
	check(t, err)
	check(t, d.Sync(t.Context(), false))
	mu.Lock()
	got := slices.Clone(ops[len(ops)-3:])
	mu.Unlock()
	if !slices.Equal(got, []string{hub.OpHostBatch, factory.OpDriverReport, "observe"}) {
		t.Fatalf("AC1: an older hub was sent %q", got)
	}
	if r := reportEvents(t, x); len(r) != 1 || !slices.Equal(refusals(t, x), []string{"old hub"}) {
		t.Fatalf("AC1: an older hub applied reports %v and observations %q", r, refusals(t, x))
	}
}

func TestAC1AnUnchangedReportIsBufferedAgainOnceTheStoreClockPassesTheReportInterval(t *testing.T) {
	_, _, d, _ := batchedDriver(t)
	d.SetBatchEvery(time.Hour)
	now := time.Now()
	d.Clock = func() time.Time { return now }
	check(t, d.ReportDriver("", hostReport(1)))
	check(t, d.ReportDriver("", hostReport(1)))
	now = now.Add(factory.HostReportEvery)
	check(t, d.ReportDriver("", hostReport(1)))
	b, err := d.remote.outbox()
	check(t, err)
	if n := bytes.Count(b, []byte("\n")); n != 2 {
		t.Fatalf("AC1: an unchanged report sent again a report interval later by the store's clock holds %d outbox entries, want 2", n)
	}
}
