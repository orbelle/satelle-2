package host

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/client"
)

type tenure struct {
	calls sync.Mutex
	mu    sync.Mutex
	in    *joined
	beat  cloud.Beat
	term  uint64
	until time.Time
}

func (t *tenure) says(b cloud.Beat) {
	b.Term, b.Holds, b.Gives, b.Ends, b.Answers, b.Grace = 0, nil, nil, nil, nil, nil
	t.calls.Lock()
	defer t.calls.Unlock()
	t.mu.Lock()
	defer t.mu.Unlock()
	t.beat = b
}

func (t *tenure) begins(j *joined, term uint64) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.in, t.term, t.until = j, term, time.Now().Add(bringing)
}

func (t *tenure) ends() {
	t.mu.Lock()
	t.in = nil
	t.mu.Unlock()
	t.calls.Lock()
	defer t.calls.Unlock()
}

func (t *tenure) now() (j *joined, b cloud.Beat, term uint64) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if !before(t.until) {
		return nil, b, 0
	}
	return t.in, t.beat, t.term
}

func (f *Factory) keepsLead(whole context.Context) error {
	f.tenure.calls.Lock()
	defer f.tenure.calls.Unlock()
	j, b, term := f.tenure.now()
	if j == nil {
		return nil
	}
	end := f.role.good(term, time.Time{})
	if !before(end) || time.Until(end) > cloud.LeaseLife*2/3 {
		return nil
	}
	s, err := client.SignedIn(j.Server)
	if err != nil {
		return err
	}
	f.share.beat(&b)
	asked := time.Now()
	if limit := asked.Add(answering); limit.Before(end) {
		end = limit
	}
	ctx, cancel := context.WithDeadline(whole, end)
	defer cancel()
	n, err := s.Beat(ctx, j.Name, b)
	if !errors.Is(whole.Err(), context.Canceled) {
		f.still.calls(asked, !unanswered(answered(whole, err)))
	}
	if err != nil || !n.Prime || n.Yield || n.Term != term {
		return err
	}
	until := asked.Add(time.Duration(n.Milliseconds) * time.Millisecond)
	if !f.role.renews(term, until) {
		return nil
	}
	return f.amend(j, func(now *joined) { now.Until = until })
}
