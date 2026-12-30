package host

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
)

const ownFiles = "tmp"

var socketName = strings.Repeat("s", 30)

func newFolder() string { return "satelle-" + newUUID()[:8] }

func inCheckout(dir string) bool {
	for !exists(filepath.Join(dir, ".git")) {
		above := filepath.Dir(dir)
		if above == dir {
			return false
		}
		dir = above
	}
	return true
}

func temporaryIn() (places []string) {
	wanted := []string{os.TempDir(), "/var/tmp"}
	if caches, err := os.UserCacheDir(); err == nil {
		own := filepath.Join(caches, "satelle")
		os.MkdirAll(own, 0o700)
		wanted = append(wanted, own)
	}
	for _, dir := range append(wanted, "/tmp") {
		if !filepath.IsAbs(dir) {
			continue
		}
		dir, err := filepath.EvalSymlinks(dir)
		if err != nil || slices.Contains(places, dir) || inCheckout(dir) ||
			len(filepath.Join(dir, newFolder(), ownFiles, socketName)) >= len(syscall.RawSockaddrUnix{}.Path) {
			continue
		}
		places = append(places, dir)
	}
	slices.SortStableFunc(places, func(a, b string) int {
		switch first, second := liesInMemory(a), liesInMemory(b); {
		case first == second:
			return 0
		case second:
			return -1
		}
		return 1
	})
	return places
}

func madeIn(places []string, first func(dir string) error) (dir string, err error) {
	faults := []error{errors.New("a temporary folder cannot be made")}
	for _, place := range places {
		dir = filepath.Join(place, newFolder())
		if err = first(dir); err == nil {
			err = os.Mkdir(dir, 0o700)
		}
		if err == nil {
			return dir, nil
		}
		faults = append(faults, err)
	}
	return "", errors.Join(faults...)
}

func (f *Factory) folderLink(file string) string {
	return f.runtime("temporary", filepath.Base(file))
}

func (f *Factory) folder(file string) (dir string, err error) {
	link := f.folderLink(file)
	if err := os.MkdirAll(filepath.Dir(link), 0o700); err != nil {
		return "", err
	}
	dir, err = madeIn(temporaryIn(), func(dir string) error {
		os.Remove(link)
		return os.Symlink(dir, link)
	})
	if err != nil {
		os.Remove(link)
		return "", err
	}
	if err = os.Mkdir(filepath.Join(dir, ownFiles), 0o700); err != nil {
		f.removes(file, dir)
		return "", err
	}
	return dir, nil
}

func (f *Factory) removes(file, dir string) {
	if dir == "" {
		return
	}
	err := os.RemoveAll(dir)
	if err != nil {
		filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
			if err == nil && entry.IsDir() {
				os.Chmod(path, 0o700)
			}
			return nil
		})
		err = os.RemoveAll(dir)
	}
	if err == nil {
		os.Remove(f.folderLink(file))
	} else if f.tell != nil {
		f.tell(fmt.Sprintf("the temporary folder %s of a run cannot be removed: %v", dir, err))
	}
}

func (f *Factory) dropFolders(taken []string) {
	links, _ := filepath.Glob(f.runtime("temporary", "*"))
	for _, link := range links {
		file := f.runtime("running", filepath.Base(link))
		if slices.Contains(taken, file) || exists(file) {
			continue
		}
		if dir, err := os.Readlink(link); err == nil {
			f.removes(file, dir)
		}
	}
}
