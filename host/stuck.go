package host

import (
	"context"
	"errors"
	"maps"
	"slices"
)

type gitFault string

func (g gitFault) Error() string { return string(g) }

type stuck struct {
	item       string
	name       string
	repository Repository
	why        string
	try        func(context.Context) error
}

func commitsOf(id, name string) string { return "the commits of " + id + " in " + repositoryOf(name) }

func newestOf(name string, r Repository) string {
	return "the newest commits of branch " + r.Branch + " of " + repositoryOf(name)
}

func (f *Factory) notes(ctx context.Context, need string, s stuck, err error) {
	if ctx.Err() != nil {
		return
	}
	f.able.mu.Lock()
	defer f.able.mu.Unlock()
	if !errors.As(err, new(gitFault)) {
		delete(f.able.stuck, need)
		return
	}
	if f.able.stuck == nil {
		f.able.stuck = map[string]stuck{}
	}
	s.why = veil(err.Error())
	f.able.stuck[need] = s
}

func (f *Factory) minds(ctx context.Context, need string, s stuck) error {
	err := s.try(ctx)
	f.notes(ctx, need, s, err)
	return err
}

func (f *Factory) notesNewest(ctx context.Context, item, name string, r Repository, err error) {
	if r.Branch == r.preferred() {
		item = ""
	}
	f.notes(ctx, newestOf(name, r), stuck{item: item, name: name, repository: r, try: func(ctx context.Context) error {
		remote, err := r.remote(ctx)
		if err != nil {
			return err
		}
		return r.latest(ctx, remote, "refs/satelle/asked/"+name)
	}}, err)
}

func (f *Factory) tryAgain(ctx context.Context) error {
	f.able.mu.Lock()
	all := maps.Clone(f.able.stuck)
	f.able.mu.Unlock()
	if len(all) == 0 {
		return nil
	}
	c, err := f.Config(ctx)
	if err != nil {
		return err
	}
	ended := f.endedItems()
	for _, need := range slices.Sorted(maps.Keys(all)) {
		s := all[need]
		now, there := c.Repositories[s.name]
		_, over := ended[s.item]
		if over || !there || now.Path != s.repository.Path || s.repository.Branch != "" && now.Branch != s.repository.preferred() {
			f.notes(ctx, need, s, nil)
			continue
		}
		asked, cancel := context.WithTimeout(ctx, trying)
		err := s.try(asked)
		cancel()
		f.notes(ctx, need, s, err)
	}
	return f.noteLacks()
}
