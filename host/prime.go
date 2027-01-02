package host

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/client"
	"github.com/orbelle/satelle/v2/cloud/query"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/ledger"
	"github.com/orbelle/satelle/v2/staff"
)

const (
	OpAside   = query.OpAside
	asideFile = "ledger-aside-"
)

type role struct {
	mu      sync.Mutex
	started bool
	stands  bool
	others  bool
	absent  bool
	term    uint64
	until   time.Time
	hosts   []cloud.Host
	drains  bool
	led     time.Time
	follows time.Time
	loops   atomic.Bool
}

func (r *role) know(hosts []cloud.Host) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.hosts = hosts
}

func (r *role) expects(others bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.absent = others
}

func (r *role) known() []cloud.Host {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.hosts
}

func (r *role) many() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.started || r.absent || len(r.hosts) > 1
}

func (r *role) this() int64 {
	for _, h := range r.known() {
		if h.This {
			return h.ID
		}
	}
	return 0
}

func (r *role) heard() (at time.Time) {
	for _, h := range r.known() {
		if h.This {
			at = h.Seen
		}
	}
	return at
}

func (r *role) name(id int64) string {
	for _, h := range r.known() {
		if h.ID == id {
			return h.Name()
		}
	}
	return cloud.Host{ID: id}.Worker()
}

func (r *role) set(stands, others bool, term uint64, until time.Time) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.stands, r.others, r.term, r.until, r.drains = stands, others || r.started, term, until, false
}

func (r *role) good(term uint64, until time.Time) time.Time {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.term == term && r.until.After(until) {
		return r.until
	}
	return until
}

func (r *role) renews(term uint64, until time.Time) (leads bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.term != term || r.drains || !before(r.until) {
		return false
	}
	if until.After(r.until) {
		r.until = until
	}
	return !r.stands
}

func (r *role) drain(term uint64, anew bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if anew || !r.drains {
		r.led = time.Now()
	}
	r.stands, r.others, r.term, r.until, r.drains = true, true, term, time.Time{}, true
}

func (r *role) draining() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.drains
}

func (r *role) followed(at time.Time) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.follows = at
}

func (r *role) current() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return before(r.follows.Add(silence))
}

func (r *role) leaves() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.drains && time.Since(r.led) < silence
}

func (r *role) may() (term uint64, may bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.term, !r.stands && (!r.others || before(r.until))
}

func before(until time.Time) bool {
	now := time.Now()
	return now.Before(until) && now.Round(0).Before(until.Round(0))
}

type shift struct {
	f        *Factory
	ctx      context.Context
	loop     engine.Loop
	tell     func(string)
	next     time.Time
	soon     time.Time
	stop     context.CancelFunc
	done     chan error
	out      bool
	followed bool
	*change
	answers []cloud.Answer
}

func (s *shift) run(ctx context.Context) error {
	for {
		if s.f.role.started {
			if err := (pulse{Out: s.out}).keep(s.f.runtime(pulseFile)); err != nil {
				s.tell("that this serve still turns cannot be written: " + err.Error())
			}
		}
		if s.f.share.over() && ctx.Err() == nil {
			s.halt()
			return s.goesOn()
		}
		if err := s.step(ctx); err != nil {
			return err
		}
		if s.f.share.hurry.Swap(false) || s.due() {
			s.turn(ctx)
		}
		select {
		case <-ctx.Done():
			if s.halt() {
				return s.f.lapse()
			}
			return nil
		case err := <-s.done:
			s.done = nil
			if ctx.Err() != nil {
				return s.f.lapse()
			}
			if err != nil {
				return err
			}
			if s.f.role.draining() {
				s.next, s.soon = time.Time{}, time.Time{}
				continue
			}
			if s.f.share.over() || s.canTake() {
				continue
			}
			if s.Change != nil && !s.f.lent.together(true) {
				wait(ctx, every)
				continue
			}
			if s.Change != nil && s.replaced(ctx) {
				return s.goesOn()
			}
			if ctx.Err() == nil {
				s.takeBack()
				s.begin(ctx)
			}
		case <-s.f.hearing.woken:
		case <-time.After(every):
		}
	}
}

func (s *shift) due() bool {
	at := s.next
	if s.soon.Before(at) && !s.f.hearing.listens() && s.f.share.busy() {
		at = s.soon
	}
	return !time.Now().Before(at)
}

func (s *shift) begin(ctx context.Context) {
	if s.done != nil {
		return
	}
	if me := s.f.me(); s.loop.Worker != me {
		if err := s.f.lapse(); err != nil {
			s.tell(err.Error())
			return
		}
		s.loop.Worker = me
	}
	s.followed = false
	ctx, s.stop = context.WithCancel(ctx)
	done := make(chan error, 1)
	s.done = done
	s.f.role.loops.Store(true)
	go func() {
		err := s.loop.Run(ctx)
		s.f.role.loops.Store(false)
		done <- err
	}()
}

func (s *shift) halt() bool {
	if s.done == nil {
		return false
	}
	s.stop()
	<-s.done
	s.done = nil
	return true
}

func (s *shift) turn(ctx context.Context) {
	if err := s.take(ctx); err != nil && ctx.Err() == nil {
		s.tell(err.Error())
	}
}

func Says() cloud.Beat {
	b := cloud.Knowing()
	b.Acts, b.Duties, b.Attachments, b.Commands = true, true, true, true
	return b
}

func Rests(left time.Duration, busy bool) time.Duration {
	if busy {
		return brisk
	}
	return min(left/4, again)
}

func (s *shift) take(ctx context.Context) error {
	f := s.f
	j, err := f.joined()
	if j == nil {
		f.hearing.goes(client.SignIn{}, "")
	}
	if j == nil && f.role.started {
		return cmp.Or(err, errors.New("this machine has not joined its factory"))
	}
	if j == nil {
		s.begin(ctx)
		if err != nil {
			return err
		}
		machine, _ := os.Hostname()
		return errors.Join(f.noteAgents(ctx, []cloud.Host{{Machine: machine, This: true}}, false), f.noteLimits(ctx, []cloud.Host{{Machine: machine, This: true}}, time.Now()), f.noteTroubles(ctx, []cloud.Host{{Machine: machine, This: true}}), f.noteGivens([]cloud.Host{{Machine: machine, This: true}}), f.takeSettings(ctx), f.notePace(ctx), f.carryExceptions())
	}
	s.next = time.Now().Add(again)
	s.soon = s.next
	if err := f.wholeBeside(j); err != nil {
		return err
	}
	lacks := f.lacks(ctx)
	drains := s.done != nil && f.role.draining()
	b := Says()
	b.Leaves = lacks != nil && s.done == nil || drains && f.role.leaves() || f.standsBack(j, j.Hosts)
	b.Commands = f.Carry != nil
	if s.done != nil && !drains {
		if b.Term, _ = f.role.may(); b.Term != 0 {
			if err := f.endLeases(); err != nil {
				return err
			}
		}
	}
	if b.Term != 0 {
		b.Answers, s.answers = s.answers, nil
	}
	f.share.beat(&b)
	if err := f.dropCuts(j); err != nil {
		s.tell("why work ended here is still offered: " + err.Error())
	}
	at, asked, n, err := f.beat(ctx, j, b)
	if ctx.Err() == nil {
		f.able.heard(err)
		if fault := f.noteLacks(); fault != nil {
			s.tell("what this machine lacks cannot be written: " + fault.Error())
		}
	}
	out := client.Status(err) == http.StatusNotFound
	if out || client.Status(err) == http.StatusUnauthorized {
		f.hearing.goes(client.SignIn{}, "")
	}
	if err != nil && (out || at.Work && client.Status(err) == http.StatusUnauthorized) {
		s.out = !out
		term, _ := f.role.may()
		f.tenure.ends()
		f.role.set(true, true, term, time.Time{})
		s.halt()
		return errors.Join(err, f.take(s.ctx, nil), f.amend(j, func(now *joined) {
			now.Until, now.Removed = time.Time{}, client.Removed(err)
			for i := range now.Hosts {
				if now.Hosts[i].This {
					now.Hosts[i].Does, now.Hosts[i].Manages = staff.Nothing, false
				}
			}
			f.role.know(now.Hosts)
		}))
	}
	if err != nil {
		if f.alone(j) {
			term, _ := f.role.may()
			f.role.set(false, false, term, time.Time{})
			if lacks == nil {
				s.begin(ctx)
				err = errors.Join(err, f.noteAgents(ctx, j.Hosts, false), f.noteLimits(ctx, j.Hosts, time.Now()), f.noteTroubles(ctx, j.Hosts), f.noteGivens(j.Hosts), f.takeSettings(ctx), f.notePace(ctx), f.carryExceptions())
			}
		}
		return fmt.Errorf("the hub does not say which machine is prime: %w", err)
	}
	s.out = false
	left := time.Duration(n.Milliseconds) * time.Millisecond
	s.next, s.soon = asked.Add(Rests(left, false)), asked.Add(Rests(left, true))
	if now, err := client.SignedIn(j.Server); err == nil {
		f.hearing.goes(now, j.Name)
	}
	f.role.know(n.Hosts)
	f.still.hears(n.Hosts)
	f.role.expects(n.Others)
	everyone := slices.Concat(n.Hosts, n.Left)
	if lacks == nil {
		if err := f.yieldsRole(ctx, n); err != nil {
			s.tell(err.Error())
		}
	}
	if err := f.hearOthers(everyone); err != nil {
		s.tell("when a session was last heard cannot be written: " + err.Error())
	}
	var unheard []Unheard
	if n.Prime && !n.Yield && b.Term == n.Term {
		var kept []cloud.Lease
		kept, unheard = f.unheard(everyone, n.Leases)
		who := func(id int64) string {
			is := func(h cloud.Host) bool { return h.ID == id }
			switch {
			case slices.ContainsFunc(n.Hosts, is):
				return cloud.Shorts(n.Hosts)[id]
			case slices.ContainsFunc(everyone, is):
				return cloud.NameOf(everyone, id)
			}
			return cloud.NameOf(j.Hosts, id)
		}
		f.share.told(b, n.Leases, append(f.awaited(), kept...), who, f.barring(everyone, who))
	}
	f.share.keeps(unheard)
	until := asked.Add(left)
	others := len(n.Hosts) > 1 || n.Others
	term, _ := f.role.may()
	leads := n.Yield || n.Prime && s.done != nil && term == n.Term
	prime, named := cloud.PrimeOf(n.Hosts)
	me := thisOf(n.Hosts)
	stays := me.OfManager() && me.TakesAny()
	if !n.Prime || n.Yield {
		f.tenure.ends()
	}
	drains = s.done != nil && !n.Prime && stays && (named || f.role.draining())
	follows := !drains || named && f.share.within(j.Sent)
	switch {
	case drains && named:
		f.role.drain(n.Term, !follows)
	case n.Prime && !n.Yield:
		f.role.set(!leads, others, n.Term, f.role.good(n.Term, until))
		f.tenure.begins(j, n.Term)
	case !drains:
		f.role.set(!leads, others, n.Term, until)
	}
	if err := f.amend(j, func(now *joined) {
		now.Removed, now.Term = false, n.Term
		if now.Hosts, now.Others = n.Hosts, n.Others; !n.Prime || n.Yield {
			now.Until = time.Time{}
		}
		if named && !n.Prime {
			now.Unled = time.Time{}
		}
	}); err != nil {
		return err
	}
	switch {
	case n.Yield:
		s.tell(fmt.Sprintf("this machine was prime under number %d, and it hands over to a machine that comes first", n.Term))
		defer f.handsOver(s.tell).Close()
		if !stays && s.halt() {
			if err := f.lapse(); err != nil {
				return err
			}
		}
		if s.done != nil {
			f.role.drain(n.Term, true)
			if err := f.sendAs(ctx, n.Term); err != nil {
				f.role.set(false, others, n.Term, until)
				return err
			}
		} else {
			if err := f.send(ctx); err != nil {
				return err
			}
			f.role.set(true, true, n.Term, time.Time{})
		}
		if f.share.over() {
			return nil
		}
		_, _, _, err := f.beat(ctx, j, f.leaving())
		return err
	case n.Prime:
		if s.followed {
			s.halt()
		}
		limited, cancel := context.WithTimeout(ctx, bringing)
		var err error
		if f.stock.Load() != nil {
			err = f.readsWhole(limited, at, j)
		}
		if err == nil {
			err = f.follow(limited, at, j, n.Head, true, s.halt)
		}
		cancel()
		behind := err == nil && s.done == nil && (f.lacks(ctx) != nil || f.standsBack(j, n.Hosts))
		if err == nil && !behind {
			err = f.amend(j, func(now *joined) { now.Until = f.role.good(n.Term, until) })
		}
		if err == nil && !behind {
			err = f.leadsAgain(j)
		}
		if err != nil || behind {
			s.halt()
			f.tenure.ends()
			f.role.set(true, others, n.Term, time.Time{})
			if f.share.over() {
				return err
			}
			_, _, _, left := f.beat(ctx, j, f.leaving())
			return errors.Join(err, left)
		}
		noted := errors.Join(f.record(n.Hosts), f.settleAsides(), f.recount(ctx))
		f.role.set(false, others, n.Term, f.role.good(n.Term, until))
		if s.done == nil {
			noted = errors.Join(noted, f.endsCut())
		}
		s.tell(fmt.Sprintf("this machine is prime under number %d", n.Term))
		taken := f.take(s.ctx, n.Leases)
		s.begin(ctx)
		kept := f.carryOutKept()
		var fault error
		if s.answers, fault = f.orders(ctx, everyone, n.Orders); b.Term == n.Term {
			carried, faults := f.carryCommands(ctx, everyone, n.Head, n.Commands)
			s.answers, fault = append(s.answers, carried...), errors.Join(fault, faults)
		}
		if len(s.answers) != 0 {
			f.share.hurry.Store(true)
		}
		return errors.Join(noted, taken, kept, fault, f.obey(ctx, n.Acts), f.noteRefusals(n.Hosts), f.noteGivens(n.Hosts), f.exceptionsOf(n.Hosts, n.Head), f.noteAgents(ctx, n.Hosts, true), f.noteLimits(ctx, n.Hosts, time.Now()), f.noteTroubles(ctx, n.Hosts), f.takeSettings(ctx), f.notePace(ctx))
	}
	who := "no machine is prime now"
	if named {
		who = fmt.Sprintf("%s is prime under number %d", cloud.NameOf(n.Hosts, prime.ID), n.Term)
	}
	halt := s.halt
	if drains {
		s.tell(who + ", and what runs here goes on to its end")
		halt = func() bool {
			s.followed = true
			return false
		}
	} else {
		s.halt()
		s.tell(who + ", and this machine stands by for work")
	}
	if !follows {
		return nil
	}
	if err = f.keepsUp(ctx, at, j, n, halt); err == nil {
		f.role.followed(asked)
		err = f.recount(ctx)
	}
	err = errors.Join(err, f.take(s.ctx, n.Leases))
	if lacks == nil && !f.share.over() && f.lacks(ctx) != nil {
		_, _, _, left := f.beat(ctx, j, f.leaving())
		return errors.Join(err, left)
	}
	return err
}

func (f *Factory) standsBack(j *joined, hosts []cloud.Host) bool {
	making, failed := f.start.now()
	return making && !before(j.Until) && thisOf(hosts).Leads() &&
		slices.ContainsFunc(hosts, func(h cloud.Host) bool { return !h.This && h.Leads() && (!failed || h.Serves && !h.Making()) })
}

func (f *Factory) leaving() cloud.Beat {
	b := cloud.Beat{Leaves: true}
	f.share.beat(&b)
	return b
}

func (f *Factory) leadsAgain(j *joined) error {
	if _, err := f.pended(); err != nil || j.Unled.IsZero() {
		return err
	}
	if from := j.Unled.Add(silence); time.Now().After(from) {
		if err := f.Book.Away(from, satelle); err != nil {
			return err
		}
	}
	return f.amend(j, func(now *joined) { now.Unled = time.Time{} })
}

func (f *Factory) beat(whole context.Context, j *joined, b cloud.Beat) (s client.SignIn, asked time.Time, n cloud.Naming, err error) {
	if b.Leaves {
		f.tenure.ends()
	}
	asked = time.Now()
	if s, err = client.SignedIn(j.Server); err != nil {
		return s, asked, n, err
	}
	made, done := context.WithTimeout(whole, bringing)
	defer done()
	if b.Aside, b.Offer, err = f.offering(made); err != nil {
		return s, asked, n, err
	}
	if !j.Away.IsZero() {
		c, _ := f.Config(made)
		grace := c.Machine.grace().Milliseconds()
		b.Grace = &grace
	}
	b.Version = f.Version
	b.Agents, _ = f.agentsNow(made)
	f.tenure.says(b)
	asked = time.Now()
	ctx, cancel := context.WithTimeout(whole, answering)
	defer cancel()
	n, err = s.Beat(ctx, j.Name, b)
	if errors.Is(whole.Err(), context.Canceled) {
		return s, asked, n, err
	}
	err = answered(whole, err)
	f.still.calls(asked, !unanswered(err))
	return s, asked, n, errors.Join(err, f.heardOf(j, asked, err))
}

func (f *Factory) heardOf(j *joined, asked time.Time, err error) error {
	if unanswered(err) != j.Away.IsZero() {
		return nil
	}
	if !unanswered(err) {
		asked = time.Time{}
	}
	j.Away = asked
	return f.amend(j, func(now *joined) {
		if now.Away = asked; !asked.IsZero() && now.Unled.IsZero() && !f.alone(now) {
			now.Unled = asked
		}
	})
}

func (f *Factory) leave(tell func(string)) {
	j, err := f.joined()
	if j == nil || err != nil {
		return
	}
	defer f.handsOver(tell).Close()
	ctx, cancel := context.WithTimeout(context.Background(), answering)
	defer cancel()
	if err = f.amend(j, func(now *joined) { now.Until = time.Time{} }); err == nil {
		err = f.send(ctx)
	}
	if err == nil {
		f.stops.Store(true)
		defer f.stops.Store(false)
		_, _, _, err = f.beat(ctx, j, f.leaving())
	}
	if err != nil {
		tell("the hub is not told that this machine leaves: " + err.Error())
	}
}

func (f *Factory) follow(ctx context.Context, s client.SignIn, j *joined, head cloud.Head, prime bool, halt func() bool) error {
	f.syncing.Lock()
	defer f.syncing.Unlock()
	last, err := f.store.last()
	if err != nil {
		return err
	}
	if last >= head.Sequence && (prime || last == head.Sequence) {
		if _, err := f.store.after(head); err == nil {
			if err := f.Book.Follow(); err != nil || j.Sent >= head.Sequence {
				return err
			}
			return f.sent(j, head.Sequence)
		}
	}
	halt()
	mine, theirs, same, err := f.branched(ctx, s, j, last, head)
	if err != nil {
		return err
	}
	common, _ := ledger.Head(mine[:same])
	theirs = theirs[same:]
	if extra := mine[same:]; len(extra) != 0 {
		if err := f.setAside(extra); err != nil {
			return err
		}
		err = f.Book.Replace(func() error {
			if err := f.store.TakeOver(extra[len(extra)-1].Sequence, common, theirs); err != nil {
				return err
			}
			f.told = told{}
			f.saidAt.Store(nil)
			f.pending.forget()
			f.restarts.Add(1)
			return nil
		})
		f.looksAtStart()
	} else {
		err = errors.Join(f.store.Append(theirs), f.Book.Follow())
	}
	if err != nil {
		return err
	}
	if len(theirs) != 0 {
		common, _ = ledger.Head(theirs)
	}
	return f.sent(j, common)
}

func (f *Factory) branched(ctx context.Context, s client.SignIn, j *joined, last uint64, head cloud.Head) (mine, theirs []ledger.Event, same int, err error) {
	from := max(min(j.Sent, last, head.Sequence), 1) - 1
	if mine, err = f.store.Read(from); err != nil {
		return nil, nil, 0, err
	}
	if len(mine) == 0 {
		return nil, nil, 0, errors.New("this machine has joined and its ledger is gone")
	}
	if theirs, err = Fetched(ctx, s, j.Name, from, mine[0].Prev); err != nil {
		return nil, nil, 0, err
	}
	for same < min(len(mine), len(theirs)) && mine[same].Hash == theirs[same].Hash {
		same++
	}
	if same == 0 {
		return nil, nil, 0, fmt.Errorf("the hub holds another ledger as %s, and this one is left as it is", j.Name)
	}
	return mine, theirs, same, nil
}

func (f *Factory) setAside(events []ledger.Event) error {
	var text bytes.Buffer
	for _, e := range events {
		line, err := json.Marshal(e)
		if err != nil {
			return err
		}
		text.Write(append(line, '\n'))
	}
	last := events[len(events)-1]
	name := fmt.Sprintf("%s%d-%d-%.12s.jsonl", asideFile, events[0].Sequence, last.Sequence, strings.TrimPrefix(last.Hash, "sha256:"))
	part, err := os.OpenFile(f.runtime("aside.part"), os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	_, err = part.Write(text.Bytes())
	if err := errors.Join(err, part.Sync(), part.Close()); err != nil {
		return err
	}
	return os.Rename(part.Name(), f.runtime(name))
}

func (f *Factory) recorded(file string) (bool, error) {
	_, err := f.pended()
	f.pending.mu.Lock()
	defer f.pending.mu.Unlock()
	return f.pending.sides.Files[file], err
}

func (f *Factory) record(hosts []cloud.Host) error {
	for _, h := range hosts {
		for _, a := range h.Aside {
			known, err := f.recorded(a.File)
			if err != nil {
				return err
			}
			if known {
				continue
			}
			var results []outcome
			if h.OfManager() {
				results = resultsOf(h, a.File)
			}
			why := fmt.Sprintf("%d events of %s never reached the hub before another machine was prime, and they are kept there in %s", a.Events, cloud.Short(h.Worker(), hosts), a.File)
			if err := f.Book.Note(OpAside, "", setAside{Host: cloud.NameOf(hosts, h.ID), File: a.File, Events: a.Events, Reason: why, Results: results}, satelle); err != nil {
				return err
			}
		}
	}
	return nil
}

func (f *Factory) askHosts(whole context.Context, server, name string) ([]cloud.Host, error) {
	s, err := f.signedIn(whole, server)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(whole, answering)
	defer cancel()
	hosts, err := s.Hosts(ctx, name)
	return hosts, answered(whole, err)
}

type Elsewhere struct{ Act, Prime string }

func (e Elsewhere) Error() string {
	return fmt.Sprintf("%s is refused here: %s is prime for this factory, so run it there", e.Act, e.Prime)
}

func (f *Factory) MayChange(ctx context.Context, act string) error {
	err := f.mayChange(ctx, act)
	if f.pull != nil && (err == nil || errors.As(err, new(Away))) {
		return f.Whole(act)
	}
	return err
}

func (f *Factory) mayChange(ctx context.Context, act string) error {
	j, err := f.joined()
	if j == nil || err != nil {
		return err
	}
	keeps := !f.alone(j) && (act == ExceptionBegin || act == ExceptionEnd || (act == "story new" || act == "request" || act == "story revise") && j.led())
	if keeps && !j.Away.IsZero() && f.Serving() {
		return Away{j.Away}
	}
	if before(j.Until) {
		return nil
	}
	asked := time.Now()
	hosts, err := f.askHosts(ctx, j.Server, j.Name)
	prime := slices.IndexFunc(hosts, func(h cloud.Host) bool { return h.Prime })
	switch {
	case client.Removed(err):
		return fmt.Errorf("%s is refused here: %w", act, err)
	case keeps && unanswered(err):
		if !j.Away.IsZero() {
			asked = j.Away
		}
		return Away{asked}
	case err != nil && !j.others() && j.leads():
		return nil
	case err == nil && !thisOf(hosts).Leads() && prime < 0:
		return notLeading{fmt.Errorf("%s is refused here: only the prime changes the factory, no machine is prime now, and this one cannot be: it does %s; nothing was changed", act, thisOf(hosts).DoesNow())}
	case err != nil:
		who := "no machine was"
		if i := slices.IndexFunc(j.Hosts, func(h cloud.Host) bool { return h.Prime }); i >= 0 {
			who = cloud.NameOf(j.Hosts, j.Hosts[i].ID) + " was"
		}
		return notLeading{fmt.Errorf("%s is refused here: only the prime changes the factory, %s prime when the hub last answered, and nothing was changed: %w", act, who, err)}
	case prime >= 0 && !hosts[prime].This:
		return notLeading{Elsewhere{act, cloud.NameOf(hosts, hosts[prime].ID)}}
	case prime >= 0 && j.others():
		return notLeading{fmt.Errorf("%s is refused here: this machine is prime and its serve has not taken the factory over yet, so run it again when satelle status says that serve runs", act)}
	case prime < 0 && slices.ContainsFunc(hosts, func(h cloud.Host) bool { return !h.This }):
		return notLeading{fmt.Errorf("%s is refused here: only the prime changes the factory, no machine is prime now, and nothing was changed: run satelle serve", act)}
	}
	return nil
}

func (f *Factory) HandBack(ctx context.Context) error {
	j, err := f.joined()
	if err != nil {
		return err
	}
	if j == nil {
		return errors.New("this factory has not joined a server, so there is no role to hand back")
	}
	s, err := f.signedIn(ctx, j.Server)
	if err != nil {
		return err
	}
	hosts, err := s.HandBack(ctx, j.Name)
	if err != nil {
		return err
	}
	return f.amend(j, func(now *joined) { now.Hosts = hosts })
}
