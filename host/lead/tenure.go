package lead

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/client"
	"github.com/orbelle/satelle/v2/host/factory"
)

type tenure struct {
	Calls sync.Mutex
	Mu    sync.Mutex
	in    *factory.Membership
	beat  cloud.Beat
	term  uint64
	Until time.Time
}

func (t *tenure) says(b cloud.Beat) {
	b.Term, b.Holds, b.Gives, b.Ends, b.Answers, b.Grace = 0, nil, nil, nil, nil, nil
	t.Calls.Lock()
	defer t.Calls.Unlock()
	t.Mu.Lock()
	defer t.Mu.Unlock()
	t.beat = b
}

func (t *tenure) begins(j *factory.Membership, term uint64) {
	t.Mu.Lock()
	defer t.Mu.Unlock()
	t.in, t.term, t.Until = j, term, time.Now().Add(factory.Bringing)
}

func (t *tenure) ends() {
	t.Mu.Lock()
	t.in = nil
	t.Mu.Unlock()
	t.Calls.Lock()
	defer t.Calls.Unlock()
}

func (t *tenure) now() (j *factory.Membership, b cloud.Beat, term uint64) {
	t.Mu.Lock()
	defer t.Mu.Unlock()
	if !factory.IsBefore(t.Until) {
		return nil, b, 0
	}
	return t.in, t.beat, t.term
}

func (f *Factory) KeepsLead(whole context.Context) error {
	f.Tenure.Calls.Lock()
	defer f.Tenure.Calls.Unlock()
	j, b, term := f.Tenure.now()
	if j == nil {
		return nil
	}
	end := f.Role.Good(term, time.Time{})
	if !factory.IsBefore(end) || time.Until(end) > cloud.LeaseLife*2/3 {
		return nil
	}
	s, err := client.SignedIn(j.Server)
	if err != nil {
		return err
	}
	f.Share.Beat(&b)
	asked := time.Now()
	if limit := asked.Add(factory.Answering); limit.Before(end) {
		end = limit
	}
	ctx, cancel := context.WithDeadline(whole, end)
	defer cancel()
	n, err := s.Beat(ctx, j.Name, b)
	if !errors.Is(whole.Err(), context.Canceled) {
		f.Still.Calls(asked, !factory.Unanswered(factory.Answered(whole, err)))
	}
	if err != nil || !n.Prime || n.Yield || n.Term != term {
		return err
	}
	until := asked.Add(time.Duration(n.Milliseconds) * time.Millisecond)
	if !f.Role.Renews(term, until) {
		return nil
	}
	return f.Amend(j, func(now *factory.Membership) { now.Until = until })
}
