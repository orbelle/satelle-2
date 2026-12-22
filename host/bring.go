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
	"time"

	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/ledger"
)

const (
	bringing = 5 * time.Minute
	pause    = 30 * time.Second
	swept    = time.Minute
)

func (r Repository) remote(ctx context.Context) (string, error) {
	name, _ := r.tree().line(ctx, "config", "branch."+r.Branch+".remote")
	name = cmp.Or(name, "origin")
	if name != "." {
		if _, err := r.tree().line(ctx, "remote", "get-url", name); err == nil {
			return name, nil
		}
	}
	return "", fmt.Errorf("%s has no git remote for branch %s", r.Path, r.Branch)
}

func shared(id, commit string) string { return fmt.Sprintf("refs/heads/satelle/%s.%.12s", id, commit) }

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
	_, err = r.tree().git(ctx, "fetch", "--quiet", "--no-tags", "--no-write-fetch-head", remote, "+"+shared(id, commit)+":refs/satelle/got/"+id)
	return err
}

func (f *Factory) publish(ctx context.Context, id string) {
	p, err := f.place(ctx, id)
	if err != nil || !p.hasCommits() {
		return
	}
	if head := p.commit(ctx, "HEAD"); head != "" && p.publish(ctx, head) == nil {
		f.pushed.Store(id, head)
	}
}

func (f *Factory) hold(ctx context.Context, source string) error {
	if source == "" || f.tree().commit(ctx, source) != "" {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, bringing)
	defer cancel()
	_, err := f.tree().git(ctx, "fetch", "--quiet", "--all")
	if f.tree().commit(ctx, source) != "" {
		return nil
	}
	return errors.Join(fmt.Errorf("commit %s of the factory is not in %s", source, f.Root), err)
}

func (f *Factory) bring(ctx context.Context, p place, a engine.Action) error {
	if err := p.repository.fetch(ctx, a.Item, a.Revision.ID); err != nil {
		return err
	}
	for _, c := range a.Carries {
		if err := p.repository.fetch(ctx, c.Item, c.Revision.ID); err != nil {
			return err
		}
	}
	p, err := f.made(ctx, a.Item)
	if err != nil {
		return err
	}
	return f.align(ctx, p, a.Revision, &a)
}

func (p place) at() string { return "refs/satelle/at/" + p.id }

func (p place) left(commit string) string { return "refs/satelle/left/" + p.id + "/" + commit }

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

func (f *Factory) align(ctx context.Context, p place, to engine.Revision, given *engine.Action) error {
	if !p.hasCommits() || to.ID == "" {
		return nil
	}
	now := aligned{to.ID, f.settled(p.id)}
	at := aligned{settled: -1}
	if found, ok := f.at.Load(p.id); ok {
		at = found.(aligned)
	} else {
		at.revision = p.ref(ctx, p.at())
	}
	found, _ := f.turns.LoadOrStore(p.id, &turn{})
	t := found.(*turn)
	head := p.commit(ctx, "HEAD")
	if head == to.ID {
		if at != now {
			free := t.work.TryLock()
			if free {
				defer t.work.Unlock()
			}
			if err := f.mark(ctx, p, at, now, free); err != nil {
				return err
			}
		}
		if given == nil && at.revision == to.ID {
			return nil
		}
		return p.rebase(ctx, to.Base)
	}
	if p.within(ctx, to.ID, head) || given == nil && (at.revision == to.ID || at.revision == "" && !f.role.many()) {
		if elsewhere, err := f.elsewhere(p, at.revision); err != nil || !elsewhere {
			return err
		}
	}
	if given != nil {
		t.work.Lock()
	} else if !t.work.TryLock() {
		return fmt.Errorf("%s is at %s, and work on another revision is still being stopped here", p.id, to.ID)
	}
	defer t.work.Unlock()
	f.seen.Delete(p.id)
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

func (f *Factory) resets(ctx context.Context, p place, to string) error {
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

func (f *Factory) returns(ctx context.Context, p place, to string) error {
	found, _ := f.turns.LoadOrStore(p.id, &turn{})
	t := found.(*turn)
	t.work.Lock()
	defer t.work.Unlock()
	f.seen.Delete(p.id)
	return errors.Join(p.unlock(ctx), f.resets(ctx, p, to))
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
	if !free || p.commit(ctx, "HEAD") != now.revision {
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
	events, err := f.store.Read(0)
	if err != nil {
		return false, err
	}
	if known > uint64(len(events)) || known != 0 && events[known-1].Hash != hash {
		known = 0
	}
	workers := map[int]string{}
	for _, e := range events {
		if e.Subject != p.id || e.Operation != engine.OpStarted && e.Operation != engine.OpFinished {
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
	tips := []string{p.commit(ctx, "HEAD"), p.commit(ctx, "refs/heads/"+p.branch())}
	for _, tip := range slices.Compact(tips) {
		if tip == "" {
			continue
		}
		alone, err := p.line(ctx, "rev-list", "--max-count=1", tip, "--not", to, "--exclude=refs/heads/"+p.branch(), "--exclude=refs/satelle/*/"+p.id, "--glob=refs/*")
		if err != nil {
			return err
		}
		if alone == "" {
			continue
		}
		if _, err := p.git(ctx, "update-ref", p.left(tip), tip); err != nil {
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

func (f *Factory) exchange(ctx context.Context, tell func(string)) {
	type item struct {
		id, revision string
	}
	var live []item
	ended := map[string]string{}
	f.Book.View(func(_ engine.Applied, state engine.State) {
		for _, id := range state.Order {
			if it := state.Items[id]; it.Ended {
				ended[id] = it.Revision.ID
			} else if it.Revision.ID != "" {
				live = append(live, item{id, it.Revision.ID})
			}
		}
	})
	for _, it := range live {
		if at, _ := f.got.Load(it.id); at == it.revision {
			continue
		}
		if until, ok := f.paused.Load(it.id); ok && time.Now().Before(until.(time.Time)) {
			continue
		}
		p, err := f.place(ctx, it.id)
		if err == nil && p.hasCommits() {
			_, err = p.repository.remote(ctx)
			err = errors.Join(err, p.repository.there(ctx))
		}
		if err != nil || !p.hasCommits() {
			f.paused.Store(it.id, time.Now().Add(again))
			continue
		}
		if err = p.repository.fetch(ctx, it.id, it.revision); err == nil {
			if at, _ := f.pushed.Load(it.id); at != it.revision {
				err = p.publish(ctx, it.revision)
			}
		}
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			f.paused.Store(it.id, time.Now().Add(pause))
			tell(fmt.Sprintf("commit %s of %s is not shared with the git remote: %v", it.revision, it.id, err))
			continue
		}
		f.pushed.Store(it.id, it.revision)
		f.got.Store(it.id, it.revision)
	}
	if time.Since(f.swept) < swept {
		return
	}
	f.swept = time.Now()
	c, err := f.Config(ctx)
	if err != nil {
		return
	}
	for _, r := range c.Repositories {
		if err := r.sweep(ctx, ended); err != nil && ctx.Err() == nil {
			tell("the branches of ended items stay at the git remote: " + err.Error())
		}
	}
}

func (r Repository) sweep(ctx context.Context, ended map[string]string) error {
	remote, err := r.remote(ctx)
	if err != nil || r.there(ctx) != nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, bringing)
	defer cancel()
	list, err := r.tree().git(ctx, "ls-remote", "--heads", remote, "refs/heads/satelle/*.*")
	if err != nil {
		return err
	}
	push := []string{"push", "--quiet", remote, "--delete"}
	none := len(push)
	for line := range strings.Lines(list) {
		_, ref, _ := strings.Cut(strings.TrimSpace(line), "\t")
		name := strings.TrimPrefix(ref, "refs/heads/satelle/")
		id := name[:max(0, strings.LastIndex(name, "."))]
		if last, ok := ended[id]; ok && last != "" && r.tree().commit(ctx, last) != "" {
			push = append(push, ref)
		}
	}
	if len(push) == none {
		return nil
	}
	_, err = r.tree().git(ctx, push...)
	return err
}
