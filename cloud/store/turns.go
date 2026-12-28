package store

import (
	"context"
	"sync"
)

type turns struct {
	mu sync.Mutex
	of map[int64]*place
}

type place struct {
	taken chan struct{}
	told  map[int64]told
}

func (t *turns) take(ctx context.Context, factory int64) (*place, error) {
	t.mu.Lock()
	if t.of == nil {
		t.of = map[int64]*place{}
	}
	p := t.of[factory]
	if p == nil {
		p = &place{taken: make(chan struct{}, 1)}
		t.of[factory] = p
	}
	t.mu.Unlock()
	select {
	case p.taken <- struct{}{}:
		return p, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (p *place) leave() { <-p.taken }
