package work

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"sync"
	"time"

	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/ledger"
)

const Swept = time.Minute

func (f *Factory) Pushes(id, commit string) { f.Pushed.Store(factory.Shared(id, commit), id) }

func (f *Factory) HasPushed(id, commit string) bool {
	_, has := f.Pushed.Load(factory.Shared(id, commit))
	return has
}

func (f *Factory) Brings(ctx context.Context, p factory.Place, commit string) error {
	if !p.HasCommits() {
		return f.SendFiles(ctx, p, commit)
	}
	return f.minds(ctx, "the commits of "+p.ID+" at the git remote of "+factory.RepositoryOf(p.Name), factory.Stuck{Item: p.ID, Name: p.Name, Repository: p.Repository, Sends: true, Try: func(ctx context.Context) error {
		return p.Publish(ctx, commit)
	}})
}

func (f *Factory) fetched(ctx context.Context, p factory.Place, id, commit string) error {
	err := p.Repository.Fetch(ctx, id, commit)
	f.Notes(ctx, commitsOf(id, p.Name), factory.Stuck{Item: p.ID, Name: p.Name, Repository: p.Repository, Try: func(ctx context.Context) error {
		now := commit
		if id == p.ID {
			it, err := f.Item(id)
			if err != nil {
				return err
			}
			now = it.Revision.ID
		}
		return p.Repository.Fetch(ctx, id, now)
	}}, err)
	return err
}

func (f *Factory) Publish(ctx context.Context, id string) {
	p, err := f.Place(ctx, id)
	if err != nil || !p.HasCommits() {
		return
	}
	it, err := f.Item(id)
	if err != nil {
		return
	}
	head := p.Commit(ctx, "HEAD")
	if stays, _, err := p.StaysHere(ctx, head, it.Revision.ID); stays || err != nil {
		return
	}
	if head != "" && p.Publish(ctx, head) == nil {
		f.Pushes(id, head)
	}
}

func (f *Factory) Bring(ctx context.Context, p factory.Place, a engine.Action) error {
	if err := f.fetched(ctx, p, a.Item, a.Revision.ID); err != nil {
		return err
	}
	for _, c := range a.Carries {
		if err := f.fetched(ctx, p, c.Item, c.Revision.ID); err != nil {
			return err
		}
	}
	if err := f.bringDraft(ctx, a.Item); err != nil {
		return err
	}
	p, err := f.Made(ctx, a.Item)
	if err != nil {
		return err
	}
	return f.align(ctx, p, a.Revision, true, false, false)
}

func (f *Factory) Newest(ctx context.Context, a engine.Action) (engine.Action, error) {
	p, err := f.Place(ctx, a.Item)
	if err != nil {
		return a, ctx.Err()
	}
	if !p.HasCommits() {
		if p, err = f.Made(ctx, a.Item); err == nil {
			defer f.Steady(p.ID)()
			_, err = f.filesAt(ctx, p, a.Revision, true, false)
		}
		return a, err
	}
	remote, alone := p.Repository.Remote(ctx)
	if ctx.Err() != nil {
		return a, ctx.Err()
	}
	if alone == nil {
		if err := f.fetched(ctx, p, p.ID, a.Revision.ID); err != nil {
			return a, fmt.Errorf("the work of %s goes on from %s, which this machine does not hold: %w", p.ID, a.Revision.ID, err)
		}
	}
	if p, err = f.Made(ctx, a.Item); err != nil {
		return a, ctx.Err()
	}
	fresh := "refs/satelle/new/" + p.ID
	if alone == nil {
		err = p.Repository.Latest(ctx, remote, fresh)
		f.NotesNewest(ctx, p.ID, p.Name, p.Repository, err)
	}
	defer f.Steady(p.ID)()
	if alone != nil {
		_, judged, err := p.Judged(ctx, p.ID)
		if err == nil && (judged != "" || len(f.GatesBeforePush(a)) != 0) {
			err = f.align(ctx, p, a.Revision, false, true, false)
		}
		if err != nil {
			return a, err
		}
		return a, p.Drop(ctx, p.RemoteTip())
	}
	if err := f.align(ctx, p, a.Revision, false, true, false); err != nil {
		return a, err
	}
	if err != nil {
		return a, fmt.Errorf("the newest commit of branch %s of repository %s is not known, and its remote %s is asked again: %w", p.Repository.Branch, p.Name, remote, err)
	}
	tip := p.Commit(ctx, fresh)
	if tip == "" {
		return a, cmp.Or(ctx.Err(), fmt.Errorf("branch %s of remote %s of repository %s is at no commit", p.Repository.Branch, remote, p.Name))
	}
	set := fmt.Sprintf("update %s %s\ndelete %s\n", p.RemoteTip(), tip, fresh)
	moves := p.Commit(ctx, "HEAD") == p.Ref(ctx, p.Base()) && p.Ref(ctx, p.Start(a.Visit)) == ""
	if moves {
		fixed, err := f.Fixed(p.ID)
		if err != nil {
			return a, err
		}
		moves = !fixed
	}
	if err := ctx.Err(); err != nil {
		return a, err
	}
	if !moves {
		_, err := p.Feed(ctx, set, "update-ref", "--stdin")
		return a, err
	}
	if _, err := p.Git(ctx, "symbolic-ref", "HEAD", "refs/heads/"+p.Branch()); err != nil {
		return a, err
	}
	set += fmt.Sprintf("update %s %s\nupdate refs/heads/%s %s\nupdate %s %s\n", p.Base(), tip, p.Branch(), tip, p.At(), a.Revision.ID)
	if _, err := p.Feed(ctx, set, "update-ref", "--stdin"); err != nil {
		return a, err
	}
	f.At.Delete(p.ID)
	f.Seen.Delete(p.ID)
	a.Revision = engine.Revision{ID: tip, Base: tip}
	return a, p.Restore(ctx)
}

func (f *Factory) Steady(id string) (free func()) {
	found, _ := f.Turns.LoadOrStore(id, &Turn{})
	t := found.(*Turn)
	t.refs.Lock()
	return t.refs.Unlock
}

func (f *Factory) Fixed(id string) (bool, error) {
	events, err := f.Log(id)
	if err != nil {
		return false, err
	}
	var flow engine.Workflow
	f.Book.View(func(applied engine.Applied, state engine.State) {
		if it := state.Items[id]; it != nil && applied.Sets[it.Version] != nil {
			flow = applied.Sets[it.Version].Workflows[it.Workflow]
		}
	})
	var rests []string
	var first, passed string
	early := func(step string) bool {
		return first != "" && (step == first || step == flow.Place() || flow.Before(step))
	}
	kinds := map[int]engine.Kind{}
	for _, e := range events {
		var said struct {
			Kind                                   engine.Kind
			Verdict                                engine.Verdict
			Attempt                                int
			Gate, Workflow, Queue, Step, To, Cause string
			Schedule                               string
		}
		switch e.Operation {
		case engine.OpCreated, engine.OpTried, engine.OpReworded, engine.OpStarted, engine.OpFinished, engine.OpMoved, engine.OpAdopted:
			if err := json.Unmarshal([]byte(e.Evidence), &said); err != nil {
				return false, err
			}
		}
		if said.Gate != "" {
			continue
		}
		switch e.Operation {
		case engine.OpCreated, engine.OpTried:
			if said.Queue == "" && said.Schedule == "" {
				first = e.Station
			}
		case engine.OpReworded:
			if said.Workflow != "" {
				rests, passed, first = nil, "", e.Station
			}
		case engine.OpStarted:
			kinds[said.Attempt], passed = said.Kind, ""
		case engine.OpFinished:
			passed = ""
			if said.Verdict == engine.Passed && kinds[said.Attempt] != engine.KindPerson && !early(e.Station) {
				passed = e.Station
			}
		case engine.OpMoved, engine.OpAdopted:
			if said.Cause == engine.CausePass && passed != "" && passed == said.Step {
				rests = append(rests, passed)
			}
			if i := slices.Index(rests, said.To); i >= 0 {
				rests = rests[:i]
			}
			if early(said.To) {
				rests = nil
			}
			passed = ""
		}
	}
	return len(rests) != 0, nil
}

func (f *Factory) caughtUp(ctx context.Context, a engine.Action) error {
	p, err := f.Place(ctx, a.Item)
	if err != nil || !p.HasCommits() {
		return err
	}
	defer f.Steady(p.ID)()
	head := p.Commit(ctx, "HEAD")
	if head == "" || head == a.Revision.ID || head != p.Ref(ctx, p.RemoteTip()) {
		return nil
	}
	defer f.Seen.Delete(p.ID)
	return p.Rebase(ctx, head)
}

type Aligned struct {
	Revision string
	settled  int
}

func (f *Factory) lastAt(ctx context.Context, p factory.Place) Aligned {
	if found, ok := f.At.Load(p.ID); ok {
		return found.(Aligned)
	}
	return Aligned{p.Ref(ctx, p.At()), -1}
}

func (f *Factory) align(ctx context.Context, p factory.Place, to engine.Revision, given, held, own bool) error {
	if !p.HasCommits() {
		return nil
	}
	crosses := !p.Follows(ctx)
	if err := ctx.Err(); err != nil {
		return err
	}
	if to.ID == "" {
		var err error
		if crosses {
			to.ID, err = p.Tip(ctx)
			to.Base = to.ID
		} else if !own {
			to, err = p.Before(ctx)
		}
		if err != nil || to.ID == "" {
			return err
		}
	}
	found, _ := f.Turns.LoadOrStore(p.ID, &Turn{})
	t := found.(*Turn)
	if given {
		t.refs.Lock()
		defer t.refs.Unlock()
	}
	at, now := f.lastAt(ctx, p), Aligned{to.ID, f.Settled(p.ID)}
	head := p.Commit(ctx, "HEAD")
	if head == to.ID && !crosses {
		if at != now {
			free := held || t.Work.TryLock()
			if free && !held {
				defer t.Work.Unlock()
			}
			if err := f.mark(ctx, p, at, now, free); err != nil {
				return err
			}
		}
		if !given && at.Revision == to.ID {
			return nil
		}
		f.Seen.Delete(p.ID)
		return p.Rebase(ctx, to.Base)
	}
	stays, step := false, ""
	if !own {
		var err error
		if stays, step, err = p.StaysHere(ctx, head, to.ID); err != nil {
			return err
		}
	}
	if !stays && !crosses && (p.Within(ctx, to.ID, head) || !given && (at.Revision == to.ID || at.Revision == "" && !f.Role.Many())) {
		if elsewhere, err := f.elsewhere(p, at.Revision); err != nil || !elsewhere {
			return err
		}
	}
	if given {
		t.refs.Unlock()
		t.Work.Lock()
		t.refs.Lock()
	} else if !held && !t.Work.TryLock() {
		return fmt.Errorf("%s is at %s, and work on another revision is still being stopped here", p.ID, to.ID)
	}
	if !held {
		defer t.Work.Unlock()
	}
	f.Seen.Delete(p.ID)
	if step != "" {
		if err := f.keepsUnjudged(ctx, p, step, head); err != nil {
			return err
		}
	}
	if err := f.setsTo(ctx, p, to, at, now); err != nil || !crosses {
		return err
	}
	return p.Crosses(ctx)
}

func (f *Factory) setsTo(ctx context.Context, p factory.Place, to engine.Revision, at, now Aligned) error {
	if err := p.Unlock(ctx); err != nil {
		return err
	}
	if err := p.Drop(ctx, "refs/satelle/start/"+p.ID+"/"); err != nil {
		return err
	}
	if err := f.resets(ctx, p, to.ID); err != nil {
		return err
	}
	if err := f.mark(ctx, p, at, now, true); err != nil {
		return err
	}
	return p.Rebase(ctx, to.Base)
}

func (f *Factory) setsBack(ctx context.Context, a engine.Action) error {
	p, err := f.Place(ctx, a.Item)
	if err != nil || a.Revision.ID == "" || !p.Ready() || f.HasWork(ctx, p, a.Revision.ID) != nil {
		return ctx.Err()
	}
	defer f.Steady(p.ID)()
	f.Seen.Delete(p.ID)
	return f.setsTo(ctx, p, a.Revision, f.lastAt(ctx, p), Aligned{a.Revision.ID, f.Settled(p.ID)})
}

func GateAgain(a engine.Action) bool {
	return a.Gate != "" && a.Second != nil && a.Kind == engine.KindCommand
}

func (f *Factory) HeadBack(ctx context.Context, a engine.Action, to engine.Revision) error {
	if a.Kind == engine.KindCold || to.ID == "" {
		return nil
	}
	p, err := f.Place(ctx, a.Item)
	if err != nil {
		return err
	}
	if !p.HasCommits() {
		defer f.filesAlone(a)()
		defer f.Steady(p.ID)()
		return f.laysOut(ctx, p, to.ID)
	}
	defer f.Steady(p.ID)()
	f.Seen.Delete(p.ID)
	if p.Commit(ctx, "HEAD") == to.ID {
		return nil
	}
	if err := f.leaves(ctx, p, to.ID); err != nil {
		return err
	}
	for _, args := range [][]string{{"symbolic-ref", "HEAD", "refs/heads/" + p.Branch()}, {"update-ref", "refs/heads/" + p.Branch(), to.ID}} {
		if _, err := p.Git(ctx, args...); err != nil {
			return err
		}
	}
	if err := p.Rebase(ctx, to.Base); err != nil {
		return err
	}
	return f.cleans(ctx, p, a.Visit)
}

func (f *Factory) cleans(ctx context.Context, p factory.Place, visit int) error {
	found, _ := f.Turns.LoadOrStore(p.ID, &Turn{})
	t := found.(*Turn)
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.commands != 0 || p.Ref(ctx, p.Start(visit)) != "" {
		return nil
	}
	return p.Restore(ctx)
}

func (f *Factory) resets(ctx context.Context, p factory.Place, to string) error {
	if !p.HasCommits() {
		return f.laysOut(ctx, p, to)
	}
	if err := f.leaves(ctx, p, to); err != nil {
		return err
	}
	for _, args := range [][]string{{"symbolic-ref", "HEAD", "refs/heads/" + p.Branch()}, {"reset", "--quiet", "--hard", to}, {"clean", "--quiet", "-d", "--force", "--force"}} {
		if _, err := p.Git(ctx, args...); err != nil {
			return err
		}
	}
	return nil
}

func (f *Factory) Returns(ctx context.Context, p factory.Place, to engine.Revision) error {
	found, _ := f.Turns.LoadOrStore(p.ID, &Turn{})
	t := found.(*Turn)
	t.Work.Lock()
	defer t.Work.Unlock()
	defer f.Steady(p.ID)()
	f.Seen.Delete(p.ID)
	if err := errors.Join(p.Unlock(ctx), f.resets(ctx, p, to.ID)); err != nil {
		return err
	}
	return p.Rebase(ctx, to.Base)
}

func (f *Factory) mark(ctx context.Context, p factory.Place, at, now Aligned, free bool) error {
	last, err := f.Store.Last()
	if err != nil {
		return err
	}
	events, err := f.Store.Read(max(last, 1) - 1)
	if err != nil {
		return err
	}
	sequence, hash := ledger.Head(events)
	if !free || p.HasCommits() && p.Commit(ctx, "HEAD") != now.Revision {
		now.settled, sequence, hash = -1, 0, ""
	}
	if now.settled >= 0 || at.Revision == "" && !factory.Exists(p.Known()) {
		if err := factory.WriteFile(p.Known(), fmt.Sprintln(sequence, hash)); err != nil {
			return err
		}
	}
	if at.Revision != now.Revision {
		if _, err := p.Git(ctx, "update-ref", p.At(), now.Revision); err != nil {
			return err
		}
	}
	f.At.Store(p.ID, now)
	return nil
}

func (f *Factory) elsewhere(p factory.Place, at string) (bool, error) {
	data, err := os.ReadFile(p.Known())
	if errors.Is(err, os.ErrNotExist) {
		if at != "" {
			return false, nil
		}
	} else if err != nil {
		return false, err
	}
	var known uint64
	var hash string
	fmt.Sscan(string(data), &known, &hash)
	if known != 0 {
		last, err := f.Store.One(known - 1)
		if err != nil {
			return false, err
		}
		if last.Hash != hash {
			known = 0
		}
	}
	events, err := f.Store.About(p.ID)
	if err != nil {
		return false, err
	}
	workers := map[int]string{}
	for _, e := range events {
		if e.Operation != engine.OpStarted && !engine.EndsWork(e) {
			continue
		}
		var said struct {
			Gate, Worker string
			Attempt      int
		}
		if err := json.Unmarshal([]byte(e.Evidence), &said); err != nil {
			return false, err
		}
		if said.Gate != "" {
			continue
		}
		if e.Operation == engine.OpStarted {
			workers[said.Attempt] = said.Worker
		} else if _, away := f.Away(workers[said.Attempt]); away && e.Sequence > known {
			return true, nil
		}
	}
	return false, nil
}

func (f *Factory) leaves(ctx context.Context, p factory.Place, to string) error {
	tips := []string{p.Commit(ctx, "HEAD"), p.Commit(ctx, "refs/heads/"+p.Branch())}
	for _, tip := range slices.Compact(tips) {
		if tip == "" {
			continue
		}
		alone, err := p.Line(ctx, "rev-list", "--max-count=1", tip, "--not", to, "--exclude=refs/heads/"+p.Branch(), "--exclude=refs/satelle/*/"+p.ID, "--glob=refs/*")
		if err != nil {
			return err
		}
		if alone == "" {
			continue
		}
		if _, err := p.Git(ctx, "update-ref", p.Left(tip), tip); err != nil {
			return err
		}
		f.Say(fmt.Sprintf("the worktree of %s is reset to %s of the ledger, and commit %s that it leaves is kept as %s", p.ID, to, tip, p.Left(tip)))
	}
	return nil
}

type saved struct {
	factory.Place
	Revision string
	held     bool
}

func (s saved) Ref() string { return factory.Shared(s.ID, s.Revision) }

func (f *Factory) Ended(id string) (revision string, ended bool) {
	f.Book.View(func(_ engine.Applied, state engine.State) {
		if it := state.Items[id]; it != nil && it.Ended {
			revision, ended = it.Revision.ID, true
		}
	})
	return revision, ended
}

func (f *Factory) Forgets() {
	for _, of := range []*sync.Map{&f.Got, &f.Absent, &f.Unpushed, &f.Waits} {
		of.Range(func(id, _ any) bool {
			if _, over := f.Ended(id.(string)); over {
				of.Delete(id)
			}
			return true
		})
	}
	f.Pushed.Range(func(at, id any) bool {
		if _, over := f.Ended(id.(string)); over {
			f.Pushed.Delete(at)
		}
		return true
	})
	f.Tried.Range(func(of, _ any) bool {
		if _, over := f.Ended(of.(factory.Piece).Item); over {
			f.Tried.Delete(of)
		}
		return true
	})
	f.Reasons.forgets(f)
}

type endings struct {
	restarts uint64
	seen     int
}

func (e *endings) next(f *Factory) (items []engine.Item) {
	restarts := f.Restarts.Load()
	if restarts != e.restarts {
		*e = endings{restarts: restarts}
	}
	f.Book.View(func(_ engine.Applied, state engine.State) {
		for _, end := range state.Ends[min(e.seen, len(state.Ends)):] {
			if it := state.Items[end.ID]; it.Ended {
				items = append(items, *it)
			}
		}
		e.seen = len(state.Ends)
	})
	return items
}

func (f *Factory) Unsettled() (live []saved) {
	f.Book.View(func(_ engine.Applied, state engine.State) {
		for _, id := range state.Live {
			if it := state.Items[id]; it.Revision.ID != "" {
				live = append(live, saved{Place: factory.Place{ID: id}, Revision: it.Revision.ID})
			}
		}
	})
	return slices.DeleteFunc(live, func(s saved) bool {
		at, _ := f.Got.Load(s.ID)
		until, ok := f.Paused.Load(s.Ref())
		return at == s.Revision || ok && time.Now().Before(until.(time.Time))
	})
}

func (f *Factory) ShareWork(ctx context.Context, tell func(string), beside func(func())) {
	f.Forgets()
	_, prime := f.Role.May()
	rounds := map[string][]saved{}
	for _, s := range f.Unsettled() {
		p, err := f.Place(ctx, s.ID)
		if err == nil && !p.HasCommits() {
			continue
		}
		if err == nil {
			_, err = p.Repository.Remote(ctx)
			err = errors.Join(err, p.Repository.There(ctx))
			s.held = err == nil && p.Repository.Tree().Commit(ctx, s.Revision) != ""
		}
		if err != nil || !s.held && !prime {
			f.Unpushed.Store(s.ID, s.Revision)
			f.Paused.Store(s.Ref(), time.Now().Add(factory.Again))
			continue
		}
		s.Place = p
		f.Paused.Store(s.Ref(), time.Now().Add(factory.Pause))
		rounds[p.Name] = append(rounds[p.Name], s)
	}
	for _, round := range rounds {
		beside(func() { f.shareRound(ctx, round, tell, beside) })
	}
}

func (f *Factory) shareRound(ctx context.Context, round []saved, tell func(string), beside func(func())) {
	r := round[0].Repository
	remote, err := r.Remote(ctx)
	var there map[string]string
	if err == nil {
		err = f.minds(ctx, "the shared branches of "+factory.RepositoryOf(round[0].Name), factory.Stuck{Name: round[0].Name, Repository: r, Try: func(ctx context.Context) (err error) {
			there, err = r.Tree().AllShared(ctx, remote)
			return err
		}})
	}
	for _, s := range round {
		if err != nil {
			f.SharedNow(ctx, s, err, false, tell)
			continue
		}
		beside(func() {
			at := there[s.Ref()] == s.Revision
			var err error
			switch {
			case s.held && !at:
				err = f.Brings(ctx, s.Place, s.Revision)
			case !s.held:
				if err = r.Fetch(ctx, s.ID, s.Revision); err != nil && !at {
					err = errors.New("neither this machine nor the git remote has it")
				}
			}
			f.SharedNow(ctx, s, err, !at, tell)
		})
	}
}

func (f *Factory) SharedNow(ctx context.Context, s saved, err error, missing bool, tell func(string)) {
	if ctx.Err() != nil {
		return
	}
	failed := false
	f.Book.View(func(_ engine.Applied, state engine.State) {
		if it := state.Items[s.ID]; it == nil || it.Ended || it.Revision.ID != s.Revision {
			return
		}
		if err == nil {
			f.Pushes(s.ID, s.Revision)
			f.Got.Store(s.ID, s.Revision)
			f.Paused.Delete(s.Ref())
			f.Absent.Delete(s.ID)
			f.Unpushed.Delete(s.ID)
			return
		}
		at, _ := f.Got.Load(s.ID)
		if failed = at != s.Revision; failed {
			f.Unpushed.Store(s.ID, s.Revision)
		}
		if failed && missing {
			f.Absent.Store(s.ID, s.Revision)
		}
	})
	if failed {
		tell(fmt.Sprintf("revision %s of %s is not shared with the git remote: %v", s.Revision, s.ID, err))
	}
}

func (f *Factory) Exchange(ctx context.Context, tell func(string)) {
	f.shareTrials(ctx, tell)
	if time.Since(f.Swept) < Swept {
		return
	}
	f.Swept = time.Now()
	if err := f.SweepTrials(ctx); err != nil && ctx.Err() == nil {
		tell("the commits of ended trials stay at the git remote: " + err.Error())
	}
	c, err := f.Config(ctx)
	if err != nil {
		return
	}
	defer f.Forgets()
	for _, r := range c.Repositories {
		if err := r.Sweep(ctx, f.Ended); err != nil && ctx.Err() == nil {
			tell("the branches of ended items stay at the git remote: " + err.Error())
		}
	}
}
