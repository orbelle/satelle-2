package host

import (
	"cmp"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
)

type scripts struct {
	mu   sync.Mutex
	here map[uint64]bool
	seen map[uint64]engine.Script
}

type scriptAt struct {
	Event uint64 `json:"event"`
	Ended bool   `json:"ended,omitempty"`
}

func (s *scripts) notes(event uint64, ended bool) {
	if event == 0 {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.here == nil {
		s.here = map[uint64]bool{}
	}
	s.here[event] = s.here[event] || ended
}

func (s *scripts) list() (all []scriptAt) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, event := range slices.Sorted(maps.Keys(s.here)) {
		all = append(all, scriptAt{event, s.here[event]})
	}
	return all
}

func (s *scripts) keepOnly(open []engine.Action) {
	closed := func(event uint64) bool {
		return !slices.ContainsFunc(open, func(a engine.Action) bool { return a.Event() == event })
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	maps.DeleteFunc(s.here, func(event uint64, _ bool) bool { return closed(event) })
	maps.DeleteFunc(s.seen, func(event uint64, _ engine.Script) bool { return closed(event) })
}

func (s *scripts) sees(event uint64, all []scriptAt, now time.Time) engine.Script {
	s.mu.Lock()
	defer s.mu.Unlock()
	at := s.seen[event]
	i := slices.IndexFunc(all, func(o scriptAt) bool { return o.Event == event })
	if i < 0 {
		return at
	}
	if at.Began.IsZero() {
		at.Began = now
	}
	if all[i].Ended && at.Ended.IsZero() {
		at.Ended = now
	}
	if s.seen == nil {
		s.seen = map[uint64]engine.Script{}
	}
	s.seen[event] = at
	return at
}

func (f *Factory) scriptsOf(who string) []scriptAt {
	id, away := f.away(who)
	if !away {
		return f.scripts.list()
	}
	hosts := f.role.known()
	i := slices.IndexFunc(hosts, func(h cloud.Host) bool { return h.ID == id })
	if i < 0 {
		return nil
	}
	o, _ := offered(hosts[i])
	for _, d := range o.Does {
		o.Scripts = append(o.Scripts, scriptAt{Event: d.Event})
	}
	return o.Scripts
}

func (f *Factory) overstays(a engine.Action) string {
	if !a.NoPlace || a.Kind != engine.KindCommand {
		return ""
	}
	return f.Book.Overstays(a, f.scripts.sees(a.Event(), f.scriptsOf(a.Worker), time.Now()), cmp.Or(f.aroundWork, engine.Around))
}
