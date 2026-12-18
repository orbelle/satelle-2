package tui

import (
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/orbelle/satelle/v2/frame"
)

func changing(reads *atomic.Int32) func(bool) (frame.Frame, error) {
	return func(bool) (frame.Frame, error) {
		f := fixture()
		f.Factory = fmt.Sprintf("press%d", reads.Add(1))
		return f, nil
	}
}

func watched(read func(bool) (frame.Frame, error), changed <-chan struct{}) *model {
	m := newModel(read, Options{}, look{utf8: true})
	m.changed = changed
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	return m
}

func TestAC4ReadsOncePerChangeAndOtherwiseOnlyOnTheThirtySecondRefresh(t *testing.T) {
	if Refresh != 30*time.Second {
		t.Fatalf("AC4: the idle refresh is %s, want 30s", Refresh)
	}
	var reads atomic.Int32
	changed := make(chan struct{}, 1)
	m := watched(changing(&reads), changed)
	run(t, m, m.fetch())
	if r := reads.Load(); r != 1 || !strings.Contains(m.View().Content, "press1") {
		t.Fatalf("AC4: idle with no change: %d reads; want 1:\n%s", r, m.View().Content)
	}
	t.Cleanup(func() { close(changed) })
	changed <- struct{}{}
	if _, ok := m.watch()().(changedMsg); !ok {
		t.Fatal("AC4: a ledger change gives no message")
	}
	const changes = 3
	for i := range changes {
		_, cmd := m.Update(changedMsg{})
		run(t, m, cmd)
		if want := fmt.Sprintf("press%d", i+2); !strings.Contains(m.View().Content, want) {
			t.Fatalf("AC4: change %d is not drawn (%s):\n%s", i+1, want, m.View().Content)
		}
	}
	if r := reads.Load(); r != 1+changes {
		t.Fatalf("AC4: %d reads for %d changes; want %d", r, changes, 1+changes)
	}
	_, cmd := m.Update(tickMsg{})
	run(t, m, cmd)
	if r := reads.Load(); r != 2+changes {
		t.Fatalf("AC4: the refresh tick read %d times; want once", r-1-changes)
	}
}

func TestAC3AKeyOrAResizeRedrawsAtOnceWithoutReadingTheLedger(t *testing.T) {
	var reads atomic.Int32
	m := watched(changing(&reads), nil)
	run(t, m, m.Init())
	before := m.View().Content
	if _, cmd := m.Update(key(tea.KeyDown)); cmd != nil {
		t.Fatal("AC3: a key asks for a read")
	}
	if m.View().Content == before {
		t.Fatalf("AC3: a key does not redraw:\n%s", before)
	}
	if _, cmd := m.Update(tea.WindowSizeMsg{Width: 100, Height: 24}); cmd != nil {
		t.Fatal("AC3: a resize asks for a read")
	}
	if lines := strings.Split(m.View().Content, "\n"); width(lines[0]) <= 80 {
		t.Fatalf("AC3: a resize does not re-lay the board:\n%s", m.View().Content)
	}
	if r := reads.Load(); r != 1 {
		t.Fatalf("AC3: a key and a resize read the ledger %d times; want only the first read", r-1)
	}
}

func TestAC2AChangeDuringAReadIsReadAgain(t *testing.T) {
	var reads atomic.Int32
	m := watched(changing(&reads), nil)
	inflight := m.fetch()
	m.Update(changedMsg{})
	if r := reads.Load(); r != 0 {
		t.Fatalf("AC2: a second read started during the first (%d reads)", r)
	}
	run(t, m, inflight)
	if r := reads.Load(); r != 2 {
		t.Fatalf("AC2: a change recorded during a read was read %d times after it; want once", r-1)
	}
}
