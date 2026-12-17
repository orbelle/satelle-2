package gate

import (
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"
)

// AC4 and AC6: concurrent detached checkouts of one repository (as a
// station's review gates take when they run at once) each add and remove
// their own worktree; none sees another's half-removed worktree as
// prunable and fails.
func TestConcurrentDetachedCheckoutsOfOneRepository(t *testing.T) {
	dir := t.TempDir()
	git := func(args ...string) string {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatal(err, string(out))
		}
		return strings.TrimSpace(string(out))
	}
	git("init", "-q", "-b", "main")
	git("-c", "user.name=T", "-c", "user.email=t@e.org", "commit", "--allow-empty", "-qm", "base")
	rev := git("rev-parse", "HEAD")
	var wg sync.WaitGroup
	var mu sync.Mutex
	fails := 0
	for i := range 60 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			err := Detached(t.Context(), dir, rev, func(string) error { time.Sleep(time.Duration(i%7) * time.Millisecond); return nil })
			if err != nil {
				mu.Lock()
				fails++
				if fails < 5 {
					t.Log(err)
				}
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if fails > 0 {
		t.Fatalf("%d of 60 concurrent detached checkouts failed", fails)
	}
}
