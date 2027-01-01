package work

import (
	"slices"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
)

const After = "ending"

func (f *Factory) Enter(a engine.Action, l cloud.Lease) *factory.Hand {
	s := &f.Share
	s.Mu.Lock()
	defer s.Mu.Unlock()
	if i := slices.IndexFunc(s.Hands, func(h *factory.Hand) bool {
		return h.Taken && factory.SameWork(h.Action, a) && (l.ID != 0 || h.Lease.ID == 0)
	}); i >= 0 {
		h := s.Hands[i]
		h.Taken, h.Action, h.Lease = false, a, l
		return h
	}
	h := &factory.Hand{F: f.Factory, Action: a, Lease: l, Phase: factory.ToStart}
	s.Hands = append(s.Hands, h)
	return h
}

func (f *Factory) LetGo(h *factory.Hand) {
	f.Share.Mu.Lock()
	defer f.Share.Mu.Unlock()
	f.Share.LetGo(h)
}
