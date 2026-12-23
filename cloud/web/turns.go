package web

import (
	"net/http"
	"time"
)

const (
	atWork   = 8
	atWait   = 64
	longWait = 10 * time.Second
)

type turns struct{ held, work chan struct{} }

func newTurns() turns {
	return turns{held: make(chan struct{}, atWork+atWait), work: make(chan struct{}, atWork)}
}

func (t turns) gate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(out http.ResponseWriter, r *http.Request) {
		select {
		case t.held <- struct{}{}:
			defer func() { <-t.held }()
		default:
			busy(out)
			return
		}
		waited := time.NewTimer(longWait)
		defer waited.Stop()
		select {
		case t.work <- struct{}{}:
			defer func() { <-t.work }()
			next.ServeHTTP(out, r)
		case <-waited.C:
			busy(out)
		case <-r.Context().Done():
			busy(out)
		}
	})
}

func busy(out http.ResponseWriter) {
	out.Header().Set("Retry-After", "5")
	out.Header().Set("Cache-Control", "no-store")
	http.Error(out, "The server is busy. Ask again in a few seconds.", http.StatusServiceUnavailable)
}
