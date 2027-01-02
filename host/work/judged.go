package work

import (
	"context"
	"fmt"
	"strings"

	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
)

func (f *Factory) Judged(ctx context.Context, s *Status) {
	for i, l := range s.Person {
		if l.Item == "" || l.Gate == "" {
			continue
		}
		change, err := f.JudgedChange(ctx, l.Item)
		if err != nil {
			change.Cannot = "the change cannot be shown: " + factory.Veil(err.Error())
		}
		s.Person[i].Change = &change
	}
}

func (f *Factory) JudgedChange(ctx context.Context, id string) (change factory.Judged, err error) {
	it, err := f.Item(id)
	if err != nil {
		return change, err
	}
	p, err := f.Place(ctx, id)
	if err != nil {
		return change, err
	}
	if p.HasCommits() && len(it.Revision.Paths) == 0 {
		return factory.Judged{Cannot: fmt.Sprintf("revision %s changes no file", it.Revision.ID)}, nil
	}
	if err := f.HasWork(ctx, p, it.Revision.ID); err != nil {
		return change, err
	}
	at := p.Tree
	if p.HasCommits() {
		at = p.Repository.Tree()
	}
	if it.Revision.Paths, err = p.Changed(ctx, it.Revision); err != nil {
		return change, err
	}
	if len(it.Revision.Paths) == 0 {
		return factory.Judged{Cannot: fmt.Sprintf("revision %s changes no file", it.Revision.ID)}, nil
	}
	return at.ByFile(ctx, it.Revision)
}

func (f *Factory) Shows(ctx context.Context, a engine.Action) string {
	text, err := f.unlike(ctx, a)
	if err != nil {
		text = "the lines cannot be shown: " + err.Error()
	}
	return factory.Veil(text)
}

func (f *Factory) unlike(ctx context.Context, a engine.Action) (string, error) {
	p, err := f.Place(ctx, a.Item)
	if err != nil {
		return "", err
	}
	at := p.Tree
	if p.HasCommits() {
		at = p.Repository.Tree()
	}
	if _, err := at.Git(ctx, "update-ref", p.Left(a.Revision.ID), a.Revision.ID); err != nil {
		return "", err
	}
	paths := a.Last.Paths()
	if a.Last.Event == 0 || len(paths) == 0 {
		return "", nil
	}
	was := a.Last.Revision
	if p.HasCommits() {
		asked, cancel := context.WithTimeout(ctx, factory.GitLimit())
		defer cancel()
		if err := p.Repository.Fetch(asked, p.ID, was.ID); err != nil {
			return "", err
		}
	}
	if err := f.HasWork(ctx, p, was.ID); err != nil {
		return "", err
	}
	was.Paths = paths
	then, err := at.ByFile(ctx, was)
	if err != nil {
		return "", err
	}
	a.Revision.Paths = paths
	now, err := at.ByFile(ctx, a.Revision)
	if err != nil {
		return "", err
	}
	var said []string
	for i, path := range paths {
		lines, err := at.Between(ctx, then.Files[i].Text, now.Files[i].Text)
		if err != nil {
			return "", err
		}
		said = append(said, path+":\n"+lines)
	}
	return strings.Join(said, "\n"), nil
}
