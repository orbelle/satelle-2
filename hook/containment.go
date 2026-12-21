package hook

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/orbelle/satelle/v2/factory"
)

func (b Boundary) Watched() []string {
	roots := b.Roots()
	shared := tempDirs()
	var out []string
	for _, r := range roots {
		parent := filepath.Dir(r)
		if parent == r || r == b.Scratch || slices.Contains(out, parent) || slices.Contains(shared, parent) {
			continue
		}
		covered := false
		for _, other := range roots {
			if inside(other, parent) {
				covered = true
				break
			}
		}
		if !covered {
			out = append(out, parent)
		}
	}
	sort.Strings(out)
	return out
}

func tempDirs() []string {
	var out []string
	for _, d := range []string{os.TempDir(), "/tmp", "/var/tmp"} {
		if p := resolveExisting(d); !slices.Contains(out, p) {
			out = append(out, p)
		}
	}
	return out
}

func (b Boundary) Listing() map[string][]string {
	out := map[string][]string{}
	for _, dir := range b.Watched() {
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		var names []string
		for _, e := range entries {
			if !strings.HasPrefix(e.Name(), ".") {
				names = append(names, e.Name())
			}
		}
		out[dir] = names
	}
	return out
}

func (b Boundary) Appeared(before, after map[string][]string) []string {
	var out []string
	roots := b.Roots()
	for _, dir := range slices.Sorted(maps.Keys(after)) {
		old, seen := before[dir]
		if !seen {
			continue
		}
		for _, name := range after[dir] {
			if slices.Contains(old, name) {
				continue
			}
			p := filepath.Join(dir, name)
			if b.Contains(p) || slices.ContainsFunc(roots, func(r string) bool { return inside(p, r) }) || linkedWorktree(p) {
				continue
			}
			out = append(out, p)
		}
	}
	return out
}

func linkedWorktree(dir string) bool {
	data, err := os.ReadFile(filepath.Join(dir, ".git"))
	return err == nil && strings.HasPrefix(string(data), "gitdir: ")
}

func (h *handler) boundary() (Boundary, error) {
	b, err := LoadBoundary(h.control(), h.runtime())
	if err == nil && !b.Contains(h.Root) {
		b.Session = resolveExisting(h.Root)
	}
	if dir := h.scratch(); err == nil && dir != "" {
		b.Scratch = resolveExisting(dir)
	}
	return b, err
}

func (h *handler) listingPath() string {
	key := h.in.SessionID + "-" + h.in.ToolUseID
	return filepath.Join(h.runtime(), "hook", "listings", unsafeName.ReplaceAllString(key, "_")+".json")
}

func (h *handler) recordListing() error {
	if rev, err := h.Applied(); err != nil || rev == "" {
		return err
	}
	b, err := h.boundary()
	if err != nil {
		return err
	}
	data, err := json.Marshal(b.Listing())
	if err != nil {
		return err
	}
	p := h.listingPath()
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	h.sweepListings(filepath.Dir(p))
	return writeFile(p, data)
}

func (h *handler) sweepListings(dir string) {
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if info, err := e.Info(); err == nil && h.Now().Sub(info.ModTime()) > gapAfter {
			os.Remove(filepath.Join(dir, e.Name()))
		}
	}
}

func (h *handler) takeListing() (map[string][]string, bool) {
	p := h.listingPath()
	data, err := os.ReadFile(p)
	if err != nil {
		return nil, false
	}
	os.Remove(p)
	var before map[string][]string
	if json.Unmarshal(data, &before) != nil {
		return nil, false
	}
	return before, true
}

func (h *handler) outsideFactory(pol applied) error {
	before, ok := h.takeListing()
	if !ok {
		return nil
	}
	b, err := h.boundary()
	if err != nil {
		return err
	}
	found := b.Appeared(before, b.Listing())
	if len(found) == 0 {
		return nil
	}
	subject, attributed, epoch := h.attribute()
	evidence := map[string]any{
		"harness": "claude", "tool": h.in.ToolName, "paths": found, "rule": RuleOutsideFactory, "boundary": b.Roots(),
		"reason":     "new entries appeared outside the factory boundary during this tool call",
		"attributed": attributed, "epoch": epoch, "policy": pol.rev, "mode": "every", "hook_mode": string(hookMode(pol.p)),
		"sees": "entries beside the boundary's checkouts before and after the call"}
	if _, err := h.f.Observe(factory.OpTripwire, subject, evidence, false); err != nil {
		return err
	}
	if attributed != "lease" {
		return nil
	}
	data, _ := json.Marshal(evidence)
	held, err := h.f.HoldContained(subject, epoch, string(data))
	if err != nil && !errors.Is(err, factory.ErrFenced) {
		return err
	}
	if held {
		fmt.Fprintf(os.Stderr, "satelle: %s is held: %s written outside the factory boundary\n", subject, strings.Join(found, ", "))
	}
	return nil
}
