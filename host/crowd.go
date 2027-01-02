package host

import (
	"context"
	"slices"
	"sync"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
)

type placeless struct {
	visit int
	since time.Time
	full  []string
}

type crowd struct {
	mu      sync.Mutex
	waits   map[piece]placeless
	pressed map[int64]time.Time
	room    *cloud.Room
}

func (c *crowd) now() *cloud.Room {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.room
}

func (c *crowd) leaves(p piece) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.waits, p)
}

func (f *Factory) waitsForPlace(ctx context.Context, a engine.Action, who string, full []string, now time.Time) {
	p := pieceOf(a)
	if who == "" && len(full) != 0 && (a.Look == nil || !f.staysOnPrime(a)) {
		full = f.fullFor(ctx, a, full)
	} else {
		full = nil
	}
	if len(full) == 0 {
		f.crowd.leaves(p)
		return
	}
	f.crowd.mu.Lock()
	defer f.crowd.mu.Unlock()
	w := placeless{a.Visit, now, full}
	if was, ok := f.crowd.waits[p]; ok && was.visit == a.Visit {
		w.since = was.since
	}
	if f.crowd.waits == nil {
		f.crowd.waits = map[piece]placeless{}
	}
	f.crowd.waits[p] = w
}

func (f *Factory) fullFor(ctx context.Context, a engine.Action, full []string) []string {
	c, err := f.Config(ctx)
	if err != nil || c.Machine.RoomAfter == nil {
		return nil
	}
	why, short := f.pacedBy(c, a)
	if why == "" {
		return full
	}
	if !short {
		return nil
	}
	who, _, full := f.seat(ctx, c, a)
	if who != "" {
		return nil
	}
	return full
}

func (f *Factory) noteRoom(ctx context.Context, now time.Time) {
	_, may := f.role.may()
	c, err := f.Config(ctx)
	var due []engine.Action
	if err == nil && may && c.Machine.RoomAfter != nil {
		due, err = f.Book.Due()
	}
	hosts := f.role.known()
	f.crowd.mu.Lock()
	defer f.crowd.mu.Unlock()
	f.crowd.room = nil
	if err != nil || !may || c.Machine.RoomAfter == nil {
		f.crowd.waits, f.crowd.pressed = nil, nil
		return
	}
	still := map[piece]placeless{}
	items := map[string]bool{}
	room := cloud.Room{Since: now}
	for _, a := range due {
		w, ok := f.crowd.waits[pieceOf(a)]
		if !ok || !a.Works() || w.visit != a.Visit {
			continue
		}
		still[pieceOf(a)], items[a.Item] = w, true
		if w.since.Before(room.Since) {
			room.Since = w.since
		}
		for _, h := range hosts {
			if slices.Contains(w.full, h.Worker()) && !slices.Contains(room.Full, h.ID) {
				room.Full = append(room.Full, h.ID)
			}
		}
	}
	room.Items = len(items)
	slices.Sort(room.Full)
	after := time.Duration(*c.Machine.RoomAfter)
	short, pressed := now.Sub(room.Since) >= after, map[int64]time.Time{}
	for _, h := range hosts {
		if o, _ := f.offerOf(h); o.Full == "" || !slices.Contains(room.Full, h.ID) {
			continue
		}
		since, ok := f.crowd.pressed[h.ID]
		if !ok {
			since = now
		}
		pressed[h.ID], short = since, short || now.Sub(since) >= after
	}
	f.crowd.waits, f.crowd.pressed = still, pressed
	if short && room.Items != 0 {
		f.crowd.room = &room
	}
}
