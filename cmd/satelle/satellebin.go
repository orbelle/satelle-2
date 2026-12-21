package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"

	"github.com/orbelle/satelle/v2/hook"
	"github.com/orbelle/satelle/v2/kernel"
)

const satelleBinEnv = "SATELLE_BIN"

type satelleBinSource struct{ Where, Path string }

func satelleBinSettings(control string) []string {
	h, ok := kernel.LookupHarness(hook.InstalledHarness(control))
	if !ok {
		return nil
	}
	roots := []string{control}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		roots = append(roots, home)
	}
	var files []string
	for _, root := range roots {
		for _, rel := range h.Settings {
			files = append(files, filepath.Join(root, filepath.FromSlash(rel)))
		}
	}
	return files
}

func satelleBinSources(control string, getenv func(string) string) []satelleBinSource {
	var out []satelleBinSource
	if v := getenv(satelleBinEnv); v != "" {
		out = append(out, satelleBinSource{"the environment", v})
	}
	for _, file := range satelleBinSettings(control) {
		b, err := os.ReadFile(file)
		if err != nil {
			continue
		}
		var s struct {
			Env map[string]string `json:"env"`
		}
		if json.Unmarshal(b, &s) != nil {
			continue
		}
		if v := s.Env[satelleBinEnv]; v != "" {
			out = append(out, satelleBinSource{file, v})
		}
	}
	return out
}

func staleSatelleBinLines(control string, hooks hook.Binary, getenv, versionOf func(string) string) []string {
	if hooks.Path == "" || hooks.Version == "" {
		return nil
	}
	var out []string
	for _, src := range satelleBinSources(control, getenv) {
		path := src.Path
		if found, err := exec.LookPath(path); err == nil {
			path = found
		}
		if resolvedPath(path) == resolvedPath(hooks.Path) {
			continue
		}
		have := versionOf(path)
		if !olderVersion(have, hooks.Version) {
			continue
		}
		out = append(out, fmt.Sprintf("SATELLE_BIN: %s (from %s) is %s, older than %s, the satelle the hooks run (%s, %s); a session that runs \"$SATELLE_BIN\" runs the older build. Repair: set SATELLE_BIN to %s, or remove it from %s",
			src.Path, src.Where, versionOfLine(have), versionOfLine(hooks.Version), hooks.Path, hooks.Source, hooks.Path, src.Where))
	}
	return out
}

func doctorSatelleBin(w io.Writer, control string) {
	for _, line := range staleSatelleBinLines(control, hook.ResolveBinary(control), os.Getenv, pinVersion) {
		fmt.Fprintln(w, line)
	}
}
