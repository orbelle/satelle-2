package host

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/orbelle/satelle/v2/engine"
)

var sameCommit = []string{
	"GIT_AUTHOR_NAME=Satelle", "GIT_AUTHOR_EMAIL=satelle@localhost", "GIT_AUTHOR_DATE=2000-01-01T00:00:00Z",
	"GIT_COMMITTER_NAME=Satelle", "GIT_COMMITTER_EMAIL=satelle@localhost", "GIT_COMMITTER_DATE=2000-01-01T00:00:00Z",
}

func (f *Factory) filesRemote(ctx context.Context) (string, error) {
	name, none := f.remote(ctx)
	if none == nil {
		return name, nil
	}
	if remotes, err := f.tree().line(ctx, "remote"); err != nil || remotes != "" {
		return "", errors.Join(err, none)
	}
	return "", nil
}

func (f *Factory) carrying(ctx context.Context, p place) (ref string, free func()) {
	ref = "refs/satelle/files/" + p.id + "/" + newUUID()
	return ref, func() {
		ends, cancel := context.WithTimeout(context.WithoutCancel(ctx), bringing)
		defer cancel()
		for _, t := range []tree{f.tree(), p.tree} {
			if _, err := t.git(ends, "-c", "core.packedRefsTimeout=-1", "update-ref", "-d", ref); err != nil {
				f.tell(fmt.Sprintf("what carried the files of %s stays as %s: %v", p.id, ref, err))
			}
		}
	}
}

func (t tree) copies(ctx context.Context, from, ref, to string) error {
	_, err := t.git(ctx, "fetch", "--quiet", "--no-tags", "--no-write-fetch-head", "--no-recurse-submodules", "--no-auto-gc", "--refmap=", from, "+"+ref+":"+to)
	return err
}

func (f *Factory) sendFiles(ctx context.Context, p place, files string) error {
	remote, err := f.filesRemote(ctx)
	if err != nil || remote == "" {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, bringing)
	defer cancel()
	p.tree = p.stored()
	p.env = sameCommit
	commit, err := p.feed(ctx, "The files of "+p.id+"\n", "commit-tree", files)
	if err != nil {
		return err
	}
	commit = strings.TrimSpace(commit)
	ref, free := f.carrying(ctx, p)
	defer free()
	if _, err := p.git(ctx, "update-ref", ref, commit); err != nil {
		return err
	}
	if err := f.tree().copies(ctx, p.gitDir, ref, ref); err != nil {
		return err
	}
	_, err = f.tree().git(ctx, "push", "--quiet", remote, "+"+commit+":"+shared(p.id, files))
	return err
}

func (f *Factory) fetchFiles(ctx context.Context, p place, files string) error {
	remote, err := f.filesRemote(ctx)
	if err != nil {
		return err
	}
	if f.hasWork(ctx, p, files) == nil {
		return nil
	}
	if p, err = f.made(ctx, p.id); err != nil {
		return err
	}
	p.tree = p.stored()
	asked, cancel := context.WithTimeout(ctx, bringing)
	defer cancel()
	ref, free := f.carrying(ctx, p)
	defer free()
	if err := f.tree().copies(asked, remote, shared(p.id, files), ref); err != nil {
		return err
	}
	if err := p.copies(asked, f.Root, ref, ref); err != nil {
		return err
	}
	if got := p.ref(ctx, ref+"^{tree}"); got != files {
		return fmt.Errorf("%s of the remote %s holds %s and not the files %s", shared(p.id, files), remote, got, files)
	}
	return nil
}

func (f *Factory) getsFiles(ctx context.Context, p place, files string) (err error) {
	for began := time.Now(); ; wait(ctx, again) {
		if err = f.fetchFiles(ctx, p, files); err == nil || ctx.Err() != nil || time.Since(began) >= stubborn {
			return err
		}
	}
}

func (f *Factory) bringFiles(ctx context.Context, p place, to engine.Revision) error {
	if to.ID == "" {
		return nil
	}
	if err := f.fetchFiles(ctx, p, to.ID); err != nil {
		return err
	}
	found, _ := f.turns.LoadOrStore(p.id, &turn{})
	t := found.(*turn)
	t.work.Lock()
	defer t.work.Unlock()
	defer f.steady(p.id)()
	files, err := p.files(ctx)
	if err == nil && files != to.ID {
		err = errors.Join(p.drop(ctx, "refs/satelle/start/"+p.id+"/"), f.laysOut(ctx, p, to.ID))
	}
	if err != nil {
		return err
	}
	return f.mark(ctx, p, f.lastAt(ctx, p), aligned{to.ID, f.settled(p.id)}, true)
}

func (f *Factory) syncFiles(ctx context.Context, p place, files string) error {
	if f.hasWork(ctx, p, files) == nil {
		return f.sendFiles(ctx, p, files)
	}
	return f.fetchFiles(ctx, p, files)
}

func (f *Factory) filesAt(ctx context.Context, p place, to engine.Revision, held, own bool) (string, error) {
	files, err := p.files(ctx)
	if err != nil {
		return "", err
	}
	stays, step := false, ""
	if !own {
		if stays, step, err = p.staysHere(ctx, files, to.ID); err != nil {
			return "", err
		}
	}
	if to.ID == "" && stays {
		if _, to.ID, err = p.judged(ctx, p.id); err != nil {
			return "", err
		}
	}
	if to.ID == "" {
		return files, nil
	}
	found, _ := f.turns.LoadOrStore(p.id, &turn{})
	t := found.(*turn)
	at, now := f.lastAt(ctx, p), aligned{to.ID, f.settled(p.id)}
	if files == to.ID {
		if at == now {
			return files, nil
		}
		free := held || t.work.TryLock()
		if free && !held {
			defer t.work.Unlock()
		}
		return files, f.mark(ctx, p, at, now, free)
	}
	remote, err := f.filesRemote(ctx)
	if err != nil {
		return "", err
	}
	if err := f.hasWork(ctx, p, to.ID); err != nil || remote == "" && !stays {
		return files, err
	}
	if !stays && (at.revision == to.ID || at.revision == "" && !f.role.many()) {
		if elsewhere, err := f.elsewhere(p, at.revision); err != nil || !elsewhere {
			return files, err
		}
	}
	if !held {
		if !t.work.TryLock() {
			return "", fmt.Errorf("%s is at %s, and work on another revision is still being stopped here", p.id, to.ID)
		}
		defer t.work.Unlock()
	}
	if step != "" {
		if err := f.keepsUnjudged(ctx, p, step, files); err != nil {
			return "", err
		}
	}
	if err := errors.Join(p.drop(ctx, "refs/satelle/start/"+p.id+"/"), f.laysOut(ctx, p, to.ID)); err != nil {
		return "", err
	}
	return to.ID, f.mark(ctx, p, at, now, true)
}

func (f *Factory) laysOut(ctx context.Context, p place, to string) error {
	files, err := p.files(ctx)
	if err != nil || files == to {
		return err
	}
	if _, err := p.git(ctx, "update-ref", p.left(files), files); err != nil {
		return err
	}
	f.tell(fmt.Sprintf("the files of %s are put back to %s of the ledger, and what was there is kept as %s in %s", p.id, to, p.left(files), p.gitDir))
	_, err = p.git(ctx, "read-tree", "--reset", "-u", to)
	return err
}

func (f *Factory) refills(ctx context.Context, p place) error {
	it, err := f.item(p.id)
	if err != nil || it.Revision.ID == "" || f.hasWork(ctx, p, it.Revision.ID) != nil {
		return err
	}
	if err := p.unlock(ctx); err != nil {
		return err
	}
	_, files, _, err := p.folder()
	if err != nil {
		return err
	}
	if files != 0 {
		return f.laysOut(ctx, p, it.Revision.ID)
	}
	_, err = p.git(ctx, "read-tree", "--reset", "-u", it.Revision.ID)
	return err
}

const removed = ".gone"

func (f *Factory) tidyFiles(ctx context.Context, p place) error {
	f.making.Lock()
	defer f.making.Unlock()
	defer f.steady(p.id)()
	last, over := f.ended(p.id)
	if !over || f.working(p.id) {
		return nil
	}
	mark, files, holdsGit, err := p.folder()
	if err != nil {
		return err
	}
	if holdsGit {
		return errors.New("it holds a git repository, whose files are in no revision")
	}
	if files != 0 {
		if at, ok := f.stays.Load(p.id); ok && at == mark+last {
			return nil
		}
		holds, err := p.files(ctx)
		if err != nil {
			return err
		}
		if holds != last {
			if mark != "" {
				f.stays.Store(p.id, mark+last)
			}
			return fmt.Errorf("it holds something else than revision %s, at which the item ended", cmp.Or(last, "none"))
		}
	}
	for _, path := range []string{p.dir + ".ready", p.known()} {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	for _, of := range []*sync.Map{&f.at, &f.seen, &f.stays} {
		of.Delete(p.id)
	}
	gone := p.dir + removed
	if err := errors.Join(os.RemoveAll(gone), os.Rename(p.dir, gone)); err != nil {
		return err
	}
	return os.RemoveAll(gone)
}

func (f *Factory) filesWait(ctx context.Context, a engine.Action) string {
	if name, err := f.target(a.Item); err != nil || name != "" || a.Revision.ID == "" {
		return ""
	}
	remote, err := f.filesRemote(ctx)
	if err != nil {
		return err.Error()
	}
	if remote == "" {
		return ""
	}
	if !f.hasPushed(a.Item, a.Revision.ID) {
		return fmt.Sprintf("the files of %s at %.12s are not known to be at the git remote of the factory yet", a.Item, a.Revision.ID)
	}
	if at, ok := f.at.Load(a.Item); !ok || at.(aligned).revision != a.Revision.ID {
		return fmt.Sprintf("the files of %s are not yet those of %.12s on this machine", a.Item, a.Revision.ID)
	}
	return ""
}

func (f *Factory) shareFiles(ctx context.Context, tell func(string), beside func(func())) {
	f.forgets()
	if remote, err := f.filesRemote(ctx); err != nil || remote == "" {
		return
	}
	_, prime := f.role.may()
	for _, s := range f.unsettled() {
		p, err := f.place(ctx, s.id)
		if err != nil || p.hasCommits() {
			continue
		}
		s.place = p
		if f.hasWork(ctx, p, s.revision) != nil && !prime {
			f.paused.Store(s.ref(), time.Now().Add(again))
			continue
		}
		f.paused.Store(s.ref(), time.Now().Add(bringing))
		beside(func() {
			err := f.syncFiles(ctx, p, s.revision)
			f.paused.Store(s.ref(), time.Now().Add(pause))
			f.sharedNow(ctx, s, err, false, tell)
		})
	}
}

func (f *Factory) sweepFiles(ctx context.Context) error {
	remote, err := f.filesRemote(ctx)
	if err != nil || remote == "" {
		return nil
	}
	defer f.forgets()
	return f.tree().dropShared(ctx, remote, func(ref string) bool {
		name := strings.TrimPrefix(ref, "refs/heads/satelle/")
		id := name[:max(0, strings.LastIndex(name, "."))]
		last, over := f.ended(id)
		if !over {
			return false
		}
		p, err := f.place(ctx, id)
		return err == nil && !p.hasCommits() && (ref != shared(id, last) || f.fetchFiles(ctx, p, last) == nil)
	})
}
