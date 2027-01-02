package factory

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/query"
	"github.com/orbelle/satelle/v2/engine"
)

const (
	Bringing = 5 * time.Minute
	Pause    = 30 * time.Second
)

func (r Repository) Remote(ctx context.Context) (string, error) {
	name, _ := r.Tree().Line(ctx, "config", "branch."+r.Preferred()+".remote")
	name = cmp.Or(name, "origin")
	if name != "." {
		if _, err := r.Tree().Line(ctx, "remote", "get-url", name); err == nil {
			return name, nil
		}
	}
	return "", fmt.Errorf("%s has no git remote for branch %s", r.Path, r.Preferred())
}

func Shared(id, commit string) string { return fmt.Sprintf("refs/heads/satelle/%s.%.12s", id, commit) }

func (p Place) Publish(ctx context.Context, commit string) error {
	remote, err := p.Repository.Remote(ctx)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, Bringing)
	defer cancel()
	_, err = p.Repository.Tree().Git(ctx, "push", "--quiet", remote, commit+":"+Shared(p.ID, commit))
	return err
}

func (r Repository) Fetch(ctx context.Context, id, commit string) error {
	if commit == "" || r.Tree().Commit(ctx, commit) != "" {
		return nil
	}
	remote, err := r.Remote(ctx)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, Bringing)
	defer cancel()
	_, err = r.Tree().Git(ctx, "fetch", "--quiet", "--keep", "--no-tags", "--no-write-fetch-head", remote, "+"+Shared(id, commit)+":refs/satelle/got/"+id)
	if err != nil && r.Tree().Commit(ctx, commit) == "" {
		r.Latest(ctx, remote, "refs/satelle/landed/"+id)
	}
	if err != nil && r.Tree().Commit(ctx, commit) != "" {
		return nil
	}
	return err
}

func (p Place) At() string { return "refs/satelle/at/" + p.ID }

func (p Place) Left(commit string) string { return "refs/satelle/left/" + p.ID + "/" + commit }

func (p Place) RemoteTip() string { return "refs/satelle/tip/" + p.ID }

func (p Place) Onto(ctx context.Context) string {
	if p.Ref(ctx, p.RemoteTip()) != "" {
		return p.RemoteTip()
	}
	return "refs/heads/" + p.Repository.Branch
}

func (r Repository) Latest(ctx context.Context, remote, to string) error {
	limit := GitLimit()
	asked, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	_, err := r.Tree().Git(asked, "fetch", "--quiet", "--keep", "--no-tags", "--no-write-fetch-head", "--no-recurse-submodules", "--refmap=", remote,
		"+refs/heads/"+r.Branch+":"+to)
	if err != nil && ctx.Err() == nil && asked.Err() != nil {
		return GitFault(fmt.Sprintf("there was no answer within %s", limit))
	}
	return err
}

func (p Place) Known() string { return p.Dir + ".known" }

func (f *Factory) Settled(id string) (n int) {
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

func (p Place) Rebase(ctx context.Context, base string) error {
	if base == "" || p.Ref(ctx, p.Base()) == base {
		return nil
	}
	_, err := p.Git(ctx, "update-ref", p.Base(), base)
	return err
}

func (f *Factory) missingNow() (ids []string) {
	f.Book.View(func(_ engine.Applied, state engine.State) {
		for _, id := range state.Live {
			it := state.Items[id]
			lacks, _ := f.Absent.Load(id)
			at, _ := f.Got.Load(id)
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

func (f *Factory) FilesMissing(ctx context.Context, ids []string) (missing []string) {
	for _, id := range ids {
		p, err := f.Place(ctx, id)
		if err != nil || p.HasCommits() {
			continue
		}
		it, err := f.Item(id)
		if err == nil && f.HasWork(ctx, p, it.Revision.ID) != nil {
			missing = append(missing, id)
		}
	}
	if ctx.Err() != nil {
		return nil
	}
	return missing
}

func (f *Factory) LacksFiles(ctx context.Context, hosts []cloud.Host, others bool, due []engine.Action) (ids []string) {
	ids = f.overdueWork(due)
	prime, named := cloud.PrimeOf(hosts)
	switch many := f.Role.Started || others || len(hosts) > 1; {
	case !many || prime.This:
		return f.FilesMissing(ctx, ids)
	case named:
		o, _ := Offered(prime)
		return slices.DeleteFunc(ids, func(id string) bool { return !slices.Contains(o.Files, id) })
	}
	return nil
}

func (f *Factory) withoutFiles(ctx context.Context, hosts []cloud.Host, others bool, due []engine.Action) (lines []Line) {
	ids := f.LacksFiles(ctx, hosts, others, due)
	f.Crew(false, func(c query.Crew) {
		c.Hosts = hosts
		lines = c.WithoutFiles(ids)
	})
	return lines
}

func (r Repository) Sweep(ctx context.Context, ended func(id string) (revision string, ended bool)) error {
	remote, err := r.Remote(ctx)
	if err != nil || r.There(ctx) != nil {
		return nil
	}
	return r.Tree().DropShared(ctx, remote, func(ref string) bool {
		name := strings.TrimPrefix(ref, "refs/heads/satelle/")
		last, _ := ended(name[:max(0, strings.LastIndex(name, "."))])
		return last != "" && r.Tree().Commit(ctx, last) != ""
	})
}

func (t Tree) DropShared(ctx context.Context, remote string, gone func(ref string) bool) error {
	ctx, cancel := context.WithTimeout(ctx, Bringing)
	defer cancel()
	list, err := t.AllShared(ctx, remote)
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
	_, err = t.Git(ctx, push...)
	return err
}

func (t Tree) AllShared(ctx context.Context, remote string) (map[string]string, error) {
	ctx, cancel := context.WithTimeout(ctx, Bringing)
	defer cancel()
	list, err := t.Git(ctx, "ls-remote", "--heads", remote, "refs/heads/satelle/*.*")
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
