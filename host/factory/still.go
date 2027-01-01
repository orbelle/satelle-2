package factory

import (
	"slices"
	"sync"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
)

type StillSaid struct {
	Term  uint64    `json:"term"`
	Since time.Time `json:"since,omitzero"`
	Led   []string  `json:"led,omitempty"`
}

type Seating struct {
	Of PieceNow
	At []int64
}

type Standstill struct {
	mu     sync.Mutex
	looks  chan struct{}
	open   map[Piece]Seating
	config Config
	heard  StillSaid
	said   StillSaid
	term   uint64
	known  bool
	ready  time.Time
	own    time.Duration
	from   time.Time
	seen   time.Time
	cut    bool
	alone  bool
	to     int64
}

func (s *Standstill) Hears(hosts []cloud.Host) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, h := range hosts {
		if o, _ := Offered(h); o.Still != nil && o.Still.Term >= s.heard.Term {
			s.heard = *o.Still
		}
	}
}

func (s *Standstill) says() *StillSaid {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.said.Term == 0 {
		return nil
	}
	said := s.said
	return &said
}

func (s *Standstill) Calls(at time.Time, answered bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !answered && !s.cut {
		s.stops(at)
	}
	s.cut = !answered
}

func (s *Standstill) stops(at time.Time) {
	if !s.from.IsZero() && at.After(s.from) {
		s.own += at.Sub(s.from)
	}
	s.from = time.Time{}
}

func (s *Standstill) Rests() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.stops(s.seen)
}

func later(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}

func (s *Standstill) follows(open *engine.Trouble) (since time.Time, led []string) {
	before := s.said
	if s.heard.Term > before.Term {
		before = s.heard
	}
	since, led = before.Since, before.Led
	if open == nil {
		return since, led
	}
	if since.IsZero() || open.Since.Before(since) {
		since = open.Since
	}
	for _, name := range open.Machines {
		if !slices.Contains(led, name) {
			led = append(slices.Clone(led), name)
		}
	}
	return since, led
}

func (s *Standstill) Sees(now time.Time, term uint64, me string, ready bool, last time.Time, open *engine.Trouble) (since time.Time, led []string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	since, led = s.said.Since, s.said.Led
	if !s.known || s.term != term {
		since, led = s.follows(open)
		s.ready, s.to = since, 0
	}
	s.known, s.term = true, term
	switch {
	case !ready:
		s.ready = time.Time{}
	case s.ready.IsZero():
		s.ready = now.UTC().Round(0)
	}
	began := time.Time{}
	if ready {
		began = later(s.ready, last)
	}
	if !began.Equal(since) {
		led = nil
	}
	if !began.Equal(s.said.Since) {
		s.own, s.from, s.alone, s.to = 0, time.Time{}, false, 0
	}
	if began.IsZero() {
		led = nil
	} else if !slices.Contains(led, me) {
		led = append(slices.Clone(led), me)
	}
	s.said, s.seen = StillSaid{term, began, led}, now
	if s.from.IsZero() && !s.cut {
		s.from = now
	}
	return began, led
}

func (s *Standstill) Served(now time.Time) time.Duration {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.from.IsZero() {
		return s.own
	}
	return s.own + now.Sub(s.from)
}

func (s *Standstill) Passed(now time.Time, to int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.own, s.from, s.to = 0, now, to
}

func (s *Standstill) PassedTo() int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.to
}

func (s *Standstill) IsAlone() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.alone
}

func (s *Standstill) StaysAlone(alone bool) (changed bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	changed, s.alone = s.alone != alone, alone
	return changed
}

func (s *Standstill) Look(beside func(func()), do func()) <-chan struct{} {
	s.mu.Lock()
	if s.looks != nil {
		defer s.mu.Unlock()
		return s.looks
	}
	over := make(chan struct{})
	s.looks = over
	s.mu.Unlock()
	beside(func() {
		defer func() {
			s.mu.Lock()
			s.looks = nil
			s.mu.Unlock()
			close(over)
		}()
		do()
	})
	return over
}

func (s *Standstill) Finds(open map[Piece]Seating) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.open = open
}

func (s *Standstill) Found() map[Piece]Seating {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.open
}

func (s *Standstill) Reads(c Config) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.config = c
}

func (s *Standstill) Settings() Config {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.config
}
