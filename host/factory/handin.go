package factory

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/orbelle/satelle/v2/engine"
)

const HandedRefs = "refs/satelle/handed/"

func HandedRef(request, commit string) string { return HandedRefs + request + "/" + commit }

func (r Repository) FetchHanded(ctx context.Context, request, commit string) error {
	if r.Tree().Commit(ctx, commit) != "" {
		return nil
	}
	remote, err := r.Remote(ctx)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, Bringing)
	defer cancel()
	ref := HandedRef(request, commit)
	_, err = r.Tree().Git(ctx, "fetch", "--quiet", "--no-tags", "--no-write-fetch-head", "--no-recurse-submodules", "--refmap=", remote, "+"+ref+":"+ref)
	return err
}

type DraftText struct {
	engine.Handed
	File, Diff string
}

func (p Place) Became(ctx context.Context, m engine.Drafted) (*engine.Drafted, error) {
	if m.Commit == "" {
		return nil, nil
	}
	whole, err := p.Git(ctx, "diff-tree", "-r", "-z", "--name-only", "--no-renames", m.Onto, m.Commit)
	if err != nil {
		return nil, err
	}
	list, err := p.Git(ctx, "diff-tree", "-r", "-z", "--name-only", "--no-renames", m.Commit, "HEAD")
	if err != nil {
		return nil, err
	}
	changed := map[string]bool{}
	for _, name := range Names(list) {
		changed[name] = true
	}
	for _, name := range Names(whole) {
		if changed[name] {
			m.Changed = append(m.Changed, Veil(name))
		} else {
			m.Kept = append(m.Kept, Veil(name))
		}
	}
	m.Left, m.Clashed = VeiledTexts(m.Left), VeiledTexts(m.Clashed)
	return &m, nil
}

func (p Place) Signed(ctx context.Context, by *Tree, commit, from, tip string) (others string, err error) {
	const people = "--format=%an%x00%ae%x00%ad"
	out, err := p.Git(ctx, "log", "-1", "--no-show-signature", "--date=raw", people, commit)
	if err != nil {
		return "", err
	}
	author := strings.Split(strings.TrimSpace(out), "\x00")
	if len(author) != 3 {
		return "", fmt.Errorf("the author of commit %s cannot be read", commit)
	}
	by.Env = []string{"GIT_AUTHOR_NAME=" + personOf(author), "GIT_AUTHOR_EMAIL=" + author[1], "GIT_AUTHOR_DATE=@" + author[2]}
	if out, err = p.Git(ctx, "log", "--no-show-signature", "--no-merges", "--date=raw", people, commit, "--not", from, tip); err != nil {
		return "", err
	}
	also := map[string]bool{}
	for line := range strings.Lines(out) {
		other := strings.Split(strings.TrimSpace(line), "\x00")
		if len(other) == 3 && (personOf(other) != personOf(author) || other[1] != author[1]) {
			also[fmt.Sprintf("Co-authored-by: %s <%s>\n", personOf(other), other[1])] = true
		}
	}
	if len(also) == 0 {
		return "", nil
	}
	return "\n" + strings.Join(slices.Sorted(maps.Keys(also)), ""), nil
}

func personOf(author []string) string {
	const crud = " .,:;<>\"\\'"
	return cmp.Or(strings.Trim(author[0], crud), strings.Trim(author[1], crud), "unknown")
}

func (r Repository) DropHanded(ctx context.Context, over map[string]bool, shared bool) error {
	t := r.Tree()
	for id := range over {
		if err := t.Drop(ctx, HandedRefs+id+"/"); err != nil {
			return err
		}
	}
	remote, alone := r.Remote(ctx)
	if alone != nil || !shared {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, Bringing)
	defer cancel()
	list, err := t.Git(ctx, "ls-remote", remote, HandedRefs+"*")
	if err != nil {
		return err
	}
	push := []string{"push", "--quiet", remote, "--delete"}
	none := len(push)
	for line := range strings.Lines(list) {
		_, ref, _ := strings.Cut(strings.TrimSpace(line), "\t")
		id, _, _ := strings.Cut(strings.TrimPrefix(ref, HandedRefs), "/")
		if over[id] {
			push = append(push, ref)
		}
	}
	if len(push) == none {
		return nil
	}
	_, err = t.Git(ctx, push...)
	return err
}
