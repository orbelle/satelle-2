package host

import (
	"cmp"
	"context"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sync"
)

const startFolder = "start"

func (f *Factory) others(ctx context.Context, c Config, made *session, facts []fact) ([]fact, error) {
	made.repositories = filepath.Join(f.sessionDir(made.id), "repositories")
	if err := os.MkdirAll(made.repositories, 0o700); err != nil {
		return nil, err
	}
	names := slices.Sorted(maps.Keys(c.Repositories))
	found := make([]fact, len(names))
	var all sync.WaitGroup
	for i, name := range names {
		all.Go(func() {
			at := "refs/satelle/read/" + made.id + "/" + refName(name)
			found[i] = fact{repositoryOf(name), c.Repositories[name].laidOut(ctx, at, filepath.Join(made.repositories, name))}
		})
	}
	all.Wait()
	return append(append(facts, fact{"checkout", made.dir}), found...), ctx.Err()
}

func (r Repository) laidOut(ctx context.Context, ref, to string) string {
	commit, err := r.newestCommit(ctx, ref)
	stale := ""
	if err != nil {
		stale = "it could not be fetched: " + indented(err.Error())
		if commit = r.lastHeld(ctx); commit == "" {
			return "no files, because this machine holds no commit of branch " + r.Branch + ": " + stale
		}
		stale = ", the last one that this machine holds: " + stale
	}
	if err := r.tree().export(ctx, commit, to); err != nil {
		os.RemoveAll(to)
		return "no files, because " + commit + " could not be laid out: " + indented(err.Error()) + stale
	}
	return to + " at " + commit + stale
}

func (r Repository) lastHeld(ctx context.Context) string {
	held := ""
	if remote, alone := r.remote(ctx); alone == nil {
		held = r.tree().commit(ctx, "refs/remotes/"+remote+"/"+r.Branch)
	}
	return cmp.Or(held, r.tree().commit(ctx, "refs/heads/"+r.Branch))
}

func (f *Factory) dropRead(id string) {
	for _, made := range []string{"checkout", "repositories", startFolder} {
		os.RemoveAll(filepath.Join(f.sessionDir(id), made))
	}
}
