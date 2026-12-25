package host

import (
	"context"
	"fmt"

	"github.com/orbelle/satelle/v2/engine"
)

type Judged struct {
	Files  []Changed `json:",omitempty"`
	Cannot string    `json:",omitempty"`
}

type Changed struct {
	Path string
	Text string
}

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
	if len(it.Revision.Paths) == 0 {
		return Judged{Cannot: fmt.Sprintf("revision %s changes no file", it.Revision.ID)}, nil
	}
	p, err := f.place(ctx, id)
	if err != nil {
		return change, err
	}
	if err := f.hasWork(ctx, p, it.Revision.ID); err != nil {
		return change, err
	}
	at := p.tree
	if p.hasCommits() {
		at = p.repository.tree()
	}
	return at.byFile(ctx, it.Revision)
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
