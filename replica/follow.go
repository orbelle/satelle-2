package replica

import (
	"context"
	"time"
)

const (
	PollWait   = 25 * time.Second
	RetryFirst = time.Second
	RetryLast  = 30 * time.Second
)

type Followed struct {
	Moved bool
	Err   error
	Age   time.Duration
	Retry time.Duration
}

func (s *Store) Follow(ctx context.Context, each func(Followed)) {
	var retry time.Duration
	for ctx.Err() == nil {
		moved, err := s.await(ctx)
		if ctx.Err() != nil {
			return
		}
		retry = nextRetry(retry, err)
		if each != nil {
			age, _ := s.Age()
			each(Followed{Moved: moved, Err: err, Age: age, Retry: retry})
		}
		if err == nil {
			continue
		}
		select {
		case <-ctx.Done():
			return
		case <-s.wait(retry):
		}
	}
}

func nextRetry(last time.Duration, err error) time.Duration {
	if err == nil {
		return 0
	}
	return min(max(2*last, RetryFirst), RetryLast)
}

func (s *Store) wait(d time.Duration) <-chan time.Time {
	if s.after != nil {
		return s.after(d)
	}
	return time.After(d)
}
