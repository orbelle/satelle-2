package share

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/work"
)

func (f *Factory) FetchFiles(ctx context.Context, p factory.Place, files string) error {
	remote, err := f.FilesRemote(ctx)
	if err != nil {
		return err
	}
	if f.HasWork(ctx, p, files) == nil {
		return nil
	}
	if p, err = f.Made(ctx, p.ID); err != nil {
		return err
	}
	p.Tree = p.Stored()
	asked, cancel := context.WithTimeout(ctx, factory.Bringing)
	defer cancel()
	ref, free := f.Carrying(ctx, p)
	defer free()
	if err := f.Tree().Copies(asked, remote, factory.Shared(p.ID, files), ref); err != nil {
		return err
	}
	if err := p.Copies(asked, f.Root, ref, ref); err != nil {
		return err
	}
	if got := p.Ref(ctx, ref+"^{tree}"); got != files {
		return fmt.Errorf("%s of the remote %s holds %s and not the files %s", factory.Shared(p.ID, files), remote, got, files)
	}
	return nil
}

func (f *Factory) syncFiles(ctx context.Context, p factory.Place, files string) error {
	if f.HasWork(ctx, p, files) == nil {
		return f.SendFiles(ctx, p, files)
	}
	return f.FetchFiles(ctx, p, files)
}

func (f *Factory) filesWait(ctx context.Context, a engine.Action) string {
	if name, err := f.Target(a.Item); err != nil || name != "" || a.Revision.ID == "" {
		return ""
	}
	remote, err := f.FilesRemote(ctx)
	if err != nil {
		return err.Error()
	}
	if remote == "" {
		return ""
	}
	if !f.HasPushed(a.Item, a.Revision.ID) {
		return fmt.Sprintf("the files of %s at %.12s are not known to be at the git remote of the factory yet", a.Item, a.Revision.ID)
	}
	if at, ok := f.At.Load(a.Item); !ok || at.(work.Aligned).Revision != a.Revision.ID {
		return fmt.Sprintf("the files of %s are not yet those of %.12s on this machine", a.Item, a.Revision.ID)
	}
	return ""
}

func (f *Factory) ShareFiles(ctx context.Context, tell func(string), beside func(func())) {
	f.Forgets()
	if remote, err := f.FilesRemote(ctx); err != nil || remote == "" {
		return
	}
	_, prime := f.Role.May()
	for _, s := range f.Unsettled() {
		p, err := f.Place(ctx, s.ID)
		if err != nil || p.HasCommits() {
			continue
		}
		s.Place = p
		if f.HasWork(ctx, p, s.Revision) != nil && !prime {
			f.Paused.Store(s.Ref(), time.Now().Add(factory.Again))
			continue
		}
		f.Paused.Store(s.Ref(), time.Now().Add(factory.Bringing))
		beside(func() {
			err := f.syncFiles(ctx, p, s.Revision)
			f.Paused.Store(s.Ref(), time.Now().Add(factory.Pause))
			f.SharedNow(ctx, s, err, false, tell)
		})
	}
}

func (f *Factory) SweepFiles(ctx context.Context) error {
	remote, err := f.FilesRemote(ctx)
	if err != nil || remote == "" {
		return nil
	}
	defer f.Forgets()
	return f.Tree().DropShared(ctx, remote, func(ref string) bool {
		name := strings.TrimPrefix(ref, "refs/heads/satelle/")
		id := name[:max(0, strings.LastIndex(name, "."))]
		last, over := f.Ended(id)
		if !over {
			return false
		}
		p, err := f.Place(ctx, id)
		return err == nil && !p.HasCommits() && (ref != factory.Shared(id, last) || f.FetchFiles(ctx, p, last) == nil)
	})
}
