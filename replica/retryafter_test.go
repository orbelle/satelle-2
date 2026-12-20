package replica

import (
	"cmp"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/hub"
)

// shedding answers the first sheds commands 503 with Retry-After, as a hub
// whose line is longer than the client's deadline does, and records every
// command's idempotency key and every path asked for.
type shedding struct {
	next  http.Handler
	sheds int
	// skip is how many commands pass before the sheds begin; retryAfter is
	// the wait named, 2 s when empty.
	skip       int
	retryAfter string

	mu    sync.Mutex
	keys  []string
	paths []string
}

func (s *shedding) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	s.paths = append(s.paths, r.URL.Path)
	shed := false
	if r.URL.Path == "/v1/command" {
		s.keys = append(s.keys, r.Header.Get(hub.IdempotencyKey))
		shed = len(s.keys) > s.skip && len(s.keys) <= s.skip+s.sheds
	}
	s.mu.Unlock()
	if shed {
		w.Header().Set("Retry-After", cmp.Or(s.retryAfter, "2"))
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = w.Write([]byte(`{"protocol":2,"error":"the hub is busy"}`))
		return
	}
	s.next.ServeHTTP(w, r)
}

// Hub root cause story 1, AC3: a command answered 503 with Retry-After is
// sent again after that wait, under the same idempotency key, and is
// committed once.
func TestAC3ACommandShedWithRetryAfterIsSentAgainAfterItUnderTheSameKey(t *testing.T) {
	f, _, _ := newHub(t)
	proxy := &shedding{next: hub.NewHandler(f), sheds: 2}
	srv := httptest.NewServer(proxy)
	t.Cleanup(srv.Close)
	s := join(t, f, srv.URL, "bob")
	var waits []time.Duration
	s.after = func(d time.Duration) <-chan time.Time {
		waits = append(waits, d)
		c := make(chan time.Time, 1)
		c <- time.Now()
		return c
	}
	before := head(t, f)
	r, err := s.NewStory("bob", factory.StoryFile{Title: "sent again"})
	if err != nil {
		t.Fatalf("AC3: a command shed twice then accepted: %v", err)
	}
	if !slices.Equal(waits, []time.Duration{2 * time.Second, 2 * time.Second}) {
		t.Fatalf("AC3: the client waited %v, want the hub's Retry-After twice", waits)
	}
	if len(proxy.keys) != 3 || proxy.keys[0] == "" || proxy.keys[1] != proxy.keys[0] || proxy.keys[2] != proxy.keys[0] {
		t.Fatalf("AC3: the command was sent under keys %q, want one key three times", proxy.keys)
	}
	state, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	created := 0
	for _, e := range state.Events[before:] {
		if e.Operation == "story.new" {
			created++
			if e.Subject != r.ID {
				t.Fatalf("AC3: story %s was created, the answer names %s", e.Subject, r.ID)
			}
		}
	}
	if created != 1 {
		t.Fatalf("AC3: the command sent three times created %d stories", created)
	}

	always := &shedding{next: hub.NewHandler(f), sheds: 1 << 30}
	srv2 := httptest.NewServer(always)
	t.Cleanup(srv2.Close)
	s2 := join(t, f, srv2.URL, "bob")
	s2.after = s.after
	waits = nil
	// Review of d590ab1f, finding 7: once the retries are spent the caller
	// is told the hub is busy, never that it is unreachable.
	if _, err := s2.NewStory("bob", factory.StoryFile{Title: "never accepted"}); !hub.Busy(err) || hub.Unreachable(err) {
		t.Fatalf("AC3: a command the hub always sheds: %v, want busy and not unreachable", err)
	}
	if len(always.keys) != ShedRetries+1 || len(waits) != ShedRetries {
		t.Fatalf("AC3: a command the hub always sheds was sent %d times after %d waits", len(always.keys), len(waits))
	}
}

// Hub root cause story 2 (duplicate processing, Gemini row 5): a driver
// sweep's reach of the hub asks whoami, never the active fold.
func TestReachAsksWhoamiNotTheActiveFold(t *testing.T) {
	f, _, _ := newHub(t)
	proxy := &shedding{next: hub.NewHandler(f)}
	srv := httptest.NewServer(proxy)
	t.Cleanup(srv.Close)
	s := join(t, f, srv.URL, "bob")
	if _, err := f.NewStory("bob", factory.StoryFile{Title: "moves the head"}); err != nil {
		t.Fatal(err)
	}
	proxy.mu.Lock()
	proxy.paths = nil
	proxy.mu.Unlock()
	if err := s.Reach(); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(proxy.paths, []string{"/v1/whoami"}) {
		t.Fatalf("Reach asked the hub for %q", proxy.paths)
	}
}
