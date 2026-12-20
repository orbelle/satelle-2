package ledgerpg

import (
	"context"
	"sync"
	"time"
)

// line is this process's line of commands for one factory's lock: how many
// wait or hold it, and how long one holds it (a moving average). A command
// joins the line only when the wait it can expect, those ahead of it times
// the hold, ends before its request's deadline; otherwise the hub refuses it
// at once (503 with Retry-After) instead of running it for a client that
// will have given up (decision 1 of the hub root cause).
type line struct {
	mu      sync.Mutex
	waiting int           // commands in line, the holder included
	hold    time.Duration // the moving average of one hold
}

// holdWeight is the weight of the newest hold in the moving average.
const holdWeight = 0.2

// Retry-After is at least minRetry and at most maxRetry.
const (
	minRetry = time.Second
	maxRetry = 30 * time.Second
)

// join adds a command to the line and reports true, or, when the wait it
// can expect is longer than req allows, reports false and the wait.
func (l *line) join(req context.Context, now time.Time) (time.Duration, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	expect := time.Duration(l.waiting) * l.hold
	if deadline, ok := req.Deadline(); ok && l.waiting > 0 && now.Add(expect).After(deadline) {
		return clampRetry(expect), false
	}
	l.waiting++
	return expect, true
}

func (l *line) leave() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.waiting--
}

// held records how long one command held the lock.
func (l *line) held(d time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.hold == 0 {
		l.hold = d
		return
	}
	l.hold = time.Duration(holdWeight*float64(d) + (1-holdWeight)*float64(l.hold))
}

// retryAfter is the wait the line expects now.
func (l *line) retryAfter() time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	return clampRetry(time.Duration(l.waiting) * l.hold)
}

func clampRetry(d time.Duration) time.Duration {
	return min(max(d.Round(time.Second), minRetry), maxRetry)
}

// Line reports how many commands are in this process's line for the
// factory's lock and the moving average of one hold.
func (s *Store) Line() (int, time.Duration) {
	s.line.mu.Lock()
	defer s.line.mu.Unlock()
	return s.line.waiting, s.line.hold
}
