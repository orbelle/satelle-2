package host

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"time"
)

type making struct {
	Story      string
	Repository string
	Path       string
	Since      time.Time
}

type makingLock struct {
	f    *Factory
	file *os.File
}

func worktreeOf(id, name string) string { return "a worktree of " + id + " in " + repositoryOf(name) }

func (f *Factory) lockMaking() (*makingLock, error) {
	file, err := os.OpenFile(f.runtime("making"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return nil, errors.Join(err, file.Close())
	}
	return &makingLock{f, file}, nil
}

func (f *Factory) awaitMaking(ctx context.Context) (*makingLock, error) {
	for end := time.Now().Add(answering); ; wait(ctx, between) {
		l, err := f.lockMaking()
		if !errors.Is(err, syscall.EWOULDBLOCK) {
			return l, err
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if time.Now().After(end) {
			return nil, gitFault("git that an earlier serve started is still at work on a worktree")
		}
	}
}

func (l *makingLock) release() {
	syscall.Flock(int(l.file.Fd()), syscall.LOCK_UN)
	l.file.Close()
}

func (l *makingLock) write(m making) error {
	data, err := json.Marshal(m)
	if err != nil {
		return err
	}
	if err := l.empty(); err != nil {
		return err
	}
	_, err = l.file.WriteAt(data, 0)
	return errors.Join(err, l.file.Sync())
}

func (l *makingLock) empty() error { return l.file.Truncate(0) }

func (l *makingLock) read() (m making, open bool, err error) {
	data, err := os.ReadFile(l.file.Name())
	if err != nil {
		return m, false, err
	}
	open = json.Unmarshal(data, &m) == nil
	return m, open, nil
}

func (l *makingLock) clear(ctx context.Context) error {
	m, open, err := l.read()
	if err != nil || !open {
		return err
	}
	if err = l.settle(ctx, m); err == nil {
		return l.empty()
	}
	need := worktreeOf(m.Story, m.Repository)
	if !errors.As(err, new(gitFault)) {
		err = gitFault(err.Error())
	}
	err = fmt.Errorf("the worktree of %s that was half made stays: %w", m.Story, err)
	l.f.notes(ctx, need, stuck{name: m.Repository, repository: Repository{Path: m.Path}, try: l.f.clears}, err)
	return err
}

func (l *makingLock) settle(ctx context.Context, m making) error {
	f, dir := l.f, l.f.workDir(m.Story)
	if exists(dir + ".ready") {
		return nil
	}
	if !exists(m.Path) {
		f.tell(fmt.Sprintf("whether git still holds a half-made worktree of %s is not known: repository %s is not at %s", m.Story, m.Repository, m.Path))
		return nil
	}
	common, err := tree{dir: m.Path, ceiling: filepath.Dir(m.Path)}.shared(ctx)
	if err != nil {
		return err
	}
	entries, err := worktreeEntries(common, m.Story, dir)
	if err != nil {
		return err
	}
	gone := slices.DeleteFunc(slices.Clone(entries), func(entry string) bool { return !halfMade(entry) })
	whole := len(gone) != len(entries)
	if !whole && exists(dir) {
		gone = append(gone, dir)
	}
	for _, path := range gone {
		if err := os.RemoveAll(path); err != nil {
			return err
		}
	}
	if len(gone) != 0 {
		f.tell(fmt.Sprintf("the worktree of %s in repository %s at %s was half made since %s, and is removed", m.Story, m.Repository, m.Path, m.Since.Format(time.RFC3339Nano)))
	}
	if whole && exists(filepath.Join(dir, ".git")) {
		return writeFile(dir+".ready", m.Repository+"\n")
	}
	return nil
}

func worktreeEntries(common, id, dir string) (found []string, err error) {
	at := filepath.Join(common, "worktrees")
	all, err := os.ReadDir(at)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	named := regexp.MustCompile("^" + regexp.QuoteMeta(id) + "[0-9]*$")
	for _, e := range all {
		if !named.MatchString(e.Name()) {
			continue
		}
		entry := filepath.Join(at, e.Name())
		to, err := textOf(entry, "gitdir")
		if err != nil {
			return nil, err
		}
		if to != "" && !filepath.IsAbs(to) {
			to = filepath.Join(entry, to)
		}
		if to == "" || resolved(filepath.Dir(to)) == resolved(dir) {
			found = append(found, entry)
		}
	}
	return found, err
}

func resolved(path string) string {
	above, err := filepath.EvalSymlinks(filepath.Dir(path))
	if err != nil {
		return filepath.Clean(path)
	}
	return filepath.Join(above, filepath.Base(path))
}

func textOf(entry, name string) (string, error) {
	data, err := os.ReadFile(filepath.Join(entry, name))
	if errors.Is(err, os.ErrNotExist) {
		err = nil
	}
	return strings.TrimSpace(string(bytes.Trim(data, "\x00"))), err
}

func halfMade(entry string) bool {
	holds := func(name string) bool {
		text, err := textOf(entry, name)
		return err != nil || text != ""
	}
	if !holds("HEAD") || !holds("commondir") {
		return true
	}
	why, err := textOf(entry, "locked")
	return err == nil && (why == "initializing" || why == "" && exists(filepath.Join(entry, "locked")) && !holds("index"))
}

func (f *Factory) clears(ctx context.Context) error {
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
	return l.clear(ctx)
}
