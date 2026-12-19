//go:build !race

package integration

import (
	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/gate"
	"github.com/orbelle/satelle/v2/internal/hostfs"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// D1: holding the per-user gate.lock does not block an isolated gate.Run, and
// a check queued on a busy slot records a queue wait once QueueWait passes.
func TestGateQueueSlotIsolationAndWaitBound(t *testing.T) {
	c := newCLI(t)
	root := testutil.TempDir(t)
	git(t, root, "init", "-q", "-b", "main")
	c.expect(0, root, "init")
	project := filepath.Join(root, ".satelle")
	writeFile(t, filepath.Join(project, "satelle.toml"), `name="slot"
[members.self.commands]
ok='true'
`)
	writeFile(t, filepath.Join(project, "gates.toml"), `[gates]
probe={kind="check",command="ok"}
`)
	writeFile(t, filepath.Join(project, "workflows", "verify.toml"), `name="verify"
kind="story"
prefix="sto"
version=1
start="check"
[stations]
check={gates=["probe"],return="check",rounds=2,next="end"}
end={terminal=true}
`)
	base := commit(t, root, "policy")
	c.expect(0, root, "policy", "apply", base)
	f, err := factory.Open(filepath.Join(project, "runtime"))
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(root, "file.txt"), "ok\n")
	rev := commit(t, root, "change")

	// Hold the default user-cache gate.lock in another scope.
	outerCache := t.TempDir()
	for _, k := range []string{"HOME", "XDG_CACHE_HOME", "LocalAppData"} {
		t.Setenv(k, outerCache)
	}
	outerLockPath := filepath.Join(outerCache, "satelle", "gate.lock")
	if err := os.MkdirAll(filepath.Dir(outerLockPath), 0700); err != nil {
		t.Fatal(err)
	}
	outerLock, err := os.OpenFile(outerLockPath, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		t.Fatal(err)
	}
	defer outerLock.Close()
	if err := hostfs.Lock(outerLock); err != nil {
		t.Fatal(err)
	}

	// An isolated SATELLE_GATE_LOCK runs gate.Run without waiting for outerLock.
	id := c.confirm(root, c.run(root, true, "+++\ntitle='isolated'\n+++\n", "story", "new", "-"))
	results, err := gate.Run(t.Context(), f, root, id, base, rev)
	if err != nil || len(results) != 1 || results[0].Result != "pass" {
		t.Fatalf("isolated gate.Run under held host lock: %+v %v", results, err)
	}

	// Sharing the held outer slot hits the bounded queue wait instead of hanging.
	t.Setenv(gate.LockDirEnv, "")
	prev := gate.QueueWait
	gate.QueueWait = 60 * time.Millisecond
	t.Cleanup(func() { gate.QueueWait = prev })

	waiting := c.confirm(root, c.run(root, true, "+++\ntitle='queued'\n+++\n", "story", "new", "-"))
	start := time.Now()
	results, err = gate.Run(t.Context(), f, root, waiting, base, rev)
	elapsed := time.Since(start)
	if err != nil || len(results) != 1 {
		t.Fatalf("queued gate.Run: %+v %v", results, err)
	}
	r := results[0]
	// The bound is on the queue wait itself (QueuedMS); the wall-clock limit
	// only catches a hang, since the rest of gate.Run (git, worktree) can take
	// seconds under -race on a loaded host.
	if r.Result != "wait" || r.Cause != "queue" || r.QueuedMS > time.Second.Milliseconds() || elapsed > 30*time.Second {
		t.Fatalf("expected bounded queue wait: %+v (elapsed %s)", r, elapsed)
	}
	out, err := f.Blob(r.Output)
	if err != nil || !strings.Contains(string(out), gate.ErrQueueWait.Error()) {
		t.Fatalf("queue wait output %q (%v)", out, err)
	}
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	if it := s.Items[waiting]; it.CheckWait == nil || it.CheckWait.Cause != "queue" || len(it.Rejections) != 0 {
		t.Fatalf("item wait state: %+v", it)
	}
}
