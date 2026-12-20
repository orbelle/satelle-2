package tui

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/frame"
)

type screen struct {
	mu      sync.Mutex
	renders int
	drawn   chan struct{}
}

func newScreen() *screen { return &screen{drawn: make(chan struct{}, 16)} }

func (s *screen) Write(p []byte) (int, error) {
	if bytes.HasPrefix(p, []byte("\x1b[H\x1b[2J")) {
		s.mu.Lock()
		s.renders++
		s.mu.Unlock()
		s.drawn <- struct{}{}
	}
	return len(p), nil
}

func (s *screen) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.renders
}

func (s *screen) await(t *testing.T, within time.Duration, what string) {
	t.Helper()
	select {
	case <-s.drawn:
	case <-time.After(within):
		t.Fatalf("no render within %s of %s", within, what)
	}
}

func changing(reads *atomic.Int32) func(bool) (frame.Frame, error) {
	return func(bool) (frame.Frame, error) {
		f := fixture()
		f.Factory = fmt.Sprintf("press%d", reads.Add(1))
		return f, nil
	}
}

func run(t *testing.T, read func(bool) (frame.Frame, error), s signals, out *screen, size func() (int, int)) func() {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- loop(ctx, read, Options{}, false, s, out, size) }()
	return func() {
		cancel()
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
}

func fixed() (int, int) { return 80, 24 }

func TestAC4RendersAtMostOncePerChangePlusOncePerSecondWhileIdle(t *testing.T) {
	const idleInterval, quietAfterChanges = 2 * time.Second, time.Second
	var reads atomic.Int32
	changed := make(chan struct{}, 1)
	ticks := make(chan time.Time)
	out := newScreen()
	stop := run(t, changing(&reads), signals{changed: changed, ticks: ticks}, out, fixed)
	out.await(t, 10*time.Second, "the first frame")
	time.Sleep(idleInterval)
	if n, r := out.count(), reads.Load(); n != 1 || r != 1 {
		t.Fatalf("AC4: idle for %s with no change: %d renders, %d reads; want 1 and 1", idleInterval, n, r)
	}
	const changes, refreshes = 3, 2
	for i := range changes {
		changed <- struct{}{}
		out.await(t, 10*time.Second, fmt.Sprintf("change %d", i+1))
	}
	for i := range refreshes {
		ticks <- time.Time{}
		out.await(t, 10*time.Second, fmt.Sprintf("refresh tick %d", i+1))
	}
	time.Sleep(quietAfterChanges)
	stop()
	if n, r := out.count(), reads.Load(); n != 1+changes+refreshes || r != 1+changes+refreshes {
		t.Fatalf("AC4: %d renders and %d reads for %d changes and %d refresh ticks; want %d of each", n, r, changes, refreshes, 1+changes+refreshes)
	}
}

type redrawn struct {
	out     *screen
	reads   *atomic.Int32
	input   chan byte
	resized chan os.Signal
	width   *atomic.Int32
}

func redrawing(t *testing.T) *redrawn {
	t.Helper()
	r := &redrawn{out: newScreen(), reads: new(atomic.Int32), input: make(chan byte), resized: make(chan os.Signal, 1), width: new(atomic.Int32)}
	r.width.Store(80)
	t.Cleanup(run(t, changing(r.reads), signals{input: r.input, resized: r.resized}, r.out, func() (int, int) { return int(r.width.Load()), 24 }))
	r.out.await(t, 10*time.Second, "the first frame")
	return r
}

func (r *redrawn) press(t *testing.T) {
	t.Helper()
	r.input <- down
	r.out.await(t, 10*time.Second, "a key press")
}

func (r *redrawn) resize(t *testing.T) {
	t.Helper()
	r.width.Store(r.width.Load() + 20)
	r.resized <- os.Interrupt
	r.out.await(t, 10*time.Second, "a resize")
}

func TestAC3AKeyOrAResizeRedrawsAtOnceWithoutReadingTheLedger(t *testing.T) {
	r := redrawing(t)
	r.press(t)
	r.resize(t)
	if n := r.reads.Load(); n != 1 {
		t.Fatalf("AC3: a key and a resize read the ledger %d times; want only the first read", n-1)
	}
}

func TestAC2AChangeDuringAReadIsReadAgain(t *testing.T) {
	var reads atomic.Int32
	release := make(chan struct{})
	started := make(chan int32, 4)
	read := func(mine bool) (frame.Frame, error) {
		n := reads.Add(1)
		started <- n
		if n == 1 {
			<-release
		}
		return changing(new(atomic.Int32))(mine)
	}
	changed := make(chan struct{}, 1)
	stop := run(t, read, signals{changed: changed}, newScreen(), fixed)
	defer stop()
	<-started
	changed <- struct{}{}
	time.Sleep(50 * time.Millisecond)
	close(release)
	select {
	case n := <-started:
		if n != 2 {
			t.Fatalf("AC2: read %d after the change", n)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("AC2: a change recorded during a read was never read")
	}
}
