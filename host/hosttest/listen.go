package hosttest

import (
	"context"
	"io"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/client"
)

type Wired int

const (
	passes Wired = iota
	Broken
	Unknown404
	StandsIn
)

type wire struct {
	mu    sync.Mutex
	way   Wired
	asked int
	open  map[*http.Request]context.CancelFunc
	texts chan string
}

type cutting struct {
	atomic.Bool
	wire *wire
}

func (c *cutting) Store(cut bool) {
	c.Bool.Store(cut)
	if cut {
		c.wire.mu.Lock()
		defer c.wire.mu.Unlock()
		c.wire.ends()
	}
}

func (l *wire) ends() {
	for _, end := range l.open {
		end()
	}
}

func (l *wire) Goes(way Wired) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.way, l.asked = way, 0; l.texts == nil {
		l.texts = make(chan string)
	}
	l.ends()
}

func (l *wire) Now() (asked, open int) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.asked, len(l.open)
}

func (l *wire) takes(r *http.Request, cut *cutting) (*http.Request, Wired, func()) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.asked++
	if cut.Load() || l.way == Broken {
		return r, Broken, func() {}
	}
	if l.way == Unknown404 {
		return r, Unknown404, func() {}
	}
	ctx, end := context.WithCancel(r.Context())
	r = r.WithContext(ctx)
	if l.open == nil {
		l.open = map[*http.Request]context.CancelFunc{}
	}
	l.open[r] = end
	return r, l.way, func() {
		end()
		l.mu.Lock()
		defer l.mu.Unlock()
		delete(l.open, r)
	}
}

func (l *wire) carry(w http.ResponseWriter, r *http.Request, cut *cutting, on http.Handler) {
	r, way, over := l.takes(r, cut)
	defer over()
	switch way {
	case Broken:
		w.WriteHeader(http.StatusBadGateway)
	case Unknown404:
		http.NotFound(w, r)
	case passes:
		on.ServeHTTP(w, r)
	case StandsIn:
		w.Header().Set("Content-Type", "text/event-stream")
		silent := time.NewTicker(20 * time.Second)
		defer silent.Stop()
		for text := ":\n\n"; ; {
			io.WriteString(w, text)
			http.NewResponseController(w).Flush()
			select {
			case <-r.Context().Done():
				return
			case text = <-l.texts:
				if text == "" {
					return
				}
			case <-silent.C:
				text = ":\n\n"
			}
		}
	}
}

func (m *Member) Notifies(n int) {
	m.T.Helper()
	select {
	case m.Wire.texts <- strings.Repeat("data: {}\n\n", n):
	case <-time.After(10 * time.Second):
		m.T.Fatal("no connection for notices takes a notice")
	}
}

func (m *Member) ReadsToTheEnd() {
	m.T.Helper()
	m.Wire.mu.Lock()
	m.Wire.way = Broken
	m.Wire.mu.Unlock()
	m.Notifies(0)
	m.HearsNothing()
}

func (m *Member) Listens() {
	m.T.Helper()
	m.Until("its one connection for notices is open", func() bool {
		_, open := m.Wire.Now()
		return open == 1 && m.Hearing.Listens()
	})
}

func (m *Member) ListensWhereItCalls() bool {
	now, err := client.SignedIn(m.Server)
	atServer := 0
	if now.Hub == m.Server {
		atServer = 1
	}
	_, open := m.Wire.Now()
	return err == nil && m.Hearing.Listens() && open == atServer
}

func (m *Member) HearsNothing() {
	m.T.Helper()
	m.Until("its connection for notices is lost", func() bool {
		_, open := m.Wire.Now()
		return open == 0 && !m.Hearing.Listens()
	})
}

func (m *Member) Calls() <-chan struct{} {
	calls := make(chan struct{}, 10_000)
	m.WhenAsking(func(r *http.Request) {
		if r.URL.Path == cloud.PrimePath {
			calls <- struct{}{}
		}
	})
	return calls
}

func (s *Site) Alone() *Member {
	s.T.Helper()
	w := NewSmall(s.T)
	w.ApplyNow()
	m := s.Member(w, false)
	_, err := m.Join(s.T.Context(), m.Server, "")
	Must(s.T, err)
	m.Wire.Goes(StandsIn)
	m.ServeNow()
	m.Listens()
	return m
}
