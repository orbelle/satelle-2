package factory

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

type Speaker struct {
	At   client.SignIn
	Name string
}

type NoticeLine struct {
	mu    sync.Mutex
	to    Speaker
	ends  context.CancelFunc
	open  bool
	Woken chan struct{}
}

func (l *NoticeLine) Goes(at client.SignIn, name string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	to := Speaker{at, name}
	if l.to == to {
		return
	}
	l.to, l.open = to, false
	if l.ends != nil {
		l.ends()
	}
}

func (l *NoticeLine) begins(ctx context.Context) (context.Context, Speaker) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.ends != nil {
		l.ends()
	}
	ctx, l.ends = context.WithCancel(ctx)
	return ctx, l.to
}

func (l *NoticeLine) opens(ctx context.Context) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.open = ctx.Err() == nil
}

func (l *NoticeLine) lost() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.open = false
}

func (l *NoticeLine) Listens() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.open
}

func (l *NoticeLine) Wakes() {
	select {
	case l.Woken <- struct{}{}:
	default:
	}
}

func (l *NoticeLine) Keeps(whole context.Context, connect func(ctx context.Context, to Speaker, opened func())) {
	pause := leastPause
	for whole.Err() == nil {
		ctx, to := l.begins(whole)
		if to == (Speaker{}) {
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
		Wait(ctx, pause/2+rand.N(pause/2))
		if pause = min(2*pause, mostPause); ctx.Err() != nil {
			pause = leastPause
		}
	}
}
