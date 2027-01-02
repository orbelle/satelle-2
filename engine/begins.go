package engine

import (
	"cmp"
	"fmt"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/ledger"
)

const begunField = "BegunFor"

func (a Action) light() bool { return a.Kind == KindCommand && a.NoPlace }

func (a Action) beside() bool { return a.Look != nil || a.Gate == ReviewGate }

func (it *Item) ofStay(open Attempt) bool {
	return !open.beside() && (it.Request == nil || open.seq < it.Request.seq)
}

func later(a, b time.Time) time.Time {
	if b.After(a) {
		return b
	}
	return a
}

func (b *Book) Hears(heard map[uint64]Script, around time.Duration) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.heard, b.around = heard, around
}

func (b *Book) RanOver(a Action) (over bool) {
	b.View(func(_ Applied, state State) {
		it := state.Items[a.Item]
		if it == nil {
			return
		}
		open, is := it.Open[key(a.Gate, a.Part)]
		if !is || !open.Tells || open.Asked || it.Visit != a.Visit || open.Attempt != a.Attempt || b.heard[open.seq].Began.IsZero() {
			return
		}
		d := b.deciding()
		for _, due := range d.item(it) {
			over = over || due.over || due.Kind == KindExpire && due.Gate == a.Gate && due.Part == a.Part && due.Attempt == a.Attempt
		}
	})
	return over
}

func (b *Book) begunSince(n entry) (begun map[string]time.Duration) {
	it := b.f.state.Items[n.item]
	if it == nil || !strings.HasPrefix(n.op, "engine.") {
		return nil
	}
	runs := it.telling()
	if len(runs) == 0 {
		return nil
	}
	v := b.deciding().view(it)
	for k, open := range runs {
		if s := b.heard[open.seq]; open.Began.IsZero() && !s.Began.IsZero() {
			if begun == nil {
				begun = map[string]time.Duration{}
			}
			begun[k] = max(0, v.counts.Sub(s.Began)-open.Rest)
		}
	}
	return begun
}

func (it *Item) begunFor(e ledger.Event, at time.Time) error {
	if !strings.Contains(e.Evidence, `"`+begunField+`"`) {
		return nil
	}
	return with(e, func(v struct{ BegunFor map[string]time.Duration }) {
		var first time.Time
		for k, ran := range v.BegunFor {
			open, is := it.Open[k]
			if !is || !open.Began.IsZero() {
				continue
			}
			open.Began = at.Add(-ran)
			it.Open[k] = open
			if it.ofStay(open) && (first.IsZero() || open.Began.Before(first)) {
				first = open.Began
			}
		}
		if it.Unbegun && !first.IsZero() {
			it.Began, it.Unbegun = first, false
		}
	})
}

func (it *Item) telling() map[string]Attempt {
	var all map[string]Attempt
	for k, open := range it.Open {
		if open.Tells && !open.Asked {
			if all == nil {
				all = map[string]Attempt{}
			}
			all[k] = open
		}
	}
	return all
}

func (v view) ran(open Attempt) (began time.Time, ran time.Duration, ended, heard bool) {
	s := v.heard[open.seq]
	if s.Began.IsZero() {
		return began, 0, false, false
	}
	if began = open.Began; began.IsZero() {
		began = s.Began.Add(open.Rest)
	}
	return began, s.Ran - open.Rest - v.now.Sub(v.counts), !s.Ended.IsZero(), true
}

func exceeds(ran time.Duration, limit Duration, ended bool) bool {
	return ran > time.Duration(limit) || ran == time.Duration(limit) && !ended
}

func (v view) isOver(most Duration, open Attempt) bool {
	if !open.Tells {
		return v.spent(most, open.Started)
	}
	if open.Asked {
		return v.spent(most, cmp.Or(open.Began, open.Started))
	}
	_, ran, ended, heard := v.ran(open)
	return most != 0 && heard && exceeds(ran, most, ended)
}

func (v view) stayIsOver(began time.Time) bool {
	limit, runs := v.step.stay(), v.it.telling()
	switch {
	case limit == 0:
		return false
	case len(runs) == 0:
		return !v.it.Unbegun && v.spent(limit, began)
	case v.it.Unbegun:
		began = time.Time{}
		for _, open := range runs {
			if at, _, _, heard := v.ran(open); heard && (began.IsZero() || at.Before(began)) {
				began = at
			}
		}
	}
	for _, open := range runs {
		at, ran, ended, heard := v.ran(open)
		if !heard || !exceeds(at.Add(ran).Sub(began), limit, ended) {
			return false
		}
	}
	return true
}

func (v view) stay(open Attempt) Duration {
	if v.step.Queue != "" || v.it.Request != nil || v.it.Call != nil || open.beside() {
		return 0
	}
	return v.step.stay()
}

func (v view) isUnbegun(open Attempt, limit Duration) bool {
	s, told := v.heard[open.seq]
	return limit != 0 && open.Tells && !open.Asked && !open.light() && told && s.Began.IsZero() && v.spent(Duration(v.around), open.Started)
}

func (v view) unbegun(open Attempt) Action {
	a := v.base(KindExpire, fmt.Sprintf("it did not begin on its machine within %s", v.around))
	a.Gate, a.Part, a.Attempt = open.Gate, open.Part, open.Attempt
	return a
}
