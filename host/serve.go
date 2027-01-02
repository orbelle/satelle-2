package host

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"syscall"
	"time"

	"github.com/orbelle/satelle/v2/cloud/client"
	"github.com/orbelle/satelle/v2/cloud/query"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/placing"
	"github.com/orbelle/satelle/v2/ledger"
)

const (
	worker  = query.Alone
	every   = 500 * time.Millisecond
	seeks   = 2 * time.Second
	tidied  = 10 * time.Second
	unheld  = 500 * time.Millisecond
	between = 10 * time.Millisecond
	moves   = time.Minute
)

const (
	byService = "service"
	ByHand    = "hand"
)

var errServing = errors.New("serve already runs for this factory")

var errHeld = errors.New("another satelle holds the lock")

func (f *Factory) lock() (*os.File, error) {
	file, err := f.locks("serve.lock", 0)
	for tries := unheld / between; tries > 0 && errors.Is(err, errHeld); tries-- {
		pauses(nil)
		file, err = f.locks("serve.lock", 0)
	}
	if errors.Is(err, errHeld) {
		return nil, errServing
	}
	return file, err
}

func (f *Factory) locks(name string, limit time.Duration) (*os.File, error) {
	file, err := os.OpenFile(f.runtime(name), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	for end := time.Now().Add(limit); syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) != nil; time.Sleep(between) {
		if time.Now().After(end) {
			file.Close()
			return nil, errHeld
		}
	}
	return file, nil
}

func (f *Factory) holder() string {
	if !f.Serving() {
		return ""
	}
	if now, err := f.served(); err == nil && now.Service {
		return byService
	}
	return ByHand
}

func (f *Factory) Serving() bool {
	file, err := os.OpenFile(f.runtime("serve.lock"), os.O_RDWR, 0)
	if err != nil {
		return false
	}
	defer file.Close()
	return syscall.Flock(int(file.Fd()), syscall.LOCK_SH|syscall.LOCK_NB) != nil
}

func (f *Factory) NewID(prefix string) (string, error) {
	return ledger.NewID(prefix, func(id string) bool {
		_, err := f.item(id)
		return err == nil || exists(f.keptFile(id))
	})
}

func once(tell func(string)) func(string) {
	var mu sync.Mutex
	said := map[string]bool{}
	return func(s string) {
		mu.Lock()
		defer mu.Unlock()
		s = veil(s)
		if !said[s] {
			said[s] = true
			tell(s)
		}
	}
}

func (f *Factory) Serve(ctx context.Context, version string, tell func(string)) error {
	program, err := os.Executable()
	if err != nil {
		return err
	}
	return f.serveAs(ctx, program, version, tell)
}

func (f *Factory) serveAs(ctx context.Context, program, version string, tell func(string)) error {
	log := tell
	tell = once(tell)
	held, err := f.lock()
	if err != nil {
		return err
	}
	defer held.Close()
	defer f.start.letGo(false)
	before, mine, unread := f.handedOver()
	defer f.keepsGitToken(before, mine, tell)()
	f.recall(time.Now())
	f.able.recalls(f.lacking())
	os.Remove(f.runtime(lacksFile))
	os.Remove(f.runtime(checkFile))
	os.Remove(f.runtime(wordsFile))
	os.Remove(f.runtime(reasonsFile))
	os.Remove(f.runtime(poolFile))
	f.able.from = time.Now()
	f.program.starts(version)
	s, err := f.shift(ctx, program, version, tell)
	if err != nil {
		return err
	}
	if j, _ := f.joined(); j != nil {
		f.role.set(true, j.others(), 0, time.Time{})
		f.role.know(j.Hosts)
		f.still.hears(j.Hosts)
		f.role.expects(j.Others)
	}
	f.clearing(tell)(ctx)
	f.takeOver(ctx, before, mine, unread, tell)
	if c, err := f.Config(ctx); err == nil {
		if err := f.settle(c); err != nil {
			tell("the number of items that this machine begins with cannot be written: " + err.Error())
		}
	}
	files, spared, attached, signIns := f.taken()
	for _, file := range f.runningFiles() {
		if slices.Contains(files, file) {
			continue
		}
		if g := end(file); g != 0 {
			tell(fmt.Sprintf("process group %d may be left from an earlier serve, and it was not ended: when it began is not known", g))
		}
	}
	if f.git != nil {
		files = append(files, f.git.File)
	}
	f.dropFolders(files)
	f.dropMarks(files)
	f.dropCopies(attached)
	f.dropSignIns(signIns)
	checkouts, _ := filepath.Glob(f.runtime("sessions", "*", "checkout"))
	repositories, _ := filepath.Glob(f.runtime("sessions", "*", "repositories"))
	starts, _ := filepath.Glob(f.runtime("sessions", "*", startFolder))
	for _, dir := range slices.Concat(checkouts, repositories, starts) {
		if !slices.Contains(spared, filepath.Base(filepath.Dir(dir))) {
			os.RemoveAll(dir)
		}
	}
	tidying, done := context.WithCancel(ctx)
	var beside sync.WaitGroup
	beside.Go(func() { f.deliver(tidying, tell) })
	beside.Go(func() { f.listen(tidying) })
	beside.Go(func() { f.watch(tidying, tell) })
	f.keepingPlaces(tell)(tidying)
	for _, r := range append(f.rounds(program, tell, beside.Go), round{every, func(context.Context) { f.tellRemade(log, tell) }}) {
		beside.Go(func() {
			for tidying.Err() == nil {
				r.do(tidying)
				wait(tidying, r.every)
			}
		})
	}
	err = s.run(ctx)
	cut := !f.share.over() && f.share.holds()
	f.share.stop()
	done()
	beside.Wait()
	if errors.As(err, new(Replaced)) {
		if ctx.Err() == nil {
			if _, may := f.role.may(); cut && !may {
				f.leave(tell)
			}
			if !f.share.over() {
				err = errors.Join(err, f.giveUp())
			}
			return err
		}
		err = nil
	}
	err = errors.Join(err, f.giveUp())
	f.leave(tell)
	return err
}

type round struct {
	every time.Duration
	do    func(context.Context)
}

func (f *Factory) clearing(tell func(string)) func(context.Context) {
	return func(ctx context.Context) {
		if err := f.clears(ctx); err != nil && ctx.Err() == nil {
			tell(err.Error())
		}
	}
}

func (f *Factory) keepingPlaces(tell func(string)) func(context.Context) {
	return func(ctx context.Context) {
		if err := f.keepPlaces(ctx, time.Now()); err != nil {
			tell("the places of this machine are not kept: " + err.Error())
		}
	}
}

func (f *Factory) rounds(program string, tell func(string), beside func(func())) []round {
	return []round{
		{again, func(ctx context.Context) {
			if err := f.keepsStart(ctx); err != nil && ctx.Err() == nil {
				tell("the state is not kept, so each command makes it, and that is tried again: " + err.Error())
			}
		}},
		{looking, func(ctx context.Context) {
			if err := f.movesLater(ctx, tell); err != nil && ctx.Err() == nil {
				tell("the lead is not moved yet: " + err.Error())
			}
		}},
		{tidied, func(ctx context.Context) {
			f.dropClosed()
			if f.lacks(ctx) == nil {
				f.tidy(ctx, tell)
			}
		}},
		{looking, func(ctx context.Context) { f.supply(ctx, tell) }},
		{looking, func(ctx context.Context) { f.equips(ctx, tell, beside) }},
		{looking, func(ctx context.Context) {
			if err := f.measure(ctx, time.Now()); err != nil && ctx.Err() == nil {
				tell("the load of this machine is not known: " + err.Error())
			}
		}},
		{every, f.keepingPlaces(tell)},
		{every, func(ctx context.Context) { f.answersFetches(ctx, tell, beside) }},
		{every, func(ctx context.Context) {
			if err := f.keepsLead(ctx); err != nil && ctx.Err() == nil {
				tell("the hub does not renew the lead of this machine: " + err.Error())
			}
		}},
		{looking, func(ctx context.Context) {
			beside(func() {
				if err := f.learn(ctx); err != nil && ctx.Err() == nil {
					tell("what this machine can do is not known: " + err.Error())
				}
				if f.role.started {
					for _, l := range f.lacking() {
						tell("this machine lacks " + l.What + ": " + l.Why)
					}
				}
			})
		}},
		{again, f.clearing(tell)},
		{again, func(ctx context.Context) {
			if err := f.tryAgain(ctx); err != nil && ctx.Err() == nil {
				tell("what git could not do is not tried again: " + err.Error())
			}
		}},
		{looking, func(ctx context.Context) { f.converse(ctx, tell, beside) }},
		{looking, func(ctx context.Context) {
			if err := f.askAround(ctx, time.Now(), tell); err != nil && ctx.Err() == nil {
				tell("the questions to other factories stay as they are: " + err.Error())
			}
		}},
		{looking, func(ctx context.Context) { f.noteRoom(ctx, time.Now()) }},
		{looking, func(ctx context.Context) {
			if err := f.noteStandstill(ctx, time.Now(), beside); err != nil && ctx.Err() == nil {
				tell("whether nothing starts is not looked at to the end, and that is tried again: " + err.Error())
			}
		}},
		{looking, func(ctx context.Context) {
			if err := f.hires(ctx, time.Now(), beside); err != nil && ctx.Err() == nil {
				tell("no machine of the pool is started or stopped: " + err.Error())
			}
		}},
		{every, func(ctx context.Context) {
			if f.role.many() {
				f.shareWork(ctx, tell, beside)
			}
		}},
		{every, func(ctx context.Context) { f.shareFiles(ctx, tell, beside) }},
		{swept, func(ctx context.Context) {
			if _, may := f.role.may(); may {
				if err := f.sweepFiles(ctx); err != nil && ctx.Err() == nil {
					tell("the files of ended items stay at the git remote: " + err.Error())
				}
			}
		}},
		{every, func(ctx context.Context) {
			if _, may := f.role.may(); may && f.role.many() {
				f.exchange(ctx, tell)
			}
		}},
		{looking, func(ctx context.Context) {
			if _, may := f.role.may(); may {
				f.readHanded(ctx, tell)
			}
		}},
		{tidied, func(ctx context.Context) { f.dropHanded(ctx, tell) }},
		{every, func(ctx context.Context) {
			if _, may := f.role.may(); !may || time.Since(f.compared) < swept || f.lacks(ctx) != nil {
				return
			}
			f.compared = time.Now()
			if err := f.compare(ctx, tell); err != nil && ctx.Err() == nil {
				tell("what reached the branches is not known: " + err.Error())
			}
		}},
		{every, func(ctx context.Context) {
			if err := f.noteDoing(); err != nil {
				tell("what runs here cannot be written for the screen: " + err.Error())
			}
		}},
		{every, func(ctx context.Context) {
			if err := f.prepareAsides(ctx); err != nil && ctx.Err() == nil {
				tell("what was set aside cannot be offered: " + err.Error())
			}
		}},
		{again, func(ctx context.Context) {
			if f.lacks(ctx) == nil {
				f.followPrime(ctx, program, tell)
			}
		}},
		{moves, func(ctx context.Context) { f.dropLeft(ctx, time.Now(), tell) }},
		{moves, func(ctx context.Context) {
			if j, _ := f.joined(); j != nil {
				if _, err := client.Moved(ctx, j.Server); err != nil {
					tell(notKept(j.Server, err))
				}
			}
		}},
	}
}

func (f *Factory) shift(ctx context.Context, program, version string, tell func(string)) (*shift, error) {
	c, err := f.watched(program, version)
	if err != nil {
		return nil, err
	}
	f.tell = tell
	commands := f.runner(f.command)
	f.runners = map[engine.Kind]engine.Runner{engine.KindCommand: commands, engine.KindAsk: commands, engine.KindCheck: commands,
		engine.KindAgent: f.runner(f.perform), engine.KindCold: f.runner(f.cold)}
	spreads := map[engine.Kind]engine.Runner{}
	for kind, local := range f.runners {
		spreads[kind] = spread{f, local}
	}
	s := &shift{f: f, ctx: ctx, tell: tell, change: c}
	asks := map[string]piece{}
	s.loop = engine.Loop{Book: f.Book, By: satelle, Worker: worker, Revisions: f, Every: every,
		NewID: func() (string, error) { return f.NewID("tsk") }, Machines: f.scheduling(), Runs: f.runsSchedule, Names: f.named, Tags: f.tagsAt, Seeks: seeks, Overdue: f.overdue, Overstays: f.overstays,
		Presence: func() engine.Presence {
			p, err := f.presence()
			if err != nil {
				tell("whether a session is there cannot be read, so one counts as there: " + err.Error())
			}
			return p
		},
		May:  func() bool { _, may := f.role.may(); return may },
		Ends: func() bool { return f.ends.Load() || f.role.draining() },
		Take: func(a engine.Action) (string, []string) {
			began := time.Now()
			who, why, full := f.assign(ctx, a)
			p, place := f.pool(), placeFor(a, f.held()[f.me()][a.Item])
			wished := p != nil && p.wished(f.Root, place, began)
			f.waitsForPlace(ctx, a, who, full, time.Now())
			f.notesMachineless(ctx, a, who, why, full)
			if p != nil && !a.NoPlace {
				if of, is := asks[place]; wished {
					asks[place] = pieceOf(a)
				} else if !is || of == pieceOf(a) {
					delete(asks, place)
					p.passes(f.Root, place)
				}
			}
			var err error
			if f.turnOf(a) != "" {
				err = f.leavesForTurn(a, why)
			} else {
				err = f.meets(a.Item, why, len(full) != 0, f.lackPlace(ctx, a, full)...)
			}
			if err != nil {
				tell(err.Error())
			}
			return who, f.withoutShort(full)
		},
		Starts: func(a engine.Action, who string, begin func() (bool, error)) (bool, error) {
			p := f.pool()
			if p == nil {
				return begin()
			}
			place := placeFor(a, f.held()[f.me()][a.Item])
			if _, away := f.away(who); away || a.NoPlace || f.mayClear(a) {
				p.passes(f.Root, place)
				if !away && f.startsAlone(a) {
					return p.alone(f.Root, time.Now(), begin)
				}
				return begin()
			}
			delete(asks, place)
			return p.begins(f.Root, place, time.Now(), begin)
		},
		Passes: func(a engine.Action, r engine.Report) bool {
			if _, away := f.away(a.Worker); away || r.Left {
				return r.Left
			}
			return f.passesOn(a)
		},
		Keeps: f.keeps,
		Code:  func(a engine.Action) (string, error) { return f.code(ctx, a) },
		Shows: f.shows,
		Goes:  f.goes,
		Had:   func(a engine.Action) (*engine.Report, engine.Action, bool) { return f.had(ctx, a) },
		Leave: func(jobs []engine.Action) bool {
			if f.role.draining() {
				return !slices.ContainsFunc(jobs, f.does)
			}
			return s.leave(ctx, jobs)
		},
		Tell: tell,
		At: func(a engine.Action, who string, author engine.Author) (engine.Author, error) {
			return f.authorAt(ctx, a, who, author)
		},
		Author: func(a engine.Action) (engine.Author, error) {
			who, err := f.author(ctx, a)
			if err == nil {
				return who, nil
			}
			var waits engine.Waits
			c, unread := f.Config(ctx)
			w := f.workFor(ctx, c, unread, a)
			if errors.As(err, &waits) && placing.Of(w, placing.Words).Why != "" {
				return who, nil
			}
			f.reasons.notes(f, a, cmp.Or(placing.Author(w).Why, err.Error()), false)
			f.crowd.leaves(pieceOf(a))
			f.hiring.notes(pieceOf(a), machineless{visit: a.Visit})
			if errors.As(err, &waits) || a.Kind == engine.KindAgent && f.keeps(a.Item) {
				if err := f.meets(a.Item, err.Error(), false); err != nil {
					tell(err.Error())
				}
			}
			return who, err
		}, Runners: spreads}
	return s, nil
}

func (f *Factory) lackPlace(ctx context.Context, a engine.Action, full []string) []string {
	if len(full) == 0 {
		return nil
	}
	c, err := f.Config(ctx)
	if err != nil {
		return nil
	}
	if why, _ := f.pacedBy(c, a); why != "" {
		return nil
	}
	return full
}

func (f *Factory) does(a engine.Action) bool {
	return f.share.inHand(a, true) || slices.ContainsFunc(f.share.own(), func(o engine.Action) bool { return sameWork(o, a) })
}

func (f *Factory) lapse() error {
	for _, who := range []string{worker, f.me()} {
		var held []string
		f.Book.View(func(_ engine.Applied, state engine.State) {
			for _, id := range state.Live {
				for _, open := range state.Items[id].Open {
					if open.Worker == who && !slices.Contains(held, id) {
						held = append(held, id)
					}
				}
			}
		})
		for _, id := range held {
			var refused engine.Refusal
			if err := f.Book.LapseBut(id, who, "serve was stopped before it was finished", satelle, f.goes); err != nil && !errors.As(err, &refused) {
				return err
			}
		}
	}
	return nil
}

func sessions(held map[string][]engine.Action, agent string) (n int) {
	for _, open := range held {
		for _, o := range open {
			if o.Agent == agent {
				n++
			}
		}
	}
	return n
}

func (f *Factory) room(ctx context.Context, a engine.Action) (why string, full bool) {
	c, err := f.Config(ctx)
	if err != nil {
		return err.Error(), false
	}
	busy, needsPlace := f.busyHere(c), !a.NoPlace && !f.mayClear(a)
	why, full = f.crowded(ctx, a, busy, f.held()[f.me()], here, f.number(c))
	if full && !needsPlace {
		why, full = "", false
	}
	if why == "" && a.NoPlace {
		why = f.runsQuick(ctx, a)
	}
	place := placeFor(a, busy[a.Item])
	if placesIn(busy)[place] || why != "" && !full {
		if why == "" && needsPlace {
			why = f.placeless(c, place)
			return why, why != ""
		}
		return why, false
	}
	if p, err := f.place(ctx, a.Item); err == nil {
		if err := f.hasWork(ctx, p, a.Revision.ID); err != nil {
			return err.Error(), false
		}
	}
	if !full && needsPlace {
		why = f.placeless(c, place)
	}
	return why, why != ""
}

func (f *Factory) busyHere(c Config) map[string][]engine.Action {
	held := f.busy(c)[f.me()]
	busy := map[string][]engine.Action{}
	maps.Copy(busy, held)
	f.mu.Lock()
	defer f.mu.Unlock()
	for id, runs := range f.live {
		if runs > len(f.quick[id]) {
			busy[id] = held[id]
		}
	}
	return busy
}

func (f *Factory) crowded(ctx context.Context, a engine.Action, busy, held map[string][]engine.Action, who string, items int) (why string, full bool) {
	if why := f.filled(a, held, who); why != "" {
		return why, false
	}
	agents, err := f.agentsFor(ctx, a)
	if err != nil {
		return err.Error(), false
	}
	if why := waitsItsTurn(a, held, agents); why != "" {
		return why, false
	}
	if a.Agent != "" {
		most, open := agents[a.Agent].AtOnce, sessions(held, a.Agent)
		if who == here {
			open += f.talks.with(a.Agent)
		}
		if most != 0 && open >= most {
			return fmt.Sprintf("agent %s has %d of %d sessions open", a.Agent, open, most), false
		}
	}
	if a.NoPlace {
		return "", false
	}
	places := placesIn(busy)
	if !places[placeFor(a, busy[a.Item])] && len(places) >= items {
		if len(places) != len(busy) {
			return fmt.Sprintf("%s uses %d of %d places", who, len(places), items), true
		}
		return fmt.Sprintf("%s works on %d of %d items", who, len(busy), items), true
	}
	return "", false
}

func (f *Factory) filled(a engine.Action, held map[string][]engine.Action, who string) (why string) {
	f.Book.View(func(applied engine.Applied, _ engine.State) {
		for _, g := range applied.Sets[applied.Current].Groups {
			if g.AtOnce == 0 || !slices.Contains(g.Steps, a.Step) {
				continue
			}
			others := 0
			for id, open := range held {
				if id != a.Item && slices.ContainsFunc(open, func(o engine.Action) bool { return slices.Contains(g.Steps, o.Step) }) {
					others++
				}
			}
			if others >= g.AtOnce {
				why = fmt.Sprintf("group %s has %d of %d items on %s", g.Name, others, g.AtOnce, who)
				return
			}
		}
	})
	return why
}
