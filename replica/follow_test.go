package replica

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/hub"
)

type metered struct {
	http.ResponseWriter
	n int64
}

func (m *metered) Write(b []byte) (int, error) {
	n, err := m.ResponseWriter.Write(b)
	m.n += int64(n)
	return n, err
}

type meter struct {
	h        http.Handler
	mu       sync.Mutex
	polls    chan struct{}
	requests []string
	received int64
}

func newMeter(h http.Handler) *meter { return &meter{h: h, polls: make(chan struct{}, 16)} }

func (m *meter) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if wait := r.URL.Query().Get("wait"); wait != "" && wait != "0" {
		select {
		case m.polls <- struct{}{}:
		default:
		}
	}
	mw := &metered{ResponseWriter: w}
	m.h.ServeHTTP(mw, r)
	m.mu.Lock()
	m.requests = append(m.requests, r.Method+" "+r.URL.RequestURI())
	m.received += mw.n
	m.mu.Unlock()
}

func (m *meter) reset() {
	m.mu.Lock()
	m.requests, m.received = nil, 0
	m.mu.Unlock()
}

func (m *meter) took() ([]string, int64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]string(nil), m.requests...), m.received
}

func (m *meter) polled(t *testing.T) {
	t.Helper()
	select {
	case <-m.polls:
	case <-time.After(10 * time.Second):
		t.Fatal("the replica never long-polled its hub")
	}
}

func meteredHub(t *testing.T, f *factory.Factory) (*meter, *httptest.Server) {
	t.Helper()
	m := newMeter(hub.NewHandler(f))
	srv := httptest.NewServer(m)
	t.Cleanup(srv.Close)
	return m, srv
}

func awaiting(t *testing.T, s *Store) <-chan error {
	t.Helper()
	done := make(chan error, 1)
	go func() {
		_, err := s.await(t.Context())
		done <- err
	}()
	return done
}

func fileOf(t *testing.T, s *Store, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(s.remote.path("replica/" + name))
	check(t, err)
	return b
}

func TestAC2LongPollReplyIsAppliedWithoutASecondRequest(t *testing.T) {
	f, _, _ := newHub(t)
	m, srv := meteredHub(t, f)
	s := join(t, f, srv.URL, "bob")
	s.Poll = 5 * time.Second
	before, err := s.Snapshot()
	check(t, err)
	m.reset()
	done := awaiting(t, s)
	m.polled(t)
	r, err := f.NewStory("bob", factory.StoryFile{Title: "moves the head", Body: "## Intent\nOne commit"})
	check(t, err)
	check(t, <-done)
	requests, received := m.took()
	if len(requests) != 1 || !strings.Contains(requests[0], "wait=5") {
		t.Fatalf("AC2: the head move took %d requests, want the long poll alone: %q", len(requests), requests)
	}
	after, err := s.Snapshot()
	check(t, err)
	if after.Sequence <= before.Sequence || after.Items[r.ID] == nil || after.Items[r.ID].Fields["title"] != "moves the head" {
		t.Fatalf("AC2: the replica did not apply the long poll's events and fold: %d -> %d", before.Sequence, after.Sequence)
	}
	fold := len(fileOf(t, s, "snapshot.json"))
	if received < int64(fold) || received >= 2*int64(fold) {
		t.Fatalf("AC2: received %d bytes for one head move with a fold of %d: the fold is to cross once", received, fold)
	}
}

func TestAC2ReplyVerifiedOntoHeadAsPullDoes(t *testing.T) {
	f, _, _ := newHub(t)
	var forging atomic.Bool
	h := hub.NewHandler(f)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if wait := r.URL.Query().Get("wait"); wait == "" || wait == "0" || !forging.Load() {
			h.ServeHTTP(w, r)
			return
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, r)
		var rep hub.Reply
		check(t, json.Unmarshal(rec.Body.Bytes(), &rep))
		if rep.State != nil {
			for _, it := range rep.State.Items {
				it.Station = "approved"
			}
		}
		maps.Copy(w.Header(), rec.Header())
		w.WriteHeader(rec.Code)
		check(t, json.NewEncoder(w).Encode(rep))
	}))
	t.Cleanup(srv.Close)
	s := join(t, f, srv.URL, "bob")
	s.Poll = 5 * time.Second
	forging.Store(true)
	done := awaiting(t, s)
	_, err := f.NewStory("bob", factory.StoryFile{Title: "forged at the wire"})
	check(t, err)
	if err := <-done; !errors.Is(err, ErrQuarantined) {
		t.Fatalf("AC2: a long poll reply that does not verify onto the head was applied: %v", err)
	}
}

func TestAC3PullAppendsOnlyTheNewEvents(t *testing.T) {
	f, srv, _ := newHub(t)
	s := join(t, f, srv.URL, "bob")
	path := s.remote.path("replica/events.jsonl")
	old, err := os.Stat(path)
	check(t, err)
	prefix := fileOf(t, s, "events.jsonl")
	_, err = f.NewStory("bob", factory.StoryFile{Title: "one"})
	check(t, err)
	_, err = f.NewStory("bob", factory.StoryFile{Title: "two"})
	check(t, err)
	hubState, err := f.Snapshot()
	check(t, err)
	written := s.remote.written.Load()
	check(t, s.Sync(t.Context(), false))
	now, err := os.Stat(path)
	check(t, err)
	if !os.SameFile(old, now) {
		t.Fatal("AC3: events.jsonl was rewritten as a new file, not appended to")
	}
	data := fileOf(t, s, "events.jsonl")
	if !bytes.HasPrefix(data, prefix) {
		t.Fatal("AC3: the events already held changed")
	}
	k := hubState.Sequence - uint64(bytes.Count(prefix, []byte("\n")))
	tail, err := encodeEvents(hubState.Events[len(hubState.Events)-int(k):])
	check(t, err)
	if !bytes.Equal(data[len(prefix):], tail) {
		t.Fatalf("AC3: appended %d bytes, want the %d new events (%d bytes)", len(data)-len(prefix), k, len(tail))
	}
	small := len(fileOf(t, s, "snapshot.json")) + len(fileOf(t, s, "hub.json")) + len(fileOf(t, s, "head"))
	if got := s.remote.written.Load() - written; got != int64(len(tail)+small) {
		t.Fatalf("AC3: wrote %d bytes, want the new events (%d) plus snapshot.json, hub.json and head (%d)", got, len(tail), small)
	}
}

func TestAC3CrashBetweenPublishStepsLoadsAtOldOrNewHead(t *testing.T) {
	halted := errors.New("halted")
	for _, at := range []struct {
		step   string
		moved  bool
		suffix string
	}{
		{"events.jsonl", false, ""},
		{"snapshot.json", true, ""},
		{"hub.json", true, ""},
		{"head", true, ""},
		{"partial", false, `{"seq":`},
	} {
		t.Run(at.step, func(t *testing.T) {
			f, srv, _ := newHub(t)
			s := join(t, f, srv.URL, "bob")
			before, err := s.Snapshot()
			check(t, err)
			_, err = f.NewStory("bob", factory.StoryFile{Title: "crash"})
			check(t, err)
			hubState, err := f.Snapshot()
			check(t, err)
			step := at.step
			if step == "partial" {
				step = "events.jsonl"
			}
			s.remote.halt = func(name string) error {
				if name == step {
					return halted
				}
				return nil
			}
			if err := s.Sync(t.Context(), false); !errors.Is(err, halted) {
				t.Fatalf("AC3: the publish was not stopped after %s: %v", step, err)
			}
			if at.suffix != "" {
				data := fileOf(t, s, "events.jsonl")
				lines := bytes.SplitAfter(data, []byte("\n"))
				keep := bytes.Join(lines[:before.Sequence], nil)
				check(t, os.WriteFile(s.remote.path("replica/events.jsonl"), append(keep, at.suffix...), 0600))
			}
			reopened, err := Open(s.remote.dir)
			check(t, err)
			loaded, err := reopened.Snapshot()
			if err != nil {
				t.Fatalf("AC3: after a crash past %s the replica does not load: %v", at.step, err)
			}
			want := before.Sequence
			if at.moved {
				want = hubState.Sequence
			}
			if loaded.Sequence != want {
				t.Fatalf("AC3: after a crash past %s the replica loads at %d, want %d (old %d, new %d)", at.step, loaded.Sequence, want, before.Sequence, hubState.Sequence)
			}
			data := fileOf(t, s, "events.jsonl")
			if n := uint64(bytes.Count(data, []byte("\n"))); n != want || !bytes.HasSuffix(data, []byte("\n")) {
				t.Fatalf("AC3: events.jsonl holds %d events (%d bytes) past a head at %d: not truncated", n, len(data), want)
			}
			var head hub.Head
			check(t, get(s.remote.path("replica/head"), &head))
			var m metadata
			check(t, get(s.remote.path("replica/hub.json"), &m))
			if head.Seq != want || m.Head != head {
				t.Fatalf("AC3: head %d and hub.json %d after recovery, want %d", head.Seq, m.Head.Seq, want)
			}
			check(t, reopened.Sync(t.Context(), false))
			caught, err := reopened.Snapshot()
			check(t, err)
			if caught.Sequence != hubState.Sequence {
				t.Fatalf("AC3: the recovered replica did not catch up: %d, want %d", caught.Sequence, hubState.Sequence)
			}
		})
	}
}

func TestAC3RecordedHeadOutsideTheHistoryIsStillTampering(t *testing.T) {
	f, srv, _ := newHub(t)
	s := join(t, f, srv.URL, "bob")
	_, err := f.NewStory("bob", factory.StoryFile{Title: "moves"})
	check(t, err)
	check(t, s.Sync(t.Context(), false))
	var head hub.Head
	check(t, get(s.remote.path("replica/head"), &head))
	head.Seq--
	check(t, put(s.remote.path("replica/head"), head))
	if _, err := Snapshot(s.remote.dir); !errors.Is(err, ErrQuarantined) {
		t.Fatalf("AC3: a head that is no event of the history was taken for a crash: %v", err)
	}
}

type commitCost struct {
	requests int
	received int64
	wrote    int64
	events   int
	fold     int
	head     int
}

func (c commitCost) overspent() error {
	if c.requests != 1 {
		return fmt.Errorf("one commit took %d requests", c.requests)
	}
	if bound := int64(2*c.fold+c.events) + (64 << 10); c.received > bound {
		return fmt.Errorf("received %d bytes for %d bytes of new events and a fold of %d, over %d", c.received, c.events, c.fold, bound)
	}
	if want := int64(c.events + c.fold + c.head); c.wrote != want {
		return fmt.Errorf("wrote %d bytes, want the %d bytes of new events plus the fold (%d) and %d bytes of head", c.wrote, c.events, c.fold, c.head)
	}
	return nil
}

func TestAC5CostPerCommitOfASizedFactory(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "hub")
	check(t, os.MkdirAll(dir, 0700))
	z, err := os.Open(filepath.Join("testdata", "ledger.json.gz"))
	check(t, err)
	r, err := gzip.NewReader(z)
	check(t, err)
	state, err := io.ReadAll(r)
	check(t, err)
	check(t, z.Close())
	check(t, os.WriteFile(filepath.Join(dir, "state.json"), state, 0600))
	check(t, os.WriteFile(filepath.Join(dir, "lock"), nil, 0600))
	f := &factory.Factory{Dir: dir, Store: factory.NewCachedLedger(factory.NewFileStore(dir))}
	m, srv := meteredHub(t, f)
	s := join(t, f, srv.URL, "bob")
	held, err := s.Snapshot()
	check(t, err)
	ledger := len(fileOf(t, s, "events.jsonl"))
	fold := len(fileOf(t, s, "snapshot.json"))
	if held.Sequence < 6000 || ledger < 5<<20 {
		t.Fatalf("AC5: the fixture holds %d events, %d bytes: not a factory the size of this one", held.Sequence, ledger)
	}
	committed, err := f.NewStory("bob", factory.StoryFile{Title: "one command", Body: "## Intent\nOne commit at the hub"})
	check(t, err)
	m.reset()
	written := s.remote.written.Load()
	moved, err := s.await(t.Context())
	check(t, err)
	requests, received := m.took()
	wrote := s.remote.written.Load() - written
	after, err := s.Snapshot()
	check(t, err)
	k := after.Sequence - held.Sequence
	if !moved || k == 0 || after.Items[committed.ID] == nil {
		t.Fatalf("AC5: the replica did not take the commit: moved %v, %d new events, requests %q", moved, k, requests)
	}
	events, err := encodeEvents(after.Events[held.Sequence:])
	check(t, err)
	cost := commitCost{
		requests: len(requests),
		received: received,
		wrote:    wrote,
		events:   len(events),
		fold:     len(fileOf(t, s, "snapshot.json")),
		head:     len(fileOf(t, s, "hub.json")) + len(fileOf(t, s, "head")),
	}
	if err := cost.overspent(); err != nil {
		t.Fatalf("AC5: %v (requests %q)", err, requests)
	}
	t.Run("AC4 a commit that sends or rewrites the whole ledger fails the bound", func(t *testing.T) {
		sent := cost
		sent.received += int64(ledger)
		if sent.overspent() == nil {
			t.Fatalf("AC4: a commit that received the whole %d-byte ledger passed: %+v", ledger, sent)
		}
		rewritten := cost
		rewritten.wrote += int64(ledger)
		if rewritten.overspent() == nil {
			t.Fatalf("AC4: a commit that rewrote the whole %d-byte ledger passed: %+v", ledger, rewritten)
		}
	})
	_, err = f.NewStory("bob", factory.StoryFile{Title: "timed", Body: "## Intent\nOne more commit"})
	check(t, err)
	c, err := s.remote.client()
	check(t, err)
	rep, err := c.Events(t.Context(), after.Sequence, 0)
	check(t, err)
	var load, pull time.Duration
	check(t, s.remote.withSync(t.Context(), func() error {
		start := time.Now()
		v, err := s.remote.load()
		if err != nil {
			return err
		}
		load = time.Since(start)
		err = s.remote.apply(t.Context(), c, &v, nil, &rep, true)
		pull = time.Since(start)
		return err
	}))
	t.Logf("AC5: a ledger of %d events, %d bytes, a fold of %d bytes", held.Sequence, ledger, fold)
	t.Logf("AC5: per commit: %d request, %d bytes received (%d new events, %d bytes, and the fold), %d bytes written (no rewrite of the %d-byte history)", cost.requests, cost.received, k, cost.events, cost.wrote, ledger)
	t.Logf("AC5: per pull at the replica: %s on one core, of which %s loads and verifies every event held", pull.Round(time.Millisecond), load.Round(time.Millisecond))
}

func TestAC6FollowRetriesWithBackoffFromOneToThirtySeconds(t *testing.T) {
	f, srv, _ := newHub(t)
	s := join(t, f, srv.URL, "bob")
	srv.Close()
	var waits []time.Duration
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	s.after = func(d time.Duration) <-chan time.Time {
		waits = append(waits, d)
		if len(waits) == 8 {
			cancel()
		}
		c := make(chan time.Time, 1)
		c <- time.Now()
		return c
	}
	var ages []time.Duration
	s.Follow(ctx, func(e Followed) {
		if e.Err == nil || e.Moved || e.Retry == 0 {
			t.Errorf("AC6: a failed poll reported as %+v", e)
		}
		ages = append(ages, e.Age)
	})
	want := []time.Duration{time.Second, 2 * time.Second, 4 * time.Second, 8 * time.Second, 16 * time.Second, 30 * time.Second, 30 * time.Second, 30 * time.Second}
	if len(waits) != len(want) {
		t.Fatalf("AC6: retries %v, want %v", waits, want)
	}
	for i := range want {
		if waits[i] != want[i] {
			t.Fatalf("AC6: retries %v, want %v", waits, want)
		}
	}
	if len(ages) == 0 || ages[len(ages)-1] < ages[0] {
		t.Fatalf("AC6: the replica's age was not reported: %v", ages)
	}
	if _, err := s.NewStory("bob", factory.StoryFile{Title: "offline"}); err == nil || !strings.Contains(err.Error(), "unreachable") {
		t.Fatalf("AC6: a command the hub cannot receive was not refused: %v", err)
	}
	if nextRetry(30*time.Second, nil) != 0 || nextRetry(0, errors.New("down")) != time.Second {
		t.Fatal("AC6: a success does not reset the backoff to one second")
	}
}

func TestAC3ATamperedLastEventPastTheRecordedHeadIsQuarantinedNotAPanic(t *testing.T) {
	f, srv, _ := newHub(t)
	s := join(t, f, srv.URL, "bob")
	for _, title := range []string{"one", "two"} {
		_, err := f.NewStory("bob", factory.StoryFile{Title: title})
		check(t, err)
	}
	check(t, s.Sync(t.Context(), false))
	data := fileOf(t, s, "events.jsonl")
	lines := bytes.SplitAfter(data, []byte("\n"))
	lines = lines[:len(lines)-1]
	held := uint64(len(lines))
	var last map[string]any
	check(t, json.Unmarshal(lines[held-1], &last))
	last["seq"] = held + 5
	b, err := json.Marshal(last)
	check(t, err)
	lines[held-1] = append(b, '\n')
	check(t, os.WriteFile(s.remote.path("replica/events.jsonl"), bytes.Join(lines, nil), 0600))
	var head hub.Head
	check(t, get(s.remote.path("replica/head"), &head))
	head.Seq = held + 2
	check(t, put(s.remote.path("replica/head"), head))
	if _, err := Snapshot(s.remote.dir); !errors.Is(err, ErrQuarantined) {
		t.Fatalf("AC3: a last event claiming a sequence past the history was not quarantined: %v", err)
	}
}

func TestAC6PendingObservationsWithTheHubUnreachableNeverReportAMove(t *testing.T) {
	f, srv, _ := newHub(t)
	s := join(t, f, srv.URL, "bob")
	srv.Close()
	_, err := s.Observe(factory.OpWouldRefuse, "item", map[string]string{"why": "offline"}, false)
	check(t, err)
	if !s.remote.hasOutbox() {
		t.Fatal("the observation was not queued while the hub is unreachable")
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	retries := 0
	s.after = func(time.Duration) <-chan time.Time {
		if retries++; retries == 4 {
			cancel()
		}
		c := make(chan time.Time, 1)
		c <- time.Now()
		return c
	}
	reports := 0
	s.Follow(ctx, func(e Followed) {
		reports++
		if e.Moved || e.Err == nil {
			t.Errorf("AC1, AC6: a failed flush of pending observations was reported as %+v", e)
		}
	})
	if reports == 0 {
		t.Fatal("AC6: no poll was reported")
	}
}

func TestAC1AFlushOfPendingObservationsReportsAMoveOnlyWhenTheHeadMoved(t *testing.T) {
	f, srv, _ := newHub(t)
	s := join(t, f, srv.URL, "bob")
	_, err := s.Observe(factory.OpWouldRefuse, "item", map[string]string{"why": "queued"}, false)
	check(t, err)
	pending, err := s.remote.outbox()
	check(t, err)
	flush := func(what string) bool {
		t.Helper()
		if !s.remote.hasOutbox() {
			t.Fatalf("%s: no outbox to flush", what)
		}
		before, err := s.Snapshot()
		check(t, err)
		moved, err := s.await(t.Context())
		check(t, err)
		after, err := s.Snapshot()
		check(t, err)
		if s.remote.hasOutbox() {
			t.Fatalf("%s: the outbox was not flushed", what)
		}
		if moved != (after.Sequence != before.Sequence) {
			t.Fatalf("AC1: %s reported moved %v with the head at %d before and %d after", what, moved, before.Sequence, after.Sequence)
		}
		return moved
	}
	if !flush("the first flush") {
		t.Fatal("AC1: a flush the hub recorded did not move the head")
	}
	check(t, writeAtomic(s.remote.path("outbox.jsonl"), pending))
	flush("a replay of an observation the hub holds")
}
