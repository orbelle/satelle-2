package gate

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/kernel"
)

func TestScopeOfPrecedingWriter(t *testing.T) {
	scope := kernel.Scope{Write: []string{"src/**/*.go", "ä/**"}, Deny: []string{"src/private/**"}}
	flow := kernel.Flow{Start: "build", Stations: map[string]kernel.Station{"build": {Worktree: true, Scope: scope, Next: "review"}, "review": {}}}
	r := factory.CheckResult{Gate: "boundary"}
	got := scopeOutput(&r, writerScope(flow, "review"), []byte("src/a.go\x00src/b/c.go\x00ä/one\x00src/private/a\nb.go\x00outside\x00"))
	if r.Result != "reject" || string(got) != "outside scope: \"src/private/a\\nb.go\"\noutside scope: \"outside\"\n" {
		t.Fatalf("%+v %s", r, got)
	}
}

func TestCheckExitProtocol(t *testing.T) {
	for _, tt := range []struct {
		exit       int
		output, id string
	}{
		{127, "", "probe:exit-127"}, {126, "", "probe:exit-126"}, {75, "", "probe:exit-75"},
		{-1, "SATELLE-FINDING crashed abnormal termination", "crashed"},
		{1, "SATELLE-WAIT quota 2027-03-10T01:00:00Z\nSATELLE-FINDING broken invariant failed\n", "broken"},
		{1, "Test fails when busy or quota exceeded", "probe:exit-1"},
		{2, "SATELLE-FINDING invariant broken invariant\nSATELLE-WAIT busy\n", "invariant"},
	} {
		r := factory.CheckResult{Gate: "probe"}
		classifyExit(&r, tt.exit, tt.output)
		if r.Result != "reject" || r.Exit != tt.exit || r.Cause != "" || r.Reset != "" || len(r.Findings) != 1 || r.Findings[0].ID != tt.id {
			t.Errorf("%+v: %+v", tt, r)
		}
	}
}

func TestTimeoutAndQueue(t *testing.T) {
	home := t.TempDir()
	for _, k := range []string{"HOME", "XDG_CACHE_HOME", "LocalAppData"} {
		t.Setenv(k, home)
	}
	t.Setenv(LockDirEnv, "")
	slot, err := Acquire(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer slot.Close()
	prev := QueueWait
	QueueWait = 75 * time.Millisecond
	t.Cleanup(func() { QueueWait = prev })
	c := check{timeout: 10 * time.Millisecond, definition: kernel.Gate{Builtin: "fields"}}
	f := &factory.Factory{Dir: home}
	results, err := executeSuite(t.Context(), f, "", &factory.Item{}, []check{{name: "one"}, c, {name: "two"}}, factory.CheckResult{Result: "pass"})
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range []factory.CheckResult{results[0], results[2]} {
		if r.Result != "wait" || r.Cause != "queue" || r.QueuedMS < 50 || r.QueuedMS != results[0].QueuedMS || r.MS != 0 {
			t.Fatalf("queue: %+v", results)
		}
	}
	if results[1].Result != "pass" || results[1].QueuedMS != 0 {
		t.Fatalf("fields: %+v", results[1])
	}
	if err := slot.Close(); err != nil {
		t.Fatal(err)
	}
	c.command = "echo starting; sleep 10; echo too-late"
	c.timeout = 200 * time.Millisecond
	r := factory.CheckResult{Gate: "slow"}
	out := c.runCommand(t.Context(), home, "", nil, &r, nil)
	if r.Result != "reject" || r.Cause != "timeout" || strings.Contains(string(out), "too-late") {
		t.Fatalf("timeout: %+v %q", r, out)
	}
}

func TestGateDigestBindsCommandAndScope(t *testing.T) {
	c := check{name: "g", command: "a"}
	one := c.digest()
	c.command = "b"
	two := c.digest()
	c.scope.Deny = []string{"blocked"}
	if one == two || two == c.digest() {
		t.Fatal("changed check has old digest")
	}
}

// suiteRepo returns a repository with two commits and their full IDs.
func suiteRepo(t *testing.T) (dir, base, revision string) {
	t.Helper()
	dir = t.TempDir()
	run := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-c", "user.name=Test", "-c", "user.email=test@example.org"}, args...)...)
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatal(err, string(out))
		}
		return strings.TrimSpace(string(out))
	}
	run("init", "-q", "-b", "main")
	run("commit", "--allow-empty", "-qm", "base")
	base = run("rev-parse", "HEAD")
	if err := os.WriteFile(filepath.Join(dir, "feature"), []byte("x\n"), 0600); err != nil {
		t.Fatal(err)
	}
	run("add", "feature")
	run("commit", "-qm", "feature")
	return dir, base, run("rev-parse", "HEAD")
}

// AC1, AC6: builtin checks (fields, fields with shape = true, scope) run
// without any slot while another holder keeps the host check slot; only the
// command check queues, and only on its own resource's slot.
func TestBuiltinChecksTakeNoSlot(t *testing.T) {
	t.Setenv(LockDirEnv, t.TempDir())
	prev := QueueWait
	QueueWait = 150 * time.Millisecond
	t.Cleanup(func() { QueueWait = prev })
	host, err := Acquire(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer host.Close()
	repo, base, revision := suiteRepo(t)
	it := &factory.Item{Member: "self", Fields: map[string]string{"intent": "OK"}}
	shape := kernel.Shape{}
	checks := []check{
		{name: "fields", timeout: time.Minute, definition: kernel.Gate{Kind: "check", Builtin: "fields", Fields: []kernel.Check{{Field: "intent", Op: "matches", Value: "^OK$"}}}},
		{name: "shape", timeout: time.Minute, shape: &shape, definition: kernel.Gate{Kind: "check", Builtin: "fields", Shape: true}},
		{name: "scope", timeout: time.Minute, scope: kernel.Scope{Write: []string{"**"}}, definition: kernel.Gate{Kind: "check", Builtin: "scope"}},
		{name: "unit", timeout: time.Minute, command: "true", definition: kernel.Gate{Kind: "check", Command: "test", Resource: "go-test"}},
	}
	f := &factory.Factory{Dir: t.TempDir()}
	seed := factory.CheckResult{Kind: "check", Base: base, Revision: revision, Result: "pass"}
	start := time.Now()
	results, err := executeSuite(t.Context(), f, repo, it, checks, seed)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range results {
		if r.Result != "pass" || r.QueuedMS != 0 && r.Gate != "unit" {
			t.Fatalf("%s under a held host check slot: %+v", r.Gate, r)
		}
	}
	// Queued on the held host slot, the command check would give up at
	// QueueWait as a queue wait; its outcome, not its admission latency
	// (which host load stretches), shows it took only its own resource's slot.
	if r := results[3]; r.Result != "pass" || r.Cause != "" || testutil.Overran(time.Since(start), 10*time.Second) {
		t.Fatalf("named resource check queued on the host slot: %+v", r)
	}
	// A builtin after a command check runs with that check's slot released.
	unitFirst := []check{checks[3], checks[2]}
	results, err = executeSuite(t.Context(), f, repo, it, unitFirst, seed)
	if err != nil || results[0].Result != "pass" || results[1].Result != "pass" || results[1].QueuedMS != 0 {
		t.Fatalf("unit then scope: %+v %v", results, err)
	}
	// Holding the command check's own resource makes only it wait.
	goTest, err := AcquireResource(t.Context(), "go-test")
	if err != nil {
		t.Fatal(err)
	}
	defer goTest.Close()
	results, err = executeSuite(t.Context(), f, repo, it, checks, seed)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range results[:3] {
		if r.Result != "pass" || r.QueuedMS != 0 {
			t.Fatalf("builtin %s took a slot: %+v", r.Gate, r)
		}
	}
	if r := results[3]; r.Result != "wait" || r.Cause != "queue" || r.QueuedMS < 100 {
		t.Fatalf("command check on a held resource: %+v", r)
	}
}
