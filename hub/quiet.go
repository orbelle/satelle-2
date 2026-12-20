package hub

import (
	"cmp"
	"fmt"
	"sync"
	"time"

	"github.com/orbelle/satelle/v2/factory"
)

const QuietGap = factory.LeaseSeconds * time.Second / 2

type quiet struct {
	mu     sync.Mutex
	heard  time.Time
	seeded bool
}

func (h Server) wall() time.Time {
	if h.Wall != nil {
		return h.Wall()
	}
	return time.Now()
}

func (h Server) heard(w *headWatch) error {
	q := &w.quiet
	q.mu.Lock()
	defer q.mu.Unlock()
	now, gap := h.wall(), cmp.Or(h.Quiet, QuietGap)
	by := now.Sub(q.heard)
	if !q.seeded || by > gap {
		x, err := h.Factory.Expiries()
		if err != nil {
			return err
		}
		last := x.LastHeard()
		switch {
		case last.IsZero() && !q.seeded:
			by = 0
		case !last.IsZero() && !q.seeded:
			by = h.Factory.Now().Sub(last)
		case !last.IsZero():
			by = min(by, h.Factory.Now().Sub(last))
		}
	}
	if by > gap {
		if _, err := h.Factory.ResumeLeases(by); err != nil {
			return fmt.Errorf("the hub served no request for %s and could not move the lease expiries by that period: %w", by.Round(time.Second), err)
		}
	}
	q.heard, q.seeded = now, true
	return nil
}
