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
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/client"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/ledger"
)

const (
	OpAside   = "host.set-aside"
	asideFile = "ledger-aside-"
)

type role struct {
	mu      sync.Mutex
	started bool
	stands  bool
	others  bool
	term    uint64
	until   time.Time
	hosts   []cloud.Host
}

func (r *role) know(hosts []cloud.Host) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.hosts = hosts
}

func (r *role) known() []cloud.Host {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.hosts
}

func (r *role) many() bool { return r.started || len(r.known()) > 1 }

func (r *role) this() int64 {
	for _, h := range r.known() {
		if h.This {
			return h.ID
		}
	}
	return 0
}

func (r *role) name(id int64) string {
	for _, h := range r.known() {
		if h.ID == id {
			return h.Name()
		}
	}
	return cloud.Host{ID: id}.Worker()
}

func (r *role) called(id int64) string {
	return cloud.Called(cloud.Host{ID: id}.Worker(), r.known())
}

func (r *role) set(stands, others bool, term uint64, until time.Time) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.stands, r.others, r.term, r.until = stands, others || r.started, term, until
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
	f    *Factory
	ctx  context.Context
	loop engine.Loop
	tell func(string)
	next time.Time
	stop context.CancelFunc
	done chan error
	*change
	answers []cloud.Answer
}

func (s *shift) run(ctx context.Context) error {
	for {
		if s.f.share.over() && ctx.Err() == nil {
			s.halt()
			return s.goesOn()
		}
		if err := s.step(ctx); err != nil {
			return err
		}
		if s.f.share.hurry.Swap(false) || !time.Now().Before(s.next) {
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
		case <-time.After(every):
		}
	}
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
	ctx, s.stop = context.WithCancel(ctx)
	done := make(chan error, 1)
	s.done = done
	go func() { done <- s.loop.Run(ctx) }()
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

func (s *shift) take(ctx context.Context) error {
	f := s.f
	j, err := f.joined()
	if j == nil && f.role.started {
		return cmp.Or(err, errors.New("this machine has not joined its factory"))
	}
	if j == nil {
		s.begin(ctx)
		if err != nil {
			return err
		}
		machine, _ := os.Hostname()
		return errors.Join(f.noteAgents(ctx, []cloud.Host{{Machine: machine, This: true}}, false), f.notePace(ctx))
	}
	asked := time.Now()
	s.next = asked.Add(again)
	lacks := f.lacks(ctx)
	b := cloud.Beat{Leaves: lacks != nil && s.done == nil, Offer: f.offer(ctx), Acts: true}
	if s.done != nil {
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
	at, n, err := f.beat(ctx, j, b)
	if ctx.Err() == nil {
		f.able.heard(err)
		if fault := f.noteLacks(); fault != nil {
			s.tell("what this machine lacks cannot be written: " + fault.Error())
		}
	}
	if err != nil && at.Work && client.Status(err) == http.StatusUnauthorized {
		term, _ := f.role.may()
		f.role.set(true, true, term, time.Time{})
		s.halt()
		f.take(s.ctx, nil)
		return errors.Join(err, f.amend(j, func(now *joined) { now.Until = time.Time{} }))
	}
	if err != nil {
		if !j.others() && !f.role.started {
			term, _ := f.role.may()
			f.role.set(false, false, term, time.Time{})
			if lacks == nil {
				s.begin(ctx)
				err = errors.Join(err, f.noteAgents(ctx, j.Hosts, false), f.notePace(ctx))
			}
		}
		return fmt.Errorf("the hub does not say which machine is prime: %w", err)
	}
	left := time.Duration(n.Milliseconds) * time.Millisecond
	s.next = asked.Add(min(left/4, again))
	f.role.know(n.Hosts)
	if f.share.busy() {
		s.next = asked.Add(brisk)
	}
	if n.Prime && !n.Yield && b.Term == n.Term {
		f.share.told(b, n.Leases, f.role.called)
	}
	until := asked.Add(left)
	others := len(n.Hosts) > 1
	term, _ := f.role.may()
	leads := n.Yield || n.Prime && s.done != nil && term == n.Term
	f.role.set(!leads, others, n.Term, until)
	if err := f.amend(j, func(now *joined) {
		if now.Hosts = n.Hosts; !n.Prime || n.Yield {
			now.Until = time.Time{}
		}
	}); err != nil {
		return err
	}
	switch {
	case n.Yield:
		s.tell(fmt.Sprintf("this machine was prime under number %d, and it hands over to a machine that comes first", n.Term))
		if s.halt() {
			if err := f.lapse(); err != nil {
				return err
			}
		}
		if err := f.send(ctx); err != nil {
			return err
		}
		f.role.set(true, true, n.Term, time.Time{})
		if f.share.over() {
			return nil
		}
		_, _, err := f.beat(ctx, j, f.leaving(ctx))
		return err
	case n.Prime:
		err := f.follow(ctx, at, j, n.Head, true, s.halt)
		behind := err == nil && s.done == nil && f.lacks(ctx) != nil
		if err == nil && !behind {
			err = f.amend(j, func(now *joined) { now.Until = until })
		}
		if err != nil || behind {
			s.halt()
			f.role.set(true, others, n.Term, time.Time{})
			if f.share.over() {
				return err
			}
			_, _, left := f.beat(ctx, j, f.leaving(ctx))
			return errors.Join(err, left)
		}
		f.role.set(false, others, n.Term, until)
		s.tell(fmt.Sprintf("this machine is prime under number %d", n.Term))
		s.begin(ctx)
		f.take(s.ctx, n.Leases)
		var fault error
		if s.answers, fault = f.orders(ctx, n.Orders); len(s.answers) != 0 {
			f.share.hurry.Store(true)
		}
		return errors.Join(fault, f.obey(ctx, n.Acts), f.record(n.Hosts), f.noteAgents(ctx, n.Hosts, true), f.notePace(ctx))
	}
	s.halt()
	who := "no machine is prime now"
	if i := slices.IndexFunc(n.Hosts, func(h cloud.Host) bool { return h.Prime }); i >= 0 {
		who = fmt.Sprintf("%s is prime under number %d", n.Hosts[i].Called(n.Hosts), n.Term)
	}
	s.tell(who + ", and this machine stands by for work")
	err = f.follow(ctx, at, j, n.Head, false, s.halt)
	f.take(s.ctx, n.Leases)
	if lacks == nil && !f.share.over() && f.lacks(ctx) != nil {
		_, _, left := f.beat(ctx, j, f.leaving(ctx))
		return errors.Join(err, left)
	}
	return err
}

func (f *Factory) leaving(ctx context.Context) cloud.Beat {
	b := cloud.Beat{Leaves: true, Offer: f.offer(ctx)}
	f.share.beat(&b)
	return b
}

func (f *Factory) beat(ctx context.Context, j *joined, b cloud.Beat) (client.SignIn, cloud.Naming, error) {
	ctx, cancel := context.WithTimeout(ctx, answering)
	defer cancel()
	s, err := client.SignedIn(j.Server)
	if err != nil {
		return s, cloud.Naming{}, err
	}
	if b.Aside, err = f.asides(); err != nil {
		return s, cloud.Naming{}, err
	}
	b.Version = f.Version
	b.Agents, _ = f.agentsNow(ctx)
	n, err := s.Beat(ctx, j.Name, b)
	return s, n, err
}

func (f *Factory) leave(tell func(string)) {
	j, err := f.joined()
	if j == nil || err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), answering)
	defer cancel()
	if err = f.amend(j, func(now *joined) { now.Until = time.Time{} }); err == nil {
		err = f.send(ctx)
	}
	if err == nil {
		_, _, err = f.beat(ctx, j, f.leaving(ctx))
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
	from := max(min(j.Sent, last, head.Sequence), 1) - 1
	mine, err := f.store.Read(from)
	if err != nil {
		return err
	}
	if len(mine) == 0 {
		return errors.New("this machine has joined and its ledger is gone")
	}
	theirs, err := fetched(ctx, s, j.Name, from, mine[0].Prev)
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
		if err := f.setAside(extra); err != nil {
			return err
		}
		if err := f.store.TakeOver(extra[len(extra)-1].Sequence, common, theirs); err != nil {
			return err
		}
		f.told = told{}
		err = f.Book.Restart()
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

func (f *Factory) asides() ([]cloud.Aside, error) {
	files, err := filepath.Glob(f.runtime(asideFile + "*"))
	if err != nil {
		return nil, err
	}
	var found []cloud.Aside
	for _, file := range files {
		known, err := f.recorded(file)
		if err != nil {
			return nil, err
		}
		if known {
			continue
		}
		data, err := os.ReadFile(file)
		if err != nil {
			return nil, err
		}
		n := 0
		var last ledger.Event
		for lines := json.NewDecoder(bytes.NewReader(data)); lines.More(); n++ {
			last = ledger.Event{}
			if err := lines.Decode(&last); err != nil {
				return nil, fmt.Errorf("%s: %w", file, err)
			}
		}
		if _, err := f.store.after(cloud.Head{Sequence: last.Sequence, Hash: last.Hash}); err != nil {
			found = append(found, cloud.Aside{File: file, Events: n})
		}
	}
	return found, nil
}

type setAside struct {
	Host   string
	File   string
	Events int
	Reason string
}

func (f *Factory) recorded(file string) (bool, error) {
	if _, known := f.noted.Load(file); known {
		return true, nil
	}
	events, err := f.store.Read(0)
	if err != nil {
		return false, err
	}
	for _, e := range events {
		var said setAside
		if e.Operation == OpAside && json.Unmarshal([]byte(e.Evidence), &said) == nil && said.File == file {
			f.noted.Store(file, true)
			return true, nil
		}
	}
	return false, nil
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
			why := fmt.Sprintf("%d events of %s never reached the hub before another machine was prime, and they are kept there in %s", a.Events, h.Called(hosts), a.File)
			if err := f.Book.Note(OpAside, "", setAside{h.Name(), a.File, a.Events, why}, satelle); err != nil {
				return err
			}
		}
	}
	return nil
}

func (f *Factory) askHosts(ctx context.Context, server, name string) ([]cloud.Host, error) {
	ctx, cancel := context.WithTimeout(ctx, answering)
	defer cancel()
	s, err := client.SignedIn(server)
	if err != nil {
		return nil, err
	}
	return s.Hosts(ctx, name)
}

func (f *Factory) MayChange(ctx context.Context, act string) error {
	j, err := f.joined()
	if j == nil || err != nil || before(j.Until) {
		return err
	}
	hosts, err := f.askHosts(ctx, j.Server, j.Name)
	prime := slices.IndexFunc(hosts, func(h cloud.Host) bool { return h.Prime })
	switch {
	case err != nil && !j.others():
		return nil
	case err != nil:
		who := "no machine was"
		if i := slices.IndexFunc(j.Hosts, func(h cloud.Host) bool { return h.Prime }); i >= 0 {
			who = j.Hosts[i].Called(j.Hosts) + " was"
		}
		return fmt.Errorf("%s is refused here: only the prime changes the factory, %s prime when the hub last answered, and now: %w", act, who, err)
	case prime >= 0 && !hosts[prime].This:
		return fmt.Errorf("%s is refused here: %s is prime for this factory, so run it there", act, hosts[prime].Called(hosts))
	case prime >= 0 && j.others():
		return fmt.Errorf("%s is refused here: this machine is prime and its serve has not taken the factory over yet, so run it again when satelle status says that serve runs", act)
	case prime < 0 && slices.ContainsFunc(hosts, func(h cloud.Host) bool { return !h.This }):
		return fmt.Errorf("%s is refused here: only the prime changes the factory, and no machine is prime now: run satelle serve", act)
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
	s, err := client.SignedIn(j.Server)
	if err != nil {
		return err
	}
	hosts, err := s.HandBack(ctx, j.Name)
	if err != nil {
		return err
	}
	return f.amend(j, func(now *joined) { now.Hosts = hosts })
}
