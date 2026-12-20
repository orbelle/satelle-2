package replica

import (
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/hub"
)

func countWaits(s *Store) *[]time.Duration {
	var waits []time.Duration
	s.after = func(d time.Duration) <-chan time.Time {
		waits = append(waits, d)
		c := make(chan time.Time, 1)
		c <- time.Now()
		return c
	}
	return &waits
}

// Review of d590ab1f, finding 5: one command is bounded by one budget, so a
// hub that names a wait longer than what is left is not waited for: the
// caller hears the hub is busy at once, never after minutes.
func TestAShedCommandIsNotWaitedForPastItsBudget(t *testing.T) {
	f, _, _ := newHub(t)
	proxy := &shedding{next: hub.NewHandler(f), sheds: 1 << 30, retryAfter: "60"}
	srv := httptest.NewServer(proxy)
	t.Cleanup(srv.Close)
	s := join(t, f, srv.URL, "bob")
	s.Timeout = DefaultTimeout
	waits := countWaits(s)
	_, err := s.NewStory("bob", factory.StoryFile{Title: "over budget"})
	if !hub.Busy(err) || hub.Unreachable(err) {
		t.Fatalf("a command shed past its budget: %v, want busy", err)
	}
	if len(*waits) != 0 || len(proxy.keys) != 1 {
		t.Fatalf("a command shed for 60s with a %s budget waited %v and was sent %d times", CommandBudget, *waits, len(proxy.keys))
	}
}

// Review of d590ab1f, finding 5: a shed renewal is not sent again once the
// wait would take it past its lease (the hub would refuse it); one whose
// lease outlasts the wait is.
func TestAShedRenewalIsNotSentAgainPastItsLease(t *testing.T) {
	f, _, _ := newHub(t)
	r, err := f.NewStory("bob", factory.StoryFile{Title: "leased", Body: "## Intent\nRenewed"})
	check(t, err)
	_, err = f.ConfirmStory("bob", r.ID)
	check(t, err)
	for _, tc := range []struct {
		name  string
		left  time.Duration
		waits int
	}{
		{"ending", 2 * time.Second, 0},
		{"live", time.Minute, ShedRetries},
	} {
		t.Run(tc.name, func(t *testing.T) {
			proxy := &shedding{next: hub.NewHandler(f), skip: 1, sheds: 1 << 30}
			srv := httptest.NewServer(proxy)
			t.Cleanup(srv.Close)
			agent := join(t, f, srv.URL, "agent")
			claimed, err := agent.Claim("agent", factory.Claim{Item: r.ID})
			check(t, err)
			t.Cleanup(func() { _ = f.Release("agent", r.ID, claimed.Lease.Epoch) })
			until := time.UnixMilli(claimed.Lease.Until)
			agent.Clock = func() time.Time { return until.Add(-tc.left) }
			waits := countWaits(agent)
			if _, err := agent.Renew("agent", r.ID, claimed.Lease.Epoch); !hub.Busy(err) {
				t.Fatalf("a renewal the hub sheds: %v", err)
			}
			if len(*waits) != tc.waits {
				t.Fatalf("a shed renewal %s before its lease ends waited %d times, want %d", tc.left, len(*waits), tc.waits)
			}
		})
	}
}

// late commits the first command it is sent but never answers it: it holds
// the answer until the client gives up, as a hub whose answer arrives one
// transit after the client's deadline does.
type late struct {
	next http.Handler
	mu   sync.Mutex
	keys []string
}

func (l *late) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/v1/command" {
		l.mu.Lock()
		l.keys = append(l.keys, r.Header.Get(hub.IdempotencyKey))
		first := len(l.keys) == 1
		l.mu.Unlock()
		if first {
			r.Header.Del(hub.TimeoutHeader)
			l.next.ServeHTTP(httptest.NewRecorder(), r)
			<-r.Context().Done()
			return
		}
	}
	l.next.ServeHTTP(w, r)
}

// Review of d590ab1f, finding 4: a command the hub committed after its
// client's deadline passed is sent once more under the same key, and the
// caller is given the reply the hub kept, not told it failed.
func TestACommandCommittedAfterTheClientsDeadlineIsSentOnceMoreAndAnsweredWithTheKeptReply(t *testing.T) {
	f, _, _ := newHub(t)
	proxy := &late{next: hub.NewHandler(f)}
	srv := httptest.NewServer(proxy)
	t.Cleanup(srv.Close)
	s := join(t, f, srv.URL, "bob")
	s.Timeout = 500 * time.Millisecond
	before := head(t, f)
	r, err := s.NewStory("bob", factory.StoryFile{Title: "committed late"})
	if err != nil {
		t.Fatalf("a command the hub committed after the client's deadline failed: %v", err)
	}
	if len(proxy.keys) != 2 || proxy.keys[0] == "" || proxy.keys[1] != proxy.keys[0] {
		t.Fatalf("the command was sent under keys %q, want one key twice", proxy.keys)
	}
	state, err := f.Snapshot()
	check(t, err)
	created := 0
	for _, e := range state.Events[before:] {
		if e.Operation == "story.new" {
			created++
			if e.Subject != r.ID {
				t.Fatalf("story %s was created, the answer names %s", e.Subject, r.ID)
			}
		}
	}
	if created != 1 {
		t.Fatalf("the command sent twice created %d stories", created)
	}
}

// Residual C: a store's Deadline (a hook's, set below its harness timeout)
// ends a command whatever its budget: a shed command is not waited for and
// sent again past it.
func TestAStoresDeadlineEndsAShedCommandBeforeItsBudget(t *testing.T) {
	f, _, _ := newHub(t)
	proxy := &shedding{next: hub.NewHandler(f), sheds: 1 << 30, retryAfter: "1"}
	srv := httptest.NewServer(proxy)
	t.Cleanup(srv.Close)
	s := join(t, f, srv.URL, "bob")
	s.Timeout = time.Second
	s.Deadline = time.Now().Add(1500 * time.Millisecond)
	waits := countWaits(s)
	if _, err := s.NewStory("bob", factory.StoryFile{Title: "hook deadline"}); !hub.Busy(err) {
		t.Fatalf("a shed command under a deadline: %v", err)
	}
	if len(*waits) != 0 || len(proxy.keys) != 1 {
		t.Fatalf("a shed command with 1.5s to its deadline waited %v and was sent %d times", *waits, len(proxy.keys))
	}
}

// Residual B: the driver's store tells it the hub is busy at the first shed,
// without waiting, so its sweep ends and waits the Retry-After itself.
func TestNoShedRetryAnswersBusyAtTheFirstShed(t *testing.T) {
	f, _, _ := newHub(t)
	proxy := &shedding{next: hub.NewHandler(f), sheds: 1 << 30}
	srv := httptest.NewServer(proxy)
	t.Cleanup(srv.Close)
	s := join(t, f, srv.URL, "bob")
	s.NoShedRetry = true
	waits := countWaits(s)
	_, err := s.NewStory("bob", factory.StoryFile{Title: "driver"})
	if after, ok := hub.RetryAfter(err); !hub.Busy(err) || !ok || after != 2*time.Second {
		t.Fatalf("the driver's store answered %v, want busy with the hub's Retry-After", err)
	}
	if len(*waits) != 0 || len(proxy.keys) != 1 {
		t.Fatalf("the driver's store waited %v and sent the command %d times", *waits, len(proxy.keys))
	}
}
