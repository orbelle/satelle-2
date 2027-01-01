package factory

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

type ScriptAt struct {
	Event uint64 `json:"event"`
	Ended bool   `json:"ended,omitempty"`
}

func (s *scripts) Notes(event uint64, ended bool) {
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

func (s *scripts) List() (all []ScriptAt) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, event := range slices.Sorted(maps.Keys(s.here)) {
		all = append(all, ScriptAt{event, s.here[event]})
	}
	return all
}

func (s *scripts) KeepOnly(open []engine.Action) {
	closed := func(event uint64) bool {
		return !slices.ContainsFunc(open, func(a engine.Action) bool { return a.Event() == event })
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	maps.DeleteFunc(s.here, func(event uint64, _ bool) bool { return closed(event) })
	maps.DeleteFunc(s.seen, func(event uint64, _ engine.Script) bool { return closed(event) })
}

func (s *scripts) Sees(event uint64, all []ScriptAt, now time.Time) engine.Script {
	s.mu.Lock()
	defer s.mu.Unlock()
	at := s.seen[event]
	i := slices.IndexFunc(all, func(o ScriptAt) bool { return o.Event == event })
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

func (f *Factory) ScriptsOf(who string) []ScriptAt {
	id, away := f.Away(who)
	if !away {
		return f.Scripts.List()
	}
	hosts := f.Role.Known()
	i := slices.IndexFunc(hosts, func(h cloud.Host) bool { return h.ID == id })
	if i < 0 {
		return nil
	}
	o, _ := Offered(hosts[i])
	for _, d := range o.Does {
		o.Scripts = append(o.Scripts, ScriptAt{Event: d.Event})
	}
	return o.Scripts
}

func (s *scripts) putsOff(event uint64, now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.seen == nil {
		s.seen = map[uint64]engine.Script{}
	}
	s.seen[event] = engine.Script{Began: cmp.Or(s.seen[event].Began, now), Ended: now}
}

func (f *Factory) stillBrings(a engine.Action, now time.Time) bool {
	all := f.Share.allUnbrought()
	if id, away := f.Away(a.Worker); away {
		all = nil
		for _, h := range f.Role.Known() {
			if h.ID == id {
				o, _ := Offered(h)
				all = o.Unbrought
			}
		}
	}
	return slices.ContainsFunc(all, func(u Unbrought) bool { return u.Event == a.Event() && u.Until.After(now) })
}

func (f *Factory) Overstays(a engine.Action) string {
	if !a.NoPlace || a.Kind != engine.KindCommand {
		return ""
	}
	if now := time.Now(); f.stillBrings(a, now) {
		f.Scripts.putsOff(a.Event(), now)
		return ""
	}
	return f.Book.Overstays(a, f.Scripts.Sees(a.Event(), f.ScriptsOf(a.Worker), time.Now()), cmp.Or(f.AroundWork, engine.Around))
}
