//go:build !race

package gate

import (
	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/kernel"
	"testing"
	"time"
)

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
	if r := results[3]; r.Result != "pass" || r.Cause != "" || time.Since(start) > 10*time.Second {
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
