package host

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/query"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/ledger"
)

const (
	bringing = 5 * time.Minute
	pause    = 30 * time.Second
	swept    = time.Minute
)

func (r Repository) remote(ctx context.Context) (string, error) {
	name, _ := r.tree().line(ctx, "config", "branch."+r.preferred()+".remote")
	name = cmp.Or(name, "origin")
	if name != "." {
		if _, err := r.tree().line(ctx, "remote", "get-url", name); err == nil {
			return name, nil
		}
	}
	return "", fmt.Errorf("%s has no git remote for branch %s", r.Path, r.preferred())
}

func shared(id, commit string) string { return fmt.Sprintf("refs/heads/satelle/%s.%.12s", id, commit) }

func (f *Factory) pushes(id, commit string) { f.pushed.Store(shared(id, commit), id) }

func (f *Factory) hasPushed(id, commit string) bool {
	_, has := f.pushed.Load(shared(id, commit))
	return has
}

func (p place) publish(ctx context.Context, commit string) error {
	remote, err := p.repository.remote(ctx)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, bringing)
	defer cancel()
	_, err = p.repository.tree().git(ctx, "push", "--quiet", remote, commit+":"+shared(p.id, commit))
	return err
}

func (f *Factory) brings(ctx context.Context, p place, commit string) error {
	if !p.hasCommits() {
		return f.sendFiles(ctx, p, commit)
	}
	return f.minds(ctx, "the commits of "+p.id+" at the git remote of "+repositoryOf(p.name), stuck{item: p.id, name: p.name, repository: p.repository, sends: true, try: func(ctx context.Context) error {
		return p.publish(ctx, commit)
	}})
}

func (r Repository) fetch(ctx context.Context, id, commit string) error {
	if commit == "" || r.tree().commit(ctx, commit) != "" {
		return nil
	}
	remote, err := r.remote(ctx)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, bringing)
	defer cancel()
	_, err = r.tree().git(ctx, "fetch", "--quiet", "--keep", "--no-tags", "--no-write-fetch-head", remote, "+"+shared(id, commit)+":refs/satelle/got/"+id)
	if err != nil && r.tree().commit(ctx, commit) == "" {
		r.latest(ctx, remote, "refs/satelle/landed/"+id)
	}
	if err != nil && r.tree().commit(ctx, commit) != "" {
		return nil
	}
	return err
}

func (f *Factory) fetched(ctx context.Context, p place, id, commit string) error {
	err := p.repository.fetch(ctx, id, commit)
	f.notes(ctx, commitsOf(id, p.name), stuck{item: p.id, name: p.name, repository: p.repository, try: func(ctx context.Context) error {
		now := commit
		if id == p.id {
			it, err := f.item(id)
			if err != nil {
				return err
			}
			now = it.Revision.ID
		}
		return p.repository.fetch(ctx, id, now)
	}}, err)
	return err
}

func (f *Factory) publish(ctx context.Context, id string) {
	p, err := f.place(ctx, id)
	if err != nil || !p.hasCommits() {
		return
	}
	it, err := f.item(id)
	if err != nil {
		return
	}
	head := p.commit(ctx, "HEAD")
	if stays, _, err := p.staysHere(ctx, head, it.Revision.ID); stays || err != nil {
		return
	}
	if head != "" && p.publish(ctx, head) == nil {
		f.pushes(id, head)
	}
}

func (f *Factory) bring(ctx context.Context, p place, a engine.Action) error {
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
	p, err := f.made(ctx, a.Item)
	if err != nil {
		return err
	}
	return f.align(ctx, p, a.Revision, true, false, false)
}

func (p place) at() string { return "refs/satelle/at/" + p.id }

func (p place) left(commit string) string { return "refs/satelle/left/" + p.id + "/" + commit }

func (p place) remoteTip() string { return "refs/satelle/tip/" + p.id }

func (p place) onto(ctx context.Context) string {
	if p.ref(ctx, p.remoteTip()) != "" {
		return p.remoteTip()
	}
	return "refs/heads/" + p.repository.Branch
}

func (f *Factory) newest(ctx context.Context, a engine.Action) (engine.Action, error) {
	p, err := f.place(ctx, a.Item)
	if err != nil {
		return a, ctx.Err()
	}
	if !p.hasCommits() {
		if p, err = f.made(ctx, a.Item); err == nil {
			defer f.steady(p.id)()
			_, err = f.filesAt(ctx, p, a.Revision, true, false)
		}
		return a, err
	}
	remote, alone := p.repository.remote(ctx)
	if ctx.Err() != nil {
		return a, ctx.Err()
	}
	if alone == nil {
		if err := f.fetched(ctx, p, p.id, a.Revision.ID); err != nil {
			return a, fmt.Errorf("the work of %s goes on from %s, which this machine does not hold: %w", p.id, a.Revision.ID, err)
		}
	}
	if p, err = f.made(ctx, a.Item); err != nil {
		return a, ctx.Err()
	}
	fresh := "refs/satelle/new/" + p.id
	if alone == nil {
		err = p.repository.latest(ctx, remote, fresh)
		f.notesNewest(ctx, p.id, p.name, p.repository, err)
	}
	defer f.steady(p.id)()
	if alone != nil {
		_, judged, err := p.judged(ctx, p.id)
		if err == nil && (judged != "" || len(f.gatesBeforePush(a)) != 0) {
			err = f.align(ctx, p, a.Revision, false, true, false)
		}
		if err != nil {
			return a, err
		}
		return a, p.drop(ctx, p.remoteTip())
	}
	if err := f.align(ctx, p, a.Revision, false, true, false); err != nil {
		return a, err
	}
	if err != nil {
		return a, fmt.Errorf("the newest commit of branch %s of repository %s is not known, and its remote %s is asked again: %w", p.repository.Branch, p.name, remote, err)
	}
	tip := p.commit(ctx, fresh)
	if tip == "" {
		return a, cmp.Or(ctx.Err(), fmt.Errorf("branch %s of remote %s of repository %s is at no commit", p.repository.Branch, remote, p.name))
	}
	set := fmt.Sprintf("update %s %s\ndelete %s\n", p.remoteTip(), tip, fresh)
	moves := p.commit(ctx, "HEAD") == p.ref(ctx, p.base()) && p.ref(ctx, p.start(a.Visit)) == ""
	if moves {
		fixed, err := f.fixed(p.id)
		if err != nil {
			return a, err
		}
		moves = !fixed
	}
	if err := ctx.Err(); err != nil {
		return a, err
	}
	if !moves {
		_, err := p.feed(ctx, set, "update-ref", "--stdin")
		return a, err
	}
	if _, err := p.git(ctx, "symbolic-ref", "HEAD", "refs/heads/"+p.branch()); err != nil {
		return a, err
	}
	set += fmt.Sprintf("update %s %s\nupdate refs/heads/%s %s\nupdate %s %s\n", p.base(), tip, p.branch(), tip, p.at(), a.Revision.ID)
	if _, err := p.feed(ctx, set, "update-ref", "--stdin"); err != nil {
		return a, err
	}
	f.at.Delete(p.id)
	f.seen.Delete(p.id)
	a.Revision = engine.Revision{ID: tip, Base: tip}
	return a, p.restore(ctx)
}

func (f *Factory) steady(id string) (free func()) {
	found, _ := f.turns.LoadOrStore(id, &turn{})
	t := found.(*turn)
	t.refs.Lock()
	return t.refs.Unlock
}

func (r Repository) latest(ctx context.Context, remote, to string) error {
	limit := gitLimit()
	asked, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	_, err := r.tree().git(asked, "fetch", "--quiet", "--keep", "--no-tags", "--no-write-fetch-head", "--no-recurse-submodules", "--refmap=", remote,
		"+refs/heads/"+r.Branch+":"+to)
	if err != nil && ctx.Err() == nil && asked.Err() != nil {
		return gitFault(fmt.Sprintf("there was no answer within %s", limit))
	}
	return err
}

func (f *Factory) fixed(id string) (bool, error) {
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
	p, err := f.place(ctx, a.Item)
	if err != nil || !p.hasCommits() {
		return err
	}
	defer f.steady(p.id)()
	head := p.commit(ctx, "HEAD")
	if head == "" || head == a.Revision.ID || head != p.ref(ctx, p.remoteTip()) {
		return nil
	}
	defer f.seen.Delete(p.id)
	return p.rebase(ctx, head)
}

func (p place) known() string { return p.dir + ".known" }

type aligned struct {
	revision string
	settled  int
}

func (f *Factory) settled(id string) (n int) {
	f.Book.View(func(_ engine.Applied, state engine.State) {
		if it := state.Items[id]; it != nil {
			n = it.Tries[""]
			if _, working := it.Open[""]; working {
				n--
			}
		}
	})
	return n
}

func (f *Factory) lastAt(ctx context.Context, p place) aligned {
	if found, ok := f.at.Load(p.id); ok {
		return found.(aligned)
	}
	return aligned{p.ref(ctx, p.at()), -1}
}

func (f *Factory) align(ctx context.Context, p place, to engine.Revision, given, held, own bool) error {
	if !p.hasCommits() {
		return nil
	}
	crosses := !p.follows(ctx)
	if err := ctx.Err(); err != nil {
		return err
	}
	if to.ID == "" {
		var err error
		if crosses {
			to.ID, err = p.tip(ctx)
			to.Base = to.ID
		} else if !own {
			to, err = p.before(ctx)
		}
		if err != nil || to.ID == "" {
			return err
		}
	}
	found, _ := f.turns.LoadOrStore(p.id, &turn{})
	t := found.(*turn)
	if given {
		t.refs.Lock()
		defer t.refs.Unlock()
	}
	at, now := f.lastAt(ctx, p), aligned{to.ID, f.settled(p.id)}
	head := p.commit(ctx, "HEAD")
	if head == to.ID && !crosses {
		if at != now {
			free := held || t.work.TryLock()
			if free && !held {
				defer t.work.Unlock()
			}
			if err := f.mark(ctx, p, at, now, free); err != nil {
				return err
			}
		}
		if !given && at.revision == to.ID {
			return nil
		}
		f.seen.Delete(p.id)
		return p.rebase(ctx, to.Base)
	}
	stays, step := false, ""
	if !own {
		var err error
		if stays, step, err = p.staysHere(ctx, head, to.ID); err != nil {
			return err
		}
	}
	if !stays && !crosses && (p.within(ctx, to.ID, head) || !given && (at.revision == to.ID || at.revision == "" && !f.role.many())) {
		if elsewhere, err := f.elsewhere(p, at.revision); err != nil || !elsewhere {
			return err
		}
	}
	if given {
		t.refs.Unlock()
		t.work.Lock()
		t.refs.Lock()
	} else if !held && !t.work.TryLock() {
		return fmt.Errorf("%s is at %s, and work on another revision is still being stopped here", p.id, to.ID)
	}
	if !held {
		defer t.work.Unlock()
	}
	f.seen.Delete(p.id)
	if step != "" {
		if err := f.keepsUnjudged(ctx, p, step, head); err != nil {
			return err
		}
	}
	if err := f.setsTo(ctx, p, to, at, now); err != nil || !crosses {
		return err
	}
	return p.crosses(ctx)
}

func (f *Factory) setsTo(ctx context.Context, p place, to engine.Revision, at, now aligned) error {
	if err := p.unlock(ctx); err != nil {
		return err
	}
	if err := p.drop(ctx, "refs/satelle/start/"+p.id+"/"); err != nil {
		return err
	}
	if err := f.resets(ctx, p, to.ID); err != nil {
		return err
	}
	if err := f.mark(ctx, p, at, now, true); err != nil {
		return err
	}
	return p.rebase(ctx, to.Base)
}

func (f *Factory) setsBack(ctx context.Context, a engine.Action) error {
	p, err := f.place(ctx, a.Item)
	if err != nil || a.Revision.ID == "" || !p.ready() || f.hasWork(ctx, p, a.Revision.ID) != nil {
		return ctx.Err()
	}
	defer f.steady(p.id)()
	f.seen.Delete(p.id)
	return f.setsTo(ctx, p, a.Revision, f.lastAt(ctx, p), aligned{a.Revision.ID, f.settled(p.id)})
}

func gateAgain(a engine.Action) bool {
	return a.Gate != "" && a.Second != nil && a.Kind == engine.KindCommand
}

func (f *Factory) headBack(ctx context.Context, a engine.Action, to engine.Revision) error {
	if a.Kind == engine.KindCold || to.ID == "" {
		return nil
	}
	p, err := f.made(ctx, a.Item)
	if err != nil {
		return err
	}
	if !p.hasCommits() {
		defer f.filesAlone(a)()
		defer f.steady(p.id)()
		return f.laysOut(ctx, p, to.ID)
	}
	defer f.steady(p.id)()
	f.seen.Delete(p.id)
	if p.commit(ctx, "HEAD") == to.ID {
		return nil
	}
	if err := f.leaves(ctx, p, to.ID); err != nil {
		return err
	}
	for _, args := range [][]string{{"symbolic-ref", "HEAD", "refs/heads/" + p.branch()}, {"update-ref", "refs/heads/" + p.branch(), to.ID}} {
		if _, err := p.git(ctx, args...); err != nil {
			return err
		}
	}
	if err := p.rebase(ctx, to.Base); err != nil {
		return err
	}
	return f.cleans(ctx, p, a.Visit)
}

func (f *Factory) cleans(ctx context.Context, p place, visit int) error {
	found, _ := f.turns.LoadOrStore(p.id, &turn{})
	t := found.(*turn)
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.commands != 0 || p.ref(ctx, p.start(visit)) != "" {
		return nil
	}
	return p.restore(ctx)
}

func (f *Factory) resets(ctx context.Context, p place, to string) error {
	if !p.hasCommits() {
		return f.laysOut(ctx, p, to)
	}
	if err := f.leaves(ctx, p, to); err != nil {
		return err
	}
	for _, args := range [][]string{{"symbolic-ref", "HEAD", "refs/heads/" + p.branch()}, {"reset", "--quiet", "--hard", to}, {"clean", "--quiet", "-d", "--force", "--force"}} {
		if _, err := p.git(ctx, args...); err != nil {
			return err
		}
	}
	return nil
}

func (f *Factory) returns(ctx context.Context, p place, to engine.Revision) error {
	found, _ := f.turns.LoadOrStore(p.id, &turn{})
	t := found.(*turn)
	t.work.Lock()
	defer t.work.Unlock()
	defer f.steady(p.id)()
	f.seen.Delete(p.id)
	if err := errors.Join(p.unlock(ctx), f.resets(ctx, p, to.ID)); err != nil {
		return err
	}
	return p.rebase(ctx, to.Base)
}

func (f *Factory) mark(ctx context.Context, p place, at, now aligned, free bool) error {
	last, err := f.store.last()
	if err != nil {
		return err
	}
	events, err := f.store.Read(max(last, 1) - 1)
	if err != nil {
		return err
	}
	sequence, hash := ledger.Head(events)
	if !free || p.hasCommits() && p.commit(ctx, "HEAD") != now.revision {
		now.settled, sequence, hash = -1, 0, ""
	}
	if now.settled >= 0 || at.revision == "" && !exists(p.known()) {
		if err := writeFile(p.known(), fmt.Sprintln(sequence, hash)); err != nil {
			return err
		}
	}
	if at.revision != now.revision {
		if _, err := p.git(ctx, "update-ref", p.at(), now.revision); err != nil {
			return err
		}
	}
	f.at.Store(p.id, now)
	return nil
}

func (f *Factory) elsewhere(p place, at string) (bool, error) {
	data, err := os.ReadFile(p.known())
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
		last, err := f.store.one(known - 1)
		if err != nil {
			return false, err
		}
		if last.Hash != hash {
			known = 0
		}
	}
	events, err := f.store.about(p.id)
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
		} else if _, away := f.away(workers[said.Attempt]); away && e.Sequence > known {
			return true, nil
		}
	}
	return false, nil
}

func (f *Factory) leaves(ctx context.Context, p place, to string) error {
	return f.keepsTips(ctx, p.tree, p, []string{p.commit(ctx, "HEAD"), p.commit(ctx, "refs/heads/"+p.branch())}, to)
}

func (f *Factory) keepsTips(ctx context.Context, t tree, p place, tips []string, to string) error {
	for _, tip := range slices.Compact(tips) {
		if tip == "" {
			continue
		}
		alone, err := t.line(ctx, "rev-list", "--max-count=1", tip, "--not", to, "--exclude=refs/heads/"+p.branch(), "--exclude=refs/satelle/*/"+p.id, "--glob=refs/*")
		if err != nil {
			return err
		}
		if alone == "" {
			continue
		}
		if _, err := t.git(ctx, "update-ref", p.left(tip), tip); err != nil {
			return err
		}
		f.tell(fmt.Sprintf("the worktree of %s is reset to %s of the ledger, and commit %s that it leaves is kept as %s", p.id, to, tip, p.left(tip)))
	}
	return nil
}

func (p place) rebase(ctx context.Context, base string) error {
	if base == "" || p.ref(ctx, p.base()) == base {
		return nil
	}
	_, err := p.git(ctx, "update-ref", p.base(), base)
	return err
}

type saved struct {
	place
	revision string
	held     bool
}

func (s saved) ref() string { return shared(s.id, s.revision) }

func (f *Factory) ended(id string) (revision string, ended bool) {
	f.Book.View(func(_ engine.Applied, state engine.State) {
		if it := state.Items[id]; it != nil && it.Ended {
			revision, ended = it.Revision.ID, true
		}
	})
	return revision, ended
}

func (f *Factory) forgets() {
	for _, of := range []*sync.Map{&f.got, &f.absent, &f.unpushed, &f.waits} {
		of.Range(func(id, _ any) bool {
			if _, over := f.ended(id.(string)); over {
				of.Delete(id)
			}
			return true
		})
	}
	f.pushed.Range(func(at, id any) bool {
		if _, over := f.ended(id.(string)); over {
			f.pushed.Delete(at)
		}
		return true
	})
	f.tried.Range(func(of, _ any) bool {
		if _, over := f.ended(of.(piece).item); over {
			f.tried.Delete(of)
		}
		return true
	})
}

type endings struct {
	restarts uint64
	seen     int
}

func (e *endings) next(f *Factory) (items []engine.Item) {
	restarts := f.restarts.Load()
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

func (f *Factory) unsettled() (live []saved) {
	f.Book.View(func(_ engine.Applied, state engine.State) {
		for _, id := range state.Live {
			if it := state.Items[id]; it.Revision.ID != "" {
				live = append(live, saved{place: place{id: id}, revision: it.Revision.ID})
			}
		}
	})
	return slices.DeleteFunc(live, func(s saved) bool {
		at, _ := f.got.Load(s.id)
		until, ok := f.paused.Load(s.ref())
		return at == s.revision || ok && time.Now().Before(until.(time.Time))
	})
}

func (f *Factory) shareWork(ctx context.Context, tell func(string), beside func(func())) {
	f.forgets()
	_, prime := f.role.may()
	rounds := map[string][]saved{}
	for _, s := range f.unsettled() {
		p, err := f.place(ctx, s.id)
		if err == nil && !p.hasCommits() {
			continue
		}
		if err == nil {
			_, err = p.repository.remote(ctx)
			err = errors.Join(err, p.repository.there(ctx))
			s.held = err == nil && p.repository.tree().commit(ctx, s.revision) != ""
		}
		if err != nil || !s.held && !prime {
			f.unpushed.Store(s.id, s.revision)
			f.paused.Store(s.ref(), time.Now().Add(again))
			continue
		}
		s.place = p
		f.paused.Store(s.ref(), time.Now().Add(pause))
		rounds[p.name] = append(rounds[p.name], s)
	}
	for _, round := range rounds {
		beside(func() { f.shareRound(ctx, round, tell, beside) })
	}
}

func (f *Factory) shareRound(ctx context.Context, round []saved, tell func(string), beside func(func())) {
	r := round[0].repository
	remote, err := r.remote(ctx)
	var there map[string]string
	if err == nil {
		err = f.minds(ctx, "the shared branches of "+repositoryOf(round[0].name), stuck{name: round[0].name, repository: r, try: func(ctx context.Context) (err error) {
			there, err = r.tree().allShared(ctx, remote)
			return err
		}})
	}
	for _, s := range round {
		if err != nil {
			f.sharedNow(ctx, s, err, false, tell)
			continue
		}
		beside(func() {
			at := there[s.ref()] == s.revision
			var err error
			switch {
			case s.held && !at:
				err = f.brings(ctx, s.place, s.revision)
			case !s.held:
				if err = r.fetch(ctx, s.id, s.revision); err != nil && !at {
					err = errors.New("neither this machine nor the git remote has it")
				}
			}
			f.sharedNow(ctx, s, err, !at, tell)
		})
	}
}

func (f *Factory) sharedNow(ctx context.Context, s saved, err error, missing bool, tell func(string)) {
	if ctx.Err() != nil {
		return
	}
	failed := false
	f.Book.View(func(_ engine.Applied, state engine.State) {
		if it := state.Items[s.id]; it == nil || it.Ended || it.Revision.ID != s.revision {
			return
		}
		if err == nil {
			f.pushes(s.id, s.revision)
			f.got.Store(s.id, s.revision)
			f.paused.Delete(s.ref())
			f.absent.Delete(s.id)
			f.unpushed.Delete(s.id)
			return
		}
		at, _ := f.got.Load(s.id)
		if failed = at != s.revision; failed {
			f.unpushed.Store(s.id, s.revision)
		}
		if failed && missing {
			f.absent.Store(s.id, s.revision)
		}
	})
	if failed {
		tell(fmt.Sprintf("revision %s of %s is not shared with the git remote: %v", s.revision, s.id, err))
	}
}

func (f *Factory) missingNow() (ids []string) {
	f.Book.View(func(_ engine.Applied, state engine.State) {
		for _, id := range state.Live {
			it := state.Items[id]
			lacks, _ := f.absent.Load(id)
			at, _ := f.got.Load(id)
			if lacks == it.Revision.ID && at != it.Revision.ID {
				ids = append(ids, id)
			}
		}
	})
	return ids
}

func (f *Factory) overdueWork(due []engine.Action) (ids []string) {
	f.Book.View(func(_ engine.Applied, state engine.State) { ids = query.OverdueWork(state, due, time.Now()) })
	return ids
}

func (f *Factory) filesMissing(ctx context.Context, ids []string) (missing []string) {
	var lacks []string
	for _, id := range ids {
		p, err := f.place(ctx, id)
		if err != nil || p.hasCommits() {
			continue
		}
		it, err := f.item(id)
		if err == nil && f.hasWork(ctx, p, it.Revision.ID) != nil {
			lacks = append(lacks, id)
		}
	}
	if len(lacks) == 0 || ctx.Err() != nil {
		return nil
	}
	asked, cancel := context.WithTimeout(ctx, answering)
	defer cancel()
	there, kept, err := f.remoteFiles(asked, swept)
	if err != nil || ctx.Err() != nil {
		return nil
	}
	for _, id := range lacks {
		if it, err := f.item(id); err == nil && (!kept || there[shared(id, it.Revision.ID)] == "") {
			missing = append(missing, id)
		}
	}
	return missing
}

func (f *Factory) lacksFiles(ctx context.Context, hosts []cloud.Host, others bool, due []engine.Action) (ids []string) {
	ids = f.overdueWork(due)
	prime, named := cloud.PrimeOf(hosts)
	switch many := f.role.started || others || len(hosts) > 1; {
	case !many || prime.This:
		return f.filesMissing(ctx, ids)
	case named:
		o, _ := offered(prime)
		return slices.DeleteFunc(ids, func(id string) bool { return !slices.Contains(o.Files, id) })
	}
	return nil
}

func (f *Factory) withoutFiles(ctx context.Context, hosts []cloud.Host, others bool, due []engine.Action) (lines []Line) {
	ids := f.lacksFiles(ctx, hosts, others, due)
	f.crew(false, func(c query.Crew) {
		c.Hosts = hosts
		lines = c.WithoutFiles(ids)
	})
	return lines
}

func (f *Factory) exchange(ctx context.Context, tell func(string)) {
	f.shareTrials(ctx, tell)
	if time.Since(f.swept) < swept {
		return
	}
	f.swept = time.Now()
	if err := f.sweepTrials(ctx); err != nil && ctx.Err() == nil {
		tell("the commits of ended trials stay at the git remote: " + err.Error())
	}
	c, err := f.Config(ctx)
	if err != nil {
		return
	}
	defer f.forgets()
	for _, r := range c.Repositories {
		if err := r.sweep(ctx, f.ended); err != nil && ctx.Err() == nil {
			tell("the branches of ended items stay at the git remote: " + err.Error())
		}
	}
}

func (r Repository) sweep(ctx context.Context, ended func(id string) (revision string, ended bool)) error {
	remote, err := r.remote(ctx)
	if err != nil || r.there(ctx) != nil {
		return nil
	}
	return r.tree().dropShared(ctx, remote, func(ref string) bool {
		name := strings.TrimPrefix(ref, "refs/heads/satelle/")
		last, _ := ended(name[:max(0, strings.LastIndex(name, "."))])
		return last != "" && r.tree().commit(ctx, last) != ""
	})
}

func (t tree) dropShared(ctx context.Context, remote string, gone func(ref string) bool) error {
	ctx, cancel := context.WithTimeout(ctx, bringing)
	defer cancel()
	list, err := t.allShared(ctx, remote)
	if err != nil {
		return err
	}
	push := []string{"push", "--quiet", remote, "--delete"}
	none := len(push)
	for ref := range list {
		if gone(ref) {
			push = append(push, ref)
		}
	}
	if len(push) == none {
		return nil
	}
	_, err = t.git(ctx, push...)
	return err
}

func (t tree) allShared(ctx context.Context, remote string) (map[string]string, error) {
	ctx, cancel := context.WithTimeout(ctx, bringing)
	defer cancel()
	list, err := t.git(ctx, "ls-remote", "--heads", remote, "refs/heads/satelle/*.*")
	if err != nil {
		return nil, err
	}
	found := map[string]string{}
	for line := range strings.Lines(list) {
		commit, ref, _ := strings.Cut(strings.TrimSpace(line), "\t")
		found[ref] = commit
	}
	return found, nil
}
