package work

import (
	"context"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sync"

	"github.com/orbelle/satelle/v2/host/factory"
)

func (f *Factory) others(ctx context.Context, c factory.Config, made *factory.AgentSession, facts []factory.Fact) ([]factory.Fact, error) {
	made.Repositories = filepath.Join(f.SessionDir(made.ID), "repositories")
	if err := os.MkdirAll(made.Repositories, 0o700); err != nil {
		return nil, err
	}
	names := slices.Sorted(maps.Keys(c.Repositories))
	found := make([]factory.Fact, len(names))
	var all sync.WaitGroup
	for i, name := range names {
		all.Go(func() {
			at := "refs/satelle/read/" + made.ID + "/" + factory.RefName(name)
			found[i] = factory.Fact{Name: factory.RepositoryOf(name), Value: c.Repositories[name].LaidOut(ctx, at, filepath.Join(made.Repositories, name))}
		})
	}
	all.Wait()
	return append(facts, found...), ctx.Err()
}

func (f *Factory) dropRead(id string) {
	for _, made := range []string{"checkout", "repositories"} {
		os.RemoveAll(filepath.Join(f.SessionDir(id), made))
	}
}
