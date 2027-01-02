package host

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/orbelle/satelle/v2/cloud/query"
	"github.com/orbelle/satelle/v2/engine"
)

type (
	Judged  = query.Judged
	Changed = query.Changed
)

func (f *Factory) Judged(ctx context.Context, s *Status) {
	for i, l := range s.Person {
		if l.Item == "" || l.Gate == "" {
			continue
		}
		change, err := f.judged(ctx, l.Item)
		if err != nil {
			change.Cannot = "the change cannot be shown: " + veil(err.Error())
		}
		s.Person[i].Change = &change
	}
}

func (f *Factory) judged(ctx context.Context, id string) (change Judged, err error) {
	it, err := f.item(id)
	if err != nil {
		return change, err
	}
	p, err := f.place(ctx, id)
	if err != nil {
		return change, err
	}
	if p.hasCommits() && len(it.Revision.Paths) == 0 {
		return Judged{Cannot: fmt.Sprintf("revision %s changes no file", it.Revision.ID)}, nil
	}
	at, free, err := f.shownIn(ctx, p, it.Revision.ID)
	if err != nil {
		return change, err
	}
	defer free()
	if it.Revision.Paths, err = p.changed(ctx, at, it.Revision); err != nil {
		return change, err
	}
	if len(it.Revision.Paths) == 0 {
		return Judged{Cannot: fmt.Sprintf("revision %s changes no file", it.Revision.ID)}, nil
	}
	return at.byFile(ctx, it.Revision)
}

func (f *Factory) shownIn(ctx context.Context, p place, revisions ...string) (at tree, free func(), err error) {
	var frees []func()
	free = func() {
		for _, let := range frees {
			let()
		}
	}
	at, own := f.tree(), exists(p.gitDir)
	if p.hasCommits() {
		at = p.repository.tree()
	} else if own {
		at = p.stored()
	}
	remote := ""
	for _, id := range revisions {
		missing := f.hasWork(ctx, p, id)
		if missing == nil {
			continue
		}
		if p.hasCommits() {
			return at, free, missing
		}
		if own {
			err = f.fetchFiles(ctx, p, id)
		} else if remote, err = f.filesRemote(ctx); err == nil && remote == "" {
			err = missing
		} else if err == nil {
			asked, cancel := context.WithTimeout(ctx, bringing)
			ref, let := f.carrying(ctx, p)
			frees = append(frees, let)
			err = f.copiesShared(asked, remote, p.id, id, ref)
			cancel()
		}
		if err != nil {
			free()
			return at, func() {}, err
		}
	}
	return at, free, nil
}

func (p place) changed(ctx context.Context, at tree, r engine.Revision) ([]string, error) {
	if p.hasCommits() || r.ID == "" || len(r.Paths) != 0 {
		return r.Paths, nil
	}
	list, err := at.git(ctx, "ls-tree", "-r", "-z", "--name-only", r.ID)
	return names(list), err
}

func (t tree) byFile(ctx context.Context, r engine.Revision) (change Judged, err error) {
	base := r.Base
	if base == "" {
		if base, err = t.line(ctx, "hash-object", "-t", "tree", "--stdin"); err != nil {
			return change, err
		}
	}
	for _, path := range r.Paths {
		text, err := t.git(ctx, "diff-tree", "-r", "-p", "--no-renames", "--no-ext-diff", "--no-textconv", "--no-color", base, r.ID, "--", ":(literal)"+path)
		if err != nil {
			return Judged{}, err
		}
		change.Files = append(change.Files, Changed{Path: veil(path), Text: veil(text)})
	}
	return change, nil
}

func (f *Factory) shows(ctx context.Context, a engine.Action) string {
	text, err := f.unlike(ctx, a)
	if err != nil {
		text = "the lines cannot be shown: " + err.Error()
	}
	return veil(text)
}

func (f *Factory) unlike(ctx context.Context, a engine.Action) (string, error) {
	p, err := f.place(ctx, a.Item)
	if err != nil {
		return "", err
	}
	if p.hasCommits() || exists(p.gitDir) {
		at, _, err := f.shownIn(ctx, p, a.Revision.ID)
		if err != nil {
			return "", err
		}
		if _, err := at.git(ctx, "update-ref", p.left(a.Revision.ID), a.Revision.ID); err != nil {
			return "", err
		}
	}
	paths := a.Last.Paths()
	if a.Last.Event == 0 || len(paths) == 0 {
		return "", nil
	}
	was := a.Last.Revision
	if p.hasCommits() {
		asked, cancel := context.WithTimeout(ctx, gitLimit())
		defer cancel()
		if err := p.repository.fetch(asked, p.id, was.ID); err != nil {
			return "", err
		}
	}
	at, free, err := f.shownIn(ctx, p, was.ID, a.Revision.ID)
	if err != nil {
		return "", err
	}
	defer free()
	was.Paths = paths
	then, err := at.byFile(ctx, was)
	if err != nil {
		return "", err
	}
	a.Revision.Paths = paths
	now, err := at.byFile(ctx, a.Revision)
	if err != nil {
		return "", err
	}
	var said []string
	for i, path := range paths {
		lines, err := at.between(ctx, then.Files[i].Text, now.Files[i].Text)
		if err != nil {
			return "", err
		}
		said = append(said, path+":\n"+lines)
	}
	return strings.Join(said, "\n"), nil
}

func (t tree) between(ctx context.Context, was, now string) (string, error) {
	if slices.ContainsFunc([]string{was, now}, func(text string) bool { return strings.Contains(text, "\nBinary files ") }) {
		return "it is binary, and its bytes are not shown", nil
	}
	was, now = unplaced(was), unplaced(now)
	if was == now {
		return "the same lines are changed at another place", nil
	}
	var ids []string
	for _, text := range []string{was, now} {
		out, err := t.feed(ctx, text, "hash-object", "-w", "--stdin")
		if err != nil {
			return "", err
		}
		ids = append(ids, strings.TrimSpace(out))
	}
	diff, err := t.git(ctx, "diff", "--no-ext-diff", "--no-textconv", "--no-color", ids[0], ids[1])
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
