package ledgerpg

import (
	"context"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
)

// Listener holds one connection listening on Channel and wakes whoever
// waits on a factory when an append to it is announced, from this machine
// or any other (SPEC 22.4 decision 3). A notice is a wake-up, never data:
// a woken poll reads hub_events. When the connection drops, every waiter is
// woken, and again once it listens anew, so each reads what it missed.
type Listener struct {
	db     *DB
	cancel context.CancelFunc
	done   chan struct{}

	mu        sync.Mutex
	waits     map[string]chan struct{}
	pid       uint32
	listening chan struct{} // closed at the next LISTEN
}

// Listen starts db's listener; Close stops it.
func (db *DB) Listen() *Listener {
	ctx, cancel := context.WithCancel(context.Background())
	l := &Listener{db: db, cancel: cancel, done: make(chan struct{}), waits: map[string]chan struct{}{}, listening: make(chan struct{})}
	go l.run(ctx)
	return l
}

// Close stops the listener and wakes every waiter.
func (l *Listener) Close() {
	l.cancel()
	<-l.done
}

// Changed returns a channel closed at the next notice of an append to
// factory, or when the listener's connection drops or listens anew. Take it
// before reading the store, so that an append between the read and the wait
// is not missed.
func (l *Listener) Changed(factory string) <-chan struct{} {
	l.mu.Lock()
	defer l.mu.Unlock()
	ch, ok := l.waits[factory]
	if !ok {
		ch = make(chan struct{})
		l.waits[factory] = ch
	}
	return ch
}

// Listening returns a channel closed once the listener next listens on a
// fresh connection, and that connection's backend PID when it already does.
func (l *Listener) Listening() (<-chan struct{}, uint32) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.listening, l.pid
}

func (l *Listener) wake(factory string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if ch, ok := l.waits[factory]; ok {
		close(ch)
		delete(l.waits, factory)
	}
}

func (l *Listener) wakeAll() {
	l.mu.Lock()
	defer l.mu.Unlock()
	for factory, ch := range l.waits {
		close(ch)
		delete(l.waits, factory)
	}
}

func (l *Listener) run(ctx context.Context) {
	defer close(l.done)
	defer l.wakeAll()
	backoff := 100 * time.Millisecond
	for ctx.Err() == nil {
		connected, err := l.listen(ctx)
		if connected {
			backoff = 100 * time.Millisecond
		}
		l.mu.Lock()
		l.pid = 0
		l.mu.Unlock()
		l.wakeAll()
		if ctx.Err() != nil {
			return
		}
		l.db.logf("ledger listener: %s; listening again", l.db.fail("connection lost", err))
		select {
		case <-ctx.Done():
			return
		case <-time.After(backoff):
		}
		backoff = min(2*backoff, 5*time.Second)
	}
}

// listen connects, listens on Channel and wakes waiters per notice until
// the connection fails.
func (l *Listener) listen(ctx context.Context) (bool, error) {
	cfg, err := pgx.ParseConfig(l.db.url)
	if err != nil {
		return false, err
	}
	c, cancel := context.WithTimeout(ctx, opTimeout)
	conn, err := pgx.ConnectConfig(c, cfg)
	if err == nil {
		_, err = conn.Exec(c, "LISTEN "+Channel)
	}
	cancel()
	if err != nil {
		if conn != nil {
			conn.Close(context.Background())
		}
		return false, err
	}
	defer conn.Close(context.Background())
	l.mu.Lock()
	l.pid = conn.PgConn().PID()
	close(l.listening)
	l.listening = make(chan struct{})
	l.mu.Unlock()
	// Anything appended while no connection listened is read now.
	l.wakeAll()
	for {
		n, err := conn.WaitForNotification(ctx)
		if err != nil {
			return true, err
		}
		factory, rest, _ := strings.Cut(n.Payload, " ")
		l.wake(factory)
		if strings.HasPrefix(rest, "1 ") {
			l.wake(created)
		}
	}
}

// created is the waiters' key for a factory's first append.
const created = "\x00created"

// Created returns a channel closed at the next notice of a factory's first
// append (an init, or a seed replacing a blank factory), or when the
// listener's connection drops or listens anew: a machine then adopts or
// rebinds to the factory another machine created (sto_c1a132a7).
func (l *Listener) Created() <-chan struct{} { return l.Changed(created) }
