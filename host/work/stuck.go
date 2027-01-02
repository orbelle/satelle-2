package work

import (
	"context"
	"maps"
	"slices"

	"github.com/orbelle/satelle/v2/host/factory"
)

func commitsOf(id, name string) string {
	return "the commits of " + id + " in " + factory.RepositoryOf(name)
}

func (f *Factory) minds(ctx context.Context, need string, s factory.Stuck) error {
	err := s.Try(ctx)
	f.Notes(ctx, need, s, err)
	return err
}

func (f *Factory) TryAgain(ctx context.Context) error {
	f.Able.Mu.Lock()
	all := maps.Clone(f.Able.Stuck)
	f.Able.Mu.Unlock()
	if len(all) == 0 {
		return nil
	}
	c, err := f.Config(ctx)
	if err != nil {
		return err
	}
	for _, need := range slices.Sorted(maps.Keys(all)) {
		s := all[need]
		now, there := c.Repositories[s.Name]
		_, over := f.Ended(s.Item)
		if over || !there || now.Path != s.Repository.Path || s.Repository.Branch != "" && now.Branch != s.Repository.Preferred() {
			f.Notes(ctx, need, s, nil)
			continue
		}
		asked, cancel := context.WithTimeout(ctx, factory.GitLimit())
		err := s.Try(asked)
		cancel()
		f.Notes(ctx, need, s, err)
	}
	return f.NoteLacks()
}
