package gate

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	ScratchPrefix   = "satelle-check-"
	scratchLockName = "check.lock"
	UnlockedAge     = 24 * time.Hour
)

func ScratchRoot() string { return os.TempDir() }

func holdScratch(dir string) (*os.File, error) {
	f, err := os.OpenFile(filepath.Join(dir, scratchLockName), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	held, err := tryLock(f)
	if err == nil && !held {
		err = errors.New("check directory already held")
	}
	if err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}

func scratchHeld(dir string) (held, locked bool) {
	f, err := os.OpenFile(filepath.Join(dir, scratchLockName), os.O_RDWR, 0)
	if errors.Is(err, fs.ErrNotExist) {
		return false, false
	}
	if err != nil {
		return true, true
	}
	defer f.Close()
	free, err := tryLock(f)
	return err != nil || !free, true
}

func SweepScratch(root string, age time.Duration, now time.Time) ([]string, error) {
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil, err
	}
	var removed []string
	var errs []error
	for _, e := range entries {
		if !e.IsDir() || !strings.HasPrefix(e.Name(), ScratchPrefix) {
			continue
		}
		dir := filepath.Join(root, e.Name())
		info, err := e.Info()
		if err != nil {
			continue
		}
		held, locked := scratchHeld(dir)
		if held || now.Sub(info.ModTime()) <= age || !locked && now.Sub(info.ModTime()) <= max(age, UnlockedAge) {
			continue
		}
		endProcessesIn(dir)
		if err := RemoveScratch(dir); err != nil {
			errs = append(errs, err)
			continue
		}
		removed = append(removed, dir)
	}
	return removed, errors.Join(errs...)
}

func RemoveScratch(dir string) error {
	if err := os.RemoveAll(dir); err == nil {
		return nil
	}
	_ = filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err == nil && d.IsDir() {
			_ = os.Chmod(path, 0o700)
		}
		return nil
	})
	return os.RemoveAll(dir)
}
