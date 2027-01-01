package host

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"golang.org/x/sys/unix"

	"github.com/orbelle/satelle/v2/engine"
)

const fileTick = 20 * time.Millisecond

type stamp struct {
	inode uint64
	size  int64
	at    int64
}

func stampOf(path string) (stamp, error) {
	about, err := os.Stat(path)
	if errors.Is(err, os.ErrNotExist) {
		return stamp{}, nil
	}
	if err != nil {
		return stamp{}, err
	}
	s := stamp{size: about.Size(), at: about.ModTime().UnixNano()}
	if of, ok := about.Sys().(*syscall.Stat_t); ok {
		s.inode = of.Ino
	}
	return s, nil
}

func (t tree) folders() (own, common string, err error) {
	if t.gitDir != "" {
		return t.gitDir, t.gitDir, nil
	}
	own = filepath.Join(t.dir, ".git")
	about, err := os.Stat(own)
	if err != nil || about.IsDir() {
		return own, own, err
	}
	text, err := os.ReadFile(own)
	if err != nil {
		return "", "", err
	}
	from := func(dir, path string) string {
		if filepath.IsAbs(path) {
			return path
		}
		return filepath.Join(dir, path)
	}
	path, ok := strings.CutPrefix(strings.TrimSpace(string(text)), "gitdir: ")
	if !ok {
		return "", "", fmt.Errorf("%s names no git folder", own)
	}
	own = from(t.dir, path)
	if text, err = os.ReadFile(filepath.Join(own, "commondir")); err != nil {
		return "", "", err
	}
	return own, from(own, strings.TrimSpace(string(text))), nil
}

type objectAt struct{ dir, id string }

type objectMark struct{ of, packs stamp }

type gitSaid struct{ there sync.Map }

func markOf(common, id string) (m objectMark, ok bool) {
	objects := filepath.Join(common, "objects")
	if exists(filepath.Join(objects, "info", "alternates")) {
		return m, false
	}
	of, err := stampOf(filepath.Join(objects, id[:2]))
	packs, fault := stampOf(filepath.Join(objects, "pack"))
	settled := time.Now().Add(-fileTick).UnixNano()
	return objectMark{of, packs}, err == nil && fault == nil && of.at < settled && packs.at < settled
}

func (g *gitSaid) holds(t tree, id string, ask func() bool) bool {
	if !fullID.MatchString(id) {
		return ask()
	}
	_, common, err := t.folders()
	if err != nil {
		return ask()
	}
	at := objectAt{common, id}
	now, ok := markOf(common, id)
	if was, asked := g.there.Load(at); ok && asked && was == now {
		return true
	}
	if !ask() {
		g.there.Delete(at)
		return false
	}
	if ok {
		g.there.Store(at, now)
	}
	return true
}

type basis struct {
	revision, base     string
	name, path, branch string
	settled            int
	many               bool
	refs               string
}

func (f *Factory) basis(p place, r engine.Revision) (b basis, ok bool) {
	refs, err := "", error(nil)
	if p.hasCommits() {
		refs, err = p.refs()
		ok = err == nil
	} else {
		refs, _, _, err = p.folder()
		ok = err == nil && refs != ""
	}
	return basis{r.ID, r.Base, p.name, p.repository.Path, p.repository.Branch, f.settled(p.id), f.role.many(), refs}, ok
}

func (p place) folder() (mark string, files int, holdsGit bool, err error) {
	settled := time.Now().Add(-fileTick).UnixNano()
	known, sum := true, sha256.New()
	err = filepath.WalkDir(p.dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		var s unix.Stat_t
		if err := unix.Lstat(path, &s); err != nil {
			return &fs.PathError{Op: "lstat", Path: path, Err: err}
		}
		if !d.IsDir() {
			files++
		}
		if d.Name() == ".git" {
			holdsGit = true
			known = known && d.IsDir()
		}
		known = known && s.Mtim.Nano() < settled && s.Ctim.Nano() < settled
		fmt.Fprintf(sum, "%q %o %d %d %d %d\n", path, s.Mode, s.Ino, s.Size, s.Mtim.Nano(), s.Ctim.Nano())
		return nil
	})
	if err == nil && known {
		mark = hex.EncodeToString(sum.Sum(nil))
	}
	return mark, files, holdsGit, err
}

func (p place) refs() (string, error) {
	own, common, err := p.folders()
	if err != nil {
		return "", err
	}
	var said strings.Builder
	loose := func(path string) (string, error) {
		text, err := os.ReadFile(path)
		if err != nil && !errors.Is(err, os.ErrNotExist) && !errors.Is(err, syscall.ENOTDIR) {
			return "", err
		}
		fmt.Fprintf(&said, "%q\n", text)
		return string(text), nil
	}
	head, err := loose(filepath.Join(own, "HEAD"))
	if err != nil {
		return "", err
	}
	names := []string{"refs/heads/" + p.repository.Branch, p.remoteTip(), p.base(), p.at()}
	if name, ok := strings.CutPrefix(strings.TrimSpace(head), "ref: "); ok {
		names = append(names, name)
	}
	for _, name := range names {
		text, err := loose(filepath.Join(common, name))
		if err = cmp.Or(err, leadsOn(name, text)); err != nil {
			return "", err
		}
	}
	if _, err := loose(filepath.Join(common, p.on())); err != nil {
		return "", err
	}
	for _, path := range []string{filepath.Join(common, "packed-refs"), filepath.Join(common, "reftable", "tables.list"), filepath.Join(own, "reftable", "tables.list")} {
		s, err := stampOf(path)
		if err != nil {
			return "", err
		}
		fmt.Fprintln(&said, s)
	}
	return said.String(), nil
}

func leadsOn(name, text string) error {
	if strings.HasPrefix(text, "ref: ") {
		return fmt.Errorf("%s leads on to another ref", name)
	}
	return nil
}
