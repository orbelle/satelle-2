package worktree

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/orbelle/satelle/v2/gitx"
	"github.com/orbelle/satelle/v2/internal/testutil"
)

func TestAC2AStoryWorktreeLeavesItsMemberCheckoutAPointerToTheFactory(t *testing.T) {
	root := testutil.TempDir(t)
	checkout := filepath.Join(root, "member")
	for _, args := range [][]string{{"init", "-q", "-b", "main", checkout}, {"-C", checkout, "-c", "user.name=t", "-c", "user.email=t@e", "commit", "-q", "--allow-empty", "-m", "x"}} {
		if out, err := exec.Command("git", args...).CombinedOutput(); err != nil {
			t.Fatalf("%v %s", err, out)
		}
	}
	if _, _, ok := ReadFactoryPointer(checkout); ok {
		t.Fatal("a checkout no worktree was made from has no factory pointer")
	}
	project := filepath.Join(root, "control", ".satelle")
	w, err := gitx.EnsureWorktree(checkout, filepath.Join(root, "wt"), "sto_12345678", "main", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := WritePointer(w.Path, Pointer{Project: project, Item: "sto_12345678"}); err != nil {
		t.Fatal(err)
	}
	p, top, ok := ReadFactoryPointer(filepath.Join(checkout))
	if !ok || p.Project != project || !sameDir(top, checkout) {
		t.Fatalf("factory pointer: %+v %s %t", p, top, ok)
	}
	if _, _, ok := ReadPointer(checkout); ok {
		t.Fatal("the member checkout is not a story worktree")
	}
}

func sameDir(a, b string) bool {
	ia, errA := os.Stat(a)
	ib, errB := os.Stat(b)
	return errA == nil && errB == nil && os.SameFile(ia, ib)
}

func TestAC4AFactoryPointerKeepsEveryControlProjectThatListedTheCheckout(t *testing.T) {
	root := testutil.TempDir(t)
	checkout := filepath.Join(root, "member")
	if out, err := exec.Command("git", "init", "-q", "-b", "main", checkout).CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	first, second := filepath.Join(root, "one", ".satelle"), filepath.Join(root, "two", ".satelle")
	for _, project := range []string{first, second, first} {
		if err := WriteFactoryPointer(checkout, project); err != nil {
			t.Fatal(err)
		}
	}
	p, _, ok := ReadFactoryPointer(checkout)
	if !ok || p.Project != first {
		t.Fatalf("the latest project: %+v %t", p, ok)
	}
	if all := p.All(); len(all) != 2 || all[0] != first || all[1] != second {
		t.Fatalf("every project once: %v", all)
	}
}
