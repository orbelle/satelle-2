package engine

import (
	"cmp"
	"fmt"
	"time"
)

const Around = 10 * time.Minute

type Script struct {
	Began, Ended time.Time
	Ran          time.Duration
}

func (v view) scriptLimit(a Action) (limit Duration, over string) {
	open, is := v.it.Open[key(a.Gate, a.Part)]
	if !is || a.Kind != KindCommand || open.Kind != KindCommand || open.seq != a.seq {
		return 0, ""
	}
	if g := v.set.Gates[a.Gate]; a.Gate != "" && g.light() {
		limit = cmp.Or(g.Limit, briefly)
		return limit, fmt.Sprintf("the limit of %s ran out", limit)
	}
	if a.Gate == "" && v.step.light() {
		limit = cmp.Or(v.step.Limit, briefly)
		return limit, fmt.Sprintf("the limit of %s for work without a place ran out", limit)
	}
	return 0, ""
}

func (b *Book) ScriptLimit(a Action) (limit Duration, over string) {
	b.View(func(applied Applied, state State) {
		if it := state.Items[a.Item]; it != nil {
			limit, over = deciding(applied, state, b.now()).view(it).scriptLimit(a)
		}
	})
	return limit, over
}

func (b *Book) Overstays(a Action, s Script, around time.Duration) (why string) {
	b.View(func(applied Applied, state State) {
		it := state.Items[a.Item]
		if it == nil {
			return
		}
		v := deciding(applied, state, b.now()).view(it)
		limit, over := v.scriptLimit(a)
		if limit == 0 {
			return
		}
		spent := func(most time.Duration, since time.Time) bool {
			if since.Before(it.Away) {
				since = it.Away
			}
			return v.spent(Duration(most), since)
		}
		switch {
		case !s.Ended.IsZero():
			if spent(around, s.Ended) {
				why = fmt.Sprintf("its script ended, and its result did not come within %s", around)
			}
		case !s.Began.IsZero():
			if spent(time.Duration(limit)+around, s.Began) {
				why = over
			}
		case spent(around, it.Open[key(a.Gate, a.Part)].Started):
			why = fmt.Sprintf("its script did not start within %s", around)
		}
	})
	return why
}
