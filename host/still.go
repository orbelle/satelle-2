package host

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/query"
	"github.com/orbelle/satelle/v2/engine"
)

type stillSaid struct {
	Term  uint64    `json:"term"`
	Since time.Time `json:"since,omitzero"`
	Led   []string  `json:"led,omitempty"`
}

type seating struct {
	of pieceNow
	at []int64
}

type standstill struct {
	mu     sync.Mutex
	looks  chan struct{}
	open   map[piece]seating
	config Config
	heard  stillSaid
	said   stillSaid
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

func (s *standstill) hears(hosts []cloud.Host) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, h := range hosts {
		if o, _ := offered(h); o.Still != nil && o.Still.Term >= s.heard.Term {
			s.heard = *o.Still
		}
	}
}

func (s *standstill) says() *stillSaid {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.said.Term == 0 {
		return nil
	}
	said := s.said
	return &said
}

func (s *standstill) calls(at time.Time, answered bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !answered && !s.cut {
		s.stops(at)
	}
	s.cut = !answered
}

func (s *standstill) stops(at time.Time) {
	if !s.from.IsZero() && at.After(s.from) {
		s.own += at.Sub(s.from)
	}
	s.from = time.Time{}
}

func (s *standstill) rests() {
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

func (s *standstill) follows(open *engine.Trouble) (since time.Time, led []string) {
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

func (s *standstill) sees(now time.Time, term uint64, me string, ready bool, last time.Time, open *engine.Trouble) (since time.Time, led []string) {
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
	s.said, s.seen = stillSaid{term, began, led}, now
	if s.from.IsZero() && !s.cut {
		s.from = now
	}
	return began, led
}

func (s *standstill) served(now time.Time) time.Duration {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.from.IsZero() {
		return s.own
	}
	return s.own + now.Sub(s.from)
}

func (s *standstill) passed(now time.Time, to int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.own, s.from, s.to = 0, now, to
}

func (s *standstill) passedTo() int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.to
}

func (s *standstill) isAlone() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.alone
}

func (s *standstill) staysAlone(alone bool) (changed bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	changed, s.alone = s.alone != alone, alone
	return changed
}

func (s *standstill) look(beside func(func()), do func()) <-chan struct{} {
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

func (s *standstill) finds(open map[piece]seating) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.open = open
}

func (s *standstill) found() map[piece]seating {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.open
}

func (s *standstill) reads(c Config) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.config = c
}

func (s *standstill) settings() Config {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.config
}

func (f *Factory) hostsNow() []cloud.Host {
	if hosts := f.role.known(); len(hosts) != 0 {
		return hosts
	}
	return []cloud.Host{{This: true, Machine: hostname()}}
}

func ledAs(h cloud.Host) string {
	if h.ID == 0 {
		return h.Machine
	}
	return h.Name()
}

func (f *Factory) noteStandstill(ctx context.Context, now time.Time, beside func(func())) error {
	s := &f.still
	if _, may := f.role.may(); !may {
		s.rests()
		return nil
	}
	over := s.look(beside, func() {
		ctx, cancel := context.WithTimeout(ctx, answering)
		defer cancel()
		if open := f.openWork(ctx); ctx.Err() == nil {
			s.finds(open)
		}
	})
	select {
	case <-over:
	case <-time.After(looking):
	case <-ctx.Done():
		return nil
	}
	due, err := f.Book.Due()
	if err != nil {
		return err
	}
	hosts := f.hostsNow()
	c := s.settings()
	first, items, free := f.readyIn(c, due, hosts)
	var last time.Time
	if len(items) != 0 {
		if last, err = f.store.lastStart(); err != nil {
			return err
		}
	}
	var open *engine.Trouble
	f.Book.View(func(_ engine.Applied, state engine.State) {
		if i := slices.IndexFunc(state.Troubles, func(t engine.Trouble) bool { return t.Key == query.TroubleStandstill }); i >= 0 {
			t := state.Troubles[i]
			open = &t
		}
	})
	term, may := f.role.may()
	if !may {
		s.rests()
		return nil
	}
	since, led := s.sees(now, term, ledAs(thisOf(hosts)), len(items) != 0, last, open)
	after := c.Machine.standstillAfter()
	if since.IsZero() || now.Sub(since) < after {
		if open == nil {
			return nil
		}
		return f.saysStill()
	}
	says := func() error {
		return f.saysStill(f.standsStill(first, items, free, since, led, hosts, s.isAlone()))
	}
	if err := says(); err != nil || s.served(now) < after {
		return err
	}
	alone, err := f.passesLead(ctx, c, now, since, len(items), led)
	if err == nil && s.staysAlone(alone) {
		err = says()
	}
	return err
}

func (f *Factory) saysStill(found ...engine.Trouble) error {
	return f.Book.Troubled(found, func(of engine.Trouble) bool { return of.Key != query.TroubleStandstill }, satelle)
}

func (f *Factory) standsStill(first engine.Action, items []string, free []int64, since time.Time, led []string, hosts []cloud.Host, alone bool) engine.Trouble {
	names := func(ids []int64) string {
		var all []string
		for _, id := range ids {
			all = append(all, cloud.NameOf(hosts, id))
		}
		return strings.Join(all, ", ")
	}
	lead := names([]int64{thisOf(hosts).ID})
	title := "nothing starts: " + lead + " leads"
	if alone {
		title += ", and no other machine is left to lead"
	}
	why := "it gives no reason"
	if o, ok := f.waits.Load(first.Item); ok && o.(obstacle).why != "" {
		why = o.(obstacle).why
	}
	var were []string
	for _, name := range led {
		if h, known := cloud.Recorded(name); known {
			name = cloud.NameOf(hosts, h.ID)
		}
		were = append(were, name)
	}
	return engine.Trouble{Key: query.TroubleStandstill, Kind: engine.KindBlocker, For: engine.ForOrchestrator, Since: since, Items: items, Machines: led,
		Title: veil(title), Follows: "Work that is ready waits, though places are free",
		Reason: veil(fmt.Sprintf("nothing was started since %s, and ready are %s, with a free place at %s; %s leads and says of %s: %s; the lead was in this time at %s",
			since.UTC().Format("2006-01-02 15:04:05 UTC"), itemsIn(len(items)), names(free), lead, first.Item, why, strings.Join(were, ", ")))}
}

func itemsIn(n int) string {
	if n == 1 {
		return "1 item"
	}
	return fmt.Sprintf("%d items", n)
}

func (f *Factory) passesLead(ctx context.Context, c Config, now, since time.Time, ready int, led []string) (alone bool, err error) {
	j, err := f.joined()
	if err != nil {
		return false, err
	}
	if j == nil {
		return true, nil
	}
	hosts, err := f.askHosts(ctx, j.Server, j.Name)
	if err != nil {
		return false, err
	}
	r := f.inForce(c)
	if h, _ := hostIn(hosts, f.still.passedTo()); h.ID != 0 && f.mayTakeLead(r, h, led) {
		return false, nil
	}
	i := slices.IndexFunc(hosts, func(h cloud.Host) bool { return f.mayTakeLead(r, h, led) })
	if i < 0 {
		return true, nil
	}
	why := fmt.Sprintf("nothing was started since %s, though work is ready and places are free: %s", since.UTC().Format("2006-01-02 15:04:05 UTC"), itemsIn(ready))
	if _, err := f.moveRole(ctx, j, hosts, hosts[i].ID, satelle, why); err != nil {
		return false, err
	}
	f.still.passed(now, hosts[i].ID)
	return false, nil
}

func (f *Factory) mayTakeLead(r engine.Running, h cloud.Host, led []string) bool {
	return !h.This && !slices.Contains(led, h.Name()) && h.Leads() && !h.HandedBack && h.Serves && !h.Gone && !h.LastResort() && !h.Making() &&
		h.Cannot() == "" && f.shortAt(h) == nil && !f.takesNothing(r, h)
}

func (f *Factory) readyIn(c Config, due []engine.Action, hosts []cloud.Host) (first engine.Action, items []string, free []int64) {
	known := f.still.found()
	for _, a := range due {
		if !a.Works() {
			continue
		}
		o, ok := known[pieceOf(a)]
		if !ok || o.of != nowOf(a) {
			o.at = f.openByOffer(c, a, hosts)
		}
		if len(o.at) == 0 {
			continue
		}
		if first.Item == "" {
			first = a
		}
		items, free = append(items, a.Item), append(free, o.at...)
	}
	slices.Sort(items)
	slices.Sort(free)
	return first, slices.Compact(items), slices.Compact(free)
}

func (f *Factory) openByOffer(c Config, a engine.Action, hosts []cloud.Host) (at []int64) {
	if why, short := f.pacedBy(c, a); why != "" && !short {
		return nil
	}
	r, has := f.inForce(c), f.has(c)
	for _, h := range hosts {
		o, ok := offered(h)
		if h.This && !ok {
			o.Items = 1
		}
		if (h.This || h.Serves) && f.rests(r, h, a) == "" && f.lacksRole(a, h, h.This) == "" && o.Full == "" && len(placesIn(has[f.workerAt(h)])) < o.Items {
			at = append(at, h.ID)
		}
	}
	return at
}

func (f *Factory) openWork(ctx context.Context) map[piece]seating {
	c, err := f.Config(ctx)
	if err == nil {
		f.still.reads(c)
	} else {
		c = f.still.settings()
	}
	open := map[piece]seating{}
	due, unread := f.Book.Due()
	before := f.still.found()
	if unread != nil {
		return before
	}
	gone := err == nil && f.replaced(ctx, c) != ""
	own, hosts := f.able.offer(nil), f.hostsNow()
	for _, a := range due {
		if !a.Works() {
			continue
		}
		p, was := pieceOf(a), before[pieceOf(a)]
		if gone {
			open[p] = seating{of: nowOf(a)}
		} else if at, known := f.openFor(ctx, c, a, own, hosts); err == nil && known {
			open[p] = seating{nowOf(a), at}
		} else if was.of == nowOf(a) {
			open[p] = was
		}
	}
	return open
}

func (f *Factory) openFor(ctx context.Context, c Config, a engine.Action, own offer, hosts []cloud.Host) (at []int64, known bool) {
	if why, short := f.pacedBy(c, a); why != "" && !short || f.unoffered(a, own, true).Why != "" {
		return nil, true
	}
	target, err := f.target(a.Item)
	if err == nil {
		_, err = f.agentsFor(ctx, a)
	}
	if err != nil {
		return nil, false
	}
	if a.Kind == engine.KindAgent || a.Kind == engine.KindCold {
		who, err := f.author(ctx, a)
		if err != nil {
			return nil, errors.As(err, new(engine.Waits))
		}
		a.Agent = cmp.Or(who.Agent, a.Agent)
	}
	r, busy, has := f.inForce(c), f.busy(c), f.has(c)
	first := f.keepsSecond(ctx, hosts, r, a, target)
	for _, h := range hosts {
		who := f.workerAt(h)
		if first != "" && h.Worker() != first || cmp.Or(f.rests(r, h, a), f.lacksRole(a, h, h.This), f.leavesTo(a, h)) != "" {
			continue
		}
		held := maps.Clone(has[who])
		if _, ok := busy[who][a.Item]; !ok {
			delete(held, a.Item)
		}
		o, ok := f.offerOf(h)
		does := a
		var why string
		if does.Agent, why, _ = f.suits(ctx, h, o, ok, a, target); why != "" || cmp.Or(f.turnAt(r, h, a), f.shortFor(h, a)) != "" {
			continue
		}
		if why, _ := f.freeAt(ctx, h, o, does, held); why == "" {
			at = append(at, h.ID)
		}
	}
	return at, true
}
