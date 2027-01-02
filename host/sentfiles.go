package host

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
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
		for _, t := range []tree{f.tree(), p.tree} {
			t.git(context.WithoutCancel(ctx), "update-ref", "-d", ref)
		}
	}
}

func (t tree) copies(ctx context.Context, from, ref, to string) error {
	_, err := t.git(ctx, "fetch", "--quiet", "--no-tags", "--no-write-fetch-head", "--no-recurse-submodules", "--no-auto-gc", "--refmap=", from, "+"+ref+":"+to)
	return err
}

func (f *Factory) stores(ctx context.Context, t tree) error {
	args := []string{"init", "--quiet"}
	if !exists(filepath.Join(t.gitDir, "HEAD")) {
		none, err := f.noFiles(ctx)
		if err != nil {
			return err
		}
		format := "sha1"
		if len(none) == 2*sha256.Size {
			format = "sha256"
		}
		args = append(args, "--object-format="+format)
	}
	if err := os.MkdirAll(t.gitDir, 0o755); err != nil {
		return err
	}
	_, err := t.git(ctx, args...)
	return err
}

func (p place) filesCommit(ctx context.Context, files string) (string, error) {
	t := p.stored()
	t.env = sameCommit
	commit, err := t.feed(ctx, "The files of "+p.id+"\n", "commit-tree", files)
	return strings.TrimSpace(commit), err
}

func (f *Factory) sendFiles(ctx context.Context, p place, files string) error {
	remote, err := f.filesRemote(ctx)
	if err != nil || remote == "" {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, bringing)
	defer cancel()
	commit, err := p.filesCommit(ctx, files)
	if err != nil {
		return err
	}
	p.tree = p.stored()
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
	missing := f.hasWork(ctx, p, files)
	if missing == nil {
		return nil
	}
	remote, err := f.filesRemote(ctx)
	if err != nil {
		return err
	}
	if remote == "" {
		return missing
	}
	p.tree = p.stored()
	f.making.Lock()
	err = f.stores(ctx, p.tree)
	f.making.Unlock()
	if err != nil {
		return err
	}
	asked, cancel := context.WithTimeout(ctx, bringing)
	defer cancel()
	ref, free := f.carrying(ctx, p)
	defer free()
	if err = f.copiesShared(asked, remote, p.id, files, ref); err == nil {
		err = p.copies(asked, f.Root, ref, ref)
	}
	if err == nil {
		return nil
	}
	if ctx.Err() == nil {
		f.pushed.Delete(shared(p.id, files))
		f.got.Delete(p.id)
		f.paused.Delete(shared(p.id, files))
	}
	return fmt.Errorf("the files of %s at %s cannot be fetched from the git remote %s of the factory: %w", p.id, files, remote, err)
}

func (f *Factory) copiesShared(ctx context.Context, remote, id, files, ref string) error {
	if err := f.tree().copies(ctx, remote, shared(id, files), ref); err != nil {
		return err
	}
	if got := f.tree().ref(ctx, ref+"^{tree}"); got != files {
		return fmt.Errorf("%s of the remote %s holds %s and not the files %s", shared(id, files), remote, got, files)
	}
	return nil
}

func (f *Factory) comesFromRemote(ctx context.Context, p place) bool {
	if p.hasCommits() {
		return false
	}
	remote, err := f.filesRemote(ctx)
	return err == nil && remote != ""
}

type listing struct {
	mu    sync.Mutex
	at    time.Time
	there map[string]string
	err   error
}

func (f *Factory) remoteFiles(ctx context.Context, most time.Duration) (there map[string]string, kept bool, err error) {
	remote, err := f.filesRemote(ctx)
	if err != nil || remote == "" {
		return nil, false, err
	}
	l := &f.listed
	l.mu.Lock()
	if !l.at.IsZero() && time.Since(l.at) < most {
		defer l.mu.Unlock()
		return l.there, true, l.err
	}
	l.mu.Unlock()
	began := time.Now()
	there, err = f.tree().allShared(ctx, remote)
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.at.Before(began) {
		l.at, l.there, l.err = began, there, err
	}
	return there, true, err
}

func (f *Factory) filesAway(ctx context.Context, a engine.Action) (why string) {
	p, err := f.place(ctx, a.Item)
	if err != nil || p.hasCommits() || f.hasWork(ctx, p, a.Revision.ID) == nil {
		return ""
	}
	asked, cancel := context.WithTimeout(ctx, answering)
	defer cancel()
	there, kept, err := f.remoteFiles(asked, swept)
	switch {
	case err != nil:
		return fmt.Sprintf("the files of %s at %s cannot be fetched from the git remote of the factory: %v", a.Item, a.Revision.ID, err)
	case kept && there[shared(p.id, a.Revision.ID)] == "":
		return fmt.Sprintf("neither this machine nor the git remote of the factory has the files of %s at %s", a.Item, a.Revision.ID)
	}
	return ""
}

func (f *Factory) syncFiles(ctx context.Context, p place, files string) error {
	if f.hasWork(ctx, p, files) == nil {
		if !exists(p.gitDir) {
			return nil
		}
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
	if err != nil || it.Revision.ID == "" {
		return err
	}
	_, files, _, err := p.folder()
	if err != nil {
		return err
	}
	if missing := f.hasWork(ctx, p, it.Revision.ID); missing != nil {
		if files != 0 {
			return nil
		}
		return missing
	}
	if err := p.unlock(ctx); err != nil {
		return err
	}
	if files != 0 {
		err = f.laysOut(ctx, p, it.Revision.ID)
	} else {
		_, err = p.git(ctx, "read-tree", "--reset", "-u", it.Revision.ID)
	}
	if err != nil {
		return err
	}
	return f.marksMade(ctx, p, it.Revision.ID)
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
	p, err := f.place(ctx, a.Item)
	if err != nil {
		return err.Error()
	}
	if at, ok := f.at.Load(a.Item); p.ready() && (!ok || at.(aligned).revision != a.Revision.ID) {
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
	var round []saved
	for _, s := range f.unsettled() {
		p, err := f.place(ctx, s.id)
		if err != nil || p.hasCommits() {
			continue
		}
		s.place = p
		if s.held = f.hasWork(ctx, p, s.revision) == nil; !s.held && !prime {
			f.paused.Store(s.ref(), time.Now().Add(again))
			continue
		}
		f.paused.Store(s.ref(), time.Now().Add(bringing))
		round = append(round, s)
	}
	if len(round) != 0 {
		beside(func() { f.shareFilesRound(ctx, round, tell, beside) })
	}
}

func (f *Factory) shareFilesRound(ctx context.Context, round []saved, tell func(string), beside func(func())) {
	there, _, err := f.remoteFiles(ctx, 0)
	for _, s := range round {
		switch {
		case err != nil:
			f.paused.Store(s.ref(), time.Now().Add(pause))
			f.sharedNow(ctx, s, err, false, tell)
		case there[s.ref()] != "" && (s.held || !s.ready()):
			f.sharedNow(ctx, s, nil, false, tell)
		case s.held || there[s.ref()] != "":
			beside(func() {
				err := f.syncFiles(ctx, s.place, s.revision)
				f.paused.Store(s.ref(), time.Now().Add(pause))
				f.sharedNow(ctx, s, err, false, tell)
			})
		default:
			f.paused.Store(s.ref(), time.Now().Add(pause))
			f.sharedNow(ctx, s, errors.New("neither this machine nor the git remote has it"), true, tell)
		}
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
