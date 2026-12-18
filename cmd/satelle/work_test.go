package main

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/worktree"
)

// Rework item 5: the late exit of a session launched under epoch 1, after
// the story was opened again under epoch 2, releases nothing and leaves
// epoch 2's lease and lease file usable.
func TestLateExitOfAnOldLaunchLeavesTheNextLease(t *testing.T) {
	project := filepath.Join(t.TempDir(), ".satelle")
	runtime := filepath.Join(project, "runtime")
	f, err := factory.InitOwned(runtime, "demo", factory.Owner{Name: "bob", OSUser: "bob"})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 15, 9, 0, 0, 0, time.UTC)
	f.Clock = func() time.Time { return now }
	proc := kernel.Process{Workflows: map[string]kernel.Flow{"delivery": {Name: "delivery", Kind: "story", Prefix: "sto", Version: 1, Start: "code",
		Stations: map[string]kernel.Station{"code": {Role: "developer", Agent: "claude", Worktree: true, Next: "done"}, "done": {Terminal: true}}}}}
	proc.Name, proc.Members = "demo", map[string]kernel.Member{"self": {}}
	if _, err := f.ApplyPolicy("bob", "", func(kernel.Authority, string) (kernel.Process, string, error) {
		return proc, strings.Repeat("a", 40), nil
	}); err != nil {
		t.Fatal(err)
	}
	st, err := f.NewStory("bob", factory.StoryFile{Title: "t"})
	if err != nil {
		t.Fatal(err)
	}
	confirmed(t, f, st.ID)
	first, err := f.Claim("bob", factory.Claim{Item: st.ID, Interactive: true})
	if err != nil {
		t.Fatal(err)
	}
	old := worktree.Lease{Item: st.ID, Epoch: first.Lease.Epoch, Holder: "bob", Worktree: "/wt", Project: project}
	if err := worktree.Write(runtime, old); err != nil {
		t.Fatal(err)
	}
	now = now.Add(2 * factory.LeaseSeconds * time.Second) // epoch 1 lapses
	second, err := f.Claim("bob", factory.Claim{Item: st.ID, Interactive: true})
	if err != nil {
		t.Fatal(err)
	}
	next := old
	next.Epoch, next.Until = second.Lease.Epoch, second.Lease.Until
	if err := worktree.Write(runtime, next); err != nil {
		t.Fatal(err)
	}
	if finishLaunch(f, "bob", old) {
		t.Fatal("the old launch released a lease")
	}
	l, err := worktree.Read(runtime, st.ID)
	if err != nil || l.Epoch != second.Lease.Epoch {
		t.Fatalf("epoch 2's lease file after the late exit: %+v %v", l, err)
	}
	if _, err := f.Renew("bob", st.ID, second.Lease.Epoch); err != nil {
		t.Fatalf("epoch 2's lease after the late exit: %v", err)
	}
	if !finishLaunch(f, "bob", next) {
		t.Fatal("the current launch did not release its lease")
	}
	if _, err := worktree.Read(runtime, st.ID); err == nil {
		t.Fatal("the current lease file was left behind")
	}
}

// Commit-scope reasons stop at five while every offending path is still
// counted (review round 2, item 10 follow-up).
func TestOutsideScopeKeepsFiveReasonsAndEveryPath(t *testing.T) {
	scope := kernel.Scope{Write: []string{"src/**"}}
	var staged []string
	for i := range 3000 {
		staged = append(staged, fmt.Sprintf("docs/%04d.md", i))
	}
	staged = append(staged, "src/ok.go")
	outside, reasons := outsideScope(scope, "code", staged)
	if len(outside) != 3000 || len(reasons) != maxReasons || outside[2999] != "docs/2999.md" {
		t.Fatalf("outside %d, reasons %d", len(outside), len(reasons))
	}
}
