// Package worktree holds what this host knows about the story worktrees it
// works in: the lease file per live worktree (runtime/leases/<item>.json,
// appendix D), the pointer in the worktree's private git directory that leads
// a command or a hook started there back to the factory's ledger, and the
// lookup from a working directory to its lease. The ledger (package factory)
// stays the authority on who holds a lease; these files only say where.
package worktree

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/orbelle/satelle/v2/gitx"
	"github.com/orbelle/satelle/v2/internal/hostfs"
)

// Lease is the machine-local lease file: which item a worktree on this host
// works, under which epoch, and where. The ledger decides whether it is live.
type Lease struct {
	Item     string `json:"item"`
	Epoch    uint64 `json:"epoch"`
	Until    int64  `json:"until"` // Unix milliseconds, as the hub granted it
	Holder   string `json:"holder"`
	Member   string `json:"member"`
	Station  string `json:"station"`
	Base     string `json:"base"`
	Policy   string `json:"policy"`
	Session  string `json:"session,omitempty"`
	Branch   string `json:"branch"`
	Worktree string `json:"worktree"`
	Checkout string `json:"checkout"`
	// Project is the control repository's .satelle directory.
	Project string `json:"project"`
}

// Pointer is written into a worktree's private git directory (never into
// the work tree, so git status and scope never see it).
type Pointer struct {
	Project string `json:"project"`
	Item    string `json:"item"`
}

const pointerName = "satelle.json"

// ErrNoLease means the directory is not a story worktree with a lease file on this host.
var ErrNoLease = errors.New("not in a leased story worktree")

func leaseDir(runtime string) string { return filepath.Join(runtime, "leases") }

func leasePath(runtime, item string) (string, error) {
	if item == "" || strings.ContainsAny(item, "/\\.") {
		return "", fmt.Errorf("invalid item %q", item)
	}
	return filepath.Join(leaseDir(runtime), item+".json"), nil
}

// Write stores the lease file (before launch, appendix D), atomically.
func Write(runtime string, l Lease) error {
	p, err := leasePath(runtime, l.Item)
	if err != nil {
		return err
	}
	return writeJSON(p, l)
}

func writeJSON(p string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(p), ".lease-")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.Write(append(b, '\n'))
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	return hostfs.Replace(tmp.Name(), p)
}

// Remove deletes the lease file (on release); a missing file is no error.
func Remove(runtime, item string) error {
	p, err := leasePath(runtime, item)
	if err != nil {
		return err
	}
	if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

// Read returns one lease file.
func Read(runtime, item string) (Lease, error) {
	p, err := leasePath(runtime, item)
	if err != nil {
		return Lease{}, err
	}
	b, err := os.ReadFile(p)
	if err != nil {
		return Lease{}, err
	}
	var l Lease
	if err := json.Unmarshal(b, &l); err != nil {
		return Lease{}, fmt.Errorf("%s: %w", p, err)
	}
	return l, nil
}

// All returns every lease file on this host, by item. Unreadable files are skipped.
func All(runtime string) []Lease {
	entries, _ := os.ReadDir(leaseDir(runtime))
	var out []Lease
	for _, e := range entries {
		name, ok := strings.CutSuffix(e.Name(), ".json")
		if !ok || !e.Type().IsRegular() {
			continue
		}
		if l, err := Read(runtime, name); err == nil {
			out = append(out, l)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Item < out[j].Item })
	return out
}

// Covering returns the lease file whose worktree is top (a physical path).
func Covering(runtime, top string) (Lease, bool) {
	for _, l := range All(runtime) {
		if l.Worktree == top {
			return l, true
		}
	}
	return Lease{}, false
}

// WritePointer records, in the worktree's private git directory, which
// factory and item the worktree belongs to.
func WritePointer(worktree string, p Pointer) error {
	gd, err := gitx.GitDir(worktree)
	if err != nil {
		return err
	}
	return writeJSON(filepath.Join(gd, pointerName), p)
}

// ReadPointer returns the pointer of the work tree holding dir, if it has one.
func ReadPointer(dir string) (Pointer, string, bool) {
	top, err := gitx.TopLevel(dir)
	if err != nil {
		return Pointer{}, "", false
	}
	gd, err := gitx.GitDir(top)
	if err != nil {
		return Pointer{}, "", false
	}
	b, err := os.ReadFile(filepath.Join(gd, pointerName))
	if err != nil {
		return Pointer{}, "", false
	}
	var p Pointer
	if json.Unmarshal(b, &p) != nil || p.Project == "" || p.Item == "" {
		return Pointer{}, "", false
	}
	return p, top, true
}

// Locate finds the lease of the story worktree holding dir: the pointer
// names the factory and item, and the lease file there must name this
// worktree. Agent commands (satelle commit, push, done) act on it.
func Locate(dir string) (Lease, error) {
	p, top, ok := ReadPointer(dir)
	if !ok {
		return Lease{}, fmt.Errorf("%w: %s (satelle open ITEM prepares one)", ErrNoLease, dir)
	}
	l, err := Read(filepath.Join(p.Project, "runtime"), p.Item)
	if errors.Is(err, os.ErrNotExist) {
		return Lease{}, fmt.Errorf("%w: %s belongs to %s, which has no lease file on this host (released or never claimed here)", ErrNoLease, top, p.Item)
	}
	if err != nil {
		return Lease{}, err
	}
	if l.Worktree != top {
		return Lease{}, fmt.Errorf("%w: the lease file of %s names worktree %s, not %s", ErrNoLease, p.Item, l.Worktree, top)
	}
	return l, nil
}
