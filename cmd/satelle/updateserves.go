package main

import (
	"cmp"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/orbelle/satelle/v2/driver"
)

type liveServe struct {
	control string
	runtime driver.Runtime
	unit    *installedUnit
}

func resolvedPath(p string) string {
	if p == "" {
		return ""
	}
	if real, err := filepath.EvalSymlinks(p); err == nil {
		return real
	}
	return filepath.Clean(p)
}

func liveServes(here string) []liveServe {
	controls, units := hostControlUnits(here)
	var out []liveServe
	for _, c := range controls {
		r, err := driver.ReadRuntime(c)
		if err != nil || !r.Alive() {
			continue
		}
		out = append(out, liveServe{control: c, runtime: r, unit: units[c]})
	}
	return out
}

func hostControls(here string) []string {
	controls, _ := hostControlUnits(here)
	return controls
}

func hostControlUnits(here string) ([]string, map[string]*installedUnit) {
	units := map[string]*installedUnit{}
	var controls []string
	add := func(c string) {
		if c = resolvedPath(c); c != "" && !slices.Contains(controls, c) {
			controls = append(controls, c)
		}
	}
	if dir, err := serviceUnitDir(); err == nil {
		paths, _ := filepath.Glob(filepath.Join(dir, serviceUnitPrefix+"*"+serviceUnitSuffix))
		for _, p := range paths {
			if u, err := readUnit(p); err == nil && u != nil && u.Checkout != "" {
				units[resolvedPath(u.Checkout)] = u
				add(u.Checkout)
			}
		}
	}
	add(here)
	for _, c := range serveDirsRunning() {
		add(c)
	}
	slices.Sort(controls)
	return controls, units
}

func serveDirsRunning() []string {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		cmdline, err := os.ReadFile(filepath.Join("/proc", e.Name(), "cmdline"))
		if err != nil || !slices.Contains(strings.Split(string(cmdline), "\x00"), "serve") {
			continue
		}
		cwd, err := os.Readlink(filepath.Join("/proc", e.Name(), "cwd"))
		if err != nil {
			continue
		}
		for dir := cwd; ; dir = filepath.Dir(dir) {
			if r, err := driver.ReadRuntime(dir); err == nil && r.PID == pid {
				out = append(out, dir)
				break
			}
			if filepath.Dir(dir) == dir {
				break
			}
		}
	}
	return out
}

func reportServes(w io.Writer, serves []liveServe, target, version string) {
	for _, s := range serves {
		fmt.Fprintln(w, "satelle update: "+serveMove(s, target, version))
	}
}

func serveMove(s liveServe, target, version string) string {
	r := s.runtime
	kind := "unknown build"
	if r.Kind != "" {
		kind = r.Kind + " build"
	}
	who := fmt.Sprintf("satelle serve (pid %d) for %s runs %s (%s, %s)", r.PID, s.control, cmp.Or(r.Path, "an unrecorded executable"), cmp.Or(r.Version, "?"), kind)
	if r.Path != "" && resolvedPath(r.Path) == target {
		if r.Version == version {
			return who + ": it runs " + version + " already"
		}
		if r.NoReload {
			return fmt.Sprintf("%s: it has no binary reload, so it runs %s until it starts again: %s", who, cmp.Or(r.Version, "its build"), restartStep(s))
		}
		return fmt.Sprintf("%s: it reloads onto %s between sweeps through its binary reload ([driver] reload with binary, the default), its live sessions running on; satelle status there then shows driver %s", who, version, version)
	}
	return fmt.Sprintf("%s, not %s, so this update does not move it: %s", who, target, moveStep(s, target))
}

func moveStep(s liveServe, target string) string {
	if s.unit != nil {
		unit := filepath.Base(s.unit.Path)
		if resolvedPath(s.unit.Bin) == target {
			return fmt.Sprintf("run satelle service restart in %s (%s starts %s)", s.control, unit, target)
		}
		return fmt.Sprintf("run %s service install in %s (it points %s at %s and restarts it)", target, s.control, unit, target)
	}
	return fmt.Sprintf("run satelle serve --drain in %s, then start %s serve there once it has stopped", s.control, target)
}

func restartStep(s liveServe) string {
	if s.unit != nil {
		return fmt.Sprintf("run satelle service restart in %s", s.control)
	}
	return fmt.Sprintf("run satelle serve --drain in %s, then start satelle serve there once it has stopped", s.control)
}
