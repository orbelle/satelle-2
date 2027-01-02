package work

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"

	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
)

var sameCommit = []string{
	"GIT_AUTHOR_NAME=Satelle", "GIT_AUTHOR_EMAIL=satelle@localhost", "GIT_AUTHOR_DATE=2000-01-01T00:00:00Z",
	"GIT_COMMITTER_NAME=Satelle", "GIT_COMMITTER_EMAIL=satelle@localhost", "GIT_COMMITTER_DATE=2000-01-01T00:00:00Z",
}

func (f *Factory) FilesRemote(ctx context.Context) (string, error) {
	name, none := f.Remote(ctx)
	if none == nil {
		return name, nil
	}
	if remotes, err := f.Tree().Line(ctx, "remote"); err != nil || remotes != "" {
		return "", errors.Join(err, none)
	}
	return "", nil
}

func (f *Factory) Carrying(ctx context.Context, p factory.Place) (ref string, free func()) {
	ref = "refs/satelle/files/" + p.ID + "/" + factory.NewUUID()
	return ref, func() {
		ends, cancel := context.WithTimeout(context.WithoutCancel(ctx), factory.Bringing)
		defer cancel()
		for _, t := range []factory.Tree{f.Tree(), p.Tree} {
			if _, err := t.Git(ends, "-c", "core.packedRefsTimeout=-1", "update-ref", "-d", ref); err != nil {
				f.Say(fmt.Sprintf("what carried the files of %s stays as %s: %v", p.ID, ref, err))
			}
		}
	}
}

func (f *Factory) SendFiles(ctx context.Context, p factory.Place, files string) error {
	remote, err := f.FilesRemote(ctx)
	if err != nil || remote == "" {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, factory.Bringing)
	defer cancel()
	p.Tree = p.Stored()
	p.Env = sameCommit
	commit, err := p.Feed(ctx, "The files of "+p.ID+"\n", "commit-tree", files)
	if err != nil {
		return err
	}
	commit = strings.TrimSpace(commit)
	ref, free := f.Carrying(ctx, p)
	defer free()
	if _, err := p.Git(ctx, "update-ref", ref, commit); err != nil {
		return err
	}
	if err := f.Tree().Copies(ctx, p.GitDir, ref, ref); err != nil {
		return err
	}
	_, err = f.Tree().Git(ctx, "push", "--quiet", remote, "+"+commit+":"+factory.Shared(p.ID, files))
	return err
}

func (f *Factory) filesAt(ctx context.Context, p factory.Place, to engine.Revision, held, own bool) (string, error) {
	files, err := p.Files(ctx)
	if err != nil {
		return "", err
	}
	stays, step := false, ""
	if !own {
		if stays, step, err = p.StaysHere(ctx, files, to.ID); err != nil {
			return "", err
		}
	}
	if to.ID == "" && stays {
		if _, to.ID, err = p.Judged(ctx, p.ID); err != nil {
			return "", err
		}
	}
	if to.ID == "" {
		return files, nil
	}
	found, _ := f.Turns.LoadOrStore(p.ID, &Turn{})
	t := found.(*Turn)
	at, now := f.lastAt(ctx, p), Aligned{to.ID, f.Settled(p.ID)}
	if files == to.ID {
		if at == now {
			return files, nil
		}
		free := held || t.Work.TryLock()
		if free && !held {
			defer t.Work.Unlock()
		}
		return files, f.mark(ctx, p, at, now, free)
	}
	remote, err := f.FilesRemote(ctx)
	if err != nil {
		return "", err
	}
	if err := f.HasWork(ctx, p, to.ID); err != nil || remote == "" && !stays {
		return files, err
	}
	if !stays && (at.Revision == to.ID || at.Revision == "" && !f.Role.Many()) {
		if elsewhere, err := f.elsewhere(p, at.Revision); err != nil || !elsewhere {
			return files, err
		}
	}
	if !held {
		if !t.Work.TryLock() {
			return "", fmt.Errorf("%s is at %s, and work on another revision is still being stopped here", p.ID, to.ID)
		}
		defer t.Work.Unlock()
	}
	if step != "" {
		if err := f.keepsUnjudged(ctx, p, step, files); err != nil {
			return "", err
		}
	}
	if err := errors.Join(p.Drop(ctx, "refs/satelle/start/"+p.ID+"/"), f.laysOut(ctx, p, to.ID)); err != nil {
		return "", err
	}
	return to.ID, f.mark(ctx, p, at, now, true)
}

func (f *Factory) laysOut(ctx context.Context, p factory.Place, to string) error {
	files, err := p.Files(ctx)
	if err != nil || files == to {
		return err
	}
	if _, err := p.Git(ctx, "update-ref", p.Left(files), files); err != nil {
		return err
	}
	f.Say(fmt.Sprintf("the files of %s are put back to %s of the ledger, and what was there is kept as %s in %s", p.ID, to, p.Left(files), p.GitDir))
	_, err = p.Git(ctx, "read-tree", "--reset", "-u", to)
	return err
}

func (f *Factory) refills(ctx context.Context, p factory.Place) error {
	it, err := f.Item(p.ID)
	if err != nil || it.Revision.ID == "" || f.HasWork(ctx, p, it.Revision.ID) != nil {
		return err
	}
	if err := p.Unlock(ctx); err != nil {
		return err
	}
	_, files, _, err := p.Folder()
	if err != nil {
		return err
	}
	if files != 0 {
		return f.laysOut(ctx, p, it.Revision.ID)
	}
	_, err = p.Git(ctx, "read-tree", "--reset", "-u", it.Revision.ID)
	return err
}

const removed = ".gone"

func (f *Factory) tidyFiles(ctx context.Context, p factory.Place) error {
	f.Making.Lock()
	defer f.Making.Unlock()
	defer f.Steady(p.ID)()
	last, over := f.Ended(p.ID)
	if !over || f.Working(p.ID) {
		return nil
	}
	mark, files, holdsGit, err := p.Folder()
	if err != nil {
		return err
	}
	if holdsGit {
		return errors.New("it holds a git repository, whose files are in no revision")
	}
	if files != 0 {
		if at, ok := f.stays.Load(p.ID); ok && at == mark+last {
			return nil
		}
		holds, err := p.Files(ctx)
		if err != nil {
			return err
		}
		if holds != last {
			if mark != "" {
				f.stays.Store(p.ID, mark+last)
			}
			return fmt.Errorf("it holds something else than revision %s, at which the item ended", cmp.Or(last, "none"))
		}
	}
	for _, path := range []string{p.Dir + ".ready", p.Known()} {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	for _, of := range []*sync.Map{&f.At, &f.Seen, &f.stays} {
		of.Delete(p.ID)
	}
	gone := p.Dir + removed
	if err := errors.Join(os.RemoveAll(gone), os.Rename(p.Dir, gone)); err != nil {
		return err
	}
	return os.RemoveAll(gone)
}
