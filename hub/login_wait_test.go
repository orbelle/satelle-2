package hub

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeClock is an injected clock: the test moves now and sends the ticks.
type fakeClock struct {
	mu      sync.Mutex
	now     time.Time
	tick    chan time.Time
	tickers []time.Duration
}

func newFakeClock() *fakeClock {
	return &fakeClock{now: time.Date(2026, 12, 16, 7, 0, 0, 0, time.UTC), tick: make(chan time.Time)}
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeClock) Ticker(d time.Duration) (<-chan time.Time, func()) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.tickers = append(c.tickers, d)
	return c.tick, func() {}
}

// advance moves the clock by d and delivers one tick to the wait.
func (c *fakeClock) advance(d time.Duration) {
	c.mu.Lock()
	c.now = c.now.Add(d)
	now := c.now
	c.mu.Unlock()
	c.tick <- now
}

func (c *fakeClock) tickerCount() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.tickers)
}

// lines is a Progress writer that hands each write to the test.
type lines chan string

func (l lines) Write(p []byte) (int, error) { l <- string(p); return len(p), nil }

// drain returns everything written so far, without blocking.
func (l lines) drain() string {
	var b strings.Builder
	for {
		select {
		case s := <-l:
			b.WriteString(s)
		default:
			return b.String()
		}
	}
}

// AC1, AC2, AC5: the wait starts by saying the browser must run on this
// machine (the callback on 127.0.0.1) and the time limit, then states the
// time left once per (injected) minute, and a callback still completes it.
func TestLoginWaitSaysWhereAndHowLong(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	h := newFakeHub(t)
	clock := newFakeClock()
	out := make(lines, 16)
	authorize := make(chan string, 1)
	done := make(chan error, 1)
	go func() {
		_, err := Login{Hub: h.URL, Timeout: 5 * time.Minute, Progress: out, Remind: true, Clock: clock,
			Open: func(u string) error { authorize <- u; return nil }}.Run(context.Background())
		done <- err
	}()
	q, err := url.Parse(<-authorize)
	if err != nil {
		t.Fatal(err)
	}
	start := <-out
	for _, want := range []string{"must run on this machine", "127.0.0.1:", "Waiting up to 5m; press Ctrl-C to cancel."} {
		if !strings.Contains(start, want) {
			t.Errorf("AC1: start message %q lacks %q", start, want)
		}
	}
	for _, left := range []string{"4m", "3m"} {
		clock.advance(time.Minute)
		if got, want := <-out, "Still waiting for the browser: "+left+" left.\n"; got != want {
			t.Errorf("AC2: reminder %q, want %q", got, want)
		}
	}
	clock.mu.Lock()
	d := clock.tickers
	clock.mu.Unlock()
	if len(d) != 1 || d[0] != time.Minute {
		t.Errorf("AC2: tickers %v, want one per minute", d)
	}
	resp, err := http.Get(q.Query().Get("redirect_uri") + "?" + url.Values{"code": {"the-code"}, "state": {q.Query().Get("state")}}.Encode())
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if rest := out.drain(); rest != "" {
		t.Errorf("after the callback: %q", rest)
	}
}

// AC2, AC3, AC5: without Remind (stderr not a terminal) there are no
// reminders, and the timeout says how long it waited and what to do, not
// "context deadline exceeded".
func TestLoginWaitTimeoutText(t *testing.T) {
	h := newFakeHub(t)
	clock := newFakeClock()
	out := make(lines, 16)
	_, err := Login{Hub: h.URL, Timeout: 300 * time.Millisecond, Progress: out, Clock: clock,
		Open: func(string) error { return nil }}.Run(context.Background())
	want := "sign-in not completed within 300ms: no browser reached this machine; use satelle login " + h.URL + " --device if the browser is elsewhere"
	if err == nil || err.Error() != want {
		t.Fatalf("AC3: timeout error %v, want %q", err, want)
	}
	if strings.Contains(err.Error(), "deadline exceeded") {
		t.Errorf("AC3: %v", err)
	}
	if n := clock.tickerCount(); n != 0 {
		t.Errorf("AC2: %d reminder tickers without a terminal", n)
	}
	text := out.drain()
	if !strings.Contains(text, "Waiting up to 300ms; press Ctrl-C to cancel.") || strings.Contains(text, "Still waiting") {
		t.Errorf("AC1, AC2: progress %q", text)
	}
}

// AC3: the default limit reads as 5m in the messages.
func TestShortDuration(t *testing.T) {
	for d, want := range map[time.Duration]string{
		5 * time.Minute: "5m",
		4*time.Minute + 59*time.Second + 600*time.Millisecond: "5m",
		90 * time.Second:           "1m30s",
		time.Hour:                  "1h",
		time.Hour + 30*time.Minute: "1h30m",
		300 * time.Millisecond:     "300ms",
		45 * time.Second:           "45s",
	} {
		if got := ShortDuration(d); got != want {
			t.Errorf("AC3: ShortDuration(%s) = %q, want %q", d, got, want)
		}
	}
}

// AC4, AC5: cancelling the context during the wait (Ctrl-C) ends it with
// "sign-in cancelled" and no timeout text.
func TestLoginWaitCancelled(t *testing.T) {
	h := newFakeHub(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	out := make(lines, 16)
	_, err := Login{Hub: h.URL, Timeout: time.Minute, Progress: out, Remind: true, Clock: newFakeClock(),
		Open: func(string) error { go cancel(); return nil }}.Run(ctx)
	if !errors.Is(err, ErrSignInCancelled) || err.Error() != "sign-in cancelled" {
		t.Fatalf("AC4: cancelled wait: %v", err)
	}
	if s := err.Error(); strings.Contains(s, "within") || strings.Contains(s, "deadline") || strings.Contains(s, "--device") {
		t.Errorf("AC4: timeout text in %q", s)
	}
}
