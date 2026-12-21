package driver

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/gitx"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/policy"
)

// rebaseRemote is the remote a member checkout fetches its main from and
// pushes story branches to (as gitx.EnsureWorktree reads it).
const rebaseRemote = "origin"

// rebase performs an action = "rebase" station: before any review is spent
// the driver brings the story branch up to date with the member's main, so
// a conflict with main is caught here and not at the release train.
//
// It reconciles any session still recorded on the story's tree, fetches
// origin/<main>, and in the story's worktree merges it into story/<id>
// under the driver's Git identity (no merge when the branch already
// contains it), then pushes the branch with a lease on its recorded tip and
// records the new tip, base and presentation (factory.RecordRebase). The
// station's own gates then run on that revision; without gates the story
// moves on at once. A conflict is aborted (the tree stays at the recorded
// tip) and returns the story along the station's return route with a
// finding naming the conflicting paths (factory.RecordRebaseConflict). A
// fetch, worktree or push failure is a driver.wait: no round is spent and
// a later sweep tries again.
func (d *Driver) rebase(ctx context.Context, pol *policy.Policy, it *factory.Item, st kernel.Station) {
	if ok, why := d.reconcile(ctx, it); !ok {
		d.wait(it, "the story's tree is not free to update: "+why)
		return
	}
	before, err := d.Factory.Snapshot()
	if err != nil {
		d.logf("%s: rebase at %s: %v", it.ID, it.Station, err)
		return
	}
	cur := before.Items[it.ID]
	if cur == nil || cur.Station != it.Station || cur.Hold != nil || cur.Lease != nil || cur.Done || cur.Cancelled {
		return // moved on since the sweep read it
	}
	if cur.Git == nil || cur.Git.Pushed == "" || cur.Git.Pending != "" {
		d.wait(cur, "the story has no confirmed pushed revision to bring up to date with main")
		return
	}
	from := cur.Git.Pushed
	branch := cmp.Or(cur.Git.Branch, gitx.StoryBranch(cur.ID))
	mainBranch := cmp.Or(pol.Members[cur.Member].Main, "main")
	checkout, root, err := d.memberPlace(cur.Member)
	if err != nil {
		d.wait(cur, "the story's worktree cannot be found: "+err.Error())
		return
	}
	main, err := gitx.Fetch(checkout, rebaseRemote, mainBranch)
	if err != nil {
		d.wait(cur, fmt.Sprintf("the member main %s cannot be fetched from %s: %v", mainBranch, rebaseRemote, err))
		return
	}
	w, err := gitx.EnsureWorktree(checkout, root, cur.ID, mainBranch, from)
	var blocked *gitx.WorktreeBlocked
	if errors.As(err, &blocked) {
		d.holdBlocked(cur, blocked)
		return
	}
	if err != nil {
		d.wait(cur, "the story's worktree cannot be prepared: "+err.Error())
		return
	}
	if why := cleanAt(w.Path, from); why != "" {
		d.wait(cur, why)
		return
	}
	contains, err := gitx.IsAncestor(w.Path, main, from)
	if err != nil {
		d.wait(cur, "the story branch cannot be compared with main: "+err.Error())
		return
	}
	r := factory.Rebase{Station: cur.Station, From: from, Main: main, Revision: from, Base: main}
	if !contains {
		rev, out, conflict, err := d.mergeMain(pol, w.Path, from, main, mainBranch, branch)
		switch {
		case err != nil:
			d.wait(cur, err.Error())
			return
		case conflict != nil:
			d.conflict(before, cur, mainBranch, main, conflict, out)
			return
		}
		base, err := gitx.Run(w.Path, "merge-base", rev, main)
		if err != nil || base == "" {
			restore(w.Path, from)
			d.wait(cur, fmt.Sprintf("the merged revision %s has no base on %s: %v", short(rev), mainBranch, err))
			return
		}
		if err := gitx.PushWithLease(w.Path, rebaseRemote, branch, from, rev); err != nil {
			restore(w.Path, from)
			d.wait(cur, fmt.Sprintf("the updated %s cannot be pushed to %s: %v", branch, rebaseRemote, err))
			return
		}
		blob, err := d.Factory.PutBlob(out)
		if err != nil {
			d.unpush(w.Path, cur.ID, branch, from, rev)
			d.wait(cur, "the merge output cannot be stored: "+err.Error())
			return
		}
		r.Revision, r.Base, r.Merged, r.Output = rev, base, true, blob
	}
	if err := d.primaryLedger().RecordRebase(before, cur.ID, r); err != nil {
		if r.Merged {
			d.unpush(w.Path, cur.ID, branch, from, r.Revision)
		}
		d.logf("%s: rebase at %s: %v", cur.ID, cur.Station, err)
		return
	}
	if r.Merged {
		d.logf("%s: merged %s %s into %s at %s: %s", cur.ID, mainBranch, short(main), branch, cur.Station, short(r.Revision))
	} else {
		d.logf("%s: %s already contains %s %s at %s", cur.ID, branch, mainBranch, short(main), cur.Station)
	}
	if len(st.Gates) == 0 {
		return
	}
	d.rebasedGates(ctx, pol, cur, st)
}

func (d *Driver) rebasedGates(ctx context.Context, pol *policy.Policy, cur *factory.Item, st kernel.Station) {
	s, err := d.Factory.Snapshot()
	if err != nil {
		d.logf("%s: gates at %s: %v", cur.ID, cur.Station, err)
		return
	}
	now := s.Items[cur.ID]
	if now == nil || now.Station != cur.Station || d.pausedForApply(s, now) {
		return
	}
	if run, fallback := d.gateRoute(pol, s, now, st, d.Factory.Now()); run {
		d.checks(ctx, pol, s, now, st, d.primaryLedger(), fallback)
	}
}

// mergeConflict is a merge of main that stopped on conflicts.
type mergeConflict struct {
	paths []string
}

// mergeMain merges main into the story branch checked out at dir (at from)
// under the driver's identity. It returns the merged revision and the
// merge's output; a conflict is aborted and returned with its paths; any
// other failure is an error (a wait), with the tree back at from.
func (d *Driver) mergeMain(pol *policy.Policy, dir, from, main, mainBranch, branch string) (string, []byte, *mergeConflict, error) {
	msg := fmt.Sprintf("Merge %s %s into %s", mainBranch, short(main), branch)
	out, err := gitx.Raw(dir, identity(pol.Driver), "merge", "--no-edit", "--no-verify", "-m", msg, main)
	if err != nil {
		paths := unmergedPaths(dir)
		text := strings.TrimSpace(string(out) + "\n" + err.Error())
		_, _ = gitx.Run(dir, "merge", "--abort")
		restore(dir, from)
		if len(paths) > 0 || strings.Contains(text, "CONFLICT") {
			return "", []byte(text), &mergeConflict{paths: paths}, nil
		}
		return "", nil, nil, fmt.Errorf("%s %s cannot be merged into %s: %s", mainBranch, short(main), branch, text)
	}
	rev, err := gitx.Commit(dir, "HEAD")
	if err != nil {
		restore(dir, from)
		return "", nil, nil, err
	}
	return rev, out, nil, nil
}

// unmergedPaths lists the paths a stopped merge left unmerged in dir, read
// NUL-separated so a path holding whitespace or special characters is
// named exactly (as gitx.Staged reads staged paths).
func unmergedPaths(dir string) []string {
	out, err := gitx.Raw(dir, nil, "diff", "--name-only", "-z", "--diff-filter=U")
	if err != nil {
		return nil
	}
	var paths []string
	for _, p := range strings.Split(string(out), "\x00") {
		if p != "" {
			paths = append(paths, p)
		}
	}
	return paths
}

// conflict records a merge conflict with main: its output as an evidence
// blob, and the story's return (or hold) with the conflicting paths.
func (d *Driver) conflict(before *factory.State, it *factory.Item, mainBranch, main string, c *mergeConflict, out []byte) {
	blob, err := d.Factory.PutBlob(out)
	if err != nil {
		d.wait(it, "the conflict output cannot be stored: "+err.Error())
		return
	}
	err = d.primaryLedger().RecordRebaseConflict(before, it.ID, factory.RebaseConflict{Station: it.Station, From: it.Git.Pushed,
		MainBranch: mainBranch, Main: main, Output: blob, Paths: c.paths})
	if err != nil {
		d.logf("%s: rebase conflict at %s: %v", it.ID, it.Station, err)
		return
	}
	d.logf("%s: %s conflicts with %s %s at %s (%s); returned", it.ID, it.Git.Branch, mainBranch, short(main), it.Station, strings.Join(c.paths, ", "))
}

// cleanAt explains why the tree at dir cannot be updated ("" when it can):
// it must hold no tracked change and be checked out at the recorded tip,
// so nothing a session left is lost or mixed into the merge.
func cleanAt(dir, tip string) string {
	status, err := gitx.Run(dir, "status", "--porcelain", "--untracked-files=no")
	if err != nil {
		return "the story's worktree cannot be read: " + err.Error()
	}
	if status != "" {
		return fmt.Sprintf("the story's worktree %s holds uncommitted changes; commit and push them, or discard them, and it is updated again", dir)
	}
	head, err := gitx.Commit(dir, "HEAD")
	if err != nil {
		return "the story's worktree cannot be read: " + err.Error()
	}
	if head != tip {
		return fmt.Sprintf("the story's worktree %s is at %s, not the recorded tip %s; push or reset it, and it is updated again", dir, short(head), short(tip))
	}
	return ""
}

// restore puts the tree back at the recorded tip after a merge that is
// not kept (it was clean and at from before the merge).
func restore(dir, from string) {
	_, _ = gitx.Run(dir, "reset", "--quiet", "--hard", from)
}

// unpush moves the story branch back to from on the remote, and the tree
// with it, when an update was pushed but could not be recorded: the
// recorded tip stays the truth and the next sweep merges again.
func (d *Driver) unpush(dir, id, branch, from, rev string) {
	if err := gitx.PushWithLease(dir, rebaseRemote, branch, rev, from); err != nil {
		d.logf("%s: %s was pushed at %s but not recorded, and cannot be moved back to %s: %v", id, branch, short(rev), short(from), err)
	}
	restore(dir, from)
}
