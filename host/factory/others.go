package factory

import (
	"cmp"
	"context"
	"os"
)

func (r Repository) LaidOut(ctx context.Context, ref, to string) string {
	commit, err := r.newestCommit(ctx, ref)
	stale := ""
	if err != nil {
		stale = "it could not be fetched: " + Indented(err.Error())
		if commit = r.lastHeld(ctx); commit == "" {
			return "no files, because this machine holds no commit of branch " + r.Branch + ": " + stale
		}
		stale = ", the last one that this machine holds: " + stale
	}
	if err := r.Tree().Export(ctx, commit, to); err != nil {
		os.RemoveAll(to)
		return "no files, because " + commit + " could not be laid out: " + Indented(err.Error()) + stale
	}
	return to + " at " + commit + stale
}

func (r Repository) lastHeld(ctx context.Context) string {
	held := ""
	if remote, alone := r.Remote(ctx); alone == nil {
		held = r.Tree().Commit(ctx, "refs/remotes/"+remote+"/"+r.Branch)
	}
	return cmp.Or(held, r.Tree().Commit(ctx, "refs/heads/"+r.Branch))
}
