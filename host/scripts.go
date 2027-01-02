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
	here map[uint64]ranHere
	seen map[uint64]engine.Script
}

type ranHere struct{ began, ended time.Time }

func ago(ms int64) time.Duration { return time.Duration(ms) * time.Millisecond }

func (s *scripts) notes(event uint64, ended bool) {
	if event == 0 {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.here == nil {
		s.here = map[uint64]ranHere{}
	}
	at, now := s.here[event], time.Now()
	if at.began.IsZero() {
		at.began = now
	}
	if ended && at.ended.IsZero() {
		at.ended = now
	}
	s.here[event] = at
}

func (s *scripts) takes(all []scriptAt, written time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.here == nil {
		s.here = map[uint64]ranHere{}
	}
	now := time.Now()
	for _, o := range all {
		at := ranHere{began: now.Add(-max(0, now.Sub(written)) - ago(o.Ago))}
		if o.Ended {
			at.ended = at.began.Add(ago(o.Took))
		}
		s.here[o.Event] = at
	}
}

func (s *scripts) list() (all []scriptAt) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	for _, event := range slices.Sorted(maps.Keys(s.here)) {
		at := s.here[event]
		o := scriptAt{Event: event, Ended: !at.ended.IsZero(), Ago: now.Sub(at.began).Milliseconds()}
		if o.Ended {
			o.Took = at.ended.Sub(at.began).Milliseconds()
		}
		all = append(all, o)
	}
	return all
}

func (s *scripts) at(event uint64) engine.Script {
	s.mu.Lock()
	defer s.mu.Unlock()
	at, is := s.here[event]
	if !is {
		return engine.Script{}
	}
	return engine.Script{Began: at.began, Ended: at.ended, Ran: cmp.Or(at.ended, time.Now()).Sub(at.began)}
}

func (s *scripts) keepOnly(open []engine.Action) {
	closed := func(event uint64) bool {
		return !slices.ContainsFunc(open, func(a engine.Action) bool { return a.Event() == event })
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	maps.DeleteFunc(s.here, func(event uint64, _ ranHere) bool { return closed(event) })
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
	if began := now.Add(-ago(all[i].Ago)); at.Began.IsZero() || began.Before(at.Began) {
		at.Began = began
	}
	if at.Ran = ago(all[i].Ago); all[i].Ended {
		at.Ran = ago(all[i].Took)
		at.Ended = cmp.Or(at.Ended, now)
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
	all := slices.Clone(o.Scripts)
	for _, d := range o.Does {
		all = append(all, scriptAt{Event: d.Event})
	}
	return all
}

func (s *scripts) putsOff(event uint64, now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.seen == nil {
		s.seen = map[uint64]engine.Script{}
	}
	at := s.seen[event]
	at.Began, at.Ended = cmp.Or(at.Began, now), now
	s.seen[event] = at
}

func (f *Factory) tells(who string) bool {
	id, away := f.away(who)
	return !away || slices.ContainsFunc(f.role.known(), func(h cloud.Host) bool {
		o, _ := offered(h)
		return h.ID == id && !h.Gone && o.Begins
	})
}

func (f *Factory) hears() {
	heard, now := map[uint64]engine.Script{}, time.Now()
	for _, a := range f.Book.Begun(func(a engine.Action) bool { return a.Tells && a.Kind != engine.KindCheck }) {
		if s := f.scripts.sees(a.Event(), f.scriptsOf(a.Worker), now); !s.Began.IsZero() || f.tells(a.Worker) {
			heard[a.Event()] = s
		}
	}
	f.Book.Hears(heard, cmp.Or(f.aroundWork, engine.Around))
}

func (f *Factory) stillBrings(a engine.Action, now time.Time) bool {
	all := f.share.allUnbrought()
	if id, away := f.away(a.Worker); away {
		all = nil
		for _, h := range f.role.known() {
			if h.ID == id {
				o, _ := offered(h)
				all = o.Unbrought
			}
		}
	}
	return slices.ContainsFunc(all, func(u Unbrought) bool { return u.Event == a.Event() && u.Until.After(now) })
}

func (f *Factory) overstays(a engine.Action) string {
	if !a.NoPlace || a.Kind != engine.KindCommand {
		return ""
	}
	if now := time.Now(); f.stillBrings(a, now) {
		f.scripts.putsOff(a.Event(), now)
		return ""
	}
	return f.Book.Overstays(a, f.scripts.sees(a.Event(), f.scriptsOf(a.Worker), time.Now()), cmp.Or(f.aroundWork, engine.Around))
}
