package tui

import (
	"bytes"
	"context"
	"fmt"
	"math"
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
	refresh := time.NewTicker(Refresh)
	defer refresh.Stop()
	out := newScreen()
	start := time.Now()
	stop := run(t, changing(&reads), signals{changed: changed, ticks: refresh.C}, out, fixed)
	out.await(t, 2*time.Second, "the first frame")
	time.Sleep(idleInterval)
	if n, r := out.count(), reads.Load(); n != 1 || r != 1 {
		t.Fatalf("AC4: idle for %s with no change: %d renders, %d reads; want 1 and 1", idleInterval, n, r)
	}
	const changes = 3
	for i := range changes {
		changed <- struct{}{}
		out.await(t, 2*time.Second, fmt.Sprintf("change %d", i+1))
	}
	time.Sleep(quietAfterChanges)
	stop()
	limit := changes + int(math.Ceil(time.Since(start).Seconds()))
	if n := out.count(); n > limit {
		t.Fatalf("AC4: %d renders for %d changes over %s; at most %d", n, changes, time.Since(start).Round(time.Millisecond), limit)
	}
	if r := reads.Load(); r != 1+changes {
		t.Fatalf("AC4: %d reads for %d changes; want %d", r, changes, 1+changes)
	}
}

func TestAC3AKeyOrAResizeRedrawsAtOnceWithoutReadingTheLedger(t *testing.T) {
	var reads atomic.Int32
	input := make(chan byte)
	resized := make(chan os.Signal, 1)
	var width atomic.Int32
	width.Store(80)
	out := newScreen()
	stop := run(t, changing(&reads), signals{input: input, resized: resized}, out, func() (int, int) { return int(width.Load()), 24 })
	defer stop()
	out.await(t, 2*time.Second, "the first frame")
	at := time.Now()
	input <- down
	out.await(t, 250*time.Millisecond, "a key press")
	t.Logf("AC3: key redrawn in %s", time.Since(at))
	width.Store(100)
	at = time.Now()
	resized <- os.Interrupt
	out.await(t, 250*time.Millisecond, "a resize")
	t.Logf("AC3: resize redrawn in %s", time.Since(at))
	if r := reads.Load(); r != 1 {
		t.Fatalf("AC3: a key and a resize read the ledger %d times; want only the first read", r-1)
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
