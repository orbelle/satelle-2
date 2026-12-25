package web

import (
	"context"
	"net/http"
	"sync"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
)

const (
	atWork   = 8
	atWait   = 64
	longWait = 10 * time.Second

	waitsOfOne = 4
	waitsOfAll = 64
)

type turns struct{ held, work chan struct{} }

func newTurns(atWork, atWait int) turns {
	return turns{held: make(chan struct{}, atWork+atWait), work: make(chan struct{}, atWork)}
}

type place struct {
	turns
	mu   sync.Mutex
	has  bool
	over bool
}

type turnKey struct{}

func (t turns) gate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(out http.ResponseWriter, r *http.Request) {
		mine := &place{turns: t}
		if !mine.take(r.Context()) {
			busy(out)
			return
		}
		defer mine.leave(true)
		asked := r.WithContext(context.WithValue(r.Context(), turnKey{}, mine))
		defer func() { r.Pattern = asked.Pattern }()
		next.ServeHTTP(out, asked)
	})
}

func (p *place) take(ctx context.Context) bool {
	select {
	case p.held <- struct{}{}:
	default:
		return false
	}
	waited := time.NewTimer(longWait)
	defer waited.Stop()
	select {
	case p.work <- struct{}{}:
		p.mu.Lock()
		defer p.mu.Unlock()
		if p.has = !p.over; !p.has {
			<-p.work
			<-p.held
		}
		return p.has
	case <-waited.C:
	case <-ctx.Done():
	}
	<-p.held
	return false
}

func (p *place) leave(over bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.over = p.over || over; p.has {
		<-p.work
		<-p.held
	}
	p.has = false
}

type waits struct {
	mu  sync.Mutex
	all int
	of  map[int64]int
}

func (w *waits) begin(client int64) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.of[client] >= waitsOfOne || w.all >= waitsOfAll {
		return cloud.Refuse(http.StatusTooManyRequests, "Too many questions wait already: at most %d of one client, and %d in all. End one, or ask without wait.", waitsOfOne, waitsOfAll)
	}
	w.of[client]++
	w.all++
	return nil
}

func (w *waits) end(client int64) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.all--
	if w.of[client]--; w.of[client] == 0 {
		delete(w.of, client)
	}
}

func busy(out http.ResponseWriter) {
	out.Header().Set("Retry-After", "5")
	out.Header().Set("Cache-Control", "no-store")
	http.Error(out, "The server is busy. Ask again in a few seconds.", http.StatusServiceUnavailable)
}
