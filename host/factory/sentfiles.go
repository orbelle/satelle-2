package factory

import "context"

func (t Tree) Copies(ctx context.Context, from, ref, to string) error {
	_, err := t.Git(ctx, "fetch", "--quiet", "--no-tags", "--no-write-fetch-head", "--no-recurse-submodules", "--no-auto-gc", "--refmap=", from, "+"+ref+":"+to)
	return err
}
