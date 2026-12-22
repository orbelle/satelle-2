package host

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/engine"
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

func (f *Factory) align(ctx context.Context, p place, to engine.Revision, given *engine.Action) error {
	if !p.hasCommits() || to.ID == "" {
		return nil
	}
	head := p.commit(ctx, "HEAD")
	at, cached := f.at.Load(p.id)
	if !cached {
		at = p.ref(ctx, p.at())
	}
	mark := func() error {
		if at == to.ID {
			f.at.Store(p.id, to.ID)
			if given == nil {
				return nil
			}
			return p.rebase(ctx, to.Base)
		}
		if _, err := p.git(ctx, "update-ref", p.at(), to.ID); err != nil {
			return err
		}
		f.at.Store(p.id, to.ID)
		return p.rebase(ctx, to.Base)
	}
	if head == to.ID {
		return mark()
	}
	descends := func() bool { return p.within(ctx, to.ID, head) }
	switch {
	case given != nil:
		if given.Gate == "" && at == to.ID && descends() {
			return nil
		}
	case at == to.ID, at == "" && (!f.role.many() || descends()):
		return nil
	}
	found, _ := f.turns.LoadOrStore(p.id, &turn{})
	if t := found.(*turn); given != nil {
		t.work.Lock()
		defer t.work.Unlock()
	} else if t.work.TryLock() {
		defer t.work.Unlock()
	} else {
		return fmt.Errorf("%s is at %s, and work on another revision is still being stopped here", p.id, to.ID)
	}
	f.seen.Delete(p.id)
	if err := p.unlock(ctx); err != nil {
		return err
	}
	begun, err := p.git(ctx, "for-each-ref", "--format=delete %(refname)", "refs/satelle/start/"+p.id+"/")
	if err != nil {
		return err
	}
	if _, err := p.feed(ctx, begun, "update-ref", "--stdin"); err != nil {
		return err
	}
	for _, args := range [][]string{{"symbolic-ref", "HEAD", "refs/heads/" + p.branch()}, {"reset", "--quiet", "--hard", to.ID}, {"clean", "--quiet", "-d", "--force", "--force"}} {
		if _, err := p.git(ctx, args...); err != nil {
			return err
		}
	}
	return mark()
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
