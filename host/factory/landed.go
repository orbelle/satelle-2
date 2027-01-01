package factory

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/orbelle/satelle/v2/engine"
)

func (f *Factory) rule() (rule *engine.Applies, source, version string) {
	f.Book.View(func(applied engine.Applied, _ engine.State) {
		if set := applied.Sets[applied.Current]; set != nil {
			rule, source, version = set.Applies, set.Source, applied.Current
		}
	})
	return rule, source, version
}

func (f *Factory) chosen(ctx context.Context, rule *engine.Applies, source, head string, how engine.Brought, by engine.Actor) (string, engine.Brought, error) {
	var story engine.Item
	switch {
	case how.As == engine.AsRepair && how.Item == "":
		if _, _, err := f.Load(ctx, source); err != nil {
			how.Cannot = fmt.Sprintf("this program cannot load the applied commit %.12s: %s", source, Veil(err.Error()))
		}
	case how.As == "" && how.Item != "":
		var err error
		if story, err = f.Item(how.Item); err != nil {
			return "", how, err
		}
		how.Revision = story.Revision.ID
	}
	if err := f.Book.MayBring(&engine.Set{}, how, by); err != nil {
		return "", how, err
	}
	if how.As != "" {
		if err := f.HoldCommit(ctx, head); err != nil {
			return "", how, err
		}
		return head, how, f.onBranch(ctx, rule.Branch, head)
	}
	commit, err := f.landed(ctx, rule, source, story)
	return commit, how, err
}

func (f *Factory) branchTip(ctx context.Context, branch string) (tip, at string, err error) {
	local := "refs/heads/" + branch
	remote, none := Repository{Path: f.Root, Branch: branch}.Remote(ctx)
	if none != nil {
		if remotes, err := f.Tree().Line(ctx, "remote"); err != nil || remotes != "" {
			return "", "", errors.Join(err, fmt.Errorf("%w, and it has others: git -C %s branch --set-upstream-to REMOTE/%s %s", none, f.Root, branch, branch))
		}
		if tip = f.Tree().Commit(ctx, local); tip == "" {
			return "", "", fmt.Errorf("%s has no branch %s", f.Root, branch)
		}
		return tip, "branch " + branch, nil
	}
	ctx, cancel := context.WithTimeout(ctx, Bringing)
	defer cancel()
	kept := "refs/satelle/remote/" + branch
	if _, err := f.Tree().Git(ctx, "fetch", "--quiet", "--no-tags", "--no-write-fetch-head", "--no-recurse-submodules", "--no-auto-gc", "--refmap=", remote, "+"+local+":"+kept); err != nil {
		return "", "", NotNow{fmt.Errorf("branch %s of the remote %s cannot be read: %w", branch, remote, err)}
	}
	return f.Tree().Commit(ctx, kept), fmt.Sprintf("branch %s of the remote %s", branch, remote), nil
}

func (f *Factory) onBranch(ctx context.Context, branch, commit string) error {
	tip, at, err := f.branchTip(ctx, branch)
	if err == nil && !f.Tree().Within(ctx, commit, tip) {
		err = fmt.Errorf("commit %.12s is not on %s: bring it there first", commit, at)
	}
	return err
}

func (f *Factory) landed(ctx context.Context, rule *engine.Applies, source string, story engine.Item) (string, error) {
	tip, at, err := f.branchTip(ctx, rule.Branch)
	if err != nil {
		return "", err
	}
	t := f.Tree()
	base, revision := story.Revision.Base, story.Revision.ID
	if shared, err := t.Line(ctx, "merge-base", source, revision); err == nil && t.Within(ctx, base, shared) {
		base = shared
	}
	brings, err := t.change(ctx, base, revision, Folder)
	if err != nil {
		return "", err
	}
	list, err := t.Git(ctx, "rev-list", "--first-parent", source+".."+tip, "--", Folder)
	if err != nil {
		return "", err
	}
	for _, commit := range append([]string{tip}, strings.Fields(list)...) {
		change, err := t.change(ctx, source, commit, Folder)
		if err != nil {
			return "", err
		}
		fits := change == brings
		if change == "" {
			differs, err := t.differs(ctx, revision, commit)
			if err != nil {
				return "", err
			}
			fits = !differs
		}
		if fits {
			return commit, nil
		}
	}
	since, err := t.Line(ctx, "log", "--first-parent", "--no-show-signature", "--format=%h %s", source+".."+tip, "--", Folder)
	if err != nil {
		return "", err
	}
	if since == "" {
		return "", fmt.Errorf("%s does not hold what %s changes in %s: bring it there first", at, story.ID, Folder)
	}
	return "", fmt.Errorf("%s holds another change of %s than the one of %s. Since the applied commit %.12s it has:\n%s\n"+
		"What another story landed is applied by that story first. What no story landed is taken back by a story that workflow %s takes",
		at, Folder, story.ID, source, since, rule.Workflow)
}
