package driver

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/gitx"
	"github.com/orbelle/satelle/v2/worktree"
)

func (d *Driver) host() string {
	if d.Host != "" {
		return d.Host
	}
	host, _ := os.Hostname()
	return host
}

func (d *Driver) supersedes(it *factory.Item) bool {
	r := it.Run
	return r.Unresolved() && !r.Interactive && r.Host() != "" && d.foreign(r.Driver) &&
		(it.Lease == nil || it.Lease.Epoch != r.Epoch)
}

func (d *Driver) supersededHere(it *factory.Item) bool {
	for _, r := range it.Superseded {
		if r.Unresolved() && r.Host() == d.host() {
			return true
		}
	}
	return false
}

func (d *Driver) supersededRun(id string, epoch uint64) bool {
	s, err := d.Factory.Snapshot()
	if err != nil || s.Items[id] == nil {
		return false
	}
	for _, e := range s.ItemEvents(id) {
		if e.Operation != factory.OpSuperseded || e.Epoch != epoch {
			continue
		}
		var ev struct {
			Host string `json:"host"`
		}
		if json.Unmarshal([]byte(e.Evidence), &ev) == nil && ev.Host == d.host() {
			return true
		}
	}
	return false
}

func (d *Driver) settleSuperseded(ctx context.Context, s *factory.State) {
	for _, it := range items(s) {
		for _, r := range it.Superseded {
			if ctx.Err() != nil {
				return
			}
			if !r.Unresolved() || r.Host() != d.host() {
				continue
			}
			if o, ok := d.owned(it.ID); ok && o.epoch == r.Epoch {
				continue
			}
			if r.State == factory.RunStarting && d.starter(r.Driver) != absent {
				continue
			}
			st := d.probeRun(ctx, &r)
			if st == live {
				d.logf("%s: session %s (epoch %d) runs on after another host's claim superseded it; stopping it", it.ID, r.Session, r.Epoch)
				d.setRun(it.ID, r.Epoch, factory.RunStopping, 0, "another host's claim superseded it")
				switch {
				case r.Group != 0:
					st = stopGroup(ctx, r.Group)
				case isDir(r.Dir):
					st = stopHeld(ctx, r.Alive, r.Stop, r.Dir)
				default:
					st = unknown
				}
			}
			if st != absent {
				d.logf("%s: superseded session %s (epoch %d) is %s; this host claims %s again once it is confirmed stopped", it.ID, r.Session, r.Epoch, st, it.ID)
				continue
			}
			if d.setRun(it.ID, r.Epoch, factory.RunStopped, 0, "confirmed stopped after another host's claim superseded it") {
				d.orphan(it.ID, r.Epoch)
			}
		}
	}
}

func (d *Driver) orphan(id string, epoch uint64) {
	defer d.dropCredential(id, epoch)
	s, err := d.Factory.Snapshot()
	if err != nil || s.Items[id] == nil {
		return
	}
	it := s.Items[id]
	if it.Hold != nil && it.Hold.Obligation == factory.Containment {
		return
	}
	tree, checkout, base := "", "", ""
	if l, err := worktree.Read(d.runtime(), id); err == nil && l.Epoch == epoch {
		tree, checkout, base = l.Worktree, l.Checkout, l.Base
	}
	if tree == "" {
		c, root, err := d.memberPlace(it.Member)
		if err != nil {
			return
		}
		tree, checkout = filepath.Join(root, id), c
	}
	defer func() { _ = worktree.Remove(d.runtime(), id, epoch) }()
	if !isDir(tree) || gitx.Branch(tree) != gitx.StoryBranch(id) {
		return
	}
	recorded := ""
	if it.Git != nil {
		recorded = it.Git.Pushed
		base = cmp.Or(base, it.Git.Base)
	}
	head, err := gitx.Commit(tree, "HEAD")
	if err != nil {
		d.logf("%s: the tree of epoch %d cannot be read; it is left in place: %v", id, epoch, err)
		return
	}
	if head != base && head != recorded && (recorded == "" || !ancestor(tree, head, recorded)) {
		branch, err := gitx.KeepRef(tree, fmt.Sprintf("orphan/%s-%d", id, epoch), head)
		if err != nil {
			d.logf("%s: the unpushed commits of epoch %d cannot be kept; the tree is left in place: %v", id, epoch, err)
			return
		}
		if err := d.Factory.RecordOrphan(claimant(s, id, epoch), id, epoch, head, branch); err != nil {
			d.logf("%s: kept the unpushed commits of epoch %d as %s but did not record it: %v", id, epoch, branch, err)
		} else {
			d.logf("%s: kept the unpushed commits of epoch %d as %s", id, epoch, branch)
		}
	}
	if _, err := gitx.Run(checkout, "worktree", "remove", "--force", tree); err != nil {
		d.logf("%s: the tree of epoch %d could not be removed: %v", id, epoch, err)
		return
	}
	_, _ = gitx.Run(checkout, "branch", "--quiet", "-D", gitx.StoryBranch(id))
	d.logf("%s: removed the tree of epoch %d; this host never reuses it", id, epoch)
}

func ancestor(dir, a, b string) bool {
	ok, err := gitx.IsAncestor(dir, a, b)
	return err == nil && ok
}

func claimant(s *factory.State, id string, epoch uint64) string {
	events := s.ItemEvents(id)
	for i := len(events) - 1; i >= 0; i-- {
		if e := events[i]; e.Subject == id && e.Operation == factory.OpClaim && e.Epoch == epoch {
			return e.Actor
		}
	}
	return ""
}
