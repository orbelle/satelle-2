package lead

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
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/client"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/share"
	"github.com/orbelle/satelle/v2/host/work"
	"github.com/orbelle/satelle/v2/ledger"
	"github.com/orbelle/satelle/v2/staff"
)

type Shift struct {
	F        *Factory
	Ctx      context.Context
	Loop     engine.Loop
	Tell     func(string)
	next     time.Time
	soon     time.Time
	stop     context.CancelFunc
	Done     chan error
	out      bool
	followed bool
	*Exchange
	answers []cloud.Answer
}

func (s *Shift) Run(ctx context.Context) error {
	for {
		if s.F.Role.Started {
			if err := (factory.Pulse{Out: s.out}).Keep(s.F.Runtime(factory.PulseFile)); err != nil {
				s.Tell("that this serve still turns cannot be written: " + err.Error())
			}
		}
		if s.F.Share.Over() && ctx.Err() == nil {
			s.Halt()
			return s.goesOn()
		}
		if err := s.Step(ctx); err != nil {
			return err
		}
		if s.F.Share.Hurry.Swap(false) || s.due() {
			s.Turn(ctx)
		}
		select {
		case <-ctx.Done():
			if s.Halt() {
				return s.F.lapse()
			}
			return nil
		case err := <-s.Done:
			s.Done = nil
			if ctx.Err() != nil {
				return s.F.lapse()
			}
			if err != nil {
				return err
			}
			if s.F.Role.Draining() {
				s.next, s.soon = time.Time{}, time.Time{}
				continue
			}
			if s.F.Share.Over() || s.canTake() {
				continue
			}
			if s.Change != nil && !s.F.Lent.Together(true) {
				factory.Wait(ctx, factory.Every)
				continue
			}
			if s.Change != nil && s.replaced(ctx) {
				return s.goesOn()
			}
			if ctx.Err() == nil {
				s.takeBack()
				s.begin(ctx)
			}
		case <-s.F.Hearing.Woken:
		case <-time.After(factory.Every):
		}
	}
}

func (s *Shift) due() bool {
	at := s.next
	if s.soon.Before(at) && !s.F.Hearing.Listens() && s.F.Share.Busy() {
		at = s.soon
	}
	return !time.Now().Before(at)
}

func (s *Shift) begin(ctx context.Context) {
	if s.Done != nil {
		return
	}
	if me := s.F.Me(); s.Loop.Worker != me {
		if err := s.F.lapse(); err != nil {
			s.Tell(err.Error())
			return
		}
		s.Loop.Worker = me
	}
	s.followed = false
	ctx, s.stop = context.WithCancel(ctx)
	done := make(chan error, 1)
	s.Done = done
	s.F.Role.Loops.Store(true)
	go func() {
		err := s.Loop.Run(ctx)
		s.F.Role.Loops.Store(false)
		done <- err
	}()
}

func (s *Shift) Halt() bool {
	if s.Done == nil {
		return false
	}
	s.stop()
	<-s.Done
	s.Done = nil
	return true
}

func (s *Shift) Turn(ctx context.Context) {
	if err := s.take(ctx); err != nil && ctx.Err() == nil {
		s.Tell(err.Error())
	}
}

func Rests(left time.Duration, busy bool) time.Duration {
	if busy {
		return share.Brisk
	}
	return min(left/4, factory.Again)
}

func (s *Shift) take(ctx context.Context) error {
	f := s.F
	j, err := f.Membership()
	if j == nil {
		f.Hearing.Goes(client.SignIn{}, "")
	}
	if j == nil && f.Role.Started {
		return cmp.Or(err, errors.New("this machine has not joined its factory"))
	}
	if j == nil {
		s.begin(ctx)
		if err != nil {
			return err
		}
		machine, _ := os.Hostname()
		return errors.Join(f.NoteAgents(ctx, []cloud.Host{{Machine: machine, This: true}}, false), f.NoteLimits(ctx, []cloud.Host{{Machine: machine, This: true}}, time.Now()), f.NoteTroubles(ctx, []cloud.Host{{Machine: machine, This: true}}), f.NoteGivens([]cloud.Host{{Machine: machine, This: true}}), f.TakeSettings(ctx), f.NotePace(ctx), f.CarryExceptions())
	}
	s.next = time.Now().Add(factory.Again)
	s.soon = s.next
	lacks := f.Lacks(ctx)
	drains := s.Done != nil && f.Role.Draining()
	b := factory.Says()
	b.Leaves = lacks != nil && s.Done == nil || drains && f.Role.Leaves() || f.standsBack(j, j.Hosts)
	b.Commands = f.Carry != nil
	if s.Done != nil && !drains {
		if b.Term, _ = f.Role.May(); b.Term != 0 {
			if err := f.EndLeases(); err != nil {
				return err
			}
		}
	}
	if b.Term != 0 {
		b.Answers, s.answers = s.answers, nil
	}
	f.Share.Beat(&b)
	if err := f.dropCuts(j); err != nil {
		s.Tell("why work ended here is still offered: " + err.Error())
	}
	at, asked, n, err := f.beat(ctx, j, b)
	if ctx.Err() == nil {
		f.Able.Heard(err)
		if fault := f.NoteLacks(); fault != nil {
			s.Tell("what this machine lacks cannot be written: " + fault.Error())
		}
	}
	out := client.Status(err) == http.StatusNotFound
	if out || client.Status(err) == http.StatusUnauthorized {
		f.Hearing.Goes(client.SignIn{}, "")
	}
	if err != nil && (out || at.Work && client.Status(err) == http.StatusUnauthorized) {
		s.out = !out
		term, _ := f.Role.May()
		f.Tenure.ends()
		f.Role.Set(true, true, term, time.Time{})
		s.Halt()
		return errors.Join(err, f.TakeLeases(s.Ctx, nil), f.Amend(j, func(now *factory.Membership) {
			now.Until, now.Removed = time.Time{}, client.Removed(err)
			for i := range now.Hosts {
				if now.Hosts[i].This {
					now.Hosts[i].Does, now.Hosts[i].Manages = staff.Nothing, false
				}
			}
			f.Role.Know(now.Hosts)
		}))
	}
	if err != nil {
		if f.Alone(j) {
			term, _ := f.Role.May()
			f.Role.Set(false, false, term, time.Time{})
			if lacks == nil {
				s.begin(ctx)
				err = errors.Join(err, f.NoteAgents(ctx, j.Hosts, false), f.NoteLimits(ctx, j.Hosts, time.Now()), f.NoteTroubles(ctx, j.Hosts), f.NoteGivens(j.Hosts), f.TakeSettings(ctx), f.NotePace(ctx), f.CarryExceptions())
			}
		}
		return fmt.Errorf("the hub does not say which machine is prime: %w", err)
	}
	s.out = false
	left := time.Duration(n.Milliseconds) * time.Millisecond
	s.next, s.soon = asked.Add(Rests(left, false)), asked.Add(Rests(left, true))
	if now, err := client.SignedIn(j.Server); err == nil {
		f.Hearing.Goes(now, j.Name)
	}
	f.Role.Know(n.Hosts)
	f.Still.Hears(n.Hosts)
	f.Role.Expects(n.Others)
	everyone := slices.Concat(n.Hosts, n.Left)
	if lacks == nil {
		if err := f.YieldsRole(ctx, n); err != nil {
			s.Tell(err.Error())
		}
	}
	if err := f.hearOthers(everyone); err != nil {
		s.Tell("when a session was last heard cannot be written: " + err.Error())
	}
	var unheard []factory.Unheard
	if n.Prime && !n.Yield && b.Term == n.Term {
		var kept []cloud.Lease
		kept, unheard = f.Unheard(everyone, n.Leases)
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
		f.Share.Told(b, n.Leases, append(f.Awaited(), kept...), who, f.barring(everyone, who))
	}
	f.Share.Keeps(unheard)
	until := asked.Add(left)
	others := len(n.Hosts) > 1 || n.Others
	term, _ := f.Role.May()
	leads := n.Yield || n.Prime && s.Done != nil && term == n.Term
	prime, named := cloud.PrimeOf(n.Hosts)
	me := factory.ThisOf(n.Hosts)
	stays := me.OfManager() && me.TakesAny()
	if !n.Prime || n.Yield {
		f.Tenure.ends()
	}
	drains = s.Done != nil && !n.Prime && stays && (named || f.Role.Draining())
	follows := !drains || named && f.Share.Within(j.Sent)
	switch {
	case drains && named:
		f.Role.Drain(n.Term, !follows)
	case n.Prime && !n.Yield:
		f.Role.Set(!leads, others, n.Term, f.Role.Good(n.Term, until))
		f.Tenure.begins(j, n.Term)
	case !drains:
		f.Role.Set(!leads, others, n.Term, until)
	}
	if err := f.Amend(j, func(now *factory.Membership) {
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
		s.Tell(fmt.Sprintf("this machine was prime under number %d, and it hands over to a machine that comes first", n.Term))
		defer f.handsOver(s.Tell).Close()
		if !stays && s.Halt() {
			if err := f.lapse(); err != nil {
				return err
			}
		}
		if s.Done != nil {
			f.Role.Drain(n.Term, true)
			if err := f.SendAs(ctx, n.Term); err != nil {
				f.Role.Set(false, others, n.Term, until)
				return err
			}
		} else {
			if err := f.Send(ctx); err != nil {
				return err
			}
			f.Role.Set(true, true, n.Term, time.Time{})
		}
		if f.Share.Over() {
			return nil
		}
		_, _, _, err := f.beat(ctx, j, f.leaving())
		return err
	case n.Prime:
		if s.followed {
			s.Halt()
		}
		limited, cancel := context.WithTimeout(ctx, factory.Bringing)
		err := f.Follow(limited, at, j, n.Head, true, s.Halt)
		cancel()
		behind := err == nil && s.Done == nil && (f.Lacks(ctx) != nil || f.standsBack(j, n.Hosts))
		if err == nil && !behind {
			err = f.Amend(j, func(now *factory.Membership) { now.Until = f.Role.Good(n.Term, until) })
		}
		if err == nil && !behind {
			err = f.leadsAgain(j)
		}
		if err != nil || behind {
			s.Halt()
			f.Tenure.ends()
			f.Role.Set(true, others, n.Term, time.Time{})
			if f.Share.Over() {
				return err
			}
			_, _, _, left := f.beat(ctx, j, f.leaving())
			return errors.Join(err, left)
		}
		noted := errors.Join(f.record(n.Hosts), f.SettleAsides(), f.Recount(ctx))
		f.Role.Set(false, others, n.Term, f.Role.Good(n.Term, until))
		if s.Done == nil {
			noted = errors.Join(noted, f.endsCut())
		}
		s.Tell(fmt.Sprintf("this machine is prime under number %d", n.Term))
		taken := f.TakeLeases(s.Ctx, n.Leases)
		s.begin(ctx)
		kept := f.CarryOutKept()
		var fault error
		if s.answers, fault = f.Orders(ctx, everyone, n.Orders); b.Term == n.Term {
			carried, faults := f.carryCommands(ctx, everyone, n.Head, n.Commands)
			s.answers, fault = append(s.answers, carried...), errors.Join(fault, faults)
		}
		if len(s.answers) != 0 {
			f.Share.Hurry.Store(true)
		}
		return errors.Join(noted, taken, kept, fault, f.Obey(ctx, n.Acts), f.NoteRefusals(n.Hosts), f.NoteGivens(n.Hosts), f.ExceptionsOf(n.Hosts, n.Head), f.NoteAgents(ctx, n.Hosts, true), f.NoteLimits(ctx, n.Hosts, time.Now()), f.NoteTroubles(ctx, n.Hosts), f.TakeSettings(ctx), f.NotePace(ctx))
	}
	who := "no machine is prime now"
	if named {
		who = fmt.Sprintf("%s is prime under number %d", cloud.NameOf(n.Hosts, prime.ID), n.Term)
	}
	halt := s.Halt
	if drains {
		s.Tell(who + ", and what runs here goes on to its end")
		halt = func() bool {
			s.followed = true
			return false
		}
	} else {
		s.Halt()
		s.Tell(who + ", and this machine stands by for work")
	}
	if !follows {
		return nil
	}
	if err = f.Follow(ctx, at, j, n.Head, false, halt); err == nil {
		f.Role.Followed(asked)
		err = f.Recount(ctx)
	}
	err = errors.Join(err, f.TakeLeases(s.Ctx, n.Leases))
	if lacks == nil && !f.Share.Over() && f.Lacks(ctx) != nil {
		_, _, _, left := f.beat(ctx, j, f.leaving())
		return errors.Join(err, left)
	}
	return err
}

func (f *Factory) standsBack(j *factory.Membership, hosts []cloud.Host) bool {
	making, failed := f.StartState.Now()
	return making && !factory.IsBefore(j.Until) && factory.ThisOf(hosts).Leads() &&
		slices.ContainsFunc(hosts, func(h cloud.Host) bool { return !h.This && h.Leads() && (!failed || h.Serves && !h.Making()) })
}

func (f *Factory) leaving() cloud.Beat {
	b := cloud.Beat{Leaves: true}
	f.Share.Beat(&b)
	return b
}

func (f *Factory) leadsAgain(j *factory.Membership) error {
	if _, err := f.Pended(); err != nil || j.Unled.IsZero() {
		return err
	}
	if from := j.Unled.Add(factory.Silence); time.Now().After(from) {
		if err := f.Book.Away(from, factory.Satelle); err != nil {
			return err
		}
	}
	return f.Amend(j, func(now *factory.Membership) { now.Unled = time.Time{} })
}

func (f *Factory) beat(whole context.Context, j *factory.Membership, b cloud.Beat) (s client.SignIn, asked time.Time, n cloud.Naming, err error) {
	if b.Leaves {
		f.Tenure.ends()
	}
	asked = time.Now()
	if s, err = client.SignedIn(j.Server); err != nil {
		return s, asked, n, err
	}
	made, done := context.WithTimeout(whole, factory.Bringing)
	defer done()
	if b.Aside, b.Offer, err = f.Offering(made); err != nil {
		return s, asked, n, err
	}
	if !j.Away.IsZero() {
		c, _ := f.Config(made)
		grace := c.Machine.Grace().Milliseconds()
		b.Grace = &grace
	}
	b.Version = f.Version
	b.Agents, _ = f.AgentsNow(made)
	f.Tenure.says(b)
	asked = time.Now()
	ctx, cancel := context.WithTimeout(whole, factory.Answering)
	defer cancel()
	n, err = s.Beat(ctx, j.Name, b)
	if errors.Is(whole.Err(), context.Canceled) {
		return s, asked, n, err
	}
	err = factory.Answered(whole, err)
	f.Still.Calls(asked, !factory.Unanswered(err))
	return s, asked, n, errors.Join(err, f.heardOf(j, asked, err))
}

func (f *Factory) heardOf(j *factory.Membership, asked time.Time, err error) error {
	if factory.Unanswered(err) != j.Away.IsZero() {
		return nil
	}
	if !factory.Unanswered(err) {
		asked = time.Time{}
	}
	j.Away = asked
	return f.Amend(j, func(now *factory.Membership) {
		if now.Away = asked; !asked.IsZero() && now.Unled.IsZero() && !f.Alone(now) {
			now.Unled = asked
		}
	})
}

func (f *Factory) LeaveLead(tell func(string)) {
	j, err := f.Membership()
	if j == nil || err != nil {
		return
	}
	defer f.handsOver(tell).Close()
	ctx, cancel := context.WithTimeout(context.Background(), factory.Answering)
	defer cancel()
	if err = f.Amend(j, func(now *factory.Membership) { now.Until = time.Time{} }); err == nil {
		err = f.Send(ctx)
	}
	if err == nil {
		f.Stops.Store(true)
		defer f.Stops.Store(false)
		_, _, _, err = f.beat(ctx, j, f.leaving())
	}
	if err != nil {
		tell("the hub is not told that this machine leaves: " + err.Error())
	}
}

func (f *Factory) Follow(ctx context.Context, s client.SignIn, j *factory.Membership, head cloud.Head, prime bool, halt func() bool) error {
	f.Syncing.Lock()
	defer f.Syncing.Unlock()
	last, err := f.Store.Last()
	if err != nil {
		return err
	}
	if last >= head.Sequence && (prime || last == head.Sequence) {
		if _, err := f.Store.After(head); err == nil {
			if err := f.Book.Follow(); err != nil || j.Sent >= head.Sequence {
				return err
			}
			return f.Sent(j, head.Sequence)
		}
	}
	halt()
	from := max(min(j.Sent, last, head.Sequence), 1) - 1
	mine, err := f.Store.Read(from)
	if err != nil {
		return err
	}
	if len(mine) == 0 {
		return errors.New("this machine has joined and its ledger is gone")
	}
	theirs, err := factory.Fetched(ctx, s, j.Name, from, mine[0].Prev)
	if err != nil {
		return err
	}
	same := 0
	for same < min(len(mine), len(theirs)) && mine[same].Hash == theirs[same].Hash {
		same++
	}
	if same == 0 {
		return fmt.Errorf("the hub holds another ledger as %s, and this one is left as it is", j.Name)
	}
	common, _ := ledger.Head(mine[:same])
	theirs = theirs[same:]
	if extra := mine[same:]; len(extra) != 0 {
		if err := f.SetAside(extra); err != nil {
			return err
		}
		err = f.Book.Replace(func() error {
			if err := f.Store.TakeOver(extra[len(extra)-1].Sequence, common, theirs); err != nil {
				return err
			}
			f.Told = work.Told{}
			f.Pending.Forget()
			f.Restarts.Add(1)
			return nil
		})
		f.LooksAtStart()
	} else {
		err = errors.Join(f.Store.Append(theirs), f.Book.Follow())
	}
	if err != nil {
		return err
	}
	if len(theirs) != 0 {
		common, _ = ledger.Head(theirs)
	}
	return f.Sent(j, common)
}

func (f *Factory) SetAside(events []ledger.Event) error {
	var text bytes.Buffer
	for _, e := range events {
		line, err := json.Marshal(e)
		if err != nil {
			return err
		}
		text.Write(append(line, '\n'))
	}
	last := events[len(events)-1]
	name := fmt.Sprintf("%s%d-%d-%.12s.jsonl", factory.AsideFile, events[0].Sequence, last.Sequence, strings.TrimPrefix(last.Hash, "sha256:"))
	part, err := os.OpenFile(f.Runtime("aside.part"), os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	_, err = part.Write(text.Bytes())
	if err := errors.Join(err, part.Sync(), part.Close()); err != nil {
		return err
	}
	return os.Rename(part.Name(), f.Runtime(name))
}

func (f *Factory) record(hosts []cloud.Host) error {
	for _, h := range hosts {
		for _, a := range h.Aside {
			known, err := f.Recorded(a.File)
			if err != nil {
				return err
			}
			if known {
				continue
			}
			var results []factory.Outcome
			if h.OfManager() {
				results = share.ResultsOf(h, a.File)
			}
			why := fmt.Sprintf("%d events of %s never reached the hub before another machine was prime, and they are kept there in %s", a.Events, cloud.Short(h.Worker(), hosts), a.File)
			if err := f.Book.Note(factory.OpAside, "", share.SetAside{Host: cloud.NameOf(hosts, h.ID), File: a.File, Events: a.Events, Reason: why, Results: results}, factory.Satelle); err != nil {
				return err
			}
		}
	}
	return nil
}
