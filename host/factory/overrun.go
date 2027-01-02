package factory

import (
	"slices"
	"sync"
	"time"

	"github.com/orbelle/satelle/v2/engine"
)

type Crests struct {
	mu sync.Mutex
	of map[*Hand]int
}

func (c *Crests) Begins(h *Hand) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.of == nil {
		c.of = map[*Hand]int{}
	}
	c.of[h] = h.Had
}

func (c *Crests) Rises(now int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for h, most := range c.of {
		c.of[h] = max(most, now)
	}
}

func (c *Crests) Most(h *Hand) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return max(c.of[h], h.Had)
}

func (c *Crests) Ends(h *Hand) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.of, h)
}

type overruns struct {
	Mu     sync.Mutex
	Read   uint64
	Own    uint64
	Others map[string]ToldOver
}

type ToldOver struct {
	Event uint64
	At    time.Time
}

type OverAt struct {
	Hand  *Hand
	Of    string
	Limit engine.Duration
	At    time.Time
}

func (h *Hand) AtWork() bool {
	return slices.ContainsFunc([]*Child{h.Child, h.gate}, func(c *Child) bool {
		if c == nil {
			return false
		}
		c.Mu.Lock()
		defer c.Mu.Unlock()
		return c.Killed || !c.Exited
	})
}

func (s *Share) RanOver(is func(h *Hand) (OverAt, bool)) (all []OverAt) {
	s.Mu.Lock()
	defer s.Mu.Unlock()
	for _, h := range s.Hands {
		if h.Action.NoPlace || h.Action.Kind == engine.KindCheck {
			continue
		}
		if o, ran := is(h); ran {
			o.Hand = h
			all = append(all, o)
		}
	}
	return all
}

func (f *Factory) countedOverrun() uint64 {
	f.Overruns.Mu.Lock()
	defer f.Overruns.Mu.Unlock()
	return f.Overruns.Own
}
