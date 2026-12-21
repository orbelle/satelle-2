package main

import (
	"cmp"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/orbelle/satelle/v2/driver"
	"github.com/orbelle/satelle/v2/hook"
	"github.com/orbelle/satelle/v2/internal/release"
	"github.com/orbelle/satelle/v2/policy"
)

func repointHooks(harness string) string {
	if harness == "" {
		return "satelle install --binary "
	}
	return "satelle install --harness " + harness + " --binary "
}

func versionOfLine(line string) string {
	fields := strings.Fields(line)
	if len(fields) >= 2 && fields[0] == "satelle" {
		return fields[1]
	}
	return strings.TrimSpace(line)
}

func olderVersion(have, want string) bool {
	h, okH := release.Parse(versionOfLine(have))
	w, okW := release.Parse(versionOfLine(want))
	return okH && okW && h.Less(w)
}

func hostDriver(control string) (driver.Runtime, bool) {
	r, err := driver.ReadRuntime(control)
	if err != nil || !r.Alive() || r.Version == "" {
		return driver.Runtime{}, false
	}
	return r, true
}

var selfSatelle = func() (string, string) {
	self, err := os.Executable()
	if err != nil {
		return "", Version
	}
	return resolvedPath(self), Version
}

func repointTarget(r driver.Runtime) string {
	if filepath.IsAbs(r.Path) {
		return r.Path
	}
	self, version := selfSatelle()
	if filepath.IsAbs(self) && !olderVersion(version, r.Version) {
		return self
	}
	return ""
}

func repointAdvice(r driver.Runtime, harness string) string {
	if target := repointTarget(r); target != "" {
		return repointHooks(harness) + target
	}
	if r.Version != "" {
		return repointHooks(harness) + "followed by the absolute path of a satelle at " + versionOfLine(r.Version) + " or newer"
	}
	return repointHooks(harness) + "followed by the absolute path of a current satelle"
}

func staleHookLine(control string, b hook.Binary, r driver.Runtime) string {
	if b.Path == "" || !olderVersion(b.Version, r.Version) {
		return ""
	}
	return fmt.Sprintf("hook binary: %s (from %s) is %s, older than the driver's %s on this host (%s); its hooks may not read the applied policy. Repoint it with: %s (in %s)",
		b.Path, b.Source, versionOfLine(b.Version), versionOfLine(r.Version), cmp.Or(r.Path, "an unrecorded executable"), repointAdvice(r, hook.InstalledHarness(control)), control)
}

func doctorHookBinary(w io.Writer, control string) {
	r, ok := hostDriver(control)
	if !ok {
		return
	}
	if line := staleHookLine(control, hook.ResolveBinary(control), r); line != "" {
		fmt.Fprintln(w, line)
	}
}

func pinnedBinary(control string) string {
	b, err := os.ReadFile(hook.PinFile(control))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

func hookFaultChecks(control, runtimeDir string) []hostCheck {
	pinned := resolvedPath(pinnedBinary(control))
	r, _ := hostDriver(control)
	installed := hook.InstalledHarness(control)
	var out []hostCheck
	for _, f := range hook.PolicyFaults(runtimeDir) {
		if pinned != "" && pinned != resolvedPath(f.Binary) {
			continue
		}
		fix := repointAdvice(r, cmp.Or(f.Harness, installed))
		out = append(out, fail("hook", f.Binary, f.Describe()+", recorded "+f.At, fix+" in "+control))
	}
	return out
}

func hookFaultLines(control, runtimeDir string) []string {
	var out []string
	for _, c := range hookFaultChecks(control, runtimeDir) {
		out = append(out, fmt.Sprintf("Host check failed: %s %s: %s; repair: %s.", c.Check, c.Subject, c.Detail, c.Fix))
	}
	return out
}

func hostCheckouts(controls []string) []string {
	var out []string
	add := func(c string) {
		if c = resolvedPath(c); c != "" && !slices.Contains(out, c) {
			out = append(out, c)
		}
	}
	for _, c := range controls {
		add(c)
		paths, err := policy.LoadMemberPaths(c)
		if err != nil {
			continue
		}
		for _, name := range slices.Sorted(maps.Keys(paths.Members)) {
			add(paths.Members[name].Checkout)
		}
	}
	return out
}

func reportHookPins(w io.Writer, checkouts []string, target, version string, versionOf func(string) string) {
	for _, c := range checkouts {
		pinned := pinnedBinary(c)
		if pinned == "" {
			continue
		}
		file := hook.PinFile(c)
		if resolvedPath(pinned) == target {
			fmt.Fprintf(w, "satelle update: %s names %s, so the hooks of %s now run %s\n", file, pinned, c, version)
			continue
		}
		fmt.Fprintf(w, "satelle update: left %s: it names %s (%s), not %s, so the hooks of %s still run it; to move them: %s%s (in %s)\n",
			file, pinned, cmp.Or(versionOf(pinned), "it printed no version"), target, c, repointHooks(hook.InstalledHarness(c)), target, c)
	}
}

func pinVersion(path string) string {
	line, _ := hook.Version(path)
	return versionOfLine(line)
}

func updateHookPins(w io.Writer, here, target, version string) {
	reportHookPins(w, hostCheckouts(hostControls(here)), target, version, pinVersion)
}
