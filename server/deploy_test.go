package server_test

import (
	"context"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/hub"
	"github.com/orbelle/satelle/v2/internal/pgtest"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/server"
)

type listening struct {
	mu   sync.Mutex
	addr string
	seen chan struct{}
}

func (l *listening) Write(p []byte) (int, error) {
	for _, line := range strings.Split(string(p), "\n") {
		if addr, ok := strings.CutPrefix(line, "hub listening on "); ok {
			l.mu.Lock()
			l.addr = strings.TrimSpace(addr)
			l.mu.Unlock()
			close(l.seen)
		}
	}
	return len(p), nil
}

type deployedHub struct {
	srv  *server.Server
	stop context.CancelFunc
	done chan error
	addr string
	once sync.Once
}

func deployHub(t *testing.T, srv *server.Server, addr string) *deployedHub {
	t.Helper()
	ctx, stop := context.WithCancel(context.Background())
	l := &listening{seen: make(chan struct{})}
	d := &deployedHub{srv: srv, stop: stop, done: make(chan error, 1)}
	go func() {
		d.done <- hub.Listen{Addr: addr, BehindProxy: true, Drain: 10 * time.Second}.Serve(ctx, srv, l)
	}()
	select {
	case <-l.seen:
	case err := <-d.done:
		t.Fatalf("hub on %s: %v", addr, err)
	case <-time.After(10 * time.Second):
		t.Fatal("the hub announced no listener")
	}
	l.mu.Lock()
	d.addr = l.addr
	l.mu.Unlock()
	t.Cleanup(func() { d.shut(t) })
	return d
}

func (d *deployedHub) shut(t *testing.T) {
	t.Helper()
	d.once.Do(func() {
		d.stop()
		if err := <-d.done; err != nil {
			t.Errorf("hub on %s stopped with %v", d.addr, err)
		}
		d.srv.Close()
	})
}

type roundRobin struct {
	backends []string
	next     atomic.Uint64
}

func (rr *roundRobin) handler() http.Handler {
	return &httputil.ReverseProxy{
		Rewrite: func(r *httputil.ProxyRequest) {
			backend := rr.backends[rr.next.Add(1)%uint64(len(rr.backends))]
			r.Out.URL.Scheme, r.Out.URL.Host = "http", backend
			r.Out.Header.Set("X-Forwarded-Proto", "https")
		},
		Transport: &http.Transport{},
		ErrorLog:  log.New(io.Discard, "", 0),
	}
}

func TestAC2AClientSeesNoFailedRequestWhileOneOfTwoHubsRestarts(t *testing.T) {
	u := pgtest.Schema(t)
	e := newEnv(t, emptyVolume(t), withDatabase(u))
	t.Cleanup(func() { e.srv.Close() })
	token, _ := e.accessToken(bob)
	if _, err := e.client(token).Init(t.Context(), "deploy"); err != nil {
		t.Fatalf("init: %v\n%s", err, e.logs.String())
	}
	other, err := e.start(withDatabase(u, func(c *server.Config) { c.Data = emptyVolume(t) }))
	if err != nil {
		t.Fatalf("a second hub on the database: %v\n%s", err, e.logs.String())
	}
	restarted, err := e.start(withDatabase(u))
	if err != nil {
		t.Fatal(err)
	}
	a := deployHub(t, restarted, "127.0.0.1:0")
	b := deployHub(t, other, "127.0.0.1:0")
	rr := &roundRobin{backends: []string{a.addr, b.addr}}
	front := httptest.NewServer(rr.handler())
	t.Cleanup(front.Close)
	c, err := hub.NewClient(front.URL, token)
	if err != nil {
		t.Fatal(err)
	}

	var failures []string
	var mu sync.Mutex
	failed := func(format string, args ...any) {
		mu.Lock()
		failures = append(failures, fmt.Sprintf(format, args...))
		mu.Unlock()
	}
	stream, quit := make(chan int, 1), make(chan struct{})
	var sent atomic.Int64
	var wg sync.WaitGroup
	for w := range 3 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; ; i++ {
				select {
				case <-quit:
					return
				default:
				}
				name := fmt.Sprintf("agent-%d-%d", w, i)
				rep, err := c.Command(t.Context(), hub.Command{Op: "principal.add", Item: name, Grant: &kernel.Principal{Roles: []string{"worker"}}})
				if err != nil {
					failed("command %s: %v", name, err)
					continue
				}
				if rep.Committed == nil {
					failed("command %s: the reply names no committed event", name)
				}
				raised, err := c.Command(t.Context(), hub.Command{Op: "story.new", Story: &factory.StoryFile{Title: name}})
				if err != nil {
					failed("story %s: %v", name, err)
					continue
				}
				if raised.Committed == nil || raised.Result == nil || raised.Result.Item == nil || raised.Result.Item.Fields["title"] != name {
					failed("story %s: the reply names no committed story: %+v", name, raised.Result)
					continue
				}
				read, err := c.Snapshot(t.Context())
				if err != nil {
					failed("read after %s: %v", name, err)
					continue
				}
				if _, ok := read.State.Authority[name]; !ok || read.State.Items[raised.Result.ID] == nil || read.Position.Head.Seq < raised.Position.Head.Seq {
					failed("read after %s is at %d and holds it %t", name, read.Position.Head.Seq, ok)
				}
				if sent.Add(1) == 10 {
					stream <- 1
				}
			}
		}()
	}
	select {
	case <-stream:
	case <-time.After(30 * time.Second):
		close(quit)
		wg.Wait()
		t.Fatalf("the stream did not start: %q", failures)
	}
	a.shut(t)
	again, err := e.start(withDatabase(u))
	if err != nil {
		t.Fatalf("restart: %v", err)
	}
	before := sent.Load()
	a = deployHub(t, again, a.addr)
	deadline := time.Now().Add(20 * time.Second)
	for sent.Load() < before+12 && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	close(quit)
	wg.Wait()
	if len(failures) > 0 {
		t.Fatalf("AC2: the client saw %d failed requests while a hub restarted, first: %s", len(failures), failures[0])
	}
	if sent.Load() < before+12 {
		t.Fatalf("AC2: only %d requests after the restart", sent.Load()-before)
	}
	var events, principals int
	query(t, u, `SELECT (SELECT count(*) FROM hub_events WHERE operation = 'principal.add' AND item LIKE 'agent-%'), (SELECT count(DISTINCT item) FROM hub_events WHERE operation = 'principal.add' AND item LIKE 'agent-%')`, &events, &principals)
	if events != principals {
		t.Fatalf("AC2 AC3: %d principal.add events for %d principals: a command committed twice", events, principals)
	}
	final, err := c.Snapshot(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	titles := map[string]int{}
	for _, it := range final.State.Items {
		titles[it.Fields["title"]]++
	}
	for title, n := range titles {
		if n != 1 {
			t.Fatalf("AC2 AC3: story %s was raised %d times: a command committed twice", title, n)
		}
	}
}

type discardReply struct{ header http.Header }

func (d discardReply) Header() http.Header         { return d.header }
func (d discardReply) Write(p []byte) (int, error) { return len(p), nil }
func (d discardReply) WriteHeader(int)             {}

func TestAC3ACommandCutAfterItCommittedOnOneHubIsRetriedOnTheOtherAndCommitsOnce(t *testing.T) {
	u := pgtest.Schema(t)
	e := newEnv(t, emptyVolume(t), withDatabase(u))
	first := e.srv
	t.Cleanup(func() { first.Close() })
	token, _ := e.accessToken(bob)
	if _, err := e.client(token).Init(t.Context(), "deploy"); err != nil {
		t.Fatalf("init: %v\n%s", err, e.logs.String())
	}
	other, err := e.start(withDatabase(u, func(c *server.Config) { c.Data = emptyVolume(t) }))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { other.Close() })
	var commands atomic.Int32
	front := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/command" || commands.Add(1) > 1 {
			other.ServeHTTP(w, r)
			return
		}
		first.ServeHTTP(discardReply{http.Header{}}, r)
		if conn, _, err := w.(http.Hijacker).Hijack(); err == nil {
			conn.Close()
		}
	}))
	t.Cleanup(front.Close)
	c, err := hub.NewClient(front.URL, token)
	if err != nil {
		t.Fatal(err)
	}
	rep, err := c.Command(t.Context(), hub.Command{Op: "story.new", Story: &factory.StoryFile{Title: "cut"}})
	if err != nil {
		t.Fatalf("AC3: the retried command failed: %v", err)
	}
	if commands.Load() != 2 {
		t.Fatalf("AC3: %d attempts, want the cut one and its retry", commands.Load())
	}
	var seq uint64
	var hash, item string
	var n int
	query(t, u, `SELECT count(*), max(seq), max(hash), max(item) FROM hub_events WHERE operation = 'story.new'`, &n, &seq, &hash, &item)
	if n != 1 {
		t.Fatalf("AC3: the command committed %d stories", n)
	}
	if !rep.Replayed || rep.Committed == nil || rep.Committed.Seq != seq || rep.Committed.Hash != hash {
		t.Fatalf("AC3: the retry on the other hub names %+v, the command committed %d %s", rep.Committed, seq, hash)
	}
	if rep.Result == nil || rep.Result.ID != item || rep.Result.Item == nil || rep.Result.Item.ID != item {
		t.Fatalf("AC3: the retry on the other hub answers %+v, the command raised %s", rep.Result, item)
	}
}
