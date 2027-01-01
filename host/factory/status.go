package factory

import (
	"context"

	"github.com/orbelle/satelle/v2/cloud/query"
	"github.com/orbelle/satelle/v2/engine"
)

type (
	Line    = query.StatusLine
	Stories = query.Stories
)

func (f *Factory) Crew(serving bool, see func(query.Crew)) {
	hosts := f.Role.Known()
	Stopped, turn := f.Hiring.stops()
	c := query.Crew{Hosts: hosts, Many: f.Role.Many(), Serving: serving, Own: query.Own{Machine: f.FullName(), Worker: f.Me(), Host: Hostname(), Type: f.Begun.Type, Tags: f.Begun.Tags, Stories: f.Begun.MaxStories, CanRun: f.Begun.CanRun}, Stopped: Stopped, Turn: turn}
	f.Book.View(func(applied engine.Applied, state engine.State) {
		c.Applied, c.State = applied, state
		see(c)
	})
}

func (f *Factory) WorksAt(worker string) int64 {
	if id, away := f.Away(worker); away {
		return id
	}
	return f.Role.This()
}

func (f *Factory) NameOf(worker string) (name string) {
	f.Crew(false, func(c query.Crew) { name = c.Named(worker) })
	return name
}

func (f *Factory) Newer(ctx context.Context, applied string) string {
	t := f.Tree()
	head := t.Commit(ctx, "HEAD")
	if changed, err := t.differs(ctx, applied, head); err != nil || !changed {
		return ""
	}
	if ahead, err := t.Line(ctx, "rev-list", "-1", applied+".."+head, "--", Folder); err != nil || ahead == "" {
		return ""
	}
	return head
}
