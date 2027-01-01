package host

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
)

type Unbrought struct {
	Event   uint64
	Machine int64 `json:",omitempty"`
	Item    string
	Step    string
	Commit  string
	For     string
	Until   time.Time
}

func (s *share) keepsUnbrought(u Unbrought) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, known := s.unbrought[u.Event]; !known {
		s.hurry.Store(true)
	}
	if s.unbrought == nil {
		s.unbrought = map[uint64]Unbrought{}
	}
	s.unbrought[u.Event] = u
}

func (s *share) dropsUnbrought(event uint64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, known := s.unbrought[event]; known {
		delete(s.unbrought, event)
		s.hurry.Store(true)
	}
}

func (s *share) allUnbrought() (all []Unbrought) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, event := range slices.Sorted(maps.Keys(s.unbrought)) {
		all = append(all, s.unbrought[event])
	}
	return all
}

func (f *Factory) pushWaitOf(ctx context.Context, a engine.Action) time.Duration {
	c, err := f.Config(ctx)
	if err != nil {
		c, _ = f.configAt(ctx, a.Source)
	}
	return c.Machine.pushWait()
}

func (f *Factory) placeHere(ctx context.Context, a engine.Action) (place, error) {
	p, err := f.place(ctx, a.Item)
	if err == nil || f.lacks(ctx) == nil {
		return p, err
	}
	c, err := f.configAt(ctx, a.Source)
	if err != nil {
		return p, err
	}
	return f.placeBy(a.Item, c)
}

func (f *Factory) staysOn(a engine.Action, commit string, until time.Time, cause error) string {
	name := f.fullName()
	if id := f.role.this(); id != 0 {
		name = cloud.NameOf(f.role.known(), id)
	}
	return veil(fmt.Sprintf("commit %s of %s stays on %s, which could not bring it over until %s: %v", commit, a.Item, name, until.Format(time.RFC3339), cause))
}

func (f *Factory) awaitsApplied(ctx context.Context, a engine.Action, commit string) (why string) {
	if f.lacks(ctx) == nil {
		return ""
	}
	until := handOf(ctx).waitsLong().Add(f.pushWaitOf(ctx, a))
	defer f.share.dropsUnbrought(a.Event())
	for gap := again; ; gap = min(2*gap, pause) {
		source, err := f.source()
		if err == nil {
			err = f.hold(ctx, source)
		}
		if err == nil || ctx.Err() != nil {
			return ""
		}
		left := time.Until(until)
		if left <= 0 {
			return f.staysOn(a, commit, until, err)
		}
		f.share.keepsUnbrought(Unbrought{Event: a.Event(), Item: a.Item, Step: a.Step, Commit: commit, For: veil(err.Error()), Until: until})
		wait(ctx, min(gap, left))
	}
}

func (f *Factory) endsWithoutApplied(ctx context.Context, a engine.Action) (why string) {
	if f.lacks(ctx) == nil {
		return ""
	}
	p, err := f.placeHere(ctx, a)
	commit := ""
	if err == nil {
		commit, _ = p.stands(ctx)
	}
	return f.awaitsApplied(ctx, a, cmp.Or(commit, a.Revision.ID))
}

func (f *Factory) unbrought(hosts []cloud.Host) (all []Unbrought) {
	open := f.Book.Begun(func(engine.Action) bool { return true })
	for _, h := range hosts {
		o, _ := offered(h)
		for _, u := range o.Unbrought {
			if u.Until.After(time.Now()) && slices.ContainsFunc(open, func(a engine.Action) bool { return a.Item == u.Item && a.Event() == u.Event }) {
				u.Machine = h.ID
				all = append(all, u)
			}
		}
	}
	return all
}
