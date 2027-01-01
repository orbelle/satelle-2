package share

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/query"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/work"
)

const (
	Brisk     = time.Second
	unwelcome = 5 * time.Minute
)

const onlyPrime = "only the lead does this step"

const NothingNew = query.NothingNew

const NothingMore = query.NothingMore

const (
	perhaps factory.Refusing = iota
	Crowded
	never
	Wanting
	sending
	atNumber
)

func (f *Factory) Awaited() (leases []cloud.Lease) {
	list, _ := f.Pended()
	for _, a := range f.Book.Begun(func(engine.Action) bool { return true }) {
		id, away := f.Away(a.Worker)
		ends := a.Works() && away && slices.ContainsFunc(f.Role.Known(), func(h cloud.Host) bool { return h.ID == id && f.drainsOn(h, a.Item) })
		turn := f.turn(a)
		if !ends && !slices.ContainsFunc(list, func(p *factory.Pended) bool { return p.Fits(a, turn) }) {
			continue
		}
		l := cloud.Lease{Event: a.Event(), Turn: factory.Attempted}
		if a.Kind == engine.KindCheck {
			l.Turn = factory.Checked
		}
		leases = append(leases, l)
	}
	return leases
}

func (f *Factory) drainsOn(h cloud.Host, id string) bool {
	o, _ := factory.Offered(h)
	if h.This || !h.OfManager() || !h.TakesAny() || !slices.Contains(o.Drains, id) {
		return false
	}
	return !h.Gone || f.comesBack(h) && f.Role.Heard().Before(h.Seen.Add(f.workGrace()))
}

func (f *Factory) workGrace() time.Duration {
	c, _ := f.Config(context.Background())
	return c.Machine.WorkGraceTime()
}

func (f *Factory) comesBack(h cloud.Host) bool {
	o, _ := factory.Offered(h)
	return !h.This && !o.Stops
}

func (f *Factory) Unheard(hosts []cloud.Host, leases []cloud.Lease) (kept []cloud.Lease, all []factory.Unheard) {
	i := slices.IndexFunc(hosts, func(h cloud.Host) bool { return h.This })
	if i < 0 {
		return nil, nil
	}
	f.Share.Mu.Lock()
	ends := slices.Clone(f.Share.Ends)
	f.Share.Mu.Unlock()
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
			all = append(all, factory.Unheard{Machine: h.ID, Since: h.Seen, Until: until})
		}
	}
	return kept, all
}

func (f *Factory) EndLeases() error {
	j, err := f.Membership()
	if j == nil || err != nil {
		return err
	}
	last, err := f.Store.Last()
	if err != nil || last != j.Sent {
		return err
	}
	open := f.Book.Begun(func(a engine.Action) bool { return true })
	f.Share.Mu.Lock()
	defer f.Share.Mu.Unlock()
	f.Share.Expected = slices.DeleteFunc(f.Share.Expected, func(l cloud.Lease) bool {
		return !slices.ContainsFunc(open, func(a engine.Action) bool { return factory.CarriedBy(a, l) })
	})
	for _, l := range f.Share.Leases {
		if l.Event <= last && !slices.Contains(f.Share.Ends, l.ID) && !slices.ContainsFunc(open, func(a engine.Action) bool { return factory.CarriedBy(a, l) }) {
			f.Share.Ends = append(f.Share.Ends, l.ID)
		}
	}
	return nil
}

func (f *Factory) TakeLeases(ctx context.Context, leases []cloud.Lease) error {
	host, me := f.Role.This(), f.Me()
	own := f.Share.Own()
	offers, err := f.offers()
	begun := f.Book.Begun(func(engine.Action) bool { return true })
	turns := make([]uint64, len(begun))
	for i, a := range begun {
		turns[i] = f.turn(a)
	}
	s := &f.Share
	s.Mu.Lock()
	defer s.Mu.Unlock()
	if s.Handed {
		return nil
	}
	for id, t := range s.Tasks {
		if !slices.ContainsFunc(leases, func(l cloud.Lease) bool { return l.ID == id }) {
			t.Cancel()
			delete(s.Tasks, id)
		}
	}
	if err != nil {
		return err
	}
	for _, l := range leases {
		if t := s.Tasks[l.ID]; t != nil {
			t.Kept = l.Result != ""
		}
		if l.Host != host || l.Result != "" || s.Tasks[l.ID] != nil {
			continue
		}
		i := slices.IndexFunc(begun, func(a engine.Action) bool {
			return factory.CarriedBy(a, l) && (l.Turn == factory.Checked || a.Worker == me)
		})
		if i < 0 {
			if l.Milliseconds > 0 {
				s.Hurry.Store(true)
			}
			continue
		}
		if l.Milliseconds <= 0 && !slices.ContainsFunc(s.Hands, func(h *factory.Hand) bool { return h.Taken && h.Lease.ID == 0 && factory.SameWork(h.Action, begun[i]) }) {
			continue
		}
		if slices.ContainsFunc(own, func(a engine.Action) bool { return factory.SameWork(a, begun[i]) }) {
			continue
		}
		if !slices.ContainsFunc(offers, func(p *factory.Pended) bool { return p.Fits(begun[i], turns[i]) }) {
			f.CarryAction(ctx, l, begun[i])
		}
	}
	return nil
}

func (f *Factory) CarryAction(ctx context.Context, l cloud.Lease, a engine.Action) {
	s := &f.Share
	ctx, cancel := context.WithCancel(ctx)
	t := &factory.Task{Lease: l, Cancel: cancel}
	s.Tasks[l.ID] = t
	s.All.Go(func() {
		defer cancel()
		h := f.Enter(a, l)
		var why string
		var unfit bool
		if h.At() == nil && h.Parcel == nil {
			why = f.AwaitsCheck(ctx)
			if why == "" {
				why = f.LostSince(ctx, a)
			}
			if unfit = why != ""; !unfit && l.Turn == factory.Attempted {
				var got bool
				if why, got = f.GetsPlace(ctx, a); !got && why == "" {
					f.LetGo(h)
					return
				}
			}
		}
		var p factory.Parcel
		if why != "" {
			p = factory.Lost("%s", why)
			p.Unfit = unfit
		} else {
			p = f.CarryOut(context.WithValue(ctx, factory.InHand{}, h), a)
		}
		if ctx.Err() == nil {
			p.Left = f.PassesOn(a)
		}
		text, err := json.Marshal(p)
		if err != nil {
			text = []byte(`{"Lost":"the result cannot be written"}`)
		}
		s.Mu.Lock()
		defer s.Mu.Unlock()
		s.LetGo(h)
		if ctx.Err() != nil || s.Handed {
			return
		}
		t.Result = string(text)
		s.Hurry.Store(true)
	})
}

func (f *Factory) LostSince(ctx context.Context, a engine.Action) (why string) {
	target, err := f.Target(a.Item)
	if err != nil {
		return err.Error()
	}
	for ctx.Err() == nil {
		c, _ := f.Config(ctx)
		checks, o := f.ChecksFor(c, a), f.Able.Offer(nil)
		needs := slices.Concat(factory.RepositoryParts(target), f.ToolsFor(ctx, c, a), checks)
		if a.Agent != "" {
			needs = append(needs, f.NeedOf(ctx, a.Item, a.Agent))
		}
		if why, _ = o.HasNot(o.MissingOf(needs)); why != "" {
			return why
		}
		if unsaid, _ := o.HasNot(checks); unsaid == "" {
			return ""
		}
		factory.Wait(ctx, factory.Every)
	}
	return ""
}

func (f *Factory) CarryOut(ctx context.Context, a engine.Action) factory.Parcel {
	h := factory.HandOf(ctx)
	if a.Prime && (h == nil || h.Parcel == nil) {
		if c := h.At(); c != nil {
			f.EndChild(c)
		}
		return factory.Lost("%s, and this machine is not the lead any more", onlyPrime)
	}
	if a.Gate == "" && h != nil && h.Parcel != nil {
		if why := f.AwaitsApplied(ctx, a, h.Parcel.Now.ID); why != "" {
			return leftHere(why)
		}
	}
	var p factory.Place
	var err error
	if a.Gate == "" && h.At() != nil {
		p, err = f.PlaceHere(ctx, a)
	} else {
		var source string
		if source, err = f.Source(); err == nil {
			err = f.HoldCommit(ctx, source)
		}
		if err == nil {
			p, err = f.Place(ctx, a.Item)
		}
	}
	if h != nil && h.Parcel != nil {
		f.Scripts.Notes(a.Event(), true)
	}
	if h != nil && h.Parcel != nil && err == nil {
		return f.BringBack(ctx, p, a, h.Parcel.Reported(), *h.Parcel.Now, h.Since)
	}
	if h.At() == nil {
		if a.Kind == engine.KindAgent && factory.Exists(f.SessionDir(a.Session)) && (h == nil || !h.Known) {
			return factory.Lost("the session of this attempt was stopped with the serve of its machine")
		}
		if a.Kind == engine.KindCold && factory.Exists(f.SessionDir(a.Session)) {
			a.Session = ""
		}
		if err == nil && !p.HasCommits() {
			err = errors.New("the files of an item with no repository stay on the lead")
		}
		if err == nil {
			err = f.HoldCommit(ctx, a.Source)
		}
		if err == nil {
			err = f.Bring(ctx, p, a)
		}
		if err == nil && work.GateAgain(a) {
			err = f.HeadBack(ctx, a, a.Revision)
		}
	}
	if err != nil {
		p := factory.Lost("%v", err)
		p.Unfit = true
		return p
	}
	var r engine.Report
	if a.Gate != "" && h.At() == nil && p.Commit(ctx, "HEAD") != a.Revision.ID {
		h.Goes(work.After)
		r = engine.Report{Verdict: engine.Cannot, Barred: true, Reason: fmt.Sprintf("the work of %s goes on from %s here, and that is judged next", a.Item, a.Revision.ID)}
	} else {
		r = f.Runners[a.Kind].Run(ctx, a)
	}
	if r = GivesBack(r); r.Lost != "" {
		return factory.Parcel{Report: engine.Report{Lacks: r.Lacks}, Lost: r.Lost, Unfit: r.Lacks != "" || f.lacksNoSecretOf(ctx, a)}
	}
	if a.Gate == "" && r.Now == nil {
		if why := f.EndsWithoutApplied(ctx, a); why != "" {
			return leftHere(why)
		}
	}
	now, err := f.After(ctx, a, r)
	if err != nil {
		return stays(err)
	}
	return f.BringBack(ctx, p, a, r, now, h.Began())
}

func (f *Factory) After(ctx context.Context, a engine.Action, r engine.Report) (engine.Revision, error) {
	if r.Now != nil {
		return *r.Now, nil
	}
	return f.Revision(ctx, a.Item)
}

func leftHere(why string) factory.Parcel { return factory.Parcel{Lost: why, Unfit: true} }

func stays(err error) factory.Parcel {
	p := factory.Lost("the result cannot be brought back: %v", err)
	p.Unfit = true
	return p
}

func (f *Factory) BringBack(ctx context.Context, p factory.Place, a engine.Action, r engine.Report, now engine.Revision, began time.Time) factory.Parcel {
	var err error
	made := factory.Parcel{Report: r, Barred: r.Barred, Now: &now}
	h, step := factory.HandOf(ctx), a.Kind != engine.KindCheck
	if now.ID != a.Revision.ID {
		h.Sends(&made, began)
	}
	long := step && h.IsLong()
	defer f.Share.DropsUnbrought(a.Event())
	for gap := factory.Again; now.ID != a.Revision.ID; {
		if err = f.Brings(ctx, p, now.ID); err == nil {
			break
		}
		tokenless := step && withoutToken(err)
		refused := step && !tokenless && RefusedPush(err)
		if refused || tokenless {
			h.WaitsLong()
			long = true
		}
		until := began.Add(factory.Stubborn)
		if long {
			until = began.Add(f.PushWaitOf(ctx, a))
		}
		left := time.Until(until)
		if left <= 0 || ctx.Err() != nil {
			p := stays(err)
			if long {
				p.Lost = f.StaysOn(a, now.ID, until, err)
			}
			if refused {
				p.Report.Lacks = "the git server refused the push: " + factory.Veil(err.Error())
			}
			return p
		}
		if long {
			f.Share.KeepsUnbrought(factory.Unbrought{Event: a.Event(), Item: a.Item, Step: a.Step, Commit: now.ID, For: factory.Veil(err.Error()), Until: until})
		}
		factory.Wait(ctx, min(gap, left))
		if long {
			gap = min(2*gap, factory.Pause)
		}
	}
	return made
}

func (f *Factory) GoesBack(ctx context.Context, p factory.Place, a engine.Action) {
	if a.Revision.ID == "" {
		return
	}
	if err := f.Returns(ctx, p, a.Revision); err != nil {
		f.Say(fmt.Sprintf("the worktree of %s is not reset to %s: %v", a.Item, a.Revision.ID, err))
	}
}

type Spread struct {
	F     *Factory
	Local engine.Runner
}

func (s Spread) Run(ctx context.Context, a engine.Action) engine.Report {
	f, who, turn := s.F, a.Worker, factory.Attempted
	if a.Kind == engine.KindCheck {
		var why string
		turn = factory.Checked
		if f.Share.InHand(a, true) {
			who = f.Me()
		} else if at, ok := f.Share.Expects(a); ok {
			who = cloud.Host{ID: at}.Worker()
		} else {
			if who, why, _ = f.Assign(ctx, a); who != "" {
				if err := f.Book.Looks(a.Item, f.Overdue(a, who), factory.Satelle); err != nil {
					f.Say(err.Error())
				}
			}
		}
		if f.Waits.Store(a.Item, factory.Obstacle{Why: why}); who == "" {
			return engine.Report{Verdict: engine.Cannot, Reason: why, Lost: why}
		}
	}
	host, away := f.Away(who)
	if !away && !f.Share.Carries(a.Event()) {
		f.Share.Runs(ctx, a)
		if f.Role.Draining() && !f.Share.InHand(a, true) {
			why := "this machine handed the lead on before the work began"
			return engine.Report{Verdict: engine.Cannot, Reason: why, Lost: why}
		}
		r := GivesBack(s.Local.Run(ctx, a))
		if r.Lost != "" {
			if ctx.Err() != nil {
				return r
			}
			cut := f.isCut(a)
			if !cut && f.lacksNoSecretOf(ctx, a) {
				f.givenBack(Refusal{a.Item, a.Step, who}, r)
			}
			if cut || r.Lacks != "" && a.Gate == "" {
				if p, err := f.Place(ctx, a.Item); err == nil {
					f.GoesBack(ctx, p, a)
				}
			}
			return r
		}
		if ctx.Err() != nil {
			return r
		}
		if name, err := f.Target(a.Item); f.Role.Started || err == nil && name == "" {
			a.Worker = who
			return f.Safe(ctx, a, r, time.Now())
		}
		if !f.Role.Many() {
			return r
		}
		if a.Second != nil || !r.Overran && !r.Unstarted {
			f.publishUnlessItEnds(ctx, a.Item)
		}
		return r
	}
	if !away {
		host = f.Role.This()
	}
	p := f.Share.Await(ctx, cloud.Lease{Event: a.Event(), Turn: turn, Host: host})
	r := p.Report
	r.Barred, r.Now, r.Lost, r.Left = p.Barred, p.Now, p.Lost, p.Left
	if r.Lost != "" {
		r.Verdict, r.Reason = engine.Cannot, r.Lost
		if p.Unfit {
			f.givenBack(Refusal{a.Item, a.Step, who}, r)
		}
		if p.Ended {
			f.GaveBack.Store(Refusal{Worker: who}, Back{time.Now().Add(factory.Silence), r.Lost})
		}
	} else if p.Now != nil {
		f.Pushes(a.Item, p.Now.ID)
		ctx, cancel := context.WithTimeout(ctx, factory.Answering)
		defer cancel()
		if at, err := f.Place(ctx, a.Item); err == nil && at.HasCommits() && at.Repository.There(ctx) == nil {
			at.Repository.Fetch(ctx, a.Item, p.Now.ID)
		}
	}
	return r
}

func (f *Factory) Safe(ctx context.Context, a engine.Action, r engine.Report, began time.Time) engine.Report {
	p, err := f.Place(ctx, a.Item)
	if err == nil && !p.HasCommits() {
		if remote, unknown := f.FilesRemote(ctx); unknown == nil && remote == "" {
			return r
		}
	}
	var now engine.Revision
	if err == nil {
		now, err = f.After(ctx, a, r)
	}
	var made factory.Parcel
	if err != nil {
		made = stays(err)
	} else {
		made = f.BringBack(ctx, p, a, r, now, began)
	}
	if ctx.Err() != nil {
		return r
	}
	if made.Lost == "" {
		if now.ID != a.Revision.ID {
			f.Pushes(a.Item, now.ID)
		}
		r.Now = &now
		return r
	}
	if name, err := f.Target(a.Item); err == nil && name != "" {
		f.Able.Forget(factory.RemoteOf(name))
	}
	r = engine.Report{Verdict: engine.Cannot, Reason: made.Lost, Lost: made.Lost, Lacks: made.Report.Lacks}
	f.givenBack(Refusal{a.Item, a.Step, a.Worker}, r)
	f.GoesBack(ctx, p, a)
	return r
}

func (f *Factory) publishUnlessItEnds(ctx context.Context, id string) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() {
		for !f.Ends.Load() && ctx.Err() == nil {
			factory.Wait(ctx, factory.LetsGo)
		}
		cancel()
	}()
	f.Publish(ctx, id)
}

type Refusal struct{ Item, Step, Worker string }

type Back struct {
	Until time.Time
	Why   string
}

func (f *Factory) MayRun(a engine.Action) bool {
	_, away := f.Away(a.Worker)
	return away || a.Worker != "" && f.Share.Carries(a.Event()) || f.Share.InHand(a, false)
}

func (f *Factory) Assign(ctx context.Context, a engine.Action) (who, why string, full []string) {
	if who, why, full = f.chooses(ctx, a); who == "" {
		if err := f.Book.LeavesToOthers(a, factory.Satelle); err != nil {
			f.Say(err.Error())
		}
		if waits := f.TurnOf(a); waits != "" && waits != why {
			f.Tried.Delete(PieceOf(a))
		}
	} else {
		f.Hiring.Gives(who)
	}
	return who, why, full
}

func (f *Factory) chooses(ctx context.Context, a engine.Action) (who, why string, full []string) {
	if err := f.Lacks(ctx); err != nil {
		return "", err.Error(), nil
	}
	check := a.Kind == engine.KindCheck
	if hosts := f.Role.Known(); check {
		if i := slices.IndexFunc(hosts, func(h cloud.Host) bool { return f.drainsOn(h, a.Item) }); i >= 0 {
			return "", fmt.Sprintf("%s still works on %s", cloud.Short(hosts[i].Worker(), hosts), a.Item), nil
		}
	}
	c, err := f.Config(ctx)
	if err == nil && f.Replaced(ctx, c) != "" {
		return "", HeldBack, nil
	}
	if w := f.Unoffered(a, f.Able.Offer(nil), true); w.Why != "" {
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
			if who, why, full := f.seat(ctx, c, a); f.TurnOf(a) != "" {
				return who, why, full
			}
		}
		if why := f.Paced(c, a); why != "" {
			full = []string{f.Me()}
			for _, h := range f.Role.Known() {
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

func (f *Factory) seat(ctx context.Context, c factory.Config, a engine.Action) (who, why string, full []string) {
	who, why, full, missing, turn := f.seatOf(ctx, c, a)
	t := factory.Tried{Of: NowOf(a)}
	if turn {
		t.Turn = why
	}
	if strings.HasPrefix(why, factory.Nobody) {
		t.Nowhere, t.Why, t.Missing = true, why, missing
	}
	f.Tried.Store(PieceOf(a), t)
	return who, why, full
}

func (f *Factory) seatOf(ctx context.Context, c factory.Config, a engine.Action) (who, why string, full, missing []string, turn bool) {
	check := a.Kind == engine.KindCheck
	if !f.Role.Many() {
		if why := f.Rests(f.InForce(c), cloud.Host{This: true}, a); why != "" {
			return "", why, nil, nil, false
		}
		if why, is, parts := Withheld(f.CheckNow()); is == Wanting {
			return "", factory.Nobody + why, nil, parts, false
		} else if why != "" {
			return "", why, nil, nil, false
		}
		if why := f.KeptAway(a, f.Here()); why != "" {
			return "", factory.Nobody + why, nil, nil, false
		}
		if why := f.bound(a.Item, f.Me()); why != "" {
			return "", why, nil, nil, false
		}
		if why := f.LacksRole(a, cloud.Host{This: true}, true); why != "" {
			return "", why, nil, nil, false
		}
		if why := f.withoutAgents(a, cloud.Host{This: true}); why != "" {
			return "", factory.Nobody + why, nil, nil, false
		}
		if why, _ := f.Able.Offer(nil).HasNot(f.wordsNeeded(a)); why != "" {
			return "", why, nil, nil, false
		}
		if why, needs := f.WithoutNeed(ctx, c, a, f.Able.Offer(nil)); why != "" {
			return "", why, nil, needs, false
		}
		if why, _ := f.Able.Offer(nil).HasNot(append(f.Able.OfTools(f.SecretsFor(c, a)), f.EquipmentFor(ctx, c, a)...)); why != "" {
			return "", why, nil, nil, false
		}
		if why := f.LeavesTo(a, cloud.Host{This: true}); why != "" {
			return "", why, nil, nil, false
		}
		if why := f.TurnAt(f.InForce(c), cloud.Host{This: true}, a); why != "" {
			return "", why, nil, nil, true
		}
		if why := f.KeptBack(cloud.Host{This: true}, a); why != "" {
			return "", why, []string{f.Me()}, nil, false
		}
		if !check {
			if why := f.PassedOver(a, f.Me()); why != "" {
				return "", why, nil, nil, false
			}
			name, why, missing := f.DoneAlone(ctx, a)
			if why != "" {
				return "", why, nil, missing, false
			}
			a.Agent = name
			why, crowded := f.Room(ctx, a)
			if crowded {
				full = []string{f.Me()}
			}
			if why != "" {
				return "", why, full, nil, false
			}
		}
		return f.Me(), "", nil, nil, false
	}
	return f.pick(ctx, c, a)
}

func PieceOf(a engine.Action) factory.Piece {
	return factory.Piece{Item: a.Item, Gate: a.Gate, Part: a.Part}
}

func NowOf(a engine.Action) factory.PieceNow {
	return factory.PieceNow{Visit: a.Visit, Attempt: a.Attempt, Kind: a.Kind, Revision: a.Revision.ID}
}

func (f *Factory) TurnOf(a engine.Action) string {
	if t, ok := f.Tried.Load(PieceOf(a)); ok && t.(factory.Tried).Of == NowOf(a) {
		return t.(factory.Tried).Turn
	}
	return ""
}

func (f *Factory) heavyAt(h cloud.Host) (gates []string) {
	who := h.Worker()
	if h.This {
		who, gates = f.Me(), f.Share.Heavy()
	} else {
		o, _ := factory.Offered(h)
		gates = o.Heavy
	}
	for _, open := range f.Held()[who] {
		for _, o := range open {
			if o.Heavy {
				gates = append(gates, query.GateAt(o))
			}
		}
	}
	slices.Sort(gates)
	return slices.Compact(gates)
}

func (f *Factory) TurnAt(r engine.Running, h cloud.Host, a engine.Action) string {
	if !a.Heavy {
		return ""
	}
	most, _, _ := r.HeavyGates(f.MachineOf(h))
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
	if back := f.KeptBack(h, a); back != "" {
		turn += ", and " + back
	}
	return turn
}

func (f *Factory) meetsNumber(c factory.Config, a engine.Action) bool {
	r := f.InForce(c)
	meets := func(h cloud.Host) bool { return f.TurnAt(r, h, a) != "" }
	if !f.Role.Many() {
		return meets(cloud.Host{This: true})
	}
	return slices.ContainsFunc(f.Role.Known(), meets)
}

func (f *Factory) typeAt(r engine.Running, h cloud.Host) string {
	is, _ := r.Type(f.MachineOf(h), f.SaidBy(h).Kind)
	return is
}

func (f *Factory) TakesNothing(r engine.Running, h cloud.Host) bool {
	return r.TakesNothing(f.MachineOf(h)) || f.IsStopped(h)
}

func (f *Factory) Rests(r engine.Running, h cloud.Host, a engine.Action) (why string) {
	f.Crew(false, func(c query.Crew) { why = c.Rests(r, h, a) })
	if why != "" && h.This && f.StaysOnPrime(a) {
		return ""
	}
	return why
}

func (f *Factory) pick(ctx context.Context, c factory.Config, a engine.Action) (who, why string, full, missing []string, turn bool) {
	check := a.Kind == engine.KindCheck
	target, err := f.Target(a.Item)
	if err != nil {
		return "", err.Error(), nil, nil, false
	}
	var whys []string
	most, busy, has := 0, f.Busy(c), f.Has(c)
	mayYet, lacks, places := false, false, false
	running, whoLevel, awaits := f.InForce(c), 0, 0
	hosts := f.Role.Known()
	first := f.KeepsSecond(ctx, hosts, running, a, target)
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
		if why := cmp.Or(f.Rests(running, h, a), f.LacksRole(a, h, h.This)); why != "" {
			whys = append(whys, cloud.Short(h.Worker(), hosts)+": "+why)
			continue
		}
		o, _ := f.OfferOf(h)
		further, own := work.PlaceFor(a, held[a.Item]) != a.Item, 0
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
		why, is := f.Unfit(ctx, h, a, target, held)
		if left := f.LeavesTo(a, h); left != "" && is != never && is != Wanting {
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
		if is == Crowded {
			full = append(full, h.Worker())
		}
		if why != "" {
			mayYet, lacks = mayYet || is == perhaps || is == Crowded || is == sending || is == atNumber, lacks || is == Wanting
			whys = append(whys, cloud.Short(h.Worker(), hosts)+": "+why)
			if is == Wanting {
				missing = append(missing, f.missingAt(ctx, h, a, target)...)
			}
			continue
		}
		rank := 2 * (o.Items - len(work.PlacesIn(held)))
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
			why = factory.Nobody + why
		}
		if places {
			full = nil
		}
		return "", why, full, missing, turn && who == "" && !places
	}
	return who, "", nil, nil, false
}

func firstAt(s *engine.Spoiled, h cloud.Host) bool {
	return query.IsAt(engine.Lacking{Worker: s.Worker, Machine: s.Machine}, h, factory.Hostname())
}

func (f *Factory) KeepsSecond(ctx context.Context, hosts []cloud.Host, running engine.Running, a engine.Action, target string) (first string) {
	s := a.Second
	if s == nil || !s.Overran {
		return ""
	}
	i := slices.IndexFunc(hosts, func(h cloud.Host) bool { return firstAt(s, h) && (h.This || h.Serves) })
	if i < 0 {
		return ""
	}
	h := hosts[i]
	barred := f.Rests(running, h, a) != "" || f.LacksRole(a, h, h.This) != "" || f.KeptBack(h, a) != ""
	if !barred {
		o, said := f.OfferOf(h)
		_, _, is := f.Suits(ctx, h, o, said, a, target)
		barred = is == never || is == Wanting
	}
	if barred && f.hasEnded(h, s) {
		return ""
	}
	return h.Worker()
}

func (f *Factory) hasEnded(h cloud.Host, s *engine.Spoiled) bool {
	if !h.This {
		o, _ := factory.Offered(h)
		return !slices.ContainsFunc(o.Does, func(d factory.Doing) bool { return d.Event == s.Event }) && !h.Seen.Before(s.At.Add(cloud.LeaseLife))
	}
	f.Mu.Lock()
	defer f.Mu.Unlock()
	for _, open := range f.Quick {
		if slices.ContainsFunc(open, func(o engine.Action) bool { return o.Event() == s.Event }) {
			return false
		}
	}
	return true
}

func (f *Factory) Suits(ctx context.Context, h cloud.Host, o factory.Offer, ok bool, a engine.Action, target string) (agent, why string, is factory.Refusing) {
	if a.Prime && !h.This {
		return "", onlyPrime, never
	}
	if why := f.KeptAway(a, h); why != "" {
		return "", why, Wanting
	}
	if why := f.Barred(h, a); why != "" {
		return "", why, Wanting
	}
	if why := f.bound(a.Item, f.WorkerAt(h)); why != "" {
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
	hosts := f.Role.Known()
	if why := h.Compared(hosts).Unread; why != "" {
		return "", why, never
	}
	switch {
	case o.Check != nil:
		if why, is, _ := Withheld(o.Check); why != "" {
			return "", why, is
		}
	case ok:
		return "", NoCheck, perhaps
	}
	if !h.This {
		if f.Applies(a) {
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
	} else if f.Role.Started && target == "" {
		if remote, err := f.FilesRemote(ctx); err == nil && remote == "" {
			return "", "the files of an item with no repository would be lost with this machine", never
		}
	}
	if why := f.withoutAgents(a, h); why != "" {
		return "", why, Wanting
	}
	if a.Agent != "" {
		name, why, is := f.doneBy(ctx, o, a)
		if why != "" {
			return "", why, is
		}
		a.Agent = name
	}
	needs := f.needsAt(ctx, h, a, target)
	if why, surely := o.HasNot(needs); surely {
		return "", why, Wanting
	} else if why != "" {
		return "", why, perhaps
	}
	return a.Agent, "", perhaps
}

func (f *Factory) Unfit(ctx context.Context, h cloud.Host, a engine.Action, target string, held map[string][]engine.Action) (why string, is factory.Refusing) {
	o, ok := f.OfferOf(h)
	if a.Agent, why, is = f.Suits(ctx, h, o, ok, a, target); why != "" {
		return why, is
	}
	if why := f.PassedOver(a, h.Worker()); why != "" {
		return "it is passed over for now: " + why, perhaps
	}
	if c, err := f.Config(ctx); err == nil {
		if why := f.TurnAt(f.InForce(c), h, a); why != "" {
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

func (f *Factory) roomAt(ctx context.Context, h cloud.Host, o factory.Offer, a engine.Action, held map[string][]engine.Action) (why string, is factory.Refusing) {
	if why := f.KeptBack(h, a); why != "" {
		return why, Crowded
	}
	if a.Kind == engine.KindCheck {
		return "", perhaps
	}
	if h.This {
		return crowdedOr(f.Room(ctx, a))
	}
	return f.FreeAt(ctx, h, o, a, held)
}

func (f *Factory) WorkerAt(h cloud.Host) string {
	if h.This {
		return f.Me()
	}
	return h.Worker()
}

func (f *Factory) FreeAt(ctx context.Context, h cloud.Host, o factory.Offer, a engine.Action, held map[string][]engine.Action) (why string, is factory.Refusing) {
	called := "it"
	if h.This {
		called = work.Here
	}
	why, full := f.Crowded(ctx, a, held, f.Held()[f.WorkerAt(h)], called, o.Items)
	needsPlace := !a.NoPlace && !f.MayClear(a)
	if full && !needsPlace {
		why, full = "", false
	}
	if o.Full != "" && !work.PlacesIn(held)[work.PlaceFor(a, held[a.Item])] && needsPlace && (why == "" || full) {
		return o.Full, Crowded
	}
	return crowdedOr(why, full)
}

func (f *Factory) needsAt(ctx context.Context, h cloud.Host, a engine.Action, target string) (needs []string) {
	if target != "" && (!h.This || f.Role.Started || f.Able.CannotReach(target)) {
		needs = append(needs, factory.RemoteOf(target))
	}
	if target != "" {
		needs = append(needs, factory.RepositoryOf(target))
	}
	if commit := f.TrialOf(a.Item); commit != "" {
		needs = append(needs, work.CommitOf(commit))
	}
	if a.Agent != "" {
		needs = append(needs, f.NeedOf(ctx, a.Item, a.Agent))
	}
	c, _ := f.Config(ctx)
	return slices.Concat(needs, f.SecretsFor(c, a), f.EquipmentFor(ctx, c, a), f.wordsNeeded(a))
}

func (f *Factory) lacksNoSecretOf(ctx context.Context, a engine.Action) bool {
	c, _ := f.Config(ctx)
	return len(f.Able.Offer(nil).MissingOf(f.SecretsFor(c, a))) == 0
}

func (f *Factory) missingAt(ctx context.Context, h cloud.Host, a engine.Action, target string) []string {
	o, _ := f.OfferOf(h)
	if _, is, parts := Withheld(o.Check); is == Wanting {
		return parts
	}
	return append(slices.DeleteFunc(o.MissingOf(f.needsAt(ctx, h, a, target)), IsWord), f.MissingCommands(ctx, o, a)...)
}

func crowdedOr(why string, full bool) (string, factory.Refusing) {
	if full {
		return why, Crowded
	}
	return why, perhaps
}

func (f *Factory) PassedOver(a engine.Action, who string) string {
	for _, of := range []Refusal{{a.Item, a.Step, who}, {Worker: who}} {
		if b, ok := f.GaveBack.Load(of); ok && time.Now().Before(b.(Back).Until) {
			return b.(Back).Why
		}
	}
	return ""
}

func (f *Factory) unsent(a engine.Action, target string) string {
	if why := f.Unshared(a.Item); why != "" {
		return why
	}
	if f.Able.Offer(nil).Lacks[factory.RepositoryOf(target)] != "" {
		return ""
	}
	for _, c := range append([]engine.Carried{{Item: a.Item, Revision: a.Revision}}, a.Carries...) {
		if c.Revision.ID != "" && !f.HasPushed(c.Item, c.Revision.ID) {
			return fmt.Sprintf("commit %.12s of %s is not at the git remote yet", c.Revision.ID, c.Item)
		}
	}
	return ""
}

func (f *Factory) onItsWay(a engine.Action) (comes bool) {
	if commit := f.TrialOf(a.Item); commit != "" {
		key := work.CommitOf(commit) + " for " + a.Item
		if _, done := f.Pushed.Load(key); !done {
			if _, failed := f.Paused.Load(key); failed {
				return false
			}
		}
	}
	comes = true
	f.Book.View(func(_ engine.Applied, state engine.State) {
		for _, c := range append([]engine.Carried{{Item: a.Item, Revision: a.Revision}}, a.Carries...) {
			id := c.Revision.ID
			if id == "" || f.HasPushed(c.Item, id) {
				continue
			}
			it := state.Items[c.Item]
			got, _ := f.Got.Load(c.Item)
			failed, _ := f.Unpushed.Load(c.Item)
			if it == nil || !slices.Contains(state.Live, c.Item) || it.Revision.ID != id || got == id || failed == id {
				comes = false
			}
		}
	})
	return comes
}
