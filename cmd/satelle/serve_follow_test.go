package main

import (
	"bytes"
	"context"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/driver"
	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/hub"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/replica"
)

const (
	followPoll    = time.Second
	followCeiling = time.Minute
)

type countedBody struct {
	http.ResponseWriter
	n *atomic.Int64
}

func (c countedBody) Write(b []byte) (int, error) {
	n, err := c.ResponseWriter.Write(b)
	c.n.Add(int64(n))
	return n, err
}

type followedHub struct {
	f        *factory.Factory
	url      string
	srv      *httptest.Server
	mu       sync.Mutex
	requests []string
	received atomic.Int64
	waiting  atomic.Int64
}

func newFollowedHub(t *testing.T) *followedHub {
	t.Helper()
	f, err := factory.InitOwned(t.TempDir(), "followed", factory.Owner{Name: "bob"})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.AddPrincipal("bob", "driver", kernel.Principal{Roles: []string{factory.DriverRole}}); err != nil {
		t.Fatal(err)
	}
	x := &followedHub{f: f}
	h := hub.NewHandler(f)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		long := r.URL.Query().Get("wait") != "" && r.URL.Query().Get("wait") != "0"
		if long {
			x.waiting.Add(1)
			defer x.waiting.Add(-1)
		}
		x.mu.Lock()
		x.requests = append(x.requests, r.Method+" "+r.URL.RequestURI())
		x.mu.Unlock()
		h.ServeHTTP(countedBody{w, &x.received}, r)
	}))
	t.Cleanup(srv.Close)
	x.url, x.srv = srv.URL, srv
	return x
}

func (x *followedHub) take() ([]string, int64) {
	x.mu.Lock()
	defer x.mu.Unlock()
	out := x.requests
	x.requests = nil
	return out, x.received.Swap(0)
}

func (x *followedHub) joined(t *testing.T) (*replica.Store, string) {
	t.Helper()
	t.Setenv("SATELLE_TOKEN_FILE", "")
	token, err := hub.AddToken(x.f, "bob", "driver")
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(t.TempDir(), ".satelle", "runtime")
	if err := replica.Join(t.Context(), dir, x.url, token); err != nil {
		t.Fatal(err)
	}
	s, err := replica.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	s.Poll = followPoll
	return s, dir
}

func (x *followedHub) awaitPolls(t *testing.T, n int64) {
	t.Helper()
	for deadline := time.Now().Add(followCeiling); x.waiting.Load() < n; {
		if time.Now().After(deadline) {
			t.Fatalf("%d long polls held on the hub, want %d", x.waiting.Load(), n)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

type syncedLog struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *syncedLog) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *syncedLog) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

type countedSweeps struct {
	sweeps chan time.Time
	next   atomic.Int64
	sweptN atomic.Int64
	asked  atomic.Int64
}

func (c *countedSweeps) Sweep(context.Context) error {
	c.sweptN.Add(1)
	c.sweeps <- time.Now()
	return nil
}

func (c *countedSweeps) Next() time.Time {
	defer c.asked.Add(1)
	if n := c.next.Swap(0); n != 0 {
		return time.UnixMilli(n)
	}
	return time.Time{}
}

func (c *countedSweeps) swept(t *testing.T, why string) time.Time {
	t.Helper()
	select {
	case at := <-c.sweeps:
		return at
	case <-time.After(followCeiling):
		t.Fatalf("AC1: no sweep %s", why)
		return time.Time{}
	}
}

func (c *countedSweeps) settled(t *testing.T) {
	t.Helper()
	for deadline := time.Now().Add(followCeiling); c.asked.Load() < c.sweptN.Load(); {
		if time.Now().After(deadline) {
			t.Fatalf("AC1: serve did not ask for its next deadline after %d sweeps", c.sweptN.Load())
		}
		time.Sleep(time.Millisecond)
	}
}

func (c *countedSweeps) none(t *testing.T, window time.Duration, why string) {
	t.Helper()
	select {
	case <-c.sweeps:
		t.Fatalf("AC1: a sweep %s", why)
	case <-time.After(window):
	}
}

func TestAC1JoinedServeSweepsOnHeadMovesAndDeadlinesNeverOnATimer(t *testing.T) {
	x := newFollowedHub(t)
	store, _ := x.joined(t)
	sw := &countedSweeps{sweeps: make(chan time.Time, 16)}
	log := &syncedLog{}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- followHub(ctx, store, sw, "/control", false, log) }()
	sw.swept(t, "at start")
	x.awaitPolls(t, 1)
	if !strings.Contains(log.String(), "follows the hub's head") || !strings.Contains(log.String(), "no timed pull") {
		t.Fatalf("AC1: the start line does not say it follows the hub's head:\n%s", log)
	}
	sw.none(t, 2*followPoll, "came while the hub's head stood still")
	x.take()
	if _, err := x.f.NewStory("bob", factory.StoryFile{Title: "moves the head"}); err != nil {
		t.Fatal(err)
	}
	sw.swept(t, "after the head moved")
	x.awaitPolls(t, 1)
	sw.settled(t)
	due := time.Now().Add(1500 * time.Millisecond)
	sw.next.Store(due.UnixMilli())
	if _, err := x.f.NewStory("bob", factory.StoryFile{Title: "moves it again"}); err != nil {
		t.Fatal(err)
	}
	sw.swept(t, "after the head moved again")
	at := sw.swept(t, "when the deadline fell due")
	if at.Before(due.Add(-10 * time.Millisecond)) {
		t.Fatalf("AC1: the deadline sweep came at %s, before its deadline %s", at.Format(time.RFC3339Nano), due.Format(time.RFC3339Nano))
	}
	sw.none(t, 2*followPoll, "came with no head move and no deadline")
	requests, _ := x.take()
	for _, r := range requests {
		if !strings.Contains(r, "/v1/events") || !strings.Contains(r, "wait=1") {
			t.Fatalf("AC1: the joined serve sent %q, not its long poll: %q", r, requests)
		}
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

type fileMark struct {
	size int64
	mod  time.Time
}

func runtimeFiles(t *testing.T, dir string) map[string]fileMark {
	t.Helper()
	out := map[string]fileMark{}
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		out[path] = fileMark{info.Size(), info.ModTime()}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestAC4IdleHubsCostThreeLongPollsAMinuteAndNoWrites(t *testing.T) {
	minute := time.Minute / (replica.PollWait / followPoll)
	type factoryUnderTest struct {
		hub   *followedHub
		dir   string
		files map[string]fileMark
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var all []*factoryUnderTest
	var running sync.WaitGroup
	for range 3 {
		x := newFollowedHub(t)
		serve, dir := x.joined(t)
		tui, err := replica.Open(dir)
		if err != nil {
			t.Fatal(err)
		}
		tui.Poll = followPoll
		control := filepath.Dir(filepath.Dir(dir))
		train := &driver.Train{Ledger: serve, Actor: serve.Principal, Control: control, Log: io.Discard}
		running.Add(2)
		go func() {
			defer running.Done()
			_ = followHub(ctx, serve, train, control, false, io.Discard)
		}()
		var stale atomic.Bool
		go func() {
			defer running.Done()
			tui.Follow(ctx, func(f replica.Followed) { stale.Store(f.Err != nil) })
		}()
		all = append(all, &factoryUnderTest{hub: x, dir: dir})
	}
	for _, x := range all {
		x.hub.awaitPolls(t, 2)
		x.hub.take()
		x.files = runtimeFiles(t, x.dir)
	}
	<-time.After(minute)
	for i, x := range all {
		requests, received := x.hub.take()
		after := runtimeFiles(t, x.dir)
		written := int64(0)
		for path, mark := range after {
			if before, ok := x.files[path]; !ok || before != mark {
				written += mark.size
				t.Errorf("AC4: factory %d wrote %s while its hub was idle", i+1, strings.TrimPrefix(path, x.dir))
			}
		}
		for _, r := range requests {
			if !strings.Contains(r, "wait=1") {
				t.Errorf("AC4: factory %d sent %q while its hub was idle", i+1, r)
			}
		}
		if len(requests) > 2*3 {
			t.Errorf("AC4: factory %d sent %d requests in a minute (at 1/%d scale) over two long polls: more than 3 each", i+1, len(requests), replica.PollWait/followPoll)
		}
		t.Logf("AC4: factory %d, idle for a minute (a %s poll over %s, the 25s poll over 60s at 1/%d scale): %d requests, %d bytes received, %d bytes written",
			i+1, followPoll, minute, replica.PollWait/followPoll, len(requests), received, written)
	}
	cancel()
	running.Wait()
}

func TestAC6JoinedServeReportsTheReplicaAgeWhenTheHubIsUnreachable(t *testing.T) {
	x := newFollowedHub(t)
	store, _ := x.joined(t)
	sw := &countedSweeps{sweeps: make(chan time.Time, 16)}
	log := &syncedLog{}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- followHub(ctx, store, sw, "/control", false, log) }()
	sw.swept(t, "at start")
	x.awaitPolls(t, 1)
	x.srv.Close()
	for deadline := time.Now().Add(10 * time.Second); !strings.Contains(log.String(), "hub unreachable (replica "); {
		if time.Now().After(deadline) {
			t.Fatalf("AC6: the joined serve did not report the hub unreachable with the replica's age:\n%s", log)
		}
		time.Sleep(20 * time.Millisecond)
	}
	if !strings.Contains(log.String(), "retrying in 1s") {
		t.Fatalf("AC6: the first retry is not after one second:\n%s", log)
	}
	if _, err := store.NewStory("driver", factory.StoryFile{Title: "cannot be sent"}); err == nil {
		t.Fatal("AC6: a command the hub cannot take was accepted")
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}
