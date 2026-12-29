package host

import (
	"context"
	"math/rand/v2"
	"sync"
	"time"

	"github.com/orbelle/satelle/v2/cloud/client"
)

const (
	leastPause = 2 * time.Second
	mostPause  = time.Minute
)

type speaker struct {
	at   client.SignIn
	name string
}

type hearing struct {
	mu    sync.Mutex
	to    speaker
	ends  context.CancelFunc
	open  bool
	woken chan struct{}
}

func (h *hearing) goes(at client.SignIn, name string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	to := speaker{at, name}
	if h.to == to {
		return
	}
	h.to, h.open = to, false
	if h.ends != nil {
		h.ends()
	}
}

func (h *hearing) begins(ctx context.Context) (context.Context, speaker) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.ends != nil {
		h.ends()
	}
	ctx, h.ends = context.WithCancel(ctx)
	return ctx, h.to
}

func (h *hearing) opens(ctx context.Context) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.open = ctx.Err() == nil
}

func (h *hearing) lost() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.open = false
}

func (h *hearing) listens() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.open
}

func (h *hearing) wakes() {
	select {
	case h.woken <- struct{}{}:
	default:
	}
}

func (h *hearing) keeps(whole context.Context, connect func(ctx context.Context, to speaker, opened func())) {
	pause := leastPause
	for whole.Err() == nil {
		ctx, to := h.begins(whole)
		if to == (speaker{}) {
			<-ctx.Done()
			continue
		}
		var since time.Time
		connect(ctx, to, func() {
			since = time.Now()
			h.opens(ctx)
		})
		h.lost()
		if !since.IsZero() && time.Since(since) >= mostPause {
			pause = leastPause
		}
		wait(ctx, pause/2+rand.N(pause/2))
		if pause = min(2*pause, mostPause); ctx.Err() != nil {
			pause = leastPause
		}
	}
}

func (f *Factory) listen(ctx context.Context) {
	f.hearing.keeps(ctx, func(ctx context.Context, to speaker, opened func()) {
		to.at.Listen(ctx, to.name, opened, func() {
			f.share.hurry.Store(true)
			f.hearing.wakes()
		})
	})
}
