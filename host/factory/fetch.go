package factory

import "context"

func (r Repository) Takes(ctx context.Context, from, remote string) error {
	_, err := r.Tree().Git(ctx, "fetch", "--quiet", "--no-tags", "--no-write-fetch-head", "--no-recurse-submodules", from, "+refs/heads/*:refs/remotes/"+remote+"/*")
	return err
}
