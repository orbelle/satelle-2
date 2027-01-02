package host

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"

	"github.com/orbelle/satelle/v2/engine"
)

const removed = ".gone"

var errUnrecorded = errors.New("it holds a revision that is not in the ledger")

func (f *Factory) tidy(ctx context.Context, tell func(string)) {
	found, _ := os.ReadDir(f.runtime("work"))
	for _, dir := range found {
		id := dir.Name()
		if of, left := strings.CutSuffix(id, removed); left {
			if err := os.RemoveAll(f.workDir(id)); err != nil {
				tell(fmt.Sprintf("the folder of %s stays: %v", of, err))
			} else if !exists(f.workDir(of)) {
				os.Remove(f.workDir(of) + ".ready")
				os.Remove(f.workDir(of) + ".known")
			}
			continue
		}
		if !dir.IsDir() || f.atWorkOn(id) {
			continue
		}
		it, err := f.item(id)
		if err != nil {
			continue
		}
		p, err := f.place(ctx, id)
		if err == nil && !it.Ended {
			err = f.putsAway(ctx, p)
		} else if err == nil {
			if err = f.tidyEnded(ctx, p); !exists(p.dir) {
				os.Remove(p.dir + handMark)
			}
		}
		if err != nil {
			what := "folder"
			if p.name != "" {
				what = "worktree"
			}
			tell(fmt.Sprintf("the %s of %s stays: %v", what, id, err))
		}
	}
	f.tidyStored(ctx, tell)
}

func (f *Factory) atWorkOn(id string) bool {
	return f.working(id) || f.share.handles(id) || f.inHands(id)
}

func (f *Factory) tidyEnded(ctx context.Context, p place) error {
	if !p.hasCommits() {
		return f.tidyFiles(ctx, p)
	}
	f.making.Lock()
	defer f.making.Unlock()
	at := p.repository.tree()
	for _, refs := range []string{p.left(""), judgedRefs + p.id + "/", stoppedRefs + p.id + "/", unjudgedRefs + p.id + "/"} {
		if err := at.drop(ctx, refs); err != nil {
			return err
		}
	}
	if _, err := at.git(ctx, "worktree", "remove", p.dir); err != nil {
		return err
	}
	os.Remove(p.dir + ".ready")
	os.Remove(p.known())
	return nil
}

func (f *Factory) tidyFiles(ctx context.Context, p place) error {
	f.making.Lock()
	defer f.making.Unlock()
	defer f.steady(p.id)()
	last, over := f.ended(p.id)
	if !over || f.working(p.id) {
		return nil
	}
	return f.dropsFiles(ctx, p, last, func(holds string) error {
		if holds != last {
			return fmt.Errorf("it holds something else than revision %s, at which the item ended", cmp.Or(last, "none"))
		}
		return nil
	})
}

func (f *Factory) putsAway(ctx context.Context, p place) error {
	was, err := os.ReadFile(p.dir + ".ready")
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if len(was) == 0 {
		if _, err := f.made(ctx, p.id); err != nil {
			return err
		}
		was = []byte(p.name + "\n")
	}
	f.making.Lock()
	defer f.making.Unlock()
	l, err := f.lockMaking()
	if errors.Is(err, syscall.EWOULDBLOCK) {
		return nil
	}
	if err != nil {
		return err
	}
	defer l.release()
	if err := l.clear(ctx); err != nil {
		return err
	}
	defer f.steady(p.id)()
	it, err := f.item(p.id)
	if err != nil || it.Ended || f.atWorkOn(p.id) {
		return err
	}
	name := strings.TrimSuffix(string(was), "\n")
	moved := name != p.name
	if moved {
		if p, err = f.placeBefore(ctx, p, name); err != nil {
			return err
		}
	}
	if p.hasCommits() {
		err = f.dropsWorktree(ctx, p, it, moved)
	} else {
		err = f.dropsOpenFiles(ctx, p, it, moved)
	}
	if errors.Is(err, errUnrecorded) {
		return nil
	}
	return err
}

func (f *Factory) placeBefore(ctx context.Context, p place, name string) (place, error) {
	before := place{id: p.id, name: name, tree: tree{dir: p.dir, ceiling: p.ceiling}}
	if name == "" {
		before.gitDir = f.runtime("files", p.id+".git")
		return before, nil
	}
	c, err := f.Config(ctx)
	if err != nil {
		return before, err
	}
	var ok bool
	if before.repository, ok = c.Repositories[name]; !ok {
		return before, fmt.Errorf("it is of repository %s, and %s does not hold that", name, configFile)
	}
	return before, nil
}

func (f *Factory) isRecorded(it engine.Item, at, first string) bool {
	if it.Revision.ID == "" {
		return at == first
	}
	if _, prime := f.role.may(); prime {
		return at == it.Revision.ID
	}
	return slices.Contains(it.Recorded(), at)
}

func (f *Factory) dropsWorktree(ctx context.Context, p place, it engine.Item, moved bool) error {
	head := p.commit(ctx, "HEAD")
	if head == "" {
		return cmp.Or(ctx.Err(), errors.New("it is at no commit"))
	}
	if !moved && !f.isRecorded(it, head, p.ref(ctx, p.base())) {
		return errUnrecorded
	}
	left, err := p.git(ctx, "status", "--porcelain", "--untracked-files=normal", "--ignore-submodules=none")
	if err != nil {
		return err
	}
	if left != "" {
		return errors.New("it holds what is not committed")
	}
	common, err := p.shared(ctx)
	if err != nil {
		return err
	}
	at := tree{dir: common}
	if err := f.branchTo(ctx, at, p, head); err != nil {
		return err
	}
	ready := p.dir + ".ready"
	if err := os.Remove(ready); err != nil {
		return err
	}
	if _, err := at.git(ctx, "worktree", "remove", p.dir); err != nil {
		if exists(filepath.Join(p.dir, ".git")) {
			err = errors.Join(err, writeFile(ready, p.name+"\n"))
		}
		return err
	}
	f.forgetsFolder(p)
	return nil
}

func (f *Factory) forgetsFolder(p place) {
	os.Remove(p.known())
	for _, of := range []*sync.Map{&f.at, &f.seen, &f.stays, &f.rested} {
		of.Delete(p.id)
	}
}

func (f *Factory) dropsOpenFiles(ctx context.Context, p place, it engine.Item, moved bool) error {
	none, err := f.noFiles(ctx)
	if err != nil {
		return err
	}
	return f.dropsFiles(ctx, p, "", func(holds string) error {
		ref := p.at()
		if moved {
			ref = p.left(holds)
		} else if !f.isRecorded(it, holds, none) {
			return errUnrecorded
		}
		_, err := p.git(ctx, "update-ref", ref, holds)
		return err
	})
}

func (f *Factory) dropsFiles(ctx context.Context, p place, last string, fits func(holds string) error) error {
	mark, files, holdsGit, err := p.folder()
	if err != nil {
		return err
	}
	if holdsGit {
		return errors.New("it holds a git repository, whose files are in no revision")
	}
	_, over := f.ended(p.id)
	if files != 0 || !over {
		if at, ok := f.stays.Load(p.id); ok && at == mark+last {
			return nil
		}
		holds, err := p.files(ctx)
		if err != nil {
			return err
		}
		if err := fits(holds); err != nil {
			if mark != "" && over {
				f.stays.Store(p.id, mark+last)
			}
			return err
		}
	}
	gone := p.dir + removed
	if err := errors.Join(os.RemoveAll(gone), os.Rename(p.dir, gone)); err != nil {
		return err
	}
	if err := os.Remove(p.dir + ".ready"); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	f.forgetsFolder(p)
	return os.RemoveAll(gone)
}

type storedFiles struct {
	place
	revision string
}

func (f *Factory) tidyStored(ctx context.Context, tell func(string)) {
	found, _ := os.ReadDir(f.runtime("files"))
	var all []storedFiles
	for _, dir := range found {
		if strings.HasSuffix(dir.Name(), removed) {
			if err := os.RemoveAll(f.runtime("files", dir.Name())); err != nil {
				tell(err.Error())
			}
			continue
		}
		id, is := strings.CutSuffix(dir.Name(), ".git")
		if !is || exists(f.workDir(id)) || f.atWorkOn(id) {
			continue
		}
		it, err := f.item(id)
		if at, ok := f.rested.Load(id); err != nil || it.Ended || ok && at == it.Revision.ID {
			continue
		}
		if p, err := f.place(ctx, id); err == nil && !p.hasCommits() {
			all = append(all, storedFiles{place: p, revision: it.Revision.ID})
		}
	}
	if len(all) == 0 {
		return
	}
	there, kept, err := f.remoteFiles(ctx, 0)
	if err != nil || !kept {
		return
	}
	sent := false
	ready := all[:0]
	for _, s := range all {
		var needs map[string]string
		it, err := f.item(s.id)
		if err == nil {
			needs, err = f.needsOf(ctx, s.place, it)
		}
		if errors.Is(err, errUnrecorded) {
			f.rested.Store(s.id, s.revision)
			continue
		}
		for _, files := range it.Recorded() {
			ref := shared(s.id, files)
			if commit, here := needs[ref]; err == nil && here && there[ref] != commit {
				err, sent = f.sendFiles(ctx, s.place, files), true
			}
		}
		if err != nil {
			if ctx.Err() == nil {
				tell(fmt.Sprintf("the git folder of %s stays: %v", s.id, err))
			}
			continue
		}
		ready = append(ready, s)
	}
	if sent {
		if there, _, err = f.remoteFiles(ctx, 0); err != nil {
			return
		}
	}
	for _, s := range ready {
		if err := f.dropsStored(ctx, s, there); err != nil {
			tell(fmt.Sprintf("the git folder of %s stays: %v", s.id, err))
		}
	}
}

func (f *Factory) needsOf(ctx context.Context, p place, it engine.Item) (map[string]string, error) {
	none, err := f.noFiles(ctx)
	if err != nil {
		return nil, err
	}
	at := p.stored()
	list, err := at.git(ctx, "for-each-ref", "--format=%(refname)")
	if err != nil {
		return nil, err
	}
	var trees []string
	for _, ref := range strings.Fields(list) {
		for _, only := range []string{stoppedRefs, unjudgedRefs, p.start(it.Visit)} {
			if strings.HasPrefix(ref, only) {
				return nil, errUnrecorded
			}
		}
		files := at.ref(ctx, ref+"^{tree}")
		if files == "" {
			return nil, cmp.Or(ctx.Err(), fmt.Errorf("%s names no files", ref))
		}
		trees = append(trees, files)
	}
	for _, files := range it.Recorded() {
		if f.hasWork(ctx, p, files) == nil {
			trees = append(trees, files)
		}
	}
	needs := map[string]string{}
	for _, files := range trees {
		if files == none {
			continue
		}
		if needs[shared(p.id, files)], err = p.filesCommit(ctx, files); err != nil {
			return nil, err
		}
	}
	return needs, nil
}

func (f *Factory) dropsStored(ctx context.Context, s storedFiles, there map[string]string) error {
	f.making.Lock()
	defer f.making.Unlock()
	defer f.steady(s.id)()
	it, err := f.item(s.id)
	if err != nil || it.Ended || it.Revision.ID != s.revision || exists(s.dir) || f.atWorkOn(s.id) {
		return err
	}
	needs, err := f.needsOf(ctx, s.place, it)
	if err != nil && !errors.Is(err, errUnrecorded) {
		return err
	}
	for ref, commit := range needs {
		if there[ref] != commit {
			err = errUnrecorded
		}
	}
	if err != nil {
		f.rested.Store(s.id, s.revision)
		return nil
	}
	f.forgetsFolder(s.place)
	gone := s.gitDir + removed
	if err := errors.Join(os.RemoveAll(gone), os.Rename(s.gitDir, gone)); err != nil {
		return err
	}
	return os.RemoveAll(gone)
}
