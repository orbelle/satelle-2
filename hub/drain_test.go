package hub

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os/signal"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/kernel"
)

type logLines struct {
	mu    sync.Mutex
	lines []string
	added chan struct{}
}

func newLogLines() *logLines { return &logLines{added: make(chan struct{}, 64)} }

func (l *logLines) Write(p []byte) (int, error) {
	l.mu.Lock()
	l.lines = append(l.lines, strings.Split(strings.TrimSpace(string(p)), "\n")...)
	l.mu.Unlock()
	select {
	case l.added <- struct{}{}:
	default:
	}
	return len(p), nil
}

func (l *logLines) await(t *testing.T, prefix string) string {
	t.Helper()
	deadline := time.After(10 * time.Second)
	for {
		l.mu.Lock()
		for _, line := range l.lines {
			if strings.HasPrefix(line, prefix) {
				l.mu.Unlock()
				return line
			}
		}
		l.mu.Unlock()
		select {
		case <-l.added:
		case <-time.After(10 * time.Millisecond):
		case <-deadline:
			t.Fatalf("no log line %q in %q", prefix, l.lines)
		}
	}
}

type served struct {
	addr string
	done chan error
	log  *logLines
}

func serveDraining(t *testing.T, ctx context.Context, drain time.Duration, handler http.Handler) served {
	t.Helper()
	s := served{done: make(chan error, 1), log: newLogLines()}
	go func() {
		s.done <- Listen{Addr: "127.0.0.1:0", BehindProxy: true, Drain: drain}.Serve(ctx, handler, s.log)
	}()
	s.addr = strings.TrimPrefix(s.log.await(t, "hub listening on "), "hub listening on ")
	return s
}

func proxied(t *testing.T, method, url string) *http.Request {
	t.Helper()
	req, err := http.NewRequest(method, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("X-Forwarded-Proto", "https")
	return req
}

type httpsProxy struct{ next http.RoundTripper }

func (p httpsProxy) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("X-Forwarded-Proto", "https")
	return p.next.RoundTrip(r)
}

func TestAC1AHubGivenSIGTERMAcceptsNoNewRequestFinishesThoseInFlightAndExitsWithinItsDrainTime(t *testing.T) {
	f, err := factory.InitOwned(t.TempDir(), "test", factory.Owner{Name: "owner"})
	if err != nil {
		t.Fatal(err)
	}
	token, err := AddToken(f, "owner", "owner")
	if err != nil {
		t.Fatal(err)
	}
	entered, release := make(chan struct{}), make(chan struct{})
	mux := http.NewServeMux()
	mux.HandleFunc("/slow", func(w http.ResponseWriter, r *http.Request) {
		close(entered)
		<-release
		_, _ = io.WriteString(w, "finished")
	})
	polling := make(chan struct{})
	var reached sync.Once
	hubHandler := NewHandler(f)
	mux.Handle("/", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/events" {
			reached.Do(func() { close(polling) })
		}
		hubHandler.ServeHTTP(w, r)
	}))
	ctx, stop := signal.NotifyContext(t.Context(), syscall.SIGTERM)
	defer stop()
	const drain = 5 * time.Second
	s := serveDraining(t, ctx, drain, mux)

	client := &http.Client{Transport: &http.Transport{}}
	slow := make(chan string, 1)
	go func() {
		resp, err := client.Do(proxied(t, "GET", "http://"+s.addr+"/slow"))
		if err != nil {
			slow <- "error: " + err.Error()
			return
		}
		defer resp.Body.Close()
		body, _ := io.ReadAll(resp.Body)
		slow <- resp.Status + " " + string(body)
	}()
	<-entered
	hc, err := NewClient("http://"+s.addr, token)
	if err != nil {
		t.Fatal(err)
	}
	hc.http.Transport = httpsProxy{http.DefaultTransport}
	snap, err := hc.Snapshot(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	type polled struct {
		rep Reply
		err error
	}
	poll := make(chan polled, 1)
	go func() {
		rep, err := hc.Events(t.Context(), snap.Position.Head.Seq, 30)
		poll <- polled{rep, err}
	}()
	<-polling

	withinDrain := time.After(drain)
	if err := syscall.Kill(syscall.Getpid(), syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	s.log.await(t, "hub draining")
	refused := time.Now().Add(2 * time.Second)
	for {
		conn, err := net.DialTimeout("tcp", s.addr, time.Second)
		if err != nil {
			break
		}
		conn.Close()
		if time.Now().After(refused) {
			t.Fatal("AC1: a draining hub still accepts connections")
		}
		time.Sleep(10 * time.Millisecond)
	}
	select {
	case p := <-poll:
		if p.err != nil || p.rep.Position.Head.Seq != snap.Position.Head.Seq {
			t.Fatalf("AC1: the long poll in flight did not answer when the drain began: %+v %v", p.rep.Position, p.err)
		}
	case <-time.After(drain):
		t.Fatal("AC1: the long poll in flight held the drain")
	}
	select {
	case err := <-s.done:
		t.Fatalf("AC1: the hub exited with a request in flight: %v", err)
	case <-time.After(200 * time.Millisecond):
	}
	close(release)
	if got := <-slow; got != "200 OK finished" {
		t.Fatalf("AC1: the request in flight did not finish: %s", got)
	}
	select {
	case err := <-s.done:
		if err != nil {
			t.Fatalf("AC1: the drained hub returned %v", err)
		}
	case <-time.After(drain):
		t.Fatal("AC1: the hub did not exit within its drain time")
	}
	select {
	case <-withinDrain:
		t.Fatalf("AC1: the hub stopped beyond its drain time %s after SIGTERM", drain)
	default:
	}
}

func TestAC1AHubWhoseRequestOutlivesItsDrainTimeStillExitsWithinIt(t *testing.T) {
	stuck := make(chan struct{})
	defer close(stuck)
	entered := make(chan struct{})
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(entered)
		<-stuck
	})
	ctx, cancel := context.WithCancel(t.Context())
	const drain = 300 * time.Millisecond
	s := serveDraining(t, ctx, drain, handler)
	cut := make(chan error, 1)
	go func() {
		resp, err := (&http.Client{Transport: &http.Transport{}}).Do(proxied(t, "GET", "http://"+s.addr+"/"))
		if err == nil {
			resp.Body.Close()
		}
		cut <- err
	}()
	<-entered
	drained := time.After(drain)
	late := time.After(drain + time.Second)
	cancel()
	select {
	case err := <-s.done:
		if err != nil {
			t.Fatal(err)
		}
	case <-late:
		t.Fatal("AC1: a request beyond the drain time kept the hub running")
	}
	select {
	case <-drained:
	default:
		t.Fatalf("AC1: the hub stopped before its drain time %s with a request in flight", drain)
	}
	if err := <-cut; err == nil {
		t.Fatal("AC1: the request beyond the drain time was answered")
	}
	s.log.await(t, "hub drain time")
}

type cutOnce struct {
	next http.Handler
	mu   sync.Mutex
	cut  bool
	keys []string
}

func (c *cutOnce) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/v1/command" {
		c.next.ServeHTTP(w, r)
		return
	}
	c.mu.Lock()
	c.keys = append(c.keys, r.Header.Get(IdempotencyKey))
	first := !c.cut
	c.cut = true
	c.mu.Unlock()
	if !first {
		c.next.ServeHTTP(w, r)
		return
	}
	c.next.ServeHTTP(discard{header: http.Header{}}, r)
	conn, _, err := w.(http.Hijacker).Hijack()
	if err == nil {
		conn.Close()
	}
}

type discard struct{ header http.Header }

func (d discard) Header() http.Header         { return d.header }
func (d discard) Write(p []byte) (int, error) { return len(p), nil }
func (d discard) WriteHeader(int)             {}

func TestAC3ACommandWhoseConnectionClosedBeforeTheReplyCommitsOnceWhenRetriedAndTheReplyNamesTheEvent(t *testing.T) {
	f, err := factory.InitOwned(t.TempDir(), "test", factory.Owner{Name: "owner"})
	if err != nil {
		t.Fatal(err)
	}
	token, err := AddToken(f, "owner", "owner")
	if err != nil {
		t.Fatal(err)
	}
	cut := &cutOnce{next: NewHandler(f)}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	s := serveDraining(t, ctx, time.Second, cut)
	c, err := NewClient("http://"+s.addr, token)
	if err != nil {
		t.Fatal(err)
	}
	c.http.Transport = httpsProxy{&http.Transport{}}
	before, err := c.Snapshot(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	retried := addWorker("retried")
	retried.Base = &before.Position
	rep, err := c.Command(t.Context(), retried)
	if err != nil {
		t.Fatalf("AC3: the retried command failed: %v", err)
	}
	if len(cut.keys) != 2 || cut.keys[0] == "" || cut.keys[0] != cut.keys[1] {
		t.Fatalf("AC3: the command was not retried with its key: %q", cut.keys)
	}
	if !rep.Replayed || rep.Committed == nil || rep.Result == nil {
		t.Fatalf("AC3: the retry's reply names no committed event: %+v", rep)
	}
	s2, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	var committed []factory.Event
	for _, e := range s2.Events {
		if e.Subject == "retried" {
			committed = append(committed, e)
		}
	}
	if len(committed) != 1 {
		t.Fatalf("AC3: the retried command committed %d events", len(committed))
	}
	if rep.Committed.Seq != committed[0].Sequence || rep.Committed.Hash != committed[0].Hash {
		t.Fatalf("AC3: the reply names %+v, the command committed event %d %s", *rep.Committed, committed[0].Sequence, committed[0].Hash)
	}
	fresh, err := c.Command(t.Context(), addWorker("fresh"))
	if err != nil || fresh.Replayed || fresh.Committed == nil || fresh.Committed.Seq != rep.Committed.Seq+1 {
		t.Fatalf("AC3: a new command is not committed as its own event: %+v %v", fresh, err)
	}
}

func TestAC3TheSameKeyAgainCommitsNothingAndNamesTheFirstCommit(t *testing.T) {
	f, err := factory.InitOwned(t.TempDir(), "test", factory.Owner{Name: "owner"})
	if err != nil {
		t.Fatal(err)
	}
	token, err := AddToken(f, "owner", "owner")
	if err != nil {
		t.Fatal(err)
	}
	h := NewHandler(f)
	send := func(key string, cmd string) (int, Reply) {
		req, _ := http.NewRequest("POST", "/v1/command", strings.NewReader(cmd))
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Satelle-Protocol", strconv.Itoa(Protocol))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set(IdempotencyKey, key)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		var rep Reply
		_ = json.Unmarshal(w.Body.Bytes(), &rep)
		return w.Code, rep
	}
	add := `{"op":"principal.add","item":"twice","grant":{"Roles":["worker"]}}`
	status, first := send("k-1", add)
	if status != 200 || first.Committed == nil || first.Replayed {
		t.Fatalf("AC3: %d %+v", status, first)
	}
	status, again := send("k-1", add)
	if status != 200 || !again.Replayed || again.Committed == nil || *again.Committed != *first.Committed || again.Position.Head.Seq != first.Committed.Seq {
		t.Fatalf("AC3: the same key again: %d %+v", status, again)
	}
	snap, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	if snap.Sequence != first.Committed.Seq {
		t.Fatalf("AC3: the same key again moved the ledger from %d to %d", first.Committed.Seq, snap.Sequence)
	}
	if status, _ := send("not a key!", add); status != 400 {
		t.Fatalf("AC3: a malformed key was accepted: %d", status)
	}
}

func addWorker(name string) Command {
	return Command{Op: "principal.add", Item: name, Grant: &kernel.Principal{Roles: []string{"worker"}}}
}
