package hub

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
)

type countingWriter struct {
	header  http.Header
	status  int
	total   int
	largest int
	each    func(total int)
}

func (w *countingWriter) Header() http.Header {
	if w.header == nil {
		w.header = http.Header{}
	}
	return w.header
}

func (w *countingWriter) WriteHeader(status int) { w.status = status }

func (w *countingWriter) Write(p []byte) (int, error) {
	if w.status == 0 {
		w.status = 200
	}
	w.total += len(p)
	w.largest = max(w.largest, len(p))
	if w.each != nil {
		w.each(w.total)
	}
	return len(p), nil
}

func snapshotRequest(token string) *http.Request {
	req := httptest.NewRequest("GET", SnapshotPath, nil)
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Satelle-Protocol", strconv.Itoa(Protocol))
	return req
}

func TestAC1ASnapshotOf20000ItemsIsStreamedFromTheHeldStateInBoundedWrites(t *testing.T) {
	g := growHub(t, 20_000)
	w := &countingWriter{}
	g.h.ServeHTTP(w, snapshotRequest(g.token))
	if w.status != 200 {
		t.Fatalf("AC1: GET %s answered %d", SnapshotPath, w.status)
	}
	if w.largest > 2*snapshotChunk || w.total < 64*w.largest {
		t.Fatalf("AC1: a %d byte snapshot was written with a largest write of %d bytes, want at most %d", w.total, w.largest, 2*snapshotChunk)
	}
	rec := httptest.NewRecorder()
	g.h.ServeHTTP(rec, snapshotRequest(g.token))
	var rep Reply
	if err := json.Unmarshal(rec.Body.Bytes(), &rep); err != nil {
		t.Fatalf("AC1: the streamed snapshot is not a reply: %v", err)
	}
	if rep.State == nil || len(rep.State.Items) != 20_000 || rep.Protocol != Protocol || rep.Principal != "bob" {
		t.Fatalf("AC1: the streamed reply is protocol %d for %q with %v", rep.Protocol, rep.Principal, rep.State != nil)
	}
	if err := factory.VerifyReplica(rep.State); err != nil {
		t.Fatalf("AC1: the streamed state does not verify: %v", err)
	}
	if At(rep.State) != rep.Position {
		t.Fatalf("AC1: the streamed state is at %+v, the reply names %+v", At(rep.State), rep.Position)
	}
}

type heldWriter struct {
	countingWriter
	started chan struct{}
	once    sync.Once
	release <-chan struct{}
}

func (w *heldWriter) Write(p []byte) (int, error) {
	w.once.Do(func() { close(w.started) })
	<-w.release
	return w.countingWriter.Write(p)
}

type recordedWaits struct {
	mu    sync.Mutex
	waits []time.Duration
	each  func(n int)
}

func (r *recordedWaits) after(d time.Duration) <-chan time.Time {
	r.mu.Lock()
	r.waits = append(r.waits, d)
	n := len(r.waits)
	r.mu.Unlock()
	if r.each != nil {
		r.each(n)
	}
	c := make(chan time.Time, 1)
	c <- time.Now()
	return c
}

func (r *recordedWaits) all() []time.Duration {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]time.Duration(nil), r.waits...)
}

func countingSnapshots(t *testing.T, next http.Handler, refused *atomic.Int32) *httptest.Server {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec := httptest.NewRecorder()
		next.ServeHTTP(rec, r)
		if r.URL.Path == SnapshotPath && rec.Code == http.StatusServiceUnavailable {
			refused.Add(1)
		}
		for k, v := range rec.Header() {
			w.Header()[k] = v
		}
		w.WriteHeader(rec.Code)
		_, _ = w.Write(rec.Body.Bytes())
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestAC2AThirdSnapshotWhileTwoAreInProgressIsAnswered503WithRetryAfterAndTheClientRetries(t *testing.T) {
	g := growHub(t, 200)
	release := make(chan struct{})
	var once sync.Once
	var held sync.WaitGroup
	free := func() {
		once.Do(func() { close(release) })
		held.Wait()
	}
	writers := []*heldWriter{}
	for range SnapshotsAtOnce {
		w := &heldWriter{started: make(chan struct{}), release: release}
		writers = append(writers, w)
		held.Add(1)
		go func() {
			defer held.Done()
			g.h.ServeHTTP(w, snapshotRequest(g.token))
		}()
		<-w.started
	}
	t.Cleanup(free)
	rec := httptest.NewRecorder()
	g.h.ServeHTTP(rec, snapshotRequest(g.token))
	if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") != "1" {
		t.Fatalf("AC2: a third snapshot answered %d, Retry-After %q", rec.Code, rec.Header().Get("Retry-After"))
	}
	var refused Reply
	if err := json.Unmarshal(rec.Body.Bytes(), &refused); err != nil || refused.Protocol != Protocol || refused.Error != ErrSnapshotsBusy.Error() {
		t.Fatalf("AC2: the refusal is %s (%v)", rec.Body, err)
	}
	var busy atomic.Int32
	srv := countingSnapshots(t, g.h, &busy)
	c, err := NewClient(srv.URL, g.token)
	if err != nil {
		t.Fatal(err)
	}
	const refusals = 5
	waits := &recordedWaits{each: func(n int) {
		if n == refusals {
			free()
		}
	}}
	c.after = waits.after
	rep, err := c.Snapshot(t.Context())
	if err != nil {
		t.Fatalf("AC2: the client did not retry the refused snapshot to an answer: %v", err)
	}
	for _, w := range writers {
		if w.status != 200 || w.total == 0 {
			t.Fatalf("AC2: a snapshot in progress ended %d after %d bytes", w.status, w.total)
		}
	}
	if rep.State == nil || rep.State.Sequence != rep.Head.Seq {
		t.Fatalf("AC2: after the refusals the client read %+v", rep.Position)
	}
	got := waits.all()
	if busy.Load() != refusals || len(got) != refusals {
		t.Fatalf("AC2: the hub refused %d snapshots and the client waited %d times, want %d each", busy.Load(), len(got), refusals)
	}
	for i, base := range []time.Duration{time.Second, 2 * time.Second, 4 * time.Second, 8 * time.Second, 8 * time.Second} {
		if got[i] < SnapshotRetryAfter || got[i] < base || got[i] > base+base/2 {
			t.Fatalf("AC2: retry %d waited %v, want at least the hub's Retry-After of %v and between %v and %v (waits %v)", i+1, got[i], SnapshotRetryAfter, base, base+base/2, got)
		}
	}
}

type refusingSnapshots struct {
	retryAfter string
	refusals   int
	served     atomic.Int32
	next       http.Handler
}

func (h *refusingSnapshots) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == SnapshotPath && (h.refusals < 0 || int(h.served.Add(1)) <= h.refusals) {
		w.Header().Set("Retry-After", h.retryAfter)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusServiceUnavailable)
		_ = json.NewEncoder(w).Encode(Reply{Protocol: Protocol, Error: ErrSnapshotsBusy.Error()})
		return
	}
	h.next.ServeHTTP(w, r)
}

func TestAC2AClientWaitsAtLeastTheRetryAfterTheHubAsksForBeforeSendingTheSnapshotAgain(t *testing.T) {
	g := growHub(t, 20)
	var busy atomic.Int32
	srv := countingSnapshots(t, &refusingSnapshots{retryAfter: "20", refusals: 2, next: g.h}, &busy)
	c, err := NewClient(srv.URL, g.token)
	if err != nil {
		t.Fatal(err)
	}
	waits := &recordedWaits{}
	c.after = waits.after
	rep, err := c.Snapshot(t.Context())
	if err != nil || rep.State == nil {
		t.Fatalf("AC2: a snapshot refused twice with Retry-After 20 was not read: %v", err)
	}
	got := waits.all()
	if busy.Load() != 2 || len(got) != 2 {
		t.Fatalf("AC2: the hub refused %d and the client waited %v", busy.Load(), got)
	}
	for i, d := range got {
		if d < 20*time.Second {
			t.Fatalf("AC2: retry %d waited %v, under the hub's Retry-After of 20s (waits %v)", i+1, d, got)
		}
	}
}

func TestAC2AClientStopsRetryingASnapshotOnceItsRetryBudgetIsSpent(t *testing.T) {
	g := growHub(t, 20)
	var busy atomic.Int32
	srv := countingSnapshots(t, &refusingSnapshots{retryAfter: "1", refusals: -1, next: g.h}, &busy)
	c, err := NewClient(srv.URL, g.token)
	if err != nil {
		t.Fatal(err)
	}
	waits := &recordedWaits{}
	c.after = waits.after
	_, err = c.Snapshot(t.Context())
	if !Busy(err) {
		t.Fatalf("AC2: a snapshot always refused ended with %v, want the hub's busy refusal", err)
	}
	if after, ok := RetryAfter(err); !ok || after != time.Second {
		t.Fatalf("AC2: the client's last error carries Retry-After %v (%v)", after, ok)
	}
	got := waits.all()
	var total time.Duration
	for _, d := range got {
		total += d
	}
	if total > SnapshotRetryBudget || total+snapshotLastPause+snapshotLastPause/2 < SnapshotRetryBudget || int(busy.Load()) != len(got)+1 {
		t.Fatalf("AC2: the client waited %v in all over %d refusals (waits %v), want close to and within %v", total, busy.Load(), got, SnapshotRetryBudget)
	}
}
