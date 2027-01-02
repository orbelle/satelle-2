package share

import (
	"context"
	"slices"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/work"
)

func (f *Factory) WaitsForPlace(ctx context.Context, a engine.Action, who string, full []string, now time.Time) {
	p := work.PieceOf(a)
	if who == "" && a.Look == nil && len(full) != 0 {
		full = f.fullFor(ctx, a, full)
	} else {
		full = nil
	}
	if len(full) == 0 {
		f.Crowd.Leaves(p)
		return
	}
	f.Crowd.Mu.Lock()
	defer f.Crowd.Mu.Unlock()
	w := factory.Placeless{Visit: a.Visit, Since: now, Full: full}
	if was, ok := f.Crowd.Waits[p]; ok && was.Visit == a.Visit {
		w.Since = was.Since
	}
	if f.Crowd.Waits == nil {
		f.Crowd.Waits = map[factory.Piece]factory.Placeless{}
	}
	f.Crowd.Waits[p] = w
}

func (f *Factory) fullFor(ctx context.Context, a engine.Action, full []string) []string {
	c, err := f.Config(ctx)
	if err != nil || c.Machine.RoomAfter == nil {
		return nil
	}
	why, short := f.PacedBy(c, a)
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

func (f *Factory) NoteRoom(ctx context.Context, now time.Time) {
	_, may := f.Role.May()
	c, err := f.Config(ctx)
	var due []engine.Action
	if err == nil && may && c.Machine.RoomAfter != nil {
		due, err = f.Book.Due()
	}
	hosts := f.Role.Known()
	f.Crowd.Mu.Lock()
	defer f.Crowd.Mu.Unlock()
	f.Crowd.Room = nil
	if err != nil || !may || c.Machine.RoomAfter == nil {
		f.Crowd.Waits, f.Crowd.Pressed = nil, nil
		return
	}
	still := map[factory.Piece]factory.Placeless{}
	items := map[string]bool{}
	room := cloud.Room{Since: now}
	for _, a := range due {
		w, ok := f.Crowd.Waits[work.PieceOf(a)]
		if !ok || !a.Works() || w.Visit != a.Visit {
			continue
		}
		still[work.PieceOf(a)], items[a.Item] = w, true
		if w.Since.Before(room.Since) {
			room.Since = w.Since
		}
		for _, h := range hosts {
			if slices.Contains(w.Full, h.Worker()) && !slices.Contains(room.Full, h.ID) {
				room.Full = append(room.Full, h.ID)
			}
		}
	}
	room.Items = len(items)
	slices.Sort(room.Full)
	after := time.Duration(*c.Machine.RoomAfter)
	short, pressed := now.Sub(room.Since) >= after, map[int64]time.Time{}
	for _, h := range hosts {
		if o, _ := f.OfferOf(h); o.Full == "" || !slices.Contains(room.Full, h.ID) {
			continue
		}
		since, ok := f.Crowd.Pressed[h.ID]
		if !ok {
			since = now
		}
		pressed[h.ID], short = since, short || now.Sub(since) >= after
	}
	f.Crowd.Waits, f.Crowd.Pressed = still, pressed
	if short && room.Items != 0 {
		f.Crowd.Room = &room
	}
}
