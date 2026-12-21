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

func TestAC2AThirdSnapshotWhileTwoAreInProgressIsAnswered503WithRetryAfterAndTheClientRetries(t *testing.T) {
	g := growHub(t, 200)
	release := make(chan struct{})
	var held sync.WaitGroup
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
	rec := httptest.NewRecorder()
	g.h.ServeHTTP(rec, snapshotRequest(g.token))
	if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") != "1" {
		close(release)
		held.Wait()
		t.Fatalf("AC2: a third snapshot answered %d, Retry-After %q", rec.Code, rec.Header().Get("Retry-After"))
	}
	var refused Reply
	if err := json.Unmarshal(rec.Body.Bytes(), &refused); err != nil || refused.Protocol != Protocol || refused.Error != ErrSnapshotsBusy.Error() {
		close(release)
		held.Wait()
		t.Fatalf("AC2: the refusal is %s (%v)", rec.Body, err)
	}
	var busy atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec := httptest.NewRecorder()
		g.h.ServeHTTP(rec, r)
		if r.URL.Path == SnapshotPath && rec.Code == http.StatusServiceUnavailable {
			busy.Add(1)
		}
		for k, v := range rec.Header() {
			w.Header()[k] = v
		}
		w.WriteHeader(rec.Code)
		_, _ = w.Write(rec.Body.Bytes())
	}))
	defer srv.Close()
	c, err := NewClient(srv.URL, g.token)
	if err != nil {
		t.Fatal(err)
	}
	type answer struct {
		rep Reply
		err error
	}
	answered := make(chan answer, 1)
	go func() {
		rep, err := c.Snapshot(t.Context())
		answered <- answer{rep, err}
	}()
	for busy.Load() == 0 {
		select {
		case a := <-answered:
			close(release)
			held.Wait()
			t.Fatalf("AC2: the client's snapshot ended before the hub refused it: %+v", a.err)
		default:
			time.Sleep(10 * time.Millisecond)
		}
	}
	close(release)
	held.Wait()
	for _, w := range writers {
		if w.status != 200 || w.total == 0 {
			t.Fatalf("AC2: a snapshot in progress ended %d after %d bytes", w.status, w.total)
		}
	}
	a := <-answered
	if a.err != nil {
		t.Fatalf("AC2: the client did not retry the refused snapshot to an answer: %v", a.err)
	}
	if a.rep.State == nil || a.rep.State.Sequence != a.rep.Head.Seq || busy.Load() < 1 {
		t.Fatalf("AC2: after %d refusals the client read %+v", busy.Load(), a.rep.Position)
	}
}
