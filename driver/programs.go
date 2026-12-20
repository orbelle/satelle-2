package driver

import (
	"maps"
	"os"
	"path/filepath"
)

func (d *Driver) lookPrograms(needs []string) map[string]bool {
	var have map[string]bool
	if len(needs) > 0 {
		have = map[string]bool{}
		for _, program := range needs {
			have[program] = onPath(program, servePath(d.Path))
		}
	}
	d.mu.Lock()
	d.programs = have
	d.mu.Unlock()
	return have
}

func (d *Driver) hostPrograms() map[string]bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return maps.Clone(d.programs)
}

func servePath(path string) string {
	if path != "" {
		return path
	}
	return os.Getenv("PATH")
}

func onPath(program, path string) bool {
	if filepath.IsAbs(program) {
		return executable(program)
	}
	for _, dir := range filepath.SplitList(path) {
		if dir == "" {
			dir = "."
		}
		if executable(filepath.Join(dir, program)) {
			return true
		}
	}
	return false
}

func executable(path string) bool {
	fi, err := os.Stat(path)
	return err == nil && !fi.IsDir() && fi.Mode().Perm()&0o111 != 0
}
