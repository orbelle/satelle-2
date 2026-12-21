package driver

import (
	"cmp"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/hook"
	"github.com/orbelle/satelle/v2/internal/release"
)

type HookPins struct {
	Checkouts []string
	Binary    string
	Version   string
	Probe     func(path string) string
	mu        sync.Mutex
	oldest    string
}

func BuildOf(line string) string {
	fields := strings.Fields(line)
	if len(fields) >= 2 && fields[0] == "satelle" {
		return fields[1]
	}
	return strings.TrimSpace(line)
}

func OlderBuild(have, want string) bool {
	w, ok := release.Parse(BuildOf(want))
	if !ok {
		return false
	}
	h, ok := release.Parse(BuildOf(have))
	return !ok || h.Less(w)
}

func (p *HookPins) probe(path string) string {
	if p.Probe != nil {
		return p.Probe(path)
	}
	line, _ := hook.Version(path)
	return BuildOf(line)
}

func samePath(a, b string) bool {
	ra, errA := filepath.EvalSymlinks(a)
	rb, errB := filepath.EvalSymlinks(b)
	if errA != nil || errB != nil {
		return filepath.Clean(a) == filepath.Clean(b)
	}
	return ra == rb
}

func pinnedIn(checkout string) string {
	b, err := os.ReadFile(hook.PinFile(checkout))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

func (d *Driver) repinHooks(version string) {
	p := d.Hooks
	if p == nil || p.Binary == "" {
		return
	}
	p.mu.Lock()
	version = cmp.Or(version, p.Version)
	p.mu.Unlock()
	oldest := ""
	keep := func(v string) {
		if oldest == "" || OlderBuild(v, oldest) {
			oldest = cmp.Or(v, "unknown")
		}
	}
	for _, c := range p.Checkouts {
		pinned := pinnedIn(c)
		if pinned == "" {
			continue
		}
		if samePath(pinned, p.Binary) {
			keep(version)
			continue
		}
		have := p.probe(pinned)
		if !OlderBuild(have, version) {
			keep(have)
			continue
		}
		if err := hook.Pin(c, p.Binary); err != nil {
			d.logf("hooks: %s names %s (%s), older than this driver's %s, and was not re-pinned to %s: %v", hook.PinFile(c), pinned, cmp.Or(have, "it printed no version"), version, p.Binary, err)
			keep(have)
			continue
		}
		keep(version)
		r := factory.HooksRepinned{Checkout: c, Was: pinned, WasVersion: have, Binary: p.Binary, Version: version}
		if err := d.Factory.RecordHooksRepinned(r); err != nil {
			d.logf("hooks: hook.repinned (%s) not recorded: %v", c, err)
		}
		d.logf("hooks: re-pinned the hooks of %s from %s (%s) to %s (%s), the binary this driver runs", c, pinned, cmp.Or(have, "it printed no version"), p.Binary, version)
	}
	p.mu.Lock()
	p.Version, p.oldest = version, oldest
	p.mu.Unlock()
}

func (d *Driver) hookBuild() string {
	if d.Hooks == nil {
		return ""
	}
	d.Hooks.mu.Lock()
	defer d.Hooks.mu.Unlock()
	return d.Hooks.oldest
}
