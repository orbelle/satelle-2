package integration

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/gate"
	"github.com/orbelle/satelle/v2/internal/hostfs"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/ledger"
)

// G16: only the applied command at the exact committed revision counts.
func TestCheckEvidenceOnGit(t *testing.T) {
	c := newCLI(t)
	root := testutil.TempDir(t)
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	git(t, root, "init", "-q", "-b", "main")
	c.expect(0, root, "init")
	project := filepath.Join(root, ".satelle")
	writeFile(t, filepath.Join(project, "satelle.toml"), `name="checks"
[members.self.commands]
verify='git rev-parse HEAD; git symbolic-ref -q HEAD && exit 3; test -f green || { echo SATELLE-WAIT busy; echo SATELLE-FINDING expected missing green >&2; exit 75; }; touch scratch'
again='test ! -f scratch'
`)
	writeFile(t, filepath.Join(project, "gates.toml"), `[gates]
inside={kind="check",builtin="scope"}
probe={kind="check",command="verify",mode="enforce"}
fresh={kind="check",command="again"}
`)
	writeFile(t, filepath.Join(project, "workflows", "verify.toml"), `name="verify"
kind="story"
prefix="sto"
version=1
start="check"
[stations]
check={gates=["inside","probe","fresh"],scope.write=["src/**","green"],scope.deny=["src/private/**"],return="check",rounds=2,next="check"}
`)
	writeFile(t, filepath.Join(root, "denied"), "old\n")
	base := commit(t, root, "applied")
	// S10: an enforce check is enforced by the driver's gate results, so
	// apply no longer warns that it runs in observe mode.
	if out := c.expect(0, root, "policy", "apply", base); strings.Contains(out, "resolves to enforce") {
		t.Fatalf("stale enforcement advisory: %s", out)
	}
	f, err := factory.Open(filepath.Join(project, "runtime"))
	if err != nil {
		t.Fatal(err)
	}
	id := c.confirm(root, c.run(root, true, "+++\ntitle='fixture'\n+++\n", "story", "new", "-"))
	if _, err := f.Do("agent", factory.Command{ID: id, Op: "gate.result", Evidence: "pass"}); err == nil {
		t.Fatal("accepted an agent result")
	}
	writeFile(t, filepath.Join(root, "green"), "yes")
	pass := commit(t, root, "passing change")
	git(t, root, "mv", "denied", "moved")
	git(t, root, "rm", "green")
	writeFile(t, filepath.Join(root, "src", "private", "secret"), "no")
	writeFile(t, filepath.Join(project, "satelle.toml"), "name='candidate'\n[members.self.commands]\nverify='exit 0'\n")
	fail := commit(t, root, "candidate changes its check")
	writeFile(t, filepath.Join(root, "green"), "untracked")
	git(t, root, "replace", base, fail) // cannot substitute the applied policy
	git(t, root, "replace", pass, fail) // or the presented revision
	tmp := t.TempDir()
	for _, key := range []string{"TMPDIR", "TMP", "TEMP"} {
		t.Setenv(key, tmp)
	}
	// Simulate temp cleanup after a crash. An unrelated offline registration
	// must survive when the next check cleans up its own stale registration.
	missing := func(name string) {
		t.Helper()
		dir := filepath.Join(tmp, name, "tree")
		git(t, root, "worktree", "add", "--detach", dir, fail)
		if err := os.RemoveAll(dir); err != nil {
			t.Fatal(err)
		}
	}
	missing("other")
	before := git(t, root, "worktree", "list", "--porcelain")
	missing("satelle-check-1234")
	if _, err := gate.Run(t.Context(), f, root, id, base, "HEAD"); err == nil {
		t.Fatal("accepted a moving ref")
	}
	for i, rev := range []string{pass, fail, fail} {
		results, err := gate.Run(t.Context(), f, root, id, base, rev)
		if err != nil {
			t.Fatal(err)
		}
		probe := results[1]
		output, err := f.Blob(probe.Output)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.HasPrefix(string(output), rev) || probe.Policy != base || probe.Base != base || probe.Revision != rev || !strings.HasPrefix(probe.GateDigest, "sha256:") || results[2].Result != "pass" {
			t.Fatalf("%+v %q", results, output)
		}
		if i == 0 {
			if results[0].Result != "pass" || probe.Result != "pass" || probe.Exit != 0 {
				t.Fatal(results)
			}
		} else {
			paths, err := f.Blob(results[0].Output)
			if err != nil || !strings.Contains(string(paths), "denied") || !strings.Contains(string(paths), "src/private/secret") || probe.Result != "reject" || probe.Exit != 75 || probe.Findings[0].ID != "expected" || !strings.Contains(string(output), "missing green") {
				t.Fatalf("%+v %q %q", results, output, paths)
			}
		}
	}
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	var actions, moves []string
	for _, e := range s.Events {
		switch e.Operation {
		case factory.OpReturn, factory.OpHold:
			moves = append(moves, e.Operation)
		case factory.OpWouldRefuse:
			var observation struct {
				Gate        string
				Mode        string
				AppliedMode string `json:"applied_mode"`
				Action      string
				Return      string
			}
			if err := json.Unmarshal([]byte(e.Evidence), &observation); err != nil {
				t.Fatal(err)
			}
			want := map[string]string{"probe": "enforce", "inside": "observe"}
			if observation.Mode != want[observation.Gate] || observation.AppliedMode != "observe" {
				t.Fatalf("wrong modes: %s", e.Evidence)
			}
			actions = append(actions, observation.Action+":"+observation.Return)
		case factory.OpGateResult:
			if e.ActorKind != ledger.KindSatelle || e.Actor != "satelle" || e.Subject != id || e.Station != "check" || e.Host == "" {
				t.Fatalf("attribution: %+v", e)
			}
		}
	}
	it := s.Items[id]
	// S10: the enforce check (probe) returns the story within its rounds
	// and then holds it, for real; the observe check (inside) is only
	// recorded as what it would have done.
	if it.Hold == nil || it.Hold.Obligation != "probe" || len(it.Completed) != 1 || it.Rejections["check"] != 2 ||
		strings.Join(actions, ",") != "return:check,hold:" || strings.Join(moves, ",") != "item.return,hold" {
		t.Fatalf("%+v %v %v", it, actions, moves)
	}
	if after := git(t, root, "worktree", "list", "--porcelain"); before != after {
		t.Fatalf("wrong checkout registrations: before %s, after %s", before, after)
	}
	if _, err := os.Stat(filepath.Join(root, "scratch")); !os.IsNotExist(err) {
		t.Fatal("command touched live checkout")
	}
}

func TestCheckWaitAndMemberRetry(t *testing.T) {
	c := newCLI(t)
	root, member := testutil.TempDir(t), testutil.TempDir(t)
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	git(t, root, "init", "-q", "-b", "main")
	git(t, member, "init", "-q", "-b", "main")
	c.expect(0, root, "init")
	project := filepath.Join(root, ".satelle")
	writeFile(t, filepath.Join(project, "satelle.toml"), `name="checks"
[members.app.commands]
verify='test -f ready'
`)
	writeFile(t, filepath.Join(project, "gates.toml"), `[gates]
probe={kind="check",command="verify"}
`)
	writeFile(t, filepath.Join(project, "workflows", "verify.toml"), `name="verify"
kind="story"
prefix="sto"
version=1
start="check"
[stations]
check={gates=["probe"],return="check",rounds=1,next="end"}
end={terminal=true}
`)
	commit(t, root, "apply checks")
	c.expect(0, root, "policy", "apply", "main")
	f, err := factory.Open(filepath.Join(project, "runtime"))
	if err != nil {
		t.Fatal(err)
	}
	id := c.confirm(root, c.run(root, true, "+++\ntitle='fixture'\nmember='app'\n+++\n", "story", "new", "-"))
	writeFile(t, filepath.Join(member, "start"), "start")
	base := commit(t, member, "not ready")
	run := func(rev, cause string) *factory.Item {
		t.Helper()
		results, err := gate.Run(t.Context(), f, root, id, base, rev)
		if err != nil || len(results) != 1 || results[0].Cause != cause {
			t.Fatalf("%+v %v", results, err)
		}
		s, err := f.Snapshot()
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range s.Events {
			if e.Operation == factory.OpWouldRefuse {
				t.Fatal("infrastructure rejected", e)
			}
		}
		it := s.Items[id]
		if len(it.Rejections) > 0 || it.Hold != nil || cause != "" && (it.Station != "check" || it.CheckWait == nil || it.CheckWait.Cause != cause) {
			t.Fatalf("%+v", it)
		}
		return it
	}
	run(base, "launch")
	writeFile(t, filepath.Join(project, "members.local.toml"), "[members.app]\ncheckout='"+member+"'\n")
	// A missing commit is a checkout failure observed by the host.
	run(strings.Repeat("a", len(base)), "launch")
	writeFile(t, filepath.Join(member, "ready"), "ready")
	if it := run(commit(t, member, "ready"), ""); !it.Done || it.CheckWait != nil {
		t.Fatal(it)
	}
}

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
	if r.Result != "wait" || r.Cause != "queue" || r.QueuedMS > time.Second.Milliseconds() || testutil.Overran(elapsed, 30*time.Second) {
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
