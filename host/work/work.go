package work

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
)

func (f *Factory) Made(ctx context.Context, id string) (factory.Place, error) {
	p, err := f.Place(ctx, id)
	if err != nil {
		return p, err
	}
	f.Making.Lock()
	defer f.Making.Unlock()
	if p.Ready() {
		return p, nil
	}
	err = f.makes(ctx, p)
	if p.HasCommits() {
		f.Notes(ctx, worktreeOf(id, p.Name), factory.Stuck{Item: id, Name: p.Name, Repository: p.Repository, Try: func(ctx context.Context) error {
			_, err := f.Made(ctx, id)
			return err
		}}, err)
	}
	return p, err
}

func (f *Factory) makes(ctx context.Context, p factory.Place) error {
	l, err := f.awaitMaking(ctx)
	if err != nil {
		return err
	}
	defer l.Release()
	if err := l.clear(ctx); err != nil || p.Ready() {
		return err
	}
	ready := p.Dir + ".ready"
	if was, err := os.ReadFile(ready); err == nil && factory.Exists(p.Dir) {
		if len(was) == 0 {
			if right, err := p.Settled(ctx); err != nil {
				return err
			} else if right {
				return factory.WriteFile(ready, p.Name+"\n")
			}
		}
		if err := f.Unmake(ctx, p); err != nil {
			return err
		}
	}
	if !p.HasCommits() {
		if err := errors.Join(os.MkdirAll(p.Dir, 0o755), os.MkdirAll(p.GitDir, 0o755)); err != nil {
			return err
		}
		if _, err := p.Git(ctx, "init", "--quiet"); err != nil {
			return err
		}
		if err := f.refills(ctx, p); err != nil {
			return err
		}
		return factory.WriteFile(ready, p.Name+"\n")
	}
	if err := os.Remove(ready); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := os.RemoveAll(p.Dir); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(p.Dir), 0o755); err != nil {
		return err
	}
	it, err := f.Item(p.ID)
	if err != nil {
		return err
	}
	if err := f.HasWork(ctx, p, it.Revision.ID); err != nil {
		return err
	}
	child := p.Repository.Tree()
	tip, err := p.Tip(ctx)
	if err != nil {
		return err
	}
	if child.Ref(ctx, p.Base()) == "" {
		if !p.Follows(ctx) {
			if err := p.Follow(ctx); err != nil {
				return err
			}
		}
		if _, err := child.Git(ctx, "update-ref", p.Base(), tip); err != nil {
			return err
		}
	}
	if child.Ref(ctx, "refs/heads/"+p.Branch()) == "" {
		if _, err := child.Git(ctx, "branch", "--no-track", p.Branch(), cmp.Or(it.Revision.ID, p.Base())); err != nil {
			return err
		}
	}
	if err := l.Write(Making{Story: p.ID, Repository: p.Name, Path: p.Repository.Path, Since: time.Now().UTC()}); err != nil {
		return err
	}
	child.Holds = l.file
	if _, err := child.Git(ctx, "worktree", "add", "--quiet", "--force", "--force", p.Dir, p.Branch()); err != nil {
		return errors.Join(err, l.clear(context.WithoutCancel(ctx)))
	}
	if err := factory.WriteFile(ready, p.Name+"\n"); err != nil {
		return err
	}
	return l.empty()
}

func (f *Factory) Code(ctx context.Context, a engine.Action) (string, error) {
	p, err := f.Place(ctx, a.Item)
	if err != nil || !p.HasCommits() {
		return a.Revision.ID, err
	}
	return p.Tip(ctx)
}

func (f *Factory) Unmake(ctx context.Context, p factory.Place) error {
	f.At.Delete(p.ID)
	f.Seen.Delete(p.ID)
	if old, err := p.Shared(ctx); err == nil {
		if _, err := (factory.Tree{Dir: old}).Git(ctx, "worktree", "remove", "--force", p.Dir); err == nil {
			return nil
		}
	}
	return os.RemoveAll(p.Dir)
}

type look struct {
	head, tip string
	revision  engine.Revision
	on        factory.Basis
}

func (f *Factory) Revision(ctx context.Context, id string) (engine.Revision, error) {
	r, err := f.look(ctx, id, false)
	return r, factory.Veiled(err)
}

func (f *Factory) look(ctx context.Context, id string, own bool) (engine.Revision, error) {
	p, err := f.Made(ctx, id)
	if err != nil {
		return engine.Revision{}, err
	}
	defer f.Steady(id)()
	it, err := f.Item(id)
	if err != nil {
		return engine.Revision{}, err
	}
	missing := f.HasWork(ctx, p, it.Revision.ID)
	if missing != nil && p.HasCommits() {
		return engine.Revision{}, missing
	}
	on, known := f.Basis(p, it.Revision)
	if last, ok := f.Seen.Load(id); ok && known && missing == nil && last.(look).on == on {
		return last.(look).revision, nil
	}
	if err := f.align(ctx, p, it.Revision, false, false, own); err != nil {
		return engine.Revision{}, err
	}
	if !p.HasCommits() {
		files, err := f.filesAt(ctx, p, it.Revision, false, own)
		if err != nil {
			return engine.Revision{}, err
		}
		list, err := p.Git(ctx, "ls-tree", "-r", "-z", files)
		r := engine.Revision{ID: files, Paths: []string{}}
		for _, line := range factory.Names(list) {
			about, path, _ := strings.Cut(line, "\t")
			of := strings.Fields(about)
			r.Paths = append(r.Paths, path)
			r.Files = append(r.Files, engine.FileChange{To: of[2], Patch: of[0] + " " + of[2]})
		}
		if at, _ := f.At.Load(id); err == nil && known && files == it.Revision.ID && at == (Aligned{files, on.Settled}) {
			f.Seen.Store(id, look{revision: r, on: on})
		}
		return r, err
	}
	out, err := p.Git(ctx, "rev-parse", "HEAD", p.Onto(ctx), p.Base())
	if err != nil {
		return engine.Revision{}, err
	}
	ids := strings.Fields(out)
	head, tip, base := ids[0], ids[1], ids[2]
	keep := func(r engine.Revision) (engine.Revision, error) {
		if own {
			return r, nil
		}
		at, _ := f.At.Load(id)
		if now, ok := f.Basis(p, it.Revision); !known || !ok || now != on || head == it.Revision.ID && at != (Aligned{head, on.Settled}) {
			on = factory.Basis{}
		}
		f.Seen.Store(id, look{head, tip, r, on})
		return r, nil
	}
	if last, ok := f.Seen.Load(id); ok && last.(look).head == head && last.(look).tip == tip {
		return keep(last.(look).revision)
	}
	shared, err := p.Line(ctx, "merge-base", head, tip)
	if err == nil && shared != base {
		astray := !p.Within(ctx, base, head)
		ahead := shared != head && !(f.Role.Many() && p.Within(ctx, shared, base))
		if astray || ahead {
			if _, err := p.Git(ctx, "update-ref", p.Base(), shared); err != nil {
				return engine.Revision{}, err
			}
			base = shared
		}
	}
	r := engine.Revision{ID: head, Base: base}
	diff, err := p.Diff(ctx, base, head)
	if err != nil {
		return r, err
	}
	r.Change = factory.Digest(diff)
	list, err := p.Git(ctx, "diff-tree", "-r", "-z", "--name-only", "--no-renames", base, head)
	if err != nil {
		return r, err
	}
	r.Paths = factory.Names(list)
	r.Files = byPath(diff, len(r.Paths))
	return keep(r)
}

var (
	blobs      = regexp.MustCompile(`(?m)^index ([0-9a-f]+)\.\.([0-9a-f]+)`)
	fileStarts = regexp.MustCompile(`(?m)^diff --git .*$`)
)

func byPath(diff string, count int) (files []engine.FileChange) {
	starts := fileStarts.FindAllStringIndex(diff, -1)
	for i := 0; i < len(starts); {
		from, header := starts[i][0], diff[starts[i][0]:starts[i][1]]
		for i++; i < len(starts) && diff[starts[i][0]:starts[i][1]] == header; i++ {
		}
		to := len(diff)
		if i < len(starts) {
			to = starts[i][0]
		}
		file := engine.FileChange{Patch: factory.Digest(diff[from:to])}
		if found := blobs.FindAllStringSubmatch(diff[from:to], -1); len(found) != 0 {
			file.From, file.To = found[0][1], found[len(found)-1][2]
		}
		files = append(files, file)
	}
	if len(files) != count {
		return nil
	}
	return files
}

func (f *Factory) Tidy(ctx context.Context, tell func(string)) {
	found, _ := os.ReadDir(f.Runtime("work"))
	for _, dir := range found {
		id := dir.Name()
		if of, left := strings.CutSuffix(id, removed); left {
			if err := os.RemoveAll(f.WorkDir(id)); err != nil {
				tell(fmt.Sprintf("the folder of %s stays: %v", of, err))
			}
			continue
		}
		if _, over := f.Ended(id); !over || f.Working(id) {
			continue
		}
		p, err := f.Place(ctx, id)
		if err != nil {
			tell(fmt.Sprintf("the worktree of %s stays: %v", id, err))
			continue
		}
		if !p.HasCommits() {
			if err := f.tidyFiles(ctx, p); err != nil {
				tell(fmt.Sprintf("the folder of %s stays: %v", id, err))
			}
			continue
		}
		f.Making.Lock()
		for _, refs := range []string{p.Left(""), factory.JudgedRefs + id + "/", factory.StoppedRefs + id + "/", factory.UnjudgedRefs + id + "/"} {
			err = cmp.Or(err, p.Repository.Tree().Drop(ctx, refs))
		}
		if err == nil {
			_, err = p.Repository.Tree().Git(ctx, "worktree", "remove", p.Dir)
		}
		if err != nil {
			tell(fmt.Sprintf("the worktree of %s stays: %v", id, err))
		} else {
			os.Remove(p.Dir + ".ready")
			os.Remove(p.Known())
		}
		f.Making.Unlock()
	}
}
