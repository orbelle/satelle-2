package factory

import (
	"maps"
	"slices"

	"github.com/orbelle/satelle/v2/cloud/offers"
)

type Unbrought = offers.Unbrought

func (s *Share) KeepsUnbrought(u Unbrought) {
	s.Mu.Lock()
	defer s.Mu.Unlock()
	if _, known := s.unbrought[u.Event]; !known {
		s.Hurry.Store(true)
	}
	if s.unbrought == nil {
		s.unbrought = map[uint64]Unbrought{}
	}
	s.unbrought[u.Event] = u
}

func (s *Share) DropsUnbrought(event uint64) {
	s.Mu.Lock()
	defer s.Mu.Unlock()
	if _, known := s.unbrought[event]; known {
		delete(s.unbrought, event)
		s.Hurry.Store(true)
	}
}

func (s *Share) allUnbrought() (all []Unbrought) {
	s.Mu.Lock()
	defer s.Mu.Unlock()
	for _, event := range slices.Sorted(maps.Keys(s.unbrought)) {
		all = append(all, s.unbrought[event])
	}
	return all
}
