package judge

import (
	"context"
	"sync"
)

// Sessions bounds the cold reviewer sessions running at once: in all
// ([driver] max_reviewers) and per agent (the agent's max_parallel). One
// Sessions shared by every run of a driver bounds them across the driver;
// a run given none bounds its own gates' sessions. The zero value is ready
// to use and safe for concurrent use.
type Sessions struct {
	mu      sync.Mutex
	total   int
	agents  map[string]int
	changed chan struct{} // closed and replaced when a session ends
	// released, when set (by tests), is called as a session's place is
	// given back, before any waiting session can take it.
	released func(agent string)
}

// Acquire waits until a session of agent may start under limit sessions in
// all (at least one) and perAgent of agent's (0: unbounded), takes the
// place and returns its release. It returns ctx's error if ctx ends first.
func (s *Sessions) Acquire(ctx context.Context, agent string, limit, perAgent int) (release func(), err error) {
	limit = max(limit, 1)
	for {
		s.mu.Lock()
		if s.agents == nil {
			s.agents = map[string]int{}
		}
		if s.changed == nil {
			s.changed = make(chan struct{})
		}
		if s.total < limit && (perAgent <= 0 || s.agents[agent] < perAgent) {
			s.total++
			s.agents[agent]++
			s.mu.Unlock()
			var once sync.Once
			return func() { once.Do(func() { s.release(agent) }) }, nil
		}
		changed := s.changed
		s.mu.Unlock()
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-changed:
		}
	}
}

func (s *Sessions) release(agent string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.total--
	if s.agents[agent]--; s.agents[agent] <= 0 {
		delete(s.agents, agent)
	}
	if s.released != nil {
		s.released(agent)
	}
	close(s.changed)
	s.changed = make(chan struct{})
}

// Running is how many sessions hold a place now.
func (s *Sessions) Running() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.total
}
