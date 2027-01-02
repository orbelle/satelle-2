package factory

import (
	"cmp"
	"context"
	"sync"
	"time"
)

func (r Repository) LastHeld(ctx context.Context) string {
	held := ""
	if remote, alone := r.Remote(ctx); alone == nil {
		held = r.Tree().Commit(ctx, "refs/remotes/"+remote+"/"+r.Branch)
	}
	return cmp.Or(held, r.Tree().Commit(ctx, "refs/heads/"+r.Branch))
}

const StartFolder = "start"

const gathers = time.Second

type Fetch struct {
	Done   chan struct{}
	Commit string
	Err    error
}

type gathering struct {
	mu   sync.Mutex
	open map[[2]string]*Fetch
	ctx  context.Context
	stop context.CancelFunc
	all  sync.WaitGroup
}

func (s *gathering) Of(r Repository) *Fetch {
	s.mu.Lock()
	defer s.mu.Unlock()
	key := [2]string{r.Path, r.Branch}
	if o := s.open[key]; o != nil {
		return o
	}
	if s.open == nil {
		s.open = map[[2]string]*Fetch{}
		s.ctx, s.stop = context.WithCancel(context.Background())
	}
	o := &Fetch{Done: make(chan struct{})}
	s.open[key] = o
	s.all.Go(func() {
		defer close(o.Done)
		remote, _ := r.Remote(s.ctx)
		if remote != "" {
			Wait(s.ctx, gathers)
		}
		s.mu.Lock()
		delete(s.open, key)
		s.mu.Unlock()
		o.Commit, o.Err = r.newestCommit(s.ctx, remote, "refs/satelle/read/"+NewUUID())
	})
	return o
}

func (s *gathering) End() {
	s.mu.Lock()
	if s.stop != nil {
		s.stop()
	}
	s.mu.Unlock()
	s.all.Wait()
}
