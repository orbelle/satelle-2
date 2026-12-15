package replica

import (
	"context"
	"fmt"
	"time"

	"github.com/orbelle/satelle/v2/gitx"
	"github.com/orbelle/satelle/v2/hub"
	"github.com/orbelle/satelle/v2/worktree"
)

// Reconnecting never pushes or resets a working tree. Keep unconfirmed
// commits on a fresh local ref and report only the ref and digest to the hub.
func (r *remote) preserve(ctx context.Context, c *hub.Client, v *view) error {
	for _, l := range worktree.All(r.dir) {
		it := v.state.Items[l.Item]
		if l.Holder != v.Principal || it == nil || it.Git == nil || it.Git.Branch != l.Branch {
			continue
		}
		if live := it.Lease; live != nil && live.Epoch == l.Epoch && live.Until > time.Now().UnixMilli() {
			continue
		}
		if gitx.Branch(l.Worktree) != l.Branch {
			continue
		}
		head, err := gitx.Commit(l.Worktree, "HEAD")
		if err != nil {
			return err
		}
		if head != l.Base && head != it.Git.Pushed {
			branch, err := gitx.KeepRef(l.Worktree, fmt.Sprintf("orphan/%s-%d", l.Item, l.Epoch), head)
			if err != nil {
				return err
			}
			rep, err := r.send(ctx, c, *v, hub.Command{Op: "lease.orphan", Item: l.Item, Epoch: l.Epoch, Revision: head, Branch: branch})
			if err != nil {
				return err
			}
			if err := r.pull(ctx, c, v, &rep.Position); err != nil {
				return err
			}
		}
		if err := worktree.Remove(r.dir, l.Item, l.Epoch); err != nil {
			return err
		}
	}
	return nil
}
