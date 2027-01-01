package factory

import (
	"context"
	"slices"
	"strings"

	"github.com/orbelle/satelle/v2/cloud/query"
	"github.com/orbelle/satelle/v2/engine"
)

type (
	Judged  = query.Judged
	Changed = query.Changed
)

func (p Place) Changed(ctx context.Context, r engine.Revision) ([]string, error) {
	if p.HasCommits() || r.ID == "" || len(r.Paths) != 0 {
		return r.Paths, nil
	}
	list, err := p.Git(ctx, "ls-tree", "-r", "-z", "--name-only", r.ID)
	return Names(list), err
}

func (t Tree) ByFile(ctx context.Context, r engine.Revision) (change Judged, err error) {
	base := r.Base
	if base == "" {
		if base, err = t.Line(ctx, "hash-object", "-t", "tree", "--stdin"); err != nil {
			return change, err
		}
	}
	for _, path := range r.Paths {
		text, err := t.Git(ctx, "diff-tree", "-r", "-p", "--no-renames", "--no-ext-diff", "--no-textconv", "--no-color", base, r.ID, "--", ":(literal)"+path)
		if err != nil {
			return Judged{}, err
		}
		change.Files = append(change.Files, Changed{Path: Veil(path), Text: Veil(text)})
	}
	return change, nil
}

func (t Tree) Between(ctx context.Context, was, now string) (string, error) {
	if slices.ContainsFunc([]string{was, now}, func(text string) bool { return strings.Contains(text, "\nBinary files ") }) {
		return "it is binary, and its bytes are not shown", nil
	}
	was, now = unplaced(was), unplaced(now)
	if was == now {
		return "the same lines are changed at another place", nil
	}
	var ids []string
	for _, text := range []string{was, now} {
		out, err := t.Feed(ctx, text, "hash-object", "-w", "--stdin")
		if err != nil {
			return "", err
		}
		ids = append(ids, strings.TrimSpace(out))
	}
	diff, err := t.Git(ctx, "diff", "--no-ext-diff", "--no-textconv", "--no-color", ids[0], ids[1])
	if err != nil {
		return "", err
	}
	_, lines, _ := strings.Cut(diff, "\n@@")
	_, lines, _ = strings.Cut(lines, "\n")
	return strings.TrimRight(strings.ReplaceAll(unplaced(lines), "\n@@\n", "\n"), "\n"), nil
}

func unplaced(patch string) string {
	var kept []string
	for line := range strings.Lines(patch) {
		switch {
		case strings.HasPrefix(line, "index "):
		case strings.HasPrefix(line, "@@ "):
			kept = append(kept, "@@\n")
		default:
			kept = append(kept, line)
		}
	}
	return strings.Join(kept, "")
}
