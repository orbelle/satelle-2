package worktree

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/gitx"
	"github.com/orbelle/satelle/v2/internal/testutil"
)

func TestLocateFindsTheLeaseFromInsideAWorktree(t *testing.T) {
	root := testutil.TempDir(t)
	checkout := filepath.Join(root, "repo")
	for _, args := range [][]string{{"init", "-q", "-b", "main", checkout}, {"-C", checkout, "-c", "user.name=t", "-c", "user.email=t@e", "commit", "-q", "--allow-empty", "-m", "x"}} {
		if out, err := exec.Command("git", args...).CombinedOutput(); err != nil {
			t.Fatalf("%v %s", err, out)
		}
	}
	project := filepath.Join(checkout, ".satelle")
	runtime := filepath.Join(project, "runtime")
	w, err := gitx.EnsureWorktree(checkout, filepath.Join(root, "wt"), "sto_12345678", "main", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Locate(w.Path); !errors.Is(err, ErrNoLease) {
		t.Fatalf("no pointer yet: %v", err)
	}
	if err := WritePointer(w.Path, Pointer{Project: project, Item: "sto_12345678"}); err != nil {
		t.Fatal(err)
	}
	if _, err := Locate(w.Path); !errors.Is(err, ErrNoLease) || !strings.Contains(err.Error(), "no lease file") {
		t.Fatalf("no lease file yet: %v", err)
	}
	l := Lease{Item: "sto_12345678", Epoch: 3, Worktree: w.Path, Branch: w.Branch, Project: project}
	if err := Write(runtime, l); err != nil {
		t.Fatal(err)
	}
	sub := filepath.Join(w.Path, "deep")
	if err := exec.Command("mkdir", "-p", sub).Run(); err != nil {
		t.Fatal(err)
	}
	got, err := Locate(sub)
	if err != nil || got.Epoch != 3 || got.Worktree != w.Path {
		t.Fatalf("locate: %+v %v", got, err)
	}
	if c, ok := Covering(runtime, w.Path); !ok || c.Item != l.Item {
		t.Fatal("covering")
	}
	if _, ok := Covering(runtime, checkout); ok {
		t.Fatal("the control checkout is not the worktree")
	}
	if all := All(runtime); len(all) != 1 {
		t.Fatalf("all: %+v", all)
	}
	// The pointer lives in the worktree's private git dir: git status is clean.
	if changes, _ := gitx.Status(w.Path, nil); len(changes) != 0 {
		t.Fatalf("pointer visible to git: %+v", changes)
	}
	if err := Remove(runtime, l.Item, l.Epoch); err != nil {
		t.Fatal(err)
	}
	if _, err := Locate(w.Path); !errors.Is(err, ErrNoLease) {
		t.Fatal("released lease still located")
	}
	if err := Write(runtime, Lease{Item: "../x"}); err == nil {
		t.Fatal("unsafe item name")
	}
}

// Rework item 5: changes to a lease file are conditioned on its epoch, so a
// late cleanup, binding or renewal of epoch 1 leaves epoch 2's file usable.
func TestLateEpochChangesLeaveTheNextLeaseFile(t *testing.T) {
	runtime := t.TempDir()
	id := "sto_00000001"
	if err := Write(runtime, Lease{Item: id, Epoch: 1, Until: 10, Worktree: "/w"}); err != nil {
		t.Fatal(err)
	}
	if err := Write(runtime, Lease{Item: id, Epoch: 2, Until: 20, Worktree: "/w"}); err != nil {
		t.Fatal(err)
	}
	if err := Write(runtime, Lease{Item: id, Epoch: 1, Until: 30, Worktree: "/w"}); !errors.Is(err, ErrSuperseded) {
		t.Fatalf("an older epoch replaced the file: %v", err)
	}
	if err := Update(runtime, id, 1, func(l *Lease) { l.Session = "late"; l.Until = 99 }); !errors.Is(err, ErrSuperseded) {
		t.Fatalf("late binding: %v", err)
	}
	if err := Remove(runtime, id, 1); err != nil {
		t.Fatal(err)
	}
	l, err := Read(runtime, id)
	if err != nil || l.Epoch != 2 || l.Session != "" || l.Until != 20 {
		t.Fatalf("epoch 2 after late epoch-1 changes: %+v %v", l, err)
	}
	if err := Update(runtime, id, 2, func(l *Lease) { l.Session = "s"; l.Until = 40 }); err != nil {
		t.Fatal(err)
	}
	if l, _ := Read(runtime, id); l.Session != "s" || l.Until != 40 {
		t.Fatalf("update of the current epoch: %+v", l)
	}
	if err := Remove(runtime, id, 2); err != nil {
		t.Fatal(err)
	}
	if _, err := Read(runtime, id); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("current epoch not removed: %v", err)
	}
	if got := All(runtime); len(got) != 0 {
		t.Fatalf("lock files listed as leases: %+v", got)
	}
}
