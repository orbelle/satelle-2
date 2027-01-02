package host

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/orbelle/satelle/v2/cloud/client"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/lead"
	"github.com/orbelle/satelle/v2/host/placing"
	"github.com/orbelle/satelle/v2/host/share"
	"github.com/orbelle/satelle/v2/host/work"
)

const (
	seeks  = 2 * time.Second
	tidied = 10 * time.Second
)

func (f *Factory) Serve(ctx context.Context, version string, tell func(string)) error {
	program, err := os.Executable()
	if err != nil {
		return err
	}
	return f.ServeAs(ctx, program, version, tell)
}

func (f *Factory) ServeAs(ctx context.Context, program, version string, tell func(string)) error {
	log := tell
	tell = factory.Once(tell)
	held, err := f.Lock()
	if err != nil {
		return err
	}
	defer held.Close()
	defer f.StartState.LetGo(false)
	before, mine, unread := f.HandedOver()
	defer f.KeepsGitToken(before, mine, tell)()
	f.Recall(time.Now())
	f.Able.Recalls(f.Lacking())
	os.Remove(f.Runtime(factory.LacksFile))
	os.Remove(f.Runtime(checkFile))
	os.Remove(f.Runtime(share.WordsFile))
	os.Remove(f.Runtime(work.ReasonsFile))
	os.Remove(f.Runtime(share.PoolFile))
	f.Able.From = time.Now()
	f.Program.Starts(version)
	s, err := f.Shift(ctx, program, version, tell)
	if err != nil {
		return err
	}
	if j, _ := f.Membership(); j != nil {
		f.Role.Set(true, j.HasOthers(), 0, time.Time{})
		f.Role.Know(j.Hosts)
		f.Still.Hears(j.Hosts)
		f.Role.Expects(j.Others)
	}
	f.clearing(tell)(ctx)
	f.TakeOver(ctx, before, mine, unread, tell)
	if c, err := f.Config(ctx); err == nil {
		if err := f.Settle(c); err != nil {
			tell("the number of items that this machine begins with cannot be written: " + err.Error())
		}
	}
	files, spared, attached, signIns := f.Taken()
	for _, file := range f.RunningFiles() {
		if slices.Contains(files, file) {
			continue
		}
		if g := factory.End(file); g != 0 {
			tell(fmt.Sprintf("process group %d may be left from an earlier serve, and it was not ended: when it began is not known", g))
		}
	}
	if f.Git != nil {
		files = append(files, f.Git.File)
	}
	f.DropFolders(files)
	f.DropMarks(files)
	f.DropCopies(attached)
	f.DropSignIns(signIns)
	checkouts, _ := filepath.Glob(f.Runtime("sessions", "*", "checkout"))
	repositories, _ := filepath.Glob(f.Runtime("sessions", "*", "repositories"))
	starts, _ := filepath.Glob(f.Runtime("sessions", "*", factory.StartFolder))
	for _, dir := range slices.Concat(checkouts, repositories, starts) {
		if !slices.Contains(spared, filepath.Base(filepath.Dir(dir))) {
			os.RemoveAll(dir)
		}
	}
	tidying, done := context.WithCancel(ctx)
	var beside sync.WaitGroup
	beside.Go(func() { f.Deliver(tidying, tell) })
	beside.Go(func() { f.Listen(tidying) })
	beside.Go(func() { f.Watch(tidying, tell) })
	f.keepingPlaces(tell)(tidying)
	for _, r := range append(f.Rounds(program, tell, beside.Go), round{factory.Every, func(context.Context) { f.TellRemade(log, tell) }}) {
		beside.Go(func() {
			for tidying.Err() == nil {
				r.Do(tidying)
				factory.Wait(tidying, r.every)
			}
		})
	}
	err = s.Run(ctx)
	cut := !f.Share.Over() && f.Share.Holds()
	f.Share.Stop()
	done()
	beside.Wait()
	if errors.As(err, new(lead.Replaced)) {
		if ctx.Err() == nil {
			if _, may := f.Role.May(); cut && !may {
				f.LeaveLead(tell)
			}
			if !f.Share.Over() {
				err = errors.Join(err, f.GiveUpHeld())
			}
			return err
		}
		err = nil
	}
	err = errors.Join(err, f.GiveUpHeld())
	f.LeaveLead(tell)
	return err
}

type round struct {
	every time.Duration
	Do    func(context.Context)
}

func (f *Factory) clearing(tell func(string)) func(context.Context) {
	return func(ctx context.Context) {
		if err := f.Clears(ctx); err != nil && ctx.Err() == nil {
			tell(err.Error())
		}
	}
}

func (f *Factory) keepingPlaces(tell func(string)) func(context.Context) {
	return func(ctx context.Context) {
		if err := f.KeepPlaces(ctx, time.Now()); err != nil {
			tell("the places of this machine are not kept: " + err.Error())
		}
	}
}

func (f *Factory) Rounds(program string, tell func(string), beside func(func())) []round {
	return []round{
		{factory.Again, func(ctx context.Context) {
			if err := f.KeepsStart(ctx); err != nil && ctx.Err() == nil {
				tell("the state is not kept, so each command makes it, and that is tried again: " + err.Error())
			}
		}},
		{factory.Looking, func(ctx context.Context) {
			if err := f.MovesLater(ctx, tell); err != nil && ctx.Err() == nil {
				tell("the lead is not moved yet: " + err.Error())
			}
		}},
		{tidied, func(ctx context.Context) {
			f.DropClosed()
			if f.Lacks(ctx) == nil {
				f.Tidy(ctx, tell)
			}
		}},
		{factory.Looking, func(ctx context.Context) { f.Supply(ctx, tell) }},
		{factory.Looking, func(ctx context.Context) { f.Equips(ctx, tell, beside) }},
		{factory.Looking, func(ctx context.Context) {
			if err := f.Measure(ctx, time.Now()); err != nil && ctx.Err() == nil {
				tell("the load of this machine is not known: " + err.Error())
			}
		}},
		{factory.Every, f.keepingPlaces(tell)},
		{factory.Every, func(ctx context.Context) { f.AnswersFetches(ctx, tell, beside) }},
		{factory.Every, func(ctx context.Context) {
			if err := f.KeepsLead(ctx); err != nil && ctx.Err() == nil {
				tell("the hub does not renew the lead of this machine: " + err.Error())
			}
		}},
		{factory.Looking, func(ctx context.Context) {
			beside(func() {
				if err := f.Learn(ctx); err != nil && ctx.Err() == nil {
					tell("what this machine can do is not known: " + err.Error())
				}
				if f.Role.Started {
					for _, l := range f.Lacking() {
						tell("this machine lacks " + l.What + ": " + l.Why)
					}
				}
			})
		}},
		{factory.Again, f.clearing(tell)},
		{factory.Again, func(ctx context.Context) {
			if err := f.TryAgain(ctx); err != nil && ctx.Err() == nil {
				tell("what git could not do is not tried again: " + err.Error())
			}
		}},
		{factory.Looking, func(ctx context.Context) { f.Converse(ctx, tell, beside) }},
		{factory.Looking, func(ctx context.Context) {
			if err := f.AskAround(ctx, time.Now(), tell); err != nil && ctx.Err() == nil {
				tell("the questions to other factories stay as they are: " + err.Error())
			}
		}},
		{factory.Looking, func(ctx context.Context) { f.NoteRoom(ctx, time.Now()) }},
		{factory.Looking, func(ctx context.Context) {
			if err := f.NoteStandstill(ctx, time.Now(), beside); err != nil && ctx.Err() == nil {
				tell("whether nothing starts is not looked at to the end, and that is tried again: " + err.Error())
			}
		}},
		{factory.Looking, func(ctx context.Context) {
			if err := f.Hires(ctx, time.Now(), beside); err != nil && ctx.Err() == nil {
				tell("no machine of the pool is started or stopped: " + err.Error())
			}
		}},
		{factory.Every, func(ctx context.Context) {
			if f.Role.Many() {
				f.ShareWork(ctx, tell, beside)
			}
		}},
		{factory.Every, func(ctx context.Context) { f.ShareFiles(ctx, tell, beside) }},
		{work.Swept, func(ctx context.Context) {
			if _, may := f.Role.May(); may {
				if err := f.SweepFiles(ctx); err != nil && ctx.Err() == nil {
					tell("the files of ended items stay at the git remote: " + err.Error())
				}
			}
		}},
		{factory.Every, func(ctx context.Context) {
			if _, may := f.Role.May(); may && f.Role.Many() {
				f.Exchange(ctx, tell)
			}
		}},
		{factory.Looking, func(ctx context.Context) {
			if _, may := f.Role.May(); may {
				f.ReadHanded(ctx, tell)
			}
		}},
		{tidied, func(ctx context.Context) { f.DropHanded(ctx, tell) }},
		{factory.Every, func(ctx context.Context) {
			if _, may := f.Role.May(); !may || time.Since(f.Compared) < work.Swept || f.Lacks(ctx) != nil {
				return
			}
			f.Compared = time.Now()
			if err := f.Compare(ctx, tell); err != nil && ctx.Err() == nil {
				tell("what reached the branches is not known: " + err.Error())
			}
		}},
		{factory.Every, func(ctx context.Context) {
			if err := f.NoteDoing(); err != nil {
				tell("what runs here cannot be written for the screen: " + err.Error())
			}
		}},
		{factory.Every, func(ctx context.Context) {
			if err := f.PrepareAsides(ctx); err != nil && ctx.Err() == nil {
				tell("what was set aside cannot be offered: " + err.Error())
			}
		}},
		{factory.Again, func(ctx context.Context) {
			if f.Lacks(ctx) == nil {
				f.FollowPrime(ctx, program, tell)
			}
		}},
		{factory.Moves, func(ctx context.Context) { f.DropLeft(ctx, time.Now(), tell) }},
		{factory.Moves, func(ctx context.Context) {
			if j, _ := f.Membership(); j != nil {
				if _, err := client.Moved(ctx, j.Server); err != nil {
					tell(factory.NotKept(j.Server, err))
				}
			}
		}},
	}
}

func (f *Factory) Shift(ctx context.Context, program, version string, tell func(string)) (*lead.Shift, error) {
	c, err := f.Watched(program, version)
	if err != nil {
		return nil, err
	}
	f.Say = tell
	commands := f.Runner(f.RunCommand)
	f.Runners = map[engine.Kind]engine.Runner{engine.KindCommand: commands, engine.KindAsk: commands, engine.KindCheck: commands,
		engine.KindAgent: f.Runner(f.Perform), engine.KindCold: f.Runner(f.Cold)}
	spreads := map[engine.Kind]engine.Runner{}
	for kind, local := range f.Runners {
		spreads[kind] = share.Spread{F: f.Factory.Factory, Local: local}
	}
	s := &lead.Shift{F: f.Factory, Ctx: ctx, Tell: tell, Exchange: c}
	asks := map[string]factory.Piece{}
	s.Loop = engine.Loop{Book: f.Book, By: factory.Satelle, Worker: factory.Worker, Revisions: f, Every: factory.Every,
		NewID: func() (string, error) { return f.NewID("tsk") }, Machines: f.Scheduling(), Runs: f.RunsSchedule, Names: f.NameOf, Tags: f.TagsAt, Seeks: seeks, Overdue: f.Overdue, Overstays: f.Overstays,
		Presence: func() engine.Presence {
			p, err := f.Presence()
			if err != nil {
				tell("whether a session is there cannot be read, so one counts as there: " + err.Error())
			}
			return p
		},
		May:  func() bool { _, may := f.Role.May(); return may },
		Ends: func() bool { return f.Ends.Load() || f.Role.Draining() },
		Take: func(a engine.Action) (string, []string) {
			began := time.Now()
			who, why, full := f.Assign(ctx, a)
			p, place := f.Pool(), work.PlaceFor(a, f.Held()[f.Me()][a.Item])
			wished := p != nil && p.Wished(f.Root, place, began)
			f.WaitsForPlace(ctx, a, who, full, time.Now())
			f.NotesMachineless(ctx, a, who, why, full)
			if p != nil && !a.NoPlace {
				if of, is := asks[place]; wished {
					asks[place] = work.PieceOf(a)
				} else if !is || of == work.PieceOf(a) {
					delete(asks, place)
					p.Passes(f.Root, place)
				}
			}
			var err error
			if f.TurnOf(a) != "" {
				err = f.LeavesForTurn(a, why)
			} else {
				err = f.Meets(a.Item, why, len(full) != 0, f.lackPlace(ctx, a, full)...)
			}
			if err != nil {
				tell(err.Error())
			}
			return who, f.WithoutShort(full)
		},
		Starts: func(a engine.Action, who string, begin func() (bool, error)) (bool, error) {
			p := f.Pool()
			if p == nil {
				return begin()
			}
			place := work.PlaceFor(a, f.Held()[f.Me()][a.Item])
			if _, away := f.Away(who); away || a.NoPlace || f.MayClear(a) {
				p.Passes(f.Root, place)
				if !away && f.StartsAlone(a) {
					return p.Alone(f.Root, time.Now(), begin)
				}
				return begin()
			}
			delete(asks, place)
			return p.Begins(f.Root, place, time.Now(), begin)
		},
		Passes: func(a engine.Action, r engine.Report) bool {
			if _, away := f.Away(a.Worker); away || r.Left {
				return r.Left
			}
			return f.PassesOn(a)
		},
		Keeps: f.Keeps,
		Code:  func(a engine.Action) (string, error) { return f.Code(ctx, a) },
		Shows: f.Shows,
		Goes:  f.MayRun,
		Had:   func(a engine.Action) (*engine.Report, engine.Action, bool) { return f.Had(ctx, a) },
		Leave: func(jobs []engine.Action) bool {
			if f.Role.Draining() {
				return !slices.ContainsFunc(jobs, f.Does)
			}
			return s.Leave(ctx, jobs)
		},
		Tell: tell,
		At: func(a engine.Action, who string, author engine.Author) (engine.Author, error) {
			return f.AuthorAt(ctx, a, who, author)
		},
		Author: func(a engine.Action) (engine.Author, error) {
			who, err := f.Author(ctx, a)
			if err == nil {
				return who, nil
			}
			var waits engine.Waits
			c, unread := f.Config(ctx)
			w := f.WorkFor(ctx, c, unread, a)
			if errors.As(err, &waits) && placing.Of(w, placing.Words).Why != "" {
				return who, nil
			}
			f.Reasons.Notes(f.Base(), a, cmp.Or(placing.Author(w).Why, err.Error()), false)
			f.Crowd.Leaves(work.PieceOf(a))
			f.Hiring.Notes(work.PieceOf(a), factory.Machineless{Visit: a.Visit})
			if errors.As(err, &waits) || a.Kind == engine.KindAgent && f.Keeps(a.Item) {
				if err := f.Meets(a.Item, err.Error(), false); err != nil {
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
	if why, _ := f.PacedBy(c, a); why != "" {
		return nil
	}
	return full
}
