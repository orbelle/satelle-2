package host

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/query"
	"github.com/orbelle/satelle/v2/engine"
)

const (
	attempted = iota
	checked
)

const (
	brisk     = time.Second
	lively    = 30 * time.Second
	unwelcome = 5 * time.Minute
	stubborn  = 2 * time.Minute
	silence   = 20 * time.Second
)

const onlyPrime = "only the lead does this step"

type Unheard = query.Unheard

const (
	nobody     = query.Nobody
	nothingNew = query.NothingNew
)

const nothingMore = query.NothingMore

type refusing int

const (
	perhaps refusing = iota
	crowded
	never
	wanting
	sending
	atNumber
)

type parcel struct {
	Report engine.Report
	Barred bool             `json:",omitempty"`
	Now    *engine.Revision `json:",omitempty"`
	Lost   string           `json:",omitempty"`
	Unfit  bool             `json:",omitempty"`
	Left   bool             `json:",omitempty"`
	ended  bool
}

func lost(format string, args ...any) parcel { return parcel{Lost: veil(fmt.Sprintf(format, args...))} }

type errand struct {
	lease  cloud.Lease
	answer chan parcel
}

type task struct {
	lease  cloud.Lease
	cancel context.CancelFunc
	result string
	kept   bool
}

type share struct {
	mu       sync.Mutex
	errands  []*errand
	leases   []cloud.Lease
	ends     []int64
	tasks    map[int64]*task
	hands    []*hand
	running  []*engine.Action
	expected []cloud.Lease
	lent     loans
	handed   bool
	all      sync.WaitGroup
	lively   time.Time
	hurry    atomic.Bool
	unheard  []Unheard

	unbrought map[uint64]Unbrought
}

func same(a, b cloud.Lease) bool { return a.Event == b.Event && a.Turn == b.Turn }

func (s *share) busy() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.errands)+len(s.tasks) != 0 {
		s.lively = time.Now()
	}
	return time.Since(s.lively) < lively
}

func (s *share) holds() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, t := range s.tasks {
		if !t.kept {
			return true
		}
	}
	return false
}

func (s *share) carries(event uint64) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, t := range s.tasks {
		if t.lease.Event == event && t.lease.Turn == attempted {
			return true
		}
	}
	return false
}

func (s *share) beat(b *cloud.Beat) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, t := range s.tasks {
		b.Holds = append(b.Holds, cloud.Lease{ID: id, Result: t.result})
	}
	if b.Term == 0 {
		return
	}
	for _, e := range s.errands {
		b.Gives = append(b.Gives, e.lease)
	}
	b.Ends = slices.Clone(s.ends)
}

func (s *share) told(b cloud.Beat, leases, comes []cloud.Lease, who func(int64) string, barred func(cloud.Lease) string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.handed {
		return
	}
	s.leases = leases
	s.ends = slices.DeleteFunc(s.ends, func(id int64) bool { return slices.Contains(b.Ends, id) })
	s.errands = slices.DeleteFunc(s.errands, func(e *errand) bool {
		i := slices.IndexFunc(leases, func(l cloud.Lease) bool { return same(l, e.lease) })
		if why := barred(e.lease); why != "" {
			if i >= 0 {
				s.ends = append(s.ends, leases[i].ID)
			}
			e.answer <- lost("%s", why)
			return true
		}
		if i < 0 {
			if slices.ContainsFunc(b.Gives, func(l cloud.Lease) bool { return same(l, e.lease) }) {
				e.answer <- lost("%s is no longer a machine of this factory", who(e.lease.Host))
				return true
			}
			return false
		}
		l := leases[i]
		var p parcel
		switch {
		case l.Result != "":
			if err := json.Unmarshal([]byte(l.Result), &p); err != nil {
				p = lost("the result of %s cannot be read", who(l.Host))
			}
		case l.Milliseconds <= 0 && slices.ContainsFunc(comes, func(c cloud.Lease) bool { return same(c, l) }):
			return false
		case l.Milliseconds <= 0:
			p = lost("the lease of %s ended without a result", who(l.Host))
			p.ended = true
		default:
			return false
		}
		if l.Turn == checked {
			s.ends = append(s.ends, l.ID)
		}
		e.answer <- p
		return true
	})
	for _, l := range leases {
		if l.Turn == checked && !slices.Contains(s.ends, l.ID) && !slices.ContainsFunc(s.errands, func(e *errand) bool { return same(l, e.lease) }) &&
			!slices.ContainsFunc(s.expected, func(e cloud.Lease) bool { return same(l, e) }) {
			s.ends = append(s.ends, l.ID)
		}
	}
}

func (f *Factory) awaited() (leases []cloud.Lease) {
	list, _ := f.pended()
	for _, a := range f.Book.Begun(func(engine.Action) bool { return true }) {
		id, away := f.away(a.Worker)
		ends := a.Works() && away && slices.ContainsFunc(f.role.known(), func(h cloud.Host) bool { return h.ID == id && f.drainsOn(h, a.Item) })
		turn := f.turn(a)
		if !ends && !slices.ContainsFunc(list, func(p *pended) bool { return p.fits(a, turn) }) {
			continue
		}
		l := cloud.Lease{Event: a.Event(), Turn: attempted}
		if a.Kind == engine.KindCheck {
			l.Turn = checked
		}
		leases = append(leases, l)
	}
	return leases
}

func (f *Factory) drainsOn(h cloud.Host, id string) bool {
	o, _ := offered(h)
	if h.This || !h.OfManager() || !h.TakesAny() || !slices.Contains(o.Drains, id) {
		return false
	}
	return !h.Gone || f.comesBack(h) && f.role.heard().Before(h.Seen.Add(f.workGrace()))
}

func (f *Factory) workGrace() time.Duration {
	c, _ := f.Config(context.Background())
	return c.Machine.workGrace()
}

func (f *Factory) comesBack(h cloud.Host) bool {
	o, _ := offered(h)
	return !h.This && !o.Stops
}

func (f *Factory) unheard(hosts []cloud.Host, leases []cloud.Lease) (kept []cloud.Lease, all []Unheard) {
	i := slices.IndexFunc(hosts, func(h cloud.Host) bool { return h.This })
	if i < 0 {
		return nil, nil
	}
	f.share.mu.Lock()
	ends := slices.Clone(f.share.ends)
	f.share.mu.Unlock()
	now, grace := hosts[i].Seen, f.workGrace()
	for _, h := range hosts {
		if now.Sub(h.Seen) < cloud.LeaseLife/2 || !f.comesBack(h) {
			continue
		}
		until := now
		for _, l := range leases {
			if l.Host != h.ID || l.Result != "" || slices.Contains(ends, l.ID) {
				continue
			}
			end := now.Add(time.Duration(l.Milliseconds) * time.Millisecond)
			from := h.Seen
			if renewed := end.Add(-cloud.LeaseLife); renewed.After(from) {
				from = renewed
			}
			if waits := from.Add(grace); waits.After(end) {
				end = waits
			}
			if end.After(now) {
				kept = append(kept, l)
			}
			if end.After(until) {
				until = end
			}
		}
		if until.After(now) {
			all = append(all, Unheard{Machine: h.ID, Since: h.Seen, Until: until})
		}
	}
	return kept, all
}

func (s *share) keeps(all []Unheard) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.unheard = all
}

func (s *share) kept() []Unheard {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.unheard
}

func (s *share) takenOver() (items []string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, h := range s.hands {
		if h.taken && h.lease.ID == 0 && h.action.Works() {
			items = append(items, h.action.Item)
		}
	}
	return items
}

func (s *share) await(ctx context.Context, l cloud.Lease) parcel {
	e := &errand{l, make(chan parcel, 1)}
	s.mu.Lock()
	s.errands = append(s.errands, e)
	s.expected = slices.DeleteFunc(s.expected, func(o cloud.Lease) bool { return same(o, l) })
	s.mu.Unlock()
	s.hurry.Store(true)
	select {
	case p := <-e.answer:
		return p
	case <-ctx.Done():
		s.mu.Lock()
		defer s.mu.Unlock()
		s.errands = slices.DeleteFunc(s.errands, func(o *errand) bool { return o == e })
		return lost("it is no longer waited for")
	}
}

func (s *share) stop() {
	s.mu.Lock()
	for id, t := range s.tasks {
		if t.cancel(); t.result == "" {
			delete(s.tasks, id)
		}
	}
	s.mu.Unlock()
	s.all.Wait()
}

func (f *Factory) endLeases() error {
	j, err := f.joined()
	if j == nil || err != nil {
		return err
	}
	last, err := f.store.last()
	if err != nil || last != j.Sent {
		return err
	}
	open := f.Book.Begun(func(a engine.Action) bool { return true })
	f.share.mu.Lock()
	defer f.share.mu.Unlock()
	f.share.expected = slices.DeleteFunc(f.share.expected, func(l cloud.Lease) bool {
		return !slices.ContainsFunc(open, func(a engine.Action) bool { return carriedBy(a, l) })
	})
	for _, l := range f.share.leases {
		if l.Event <= last && !slices.Contains(f.share.ends, l.ID) && !slices.ContainsFunc(open, func(a engine.Action) bool { return carriedBy(a, l) }) {
			f.share.ends = append(f.share.ends, l.ID)
		}
	}
	return nil
}

func carriedBy(a engine.Action, l cloud.Lease) bool {
	return a.Event() == l.Event && (a.Kind == engine.KindCheck) == (l.Turn == checked)
}

func (f *Factory) take(ctx context.Context, leases []cloud.Lease) error {
	host, me := f.role.this(), f.me()
	own := f.share.own()
	offers, err := f.offers()
	begun := f.Book.Begun(func(engine.Action) bool { return true })
	turns := make([]uint64, len(begun))
	for i, a := range begun {
		turns[i] = f.turn(a)
	}
	s := &f.share
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.handed {
		return nil
	}
	for id, t := range s.tasks {
		if !slices.ContainsFunc(leases, func(l cloud.Lease) bool { return l.ID == id }) {
			t.cancel()
			delete(s.tasks, id)
		}
	}
	if err != nil {
		return err
	}
	for _, l := range leases {
		if t := s.tasks[l.ID]; t != nil {
			t.kept = l.Result != ""
		}
		if l.Host != host || l.Result != "" || s.tasks[l.ID] != nil {
			continue
		}
		i := slices.IndexFunc(begun, func(a engine.Action) bool {
			return carriedBy(a, l) && (l.Turn == checked || a.Worker == me)
		})
		if i < 0 {
			if l.Milliseconds > 0 {
				s.hurry.Store(true)
			}
			continue
		}
		if l.Milliseconds <= 0 && !slices.ContainsFunc(s.hands, func(h *hand) bool { return h.taken && h.lease.ID == 0 && sameWork(h.action, begun[i]) }) {
			continue
		}
		if slices.ContainsFunc(own, func(a engine.Action) bool { return sameWork(a, begun[i]) }) {
			continue
		}
		if !slices.ContainsFunc(offers, func(p *pended) bool { return p.fits(begun[i], turns[i]) }) {
			f.carry(ctx, l, begun[i])
		}
	}
	return nil
}

func (f *Factory) carry(ctx context.Context, l cloud.Lease, a engine.Action) {
	s := &f.share
	ctx, cancel := context.WithCancel(ctx)
	t := &task{lease: l, cancel: cancel}
	s.tasks[l.ID] = t
	s.all.Go(func() {
		defer cancel()
		h := f.enter(a, l)
		var why string
		var unfit bool
		if h.at() == nil && h.parcel == nil {
			why = f.awaitsCheck(ctx)
			if why == "" {
				why = f.lostSince(ctx, a)
			}
			if unfit = why != ""; !unfit && l.Turn == attempted {
				var got bool
				if why, got = f.getsPlace(ctx, a); !got && why == "" {
					f.letGo(h)
					return
				}
			}
		}
		var p parcel
		if why != "" {
			p = lost("%s", why)
			p.Unfit = unfit
		} else {
			p = f.carryOut(context.WithValue(ctx, inHand{}, h), a)
		}
		if ctx.Err() == nil {
			p.Left = f.passesOn(a)
		}
		text, err := json.Marshal(p)
		if err != nil {
			text = []byte(`{"Lost":"the result cannot be written"}`)
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		s.letGo(h)
		if ctx.Err() != nil || s.handed {
			return
		}
		t.result = string(text)
		s.hurry.Store(true)
	})
}

func (f *Factory) lostSince(ctx context.Context, a engine.Action) (why string) {
	target, err := f.target(a.Item)
	if err != nil {
		return err.Error()
	}
	for ctx.Err() == nil {
		c, _ := f.Config(ctx)
		checks, o := f.checksFor(c, a), f.able.offer(nil)
		needs := slices.Concat(repositoryParts(target), f.toolsFor(ctx, c, a), checks)
		if a.Agent != "" {
			needs = append(needs, f.needOf(ctx, a.Item, a.Agent))
		}
		if why, _ = o.hasNot(o.missing(needs)); why != "" {
			return why
		}
		if unsaid, _ := o.hasNot(checks); unsaid == "" {
			return ""
		}
		wait(ctx, every)
	}
	return ""
}

func (f *Factory) carryOut(ctx context.Context, a engine.Action) parcel {
	h := handOf(ctx)
	if a.Prime && (h == nil || h.parcel == nil) {
		if c := h.at(); c != nil {
			f.endChild(c)
		}
		return lost("%s, and this machine is not the lead any more", onlyPrime)
	}
	if a.Gate == "" && h != nil && h.parcel != nil {
		if why := f.awaitsApplied(ctx, a, h.parcel.Now.ID); why != "" {
			return leftHere(why)
		}
	}
	var p place
	var err error
	if a.Gate == "" && h.at() != nil {
		p, err = f.placeHere(ctx, a)
	} else {
		var source string
		if source, err = f.source(); err == nil {
			err = f.hold(ctx, source)
		}
		if err == nil {
			p, err = f.place(ctx, a.Item)
		}
	}
	if h != nil && h.parcel != nil {
		f.scripts.notes(a.Event(), true)
	}
	if h != nil && h.parcel != nil && err == nil {
		return f.bringBack(ctx, p, a, h.parcel.report(), *h.parcel.Now, h.since)
	}
	if h.at() == nil {
		if a.Kind == engine.KindAgent && exists(f.sessionDir(a.Session)) && (h == nil || !h.known) {
			return lost("the session of this attempt was stopped with the serve of its machine")
		}
		if a.Kind == engine.KindCold && exists(f.sessionDir(a.Session)) {
			a.Session = ""
		}
		if err == nil && !p.hasCommits() {
			err = errors.New("the files of an item with no repository stay on the lead")
		}
		if err == nil {
			err = f.hold(ctx, a.Source)
		}
		if err == nil {
			err = f.bring(ctx, p, a)
		}
		if err == nil && gateAgain(a) {
			err = f.headBack(ctx, a, a.Revision)
		}
	}
	if err != nil {
		p := lost("%v", err)
		p.Unfit = true
		return p
	}
	var r engine.Report
	if a.Gate != "" && h.at() == nil && p.commit(ctx, "HEAD") != a.Revision.ID {
		h.goes(after)
		r = engine.Report{Verdict: engine.Cannot, Barred: true, Reason: fmt.Sprintf("the work of %s goes on from %s here, and that is judged next", a.Item, a.Revision.ID)}
	} else {
		r = f.runners[a.Kind].Run(ctx, a)
	}
	if r = givesBack(r); r.Lost != "" {
		return parcel{Report: engine.Report{Lacks: r.Lacks}, Lost: r.Lost, Unfit: r.Lacks != "" || f.lacksNoSecretOf(ctx, a)}
	}
	if a.Gate == "" && r.Now == nil {
		if why := f.endsWithoutApplied(ctx, a); why != "" {
			return leftHere(why)
		}
	}
	now, err := f.after(ctx, a, r)
	if err != nil {
		return stays(err)
	}
	return f.bringBack(ctx, p, a, r, now, h.began())
}

func (f *Factory) after(ctx context.Context, a engine.Action, r engine.Report) (engine.Revision, error) {
	if r.Now != nil {
		return *r.Now, nil
	}
	return f.Revision(ctx, a.Item)
}

func leftHere(why string) parcel { return parcel{Lost: why, Unfit: true} }

func stays(err error) parcel {
	p := lost("the result cannot be brought back: %v", err)
	p.Unfit = true
	return p
}

func (p parcel) report() engine.Report {
	r := p.Report
	r.Barred = p.Barred
	return r
}

func (f *Factory) bringBack(ctx context.Context, p place, a engine.Action, r engine.Report, now engine.Revision, began time.Time) parcel {
	var err error
	made := parcel{Report: r, Barred: r.Barred, Now: &now}
	h, step := handOf(ctx), a.Kind != engine.KindCheck
	if now.ID != a.Revision.ID {
		h.sends(&made, began)
	}
	long := step && h.isLong()
	defer f.share.dropsUnbrought(a.Event())
	for gap := again; now.ID != a.Revision.ID; {
		if err = f.brings(ctx, p, now.ID); err == nil {
			break
		}
		tokenless := step && withoutToken(err)
		refused := step && !tokenless && refusedPush(err)
		if refused || tokenless {
			h.waitsLong()
			long = true
		}
		until := began.Add(stubborn)
		if long {
			until = began.Add(f.pushWaitOf(ctx, a))
		}
		left := time.Until(until)
		if left <= 0 || ctx.Err() != nil {
			p := stays(err)
			if long {
				p.Lost = f.staysOn(a, now.ID, until, err)
			}
			if refused {
				p.Report.Lacks = "the git server refused the push: " + veil(err.Error())
			}
			return p
		}
		if long {
			f.share.keepsUnbrought(Unbrought{Event: a.Event(), Item: a.Item, Step: a.Step, Commit: now.ID, For: veil(err.Error()), Until: until})
		}
		wait(ctx, min(gap, left))
		if long {
			gap = min(2*gap, pause)
		}
	}
	return made
}

func (f *Factory) goesBack(ctx context.Context, p place, a engine.Action) {
	if a.Revision.ID == "" {
		return
	}
	if err := f.returns(ctx, p, a.Revision); err != nil {
		f.tell(fmt.Sprintf("the worktree of %s is not reset to %s: %v", a.Item, a.Revision.ID, err))
	}
}

func wait(ctx context.Context, d time.Duration) {
	select {
	case <-ctx.Done():
	case <-time.After(d):
	}
}

type spread struct {
	f     *Factory
	local engine.Runner
}

func (s spread) Run(ctx context.Context, a engine.Action) engine.Report {
	f, who, turn := s.f, a.Worker, attempted
	if a.Kind == engine.KindCheck {
		var why string
		turn = checked
		if f.share.inHand(a, true) {
			who = f.me()
		} else if at, ok := f.share.expects(a); ok {
			who = cloud.Host{ID: at}.Worker()
		} else {
			if who, why, _ = f.assign(ctx, a); who != "" {
				if err := f.Book.Looks(a.Item, f.overdue(a, who), satelle); err != nil {
					f.tell(err.Error())
				}
			}
		}
		if f.waits.Store(a.Item, obstacle{why: why}); who == "" {
			return engine.Report{Verdict: engine.Cannot, Reason: why, Lost: why}
		}
	}
	host, away := f.away(who)
	if !away && !f.share.carries(a.Event()) {
		f.share.runs(ctx, a)
		if f.role.draining() && !f.share.inHand(a, true) {
			why := "this machine handed the lead on before the work began"
			return engine.Report{Verdict: engine.Cannot, Reason: why, Lost: why}
		}
		r := givesBack(s.local.Run(ctx, a))
		if r.Lost != "" {
			if ctx.Err() != nil {
				return r
			}
			cut := f.isCut(a)
			if !cut && f.lacksNoSecretOf(ctx, a) {
				f.givenBack(refusal{a.Item, a.Step, who}, r)
			}
			if cut || r.Lacks != "" && a.Gate == "" {
				if p, err := f.place(ctx, a.Item); err == nil {
					f.goesBack(ctx, p, a)
				}
			}
			return r
		}
		if ctx.Err() != nil {
			return r
		}
		if name, err := f.target(a.Item); f.role.started || err == nil && name == "" {
			a.Worker = who
			return f.safe(ctx, a, r, time.Now())
		}
		if !f.role.many() {
			return r
		}
		if a.Second != nil || !r.Overran && !r.Unstarted {
			f.publishUnlessItEnds(ctx, a.Item)
		}
		return r
	}
	if !away {
		host = f.role.this()
	}
	p := f.share.await(ctx, cloud.Lease{Event: a.Event(), Turn: turn, Host: host})
	r := p.Report
	r.Barred, r.Now, r.Lost, r.Left = p.Barred, p.Now, p.Lost, p.Left
	if r.Lost != "" {
		r.Verdict, r.Reason = engine.Cannot, r.Lost
		if p.Unfit {
			f.givenBack(refusal{a.Item, a.Step, who}, r)
		}
		if p.ended {
			f.gaveBack.Store(refusal{worker: who}, back{time.Now().Add(silence), r.Lost})
		}
	} else if p.Now != nil {
		f.pushes(a.Item, p.Now.ID)
		ctx, cancel := context.WithTimeout(ctx, answering)
		defer cancel()
		if at, err := f.place(ctx, a.Item); err == nil && at.hasCommits() && at.repository.there(ctx) == nil {
			at.repository.fetch(ctx, a.Item, p.Now.ID)
		}
	}
	return r
}

func (f *Factory) safe(ctx context.Context, a engine.Action, r engine.Report, began time.Time) engine.Report {
	p, err := f.place(ctx, a.Item)
	if err == nil && !p.hasCommits() {
		if remote, unknown := f.filesRemote(ctx); unknown == nil && remote == "" {
			return r
		}
	}
	var now engine.Revision
	if err == nil {
		now, err = f.after(ctx, a, r)
	}
	var made parcel
	if err != nil {
		made = stays(err)
	} else {
		made = f.bringBack(ctx, p, a, r, now, began)
	}
	if ctx.Err() != nil {
		return r
	}
	if made.Lost == "" {
		if now.ID != a.Revision.ID {
			f.pushes(a.Item, now.ID)
		}
		r.Now = &now
		return r
	}
	if name, err := f.target(a.Item); err == nil && name != "" {
		f.able.forget(remoteOf(name))
	}
	r = engine.Report{Verdict: engine.Cannot, Reason: made.Lost, Lost: made.Lost, Lacks: made.Report.Lacks}
	f.givenBack(refusal{a.Item, a.Step, a.Worker}, r)
	f.goesBack(ctx, p, a)
	return r
}

func (f *Factory) publishUnlessItEnds(ctx context.Context, id string) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() {
		for !f.ends.Load() && ctx.Err() == nil {
			wait(ctx, letsGo)
		}
		cancel()
	}()
	f.publish(ctx, id)
}

type refusal struct{ item, step, worker string }

type back struct {
	until time.Time
	why   string
}

func (f *Factory) me() string {
	if id := f.role.this(); id != 0 {
		return cloud.Host{ID: id}.Worker()
	}
	return worker
}

func (f *Factory) away(who string) (id int64, away bool) {
	if who == worker || who == f.me() {
		return 0, false
	}
	h, away := cloud.Recorded(who)
	if !away || h.ID == f.role.this() {
		return 0, false
	}
	return h.ID, true
}

func (f *Factory) goes(a engine.Action) bool {
	_, away := f.away(a.Worker)
	return away || a.Worker != "" && f.share.carries(a.Event()) || f.share.inHand(a, false)
}

func (f *Factory) held() map[string]map[string][]engine.Action {
	held := map[string]map[string][]engine.Action{}
	for _, a := range f.Book.Begun(func(a engine.Action) bool { return a.Worker != "" }) {
		who := a.Worker
		if who == worker {
			who = f.me()
		}
		if held[who] == nil {
			held[who] = map[string][]engine.Action{}
		}
		held[who][a.Item] = append(held[who][a.Item], a)
	}
	return held
}

func placeFor(a engine.Action, open []engine.Action) string {
	if a.Apart && slices.ContainsFunc(open, func(o engine.Action) bool {
		return o.Apart && (a.Event() == 0 || o.Event() < a.Event())
	}) {
		return fmt.Sprintf("%s %s %d", a.Item, a.Gate, a.Part)
	}
	return a.Item
}

func placesIn(items map[string][]engine.Action) map[string]bool {
	places := map[string]bool{}
	for id, open := range items {
		places[id] = true
		for _, a := range open {
			places[placeFor(a, open)] = true
		}
	}
	return places
}

type offer struct {
	Items  int               `json:"items"`
	Cannot string            `json:"cannot,omitempty"`
	Full   string            `json:"full,omitempty"`
	Room   *cloud.Room       `json:"room,omitempty"`
	Ends   bool              `json:"ends,omitempty"`
	Has    []string          `json:"has,omitempty"`
	Lacks  map[string]string `json:"lacks,omitempty"`
	Waits  map[string]string `json:"waits,omitempty"`
	Load   *cloud.Load       `json:"load,omitempty"`

	Places   []string            `json:"places,omitempty"`
	PlacesAt map[string][]string `json:"places_at,omitzero"`

	Drains  []string `json:"drains,omitempty"`
	Nowhere []string `json:"nowhere,omitempty"`

	Stops bool      `json:"stops,omitempty"`
	Kept  []Unheard `json:"kept,omitempty"`

	Unbrought []Unbrought `json:"unbrought,omitempty"`

	Runs   *cloud.Program `json:"runs,omitempty"`
	Making bool           `json:"making,omitempty"`
	Turn   *cloud.Turn    `json:"turn,omitempty"`

	Aside   *ofAside     `json:"aside,omitempty"`
	Cut     []cut        `json:"cut,omitempty"`
	Refused []refusedAct `json:"refused,omitempty"`
	Notes   []givenNote  `json:"notes,omitempty"`

	Exceptions []keptException `json:"exceptions,omitempty"`

	Short string `json:"short,omitempty"`
	Type  string `json:"type,omitempty"`

	Tags []string `json:"tags,omitempty"`

	CanRun []string `json:"can_run,omitempty"`

	MaxStories int `json:"max_stories,omitempty"`

	Heavy []string          `json:"heavy,omitempty"`
	Turns map[string]string `json:"turns,omitempty"`

	Missing []string `json:"missing,omitempty"`
	Files   []string `json:"files,omitempty"`

	Does []Doing `json:"does,omitempty"`

	Scripts []scriptAt `json:"scripts,omitempty"`

	Session *time.Time `json:"session,omitempty"`

	Check *cloud.Check `json:"check,omitempty"`
	Asks  []ask        `json:"asks,omitempty"`

	Heard  []lately `json:"heard,omitempty"`
	Absent []string `json:"absent,omitempty"`

	Pool *poolOffer `json:"pool,omitempty"`

	Overrun uint64 `json:"overrun,omitempty"`

	Still *stillSaid `json:"still,omitempty"`

	Others *besides `json:"others,omitempty"`
}

type obstacle struct {
	why   string
	full  bool
	at    []string
	since time.Time
}

func offered(h cloud.Host) (o offer, ok bool) {
	err := json.Unmarshal(h.Offer, &o)
	return o, err == nil && o.Items != 0
}

func (f *Factory) offerOf(h cloud.Host) (offer, bool) {
	if h.This {
		return f.ownOffer(), true
	}
	return offered(h)
}

func waits(hosts []cloud.Host) (o offer, prime bool) {
	i := slices.IndexFunc(hosts, func(h cloud.Host) bool { return h.Prime })
	if i < 0 {
		return o, false
	}
	o, _ = offered(hosts[i])
	return o, true
}

func (f *Factory) assign(ctx context.Context, a engine.Action) (who, why string, full []string) {
	if who, why, full = f.chooses(ctx, a); who == "" {
		if err := f.Book.LeavesToOthers(a, satelle); err != nil {
			f.tell(err.Error())
		}
		if waits := f.turnOf(a); waits != "" && waits != why {
			f.tried.Delete(pieceOf(a))
		}
	} else {
		f.hiring.gives(who)
	}
	return who, why, full
}

func (f *Factory) chooses(ctx context.Context, a engine.Action) (who, why string, full []string) {
	if err := f.lacks(ctx); err != nil {
		return "", err.Error(), nil
	}
	if err := f.overran(ctx); err != nil {
		return "", err.Error(), nil
	}
	check := a.Kind == engine.KindCheck
	if hosts := f.role.known(); check {
		if i := slices.IndexFunc(hosts, func(h cloud.Host) bool { return f.drainsOn(h, a.Item) }); i >= 0 {
			return "", fmt.Sprintf("%s still works on %s", cloud.Short(hosts[i].Worker(), hosts), a.Item), nil
		}
	}
	c, err := f.Config(ctx)
	if err == nil && f.replaced(ctx, c) != "" {
		return "", heldBack, nil
	}
	if w := f.unoffered(a, f.able.offer(nil), true); w.Why != "" {
		return "", w.Why, nil
	}
	if !check {
		if err != nil {
			return "", err.Error(), nil
		}
		if why := f.unknownRun(a.Item); why != "" {
			return "", why, nil
		}
		if f.meetsNumber(c, a) {
			if who, why, full := f.seat(ctx, c, a); f.turnOf(a) != "" {
				return who, why, full
			}
		}
		if why := f.paced(c, a); why != "" {
			full = []string{f.me()}
			for _, h := range f.role.known() {
				full = append(full, h.Worker())
			}
			return "", why, full
		}
	}
	if why := f.filesWait(ctx, a); why != "" {
		return "", why, nil
	}
	return f.seat(ctx, c, a)
}

func (f *Factory) seat(ctx context.Context, c Config, a engine.Action) (who, why string, full []string) {
	who, why, full, missing, turn := f.seatOf(ctx, c, a)
	t := tried{of: nowOf(a)}
	if turn {
		t.turn = why
	}
	if strings.HasPrefix(why, nobody) {
		t.nowhere, t.why, t.missing = true, why, missing
	}
	f.tried.Store(pieceOf(a), t)
	return who, why, full
}

func (f *Factory) seatOf(ctx context.Context, c Config, a engine.Action) (who, why string, full, missing []string, turn bool) {
	check := a.Kind == engine.KindCheck
	if !f.role.many() {
		if why := f.rests(f.inForce(c), cloud.Host{This: true}, a); why != "" {
			return "", why, nil, nil, false
		}
		if why, is, parts := withheld(f.checkNow()); is == wanting {
			return "", nobody + why, nil, parts, false
		} else if why != "" {
			return "", why, nil, nil, false
		}
		if why := f.keptAway(a, f.here()); why != "" {
			return "", nobody + why, nil, nil, false
		}
		if why := f.bound(a.Item, f.me()); why != "" {
			return "", why, nil, nil, false
		}
		if why := f.lacksRole(a, cloud.Host{This: true}, true); why != "" {
			return "", why, nil, nil, false
		}
		if why := f.withoutAgents(a, cloud.Host{This: true}); why != "" {
			return "", nobody + why, nil, nil, false
		}
		if why, _ := f.able.offer(nil).hasNot(f.wordsNeeded(a)); why != "" {
			return "", why, nil, nil, false
		}
		if why, needs := f.withoutNeed(ctx, c, a, f.able.offer(nil)); why != "" {
			return "", why, nil, needs, false
		}
		if why, _ := f.able.offer(nil).hasNot(append(f.able.ofTools(f.secretsFor(c, a)), f.equipmentFor(ctx, c, a)...)); why != "" {
			return "", why, nil, nil, false
		}
		if why := f.leavesTo(a, cloud.Host{This: true}); why != "" {
			return "", why, nil, nil, false
		}
		if why := f.turnAt(f.inForce(c), cloud.Host{This: true}, a); why != "" {
			return "", why, nil, nil, true
		}
		if why := f.keptBack(cloud.Host{This: true}, a); why != "" {
			return "", why, []string{f.me()}, nil, false
		}
		if !check {
			if why := f.passedOver(a, f.me()); why != "" {
				return "", why, nil, nil, false
			}
			name, why, missing := f.doneAlone(ctx, a)
			if why != "" {
				return "", why, nil, missing, false
			}
			a.Agent = name
			why, crowded := f.room(ctx, a)
			if crowded {
				full = []string{f.me()}
			}
			if why != "" {
				return "", why, full, nil, false
			}
		}
		return f.me(), "", nil, nil, false
	}
	return f.pick(ctx, c, a)
}

type piece struct {
	item, gate string
	part       int
}

func pieceOf(a engine.Action) piece { return piece{a.Item, a.Gate, a.Part} }

type pieceNow struct {
	visit, attempt int
	kind           engine.Kind
	revision       string
}

func nowOf(a engine.Action) pieceNow { return pieceNow{a.Visit, a.Attempt, a.Kind, a.Revision.ID} }

type tried struct {
	of      pieceNow
	nowhere bool
	why     string
	missing []string
	turn    string
}

func (f *Factory) turnOf(a engine.Action) string {
	if t, ok := f.tried.Load(pieceOf(a)); ok && t.(tried).of == nowOf(a) {
		return t.(tried).turn
	}
	return ""
}

func (s *share) heavy() (gates []string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, h := range s.hands {
		if h.action.Heavy {
			gates = append(gates, query.GateAt(h.action))
		}
	}
	return gates
}

func (f *Factory) heavyAt(h cloud.Host) (gates []string) {
	who := h.Worker()
	if h.This {
		who, gates = f.me(), f.share.heavy()
	} else {
		o, _ := offered(h)
		gates = o.Heavy
	}
	for _, open := range f.held()[who] {
		for _, o := range open {
			if o.Heavy {
				gates = append(gates, query.GateAt(o))
			}
		}
	}
	slices.Sort(gates)
	return slices.Compact(gates)
}

func (f *Factory) turnAt(r engine.Running, h cloud.Host, a engine.Action) string {
	if !a.Heavy {
		return ""
	}
	most, _, _ := r.HeavyGates(f.machineOf(h))
	if most == 0 {
		return ""
	}
	run := f.heavyAt(h)
	if len(run) < most {
		return ""
	}
	var items []string
	for _, gate := range run {
		item, _, _ := strings.Cut(gate, " ")
		items = append(items, item)
	}
	turn := fmt.Sprintf("it waits for its turn: %d of %d heavy gates run there, of %s", len(run), most, strings.Join(slices.Compact(items), ", "))
	if back := f.keptBack(h, a); back != "" {
		turn += ", and " + back
	}
	return turn
}

func (f *Factory) meetsNumber(c Config, a engine.Action) bool {
	r := f.inForce(c)
	meets := func(h cloud.Host) bool { return f.turnAt(r, h, a) != "" }
	if !f.role.many() {
		return meets(cloud.Host{This: true})
	}
	return slices.ContainsFunc(f.role.known(), meets)
}

func (f *Factory) turnsOffered() map[string]string {
	turns := map[string]string{}
	f.tried.Range(func(of, t any) bool {
		if p := of.(piece); t.(tried).turn != "" {
			turns[query.GateAt(engine.Action{Item: p.item, Gate: p.gate})] = veil(t.(tried).turn)
		}
		return true
	})
	return turns
}

func (f *Factory) typeAt(r engine.Running, h cloud.Host) string {
	is, _ := r.Type(f.machineOf(h), f.saidBy(h).kind)
	return is
}

func (f *Factory) tagsOn(r engine.Running, h cloud.Host) []string {
	return r.Tags(f.machineOf(h), f.saidBy(h).tags)
}

func (f *Factory) takesNothing(r engine.Running, h cloud.Host) bool {
	return r.TakesNothing(f.machineOf(h)) || f.isStopped(h)
}

func (f *Factory) rests(r engine.Running, h cloud.Host, a engine.Action) (why string) {
	f.crew(false, func(c query.Crew) { why = c.Rests(r, h, a) })
	if why != "" && h.This && f.staysOnPrime(a) {
		return ""
	}
	return why
}

func (f *Factory) pick(ctx context.Context, c Config, a engine.Action) (who, why string, full, missing []string, turn bool) {
	check := a.Kind == engine.KindCheck
	target, err := f.target(a.Item)
	if err != nil {
		return "", err.Error(), nil, nil, false
	}
	var whys []string
	most, busy, has := 0, f.busy(c), f.has(c)
	mayYet, lacks, places := false, false, false
	running, whoLevel, awaits := f.inForce(c), 0, 0
	hosts := f.role.known()
	first := f.keepsSecond(ctx, hosts, running, a, target)
	for _, h := range hosts {
		if first != "" && h.Worker() != first {
			mayYet = true
			whys = append(whys, cloud.Short(h.Worker(), hosts)+": the time of its first try ran out on "+cloud.Short(first, hosts)+", and it is tried once more there")
			continue
		}
		held := has[h.Worker()]
		if _, ok := busy[h.Worker()][a.Item]; !ok {
			delete(held, a.Item)
		}
		if why := cmp.Or(f.rests(running, h, a), f.lacksRole(a, h, h.This)); why != "" {
			whys = append(whys, cloud.Short(h.Worker(), hosts)+": "+why)
			continue
		}
		o, _ := f.offerOf(h)
		further, own := placeFor(a, held[a.Item]) != a.Item, 0
		if a.Agent != "" {
			if name, _, _ := f.doneBy(ctx, o, a); name == a.Agent {
				own = 4
			}
		}
		if s := a.Second; s != nil && s.Unstarted && !firstAt(s, h) {
			own += 8
		}
		level := own
		if !check && f.typeAt(running, h) == engine.Server {
			level++
		}
		if a.Apart && !further {
			level += 2
		}
		why, is := f.unfit(ctx, h, a, target, held)
		if left := f.leavesTo(a, h); left != "" && is != never && is != wanting {
			mayYet = true
			whys = append(whys, cloud.Short(h.Worker(), hosts)+": "+left)
			continue
		}
		places, turn = places || is == sending, turn || is == atNumber
		if is == sending && further {
			awaits = max(awaits, own)
		} else if is == sending {
			awaits = max(awaits, level)
		}
		if is == crowded {
			full = append(full, h.Worker())
		}
		if why != "" {
			mayYet, lacks = mayYet || is == perhaps || is == crowded || is == sending || is == atNumber, lacks || is == wanting
			whys = append(whys, cloud.Short(h.Worker(), hosts)+": "+why)
			if is == wanting {
				missing = append(missing, f.missingAt(ctx, h, a, target)...)
			}
			continue
		}
		rank := 2 * (o.Items - len(placesIn(held)))
		if h.This {
			rank++
		}
		if _, ok := held[a.Item]; ok && !further || check && h.This {
			rank = math.MaxInt
		}
		if who == "" || level > whoLevel || level == whoLevel && rank > most {
			who, most, whoLevel = h.Worker(), rank, level
		}
	}
	if who == "" || awaits > whoLevel {
		why := strings.Join(whys, "; ")
		if lacks && !mayYet {
			why = nobody + why
		}
		if places {
			full = nil
		}
		return "", why, full, missing, turn && who == "" && !places
	}
	return who, "", nil, nil, false
}

func firstAt(s *engine.Spoiled, h cloud.Host) bool {
	return query.IsAt(engine.Lacking{Worker: s.Worker, Machine: s.Machine}, h, hostname())
}

func (f *Factory) keepsSecond(ctx context.Context, hosts []cloud.Host, running engine.Running, a engine.Action, target string) (first string) {
	s := a.Second
	if s == nil || !s.Overran {
		return ""
	}
	i := slices.IndexFunc(hosts, func(h cloud.Host) bool { return firstAt(s, h) && (h.This || h.Serves) })
	if i < 0 {
		return ""
	}
	h := hosts[i]
	barred := f.rests(running, h, a) != "" || f.lacksRole(a, h, h.This) != "" || f.keptBack(h, a) != ""
	if !barred {
		o, said := f.offerOf(h)
		_, _, is := f.suits(ctx, h, o, said, a, target)
		barred = is == never || is == wanting
	}
	if barred && f.hasEnded(h, s) {
		return ""
	}
	return h.Worker()
}

func (f *Factory) hasEnded(h cloud.Host, s *engine.Spoiled) bool {
	if !h.This {
		o, _ := offered(h)
		return !slices.ContainsFunc(o.Does, func(d Doing) bool { return d.Event == s.Event }) && !h.Seen.Before(s.At.Add(cloud.LeaseLife))
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, open := range f.quick {
		if slices.ContainsFunc(open, func(o engine.Action) bool { return o.Event() == s.Event }) {
			return false
		}
	}
	return true
}

func (f *Factory) suits(ctx context.Context, h cloud.Host, o offer, ok bool, a engine.Action, target string) (agent, why string, is refusing) {
	if a.Prime && !h.This {
		return "", onlyPrime, never
	}
	if why := f.keptAway(a, h); why != "" {
		return "", why, wanting
	}
	if why := f.barred(h, a); why != "" {
		return "", why, wanting
	}
	if why := f.bound(a.Item, f.workerAt(h)); why != "" {
		return "", why, never
	}
	if why := h.Cannot(); !h.This && why != "" {
		return "", why, never
	}
	if !h.This && !h.Serves {
		if o.Full != "" {
			return "", o.Full, perhaps
		}
		if h.Making() {
			return "", "it makes its state", never
		}
		return "", "its serve does not run", never
	}
	hosts := f.role.known()
	if why := h.Compared(hosts).Unread; why != "" {
		return "", why, never
	}
	switch {
	case o.Check != nil:
		if why, is, _ := withheld(o.Check); why != "" {
			return "", why, is
		}
	case ok:
		return "", noCheck, perhaps
	}
	if !h.This {
		if f.applies(a) {
			return "", "what applies commits of the factory runs on the lead", never
		}
		if a.Look != nil {
			return "", "a waiting story is looked at on the lead", never
		}
		if !ok && h.Runs() == nil {
			return "", "it does not say what it can do, nor which satelle it runs, and " + cloud.PrimeRuns(hosts), perhaps
		}
		if !ok {
			return "", "it does not say what it can do", perhaps
		}
		if o.Ends {
			return "", "it starts nothing new until it has changed its program", perhaps
		}
		if target == "" {
			return "", "the files of an item with no repository stay on the lead", never
		}
	} else if f.role.started && target == "" {
		if remote, err := f.filesRemote(ctx); err == nil && remote == "" {
			return "", "the files of an item with no repository would be lost with this machine", never
		}
	}
	if why := f.withoutAgents(a, h); why != "" {
		return "", why, wanting
	}
	if a.Agent != "" {
		name, why, is := f.doneBy(ctx, o, a)
		if why != "" {
			return "", why, is
		}
		a.Agent = name
	}
	needs := f.needsAt(ctx, h, a, target)
	if why, surely := o.hasNot(needs); surely {
		return "", why, wanting
	} else if why != "" {
		return "", why, perhaps
	}
	return a.Agent, "", perhaps
}

func (f *Factory) unfit(ctx context.Context, h cloud.Host, a engine.Action, target string, held map[string][]engine.Action) (why string, is refusing) {
	o, ok := f.offerOf(h)
	if a.Agent, why, is = f.suits(ctx, h, o, ok, a, target); why != "" {
		return why, is
	}
	if why := f.passedOver(a, h.Worker()); why != "" {
		return "it is passed over for now: " + why, perhaps
	}
	if c, err := f.Config(ctx); err == nil {
		if why := f.turnAt(f.inForce(c), h, a); why != "" {
			return why, atNumber
		}
	}
	if !h.This {
		if why := f.unsent(a, target); why != "" {
			if full, _ := f.roomAt(ctx, h, o, a, held); full == "" && f.onItsWay(a) {
				return why, sending
			}
			return why, perhaps
		}
	}
	return f.roomAt(ctx, h, o, a, held)
}

func (f *Factory) roomAt(ctx context.Context, h cloud.Host, o offer, a engine.Action, held map[string][]engine.Action) (why string, is refusing) {
	if why := f.keptBack(h, a); why != "" {
		return why, crowded
	}
	if a.Kind == engine.KindCheck {
		return "", perhaps
	}
	if h.This {
		return crowdedOr(f.room(ctx, a))
	}
	return f.freeAt(ctx, h, o, a, held)
}

func (f *Factory) workerAt(h cloud.Host) string {
	if h.This {
		return f.me()
	}
	return h.Worker()
}

func (f *Factory) freeAt(ctx context.Context, h cloud.Host, o offer, a engine.Action, held map[string][]engine.Action) (why string, is refusing) {
	called := "it"
	if h.This {
		called = here
	}
	needsPlace := !a.NoPlace && !f.mayClear(a)
	if needsPlace && !placesIn(held)[placeFor(a, held[a.Item])] && f.awaitsWord(h, o) {
		c, err := f.Config(ctx)
		if err != nil {
			return err.Error(), perhaps
		}
		if most, _ := f.inForce(c).Stories(f.machineOf(h), f.saidBy(h).stories); most == engine.Dynamic {
			return unworded, perhaps
		}
	}
	why, full := f.crowded(ctx, a, held, f.held()[f.workerAt(h)], called, o.Items)
	if full && !needsPlace {
		why, full = "", false
	}
	if o.Full != "" && !placesIn(held)[placeFor(a, held[a.Item])] && needsPlace && (why == "" || full) {
		return o.Full, crowded
	}
	return crowdedOr(why, full)
}

func repositoryParts(repository string) []string {
	if repository == "" {
		return nil
	}
	return []string{remoteOf(repository), repositoryOf(repository)}
}

func (f *Factory) needsAt(ctx context.Context, h cloud.Host, a engine.Action, target string) (needs []string) {
	if target != "" && (!h.This || f.role.started || f.able.cannotReach(target)) {
		needs = append(needs, remoteOf(target))
	}
	if target != "" {
		needs = append(needs, repositoryOf(target))
	}
	if commit := f.trialOf(a.Item); commit != "" {
		needs = append(needs, commitOf(commit))
	}
	if a.Agent != "" {
		needs = append(needs, f.needOf(ctx, a.Item, a.Agent))
	}
	c, _ := f.Config(ctx)
	return slices.Concat(needs, f.secretsFor(c, a), f.equipmentFor(ctx, c, a), f.wordsNeeded(a))
}

func (f *Factory) lacksNoSecretOf(ctx context.Context, a engine.Action) bool {
	c, _ := f.Config(ctx)
	return len(f.able.offer(nil).missing(f.secretsFor(c, a))) == 0
}

func (f *Factory) missingAt(ctx context.Context, h cloud.Host, a engine.Action, target string) []string {
	o, _ := f.offerOf(h)
	if _, is, parts := withheld(o.Check); is == wanting {
		return parts
	}
	return append(slices.DeleteFunc(o.missing(f.needsAt(ctx, h, a, target)), isWord), f.missingCommands(ctx, o, a)...)
}

func crowdedOr(why string, full bool) (string, refusing) {
	if full {
		return why, crowded
	}
	return why, perhaps
}

func (f *Factory) applies(a engine.Action) (is bool) {
	f.Book.View(func(applied engine.Applied, _ engine.State) { is = query.Applies(applied, a) })
	return is
}

func (f *Factory) passedOver(a engine.Action, who string) string {
	for _, of := range []refusal{{a.Item, a.Step, who}, {worker: who}} {
		if b, ok := f.gaveBack.Load(of); ok && time.Now().Before(b.(back).until) {
			return b.(back).why
		}
	}
	return ""
}

func (f *Factory) unsent(a engine.Action, target string) string {
	if why := f.unshared(a.Item); why != "" {
		return why
	}
	if f.able.offer(nil).Lacks[repositoryOf(target)] != "" {
		return ""
	}
	for _, c := range append([]engine.Carried{{Item: a.Item, Revision: a.Revision}}, a.Carries...) {
		if c.Revision.ID != "" && !f.hasPushed(c.Item, c.Revision.ID) {
			return fmt.Sprintf("commit %.12s of %s is not at the git remote yet", c.Revision.ID, c.Item)
		}
	}
	return ""
}

func (f *Factory) onItsWay(a engine.Action) (comes bool) {
	if commit := f.trialOf(a.Item); commit != "" {
		key := commitOf(commit) + " for " + a.Item
		if _, done := f.pushed.Load(key); !done {
			if _, failed := f.paused.Load(key); failed {
				return false
			}
		}
	}
	comes = true
	f.Book.View(func(_ engine.Applied, state engine.State) {
		for _, c := range append([]engine.Carried{{Item: a.Item, Revision: a.Revision}}, a.Carries...) {
			id := c.Revision.ID
			if id == "" || f.hasPushed(c.Item, id) {
				continue
			}
			it := state.Items[c.Item]
			got, _ := f.got.Load(c.Item)
			failed, _ := f.unpushed.Load(c.Item)
			if it == nil || !slices.Contains(state.Live, c.Item) || it.Revision.ID != id || got == id || failed == id {
				comes = false
			}
		}
	})
	return comes
}
