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

type noticeLine struct {
	mu    sync.Mutex
	to    speaker
	ends  context.CancelFunc
	open  bool
	woken chan struct{}
}

func (l *noticeLine) goes(at client.SignIn, name string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	to := speaker{at, name}
	if l.to == to {
		return
	}
	l.to, l.open = to, false
	if l.ends != nil {
		l.ends()
	}
}

func (l *noticeLine) begins(ctx context.Context) (context.Context, speaker) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.ends != nil {
		l.ends()
	}
	ctx, l.ends = context.WithCancel(ctx)
	return ctx, l.to
}

func (l *noticeLine) opens(ctx context.Context) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.open = ctx.Err() == nil
}

func (l *noticeLine) lost() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.open = false
}

func (l *noticeLine) listens() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.open
}

func (l *noticeLine) wakes() {
	select {
	case l.woken <- struct{}{}:
	default:
	}
}

func (l *noticeLine) keeps(whole context.Context, connect func(ctx context.Context, to speaker, opened func())) {
	pause := leastPause
	for whole.Err() == nil {
		ctx, to := l.begins(whole)
		if to == (speaker{}) {
			<-ctx.Done()
			continue
		}
		var since time.Time
		connect(ctx, to, func() {
			since = time.Now()
			l.opens(ctx)
		})
		l.lost()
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
