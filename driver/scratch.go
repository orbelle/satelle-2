package driver

import (
	"cmp"
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/gate"
	"github.com/orbelle/satelle/v2/kernel"
)

const DefaultTrimEvery = 10 * time.Minute

func (d *Driver) sweepScratch(p *kernel.Process) {
	age := factory.GatesTimeout(p.Gates, slices.Sorted(maps.Keys(p.Gates)))
	removed, err := gate.SweepScratch(cmp.Or(d.Scratch, gate.ScratchRoot()), age, time.Now())
	for _, dir := range removed {
		d.logf("scratch: removed %s: no check holds it and it is older than the longest gate timeout (%s)", dir, age)
	}
	if err != nil {
		d.logf("scratch: %v", err)
	}
}

func (d *Driver) trimCaches(settings kernel.Driver) {
	limit := settings.CacheLimit()
	if limit <= 0 {
		return
	}
	d.mu.Lock()
	busy := len(d.checking) > 0 || len(d.reviewing) > 0 || d.training || !d.trimmed.IsZero() && time.Since(d.trimmed) < cmp.Or(d.TrimEvery, DefaultTrimEvery)
	if !busy {
		d.trimmed = time.Now()
	}
	d.mu.Unlock()
	if busy {
		return
	}
	for _, dir := range settings.CheckCaches {
		t, err := trimCache(dir, limit)
		if t.files > 0 {
			d.logf("check cache %s: %d bytes over its limit of %d; trimmed %d least recently used files, freed %d bytes", dir, t.before-limit, limit, t.files, t.freed)
		}
		if err != nil {
			d.logf("check cache %s: %v", dir, err)
		}
	}
}

type trim struct {
	before, freed int64
	files         int
}

func trimCache(dir string, limit int64) (trim, error) {
	type entry struct {
		path string
		size int64
		used time.Time
	}
	var entries []entry
	var t trim
	err := filepath.WalkDir(dir, func(path string, e fs.DirEntry, err error) error {
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			return err
		}
		if !e.Type().IsRegular() {
			return nil
		}
		info, err := e.Info()
		if err != nil {
			return nil
		}
		entries = append(entries, entry{path, info.Size(), info.ModTime()})
		t.before += info.Size()
		return nil
	})
	if err != nil || t.before <= limit {
		return t, err
	}
	slices.SortFunc(entries, func(a, b entry) int { return a.used.Compare(b.used) })
	total := t.before
	var errs []error
	for _, e := range entries {
		if total <= limit {
			break
		}
		if err := os.Remove(e.path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			errs = append(errs, err)
			continue
		}
		total -= e.size
		t.freed += e.size
		t.files++
	}
	return t, errors.Join(errs...)
}
