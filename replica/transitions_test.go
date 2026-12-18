package replica

import (
	"errors"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/hub"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/kernel"
)

func TestTransitionsAC8ALocalFileHubAppliesTheSameRulesToEveryCommand(t *testing.T) {
	f, err := factory.InitOwned(testutil.TempDir(t), "local", factory.Owner{Name: "bob"})
	check(t, err)
	for name, roles := range map[string][]string{"m1": {factory.DriverRole}, "claude": {"developer"}} {
		check(t, f.AddPrincipal("bob", name, kernel.Principal{Roles: roles}))
	}
	policy := strings.Repeat("a", 40)
	proc := kernel.Process{Workflows: map[string]kernel.Flow{"delivery": {Name: "delivery", Kind: "story", Prefix: "sto", Version: 1, Start: "code", Mode: kernel.Enforce,
		Stations: map[string]kernel.Station{
			"code": {Role: "developer", Agent: "claude", Worktree: true, Gates: []string{"scope", "unit"}, Failure: "code", Rounds: 2, Next: "done"},
			"done": {Terminal: true}}}}}
	proc.Name, proc.Members = "local", map[string]kernel.Member{"self": {Commands: map[string]string{"scope": "true", "unit": "true"}}}
	proc.Gates = map[string]kernel.Gate{"scope": {Kind: "check", Command: "scope", Mode: kernel.Enforce}, "unit": {Kind: "check", Command: "unit", Mode: kernel.Enforce}}
	_, err = f.ApplyPolicy("bob", "", func(kernel.Authority, string) (kernel.Process, string, error) { return proc, policy, nil })
	check(t, err)
	store := &Store{Local: f}
	raise := func(title string) string {
		r, err := store.NewStory("bob", factory.StoryFile{Title: title})
		check(t, err)
		r, err = store.ConfirmStory("bob", r.ID)
		check(t, err)
		return r.ID
	}
	item := func(id string) *factory.Item {
		s, err := store.Snapshot()
		check(t, err)
		return s.Items[id]
	}
	base, tip := strings.Repeat("b", 40), strings.Repeat("c", 40)
	present := func(id string) (uint64, factory.Presentation) {
		it, err := store.Claim("m1", factory.Claim{Item: id, For: "claude"})
		check(t, err)
		n := it.Lease.Epoch
		check(t, store.RecordWorktree("m1", id, n, "story/"+id, base))
		check(t, store.Push("claude", id, n, "", tip))
		check(t, store.PushConfirmed("claude", id, n, tip))
		p, err := store.Present("claude", id, n, tip)
		check(t, err)
		return n, p
	}
	result := func(gate string, p factory.Presentation) factory.CheckResult {
		return factory.CheckResult{Gate: gate, Kind: "check", Mode: kernel.Enforce, Result: "pass", Revision: p.Revision, Base: p.Base, Policy: policy,
			GateDigest: factory.BlobDigest([]byte("g")), Output: factory.BlobDigest([]byte("o"))}
	}

	presented := raise("presented")
	_, p := present(presented)
	if it := item(presented); it.Station != "code" || it.Lease != nil {
		t.Fatalf("AC1: after present: station %s lease %+v", it.Station, it.Lease)
	}
	s, err := store.Snapshot()
	check(t, err)
	if err := store.RecordChecks(s, presented, []factory.CheckResult{result("scope", p)}); err == nil {
		t.Fatal("AC3: a submission naming one gate of two was accepted")
	}
	if it := item(presented); it.Station != "code" {
		t.Fatalf("AC3: an incomplete submission moved the item to %s", it.Station)
	}
	stale := p
	stale.Revision = strings.Repeat("d", 40)
	if err := store.RecordChecks(s, presented, []factory.CheckResult{result("scope", stale), result("unit", stale)}); err == nil {
		t.Fatal("AC5: results for another presentation were accepted")
	}
	check(t, store.RecordChecks(s, presented, []factory.CheckResult{result("scope", p), result("unit", p)}))
	if it := item(presented); it.Station != "done" {
		t.Fatalf("AC3: both gates passed and the item is at %s", it.Station)
	}

	faulted := raise("faulted")
	it, err := store.Claim("m1", factory.Claim{Item: faulted, For: "claude"})
	check(t, err)
	if _, err := store.RecordFault("claude", faulted, factory.FaultReport{Gate: "scope", Epoch: it.Lease.Epoch}); err != nil {
		t.Fatal(err)
	}
	if it := item(faulted); it.Hold == nil || it.Lease != nil || it.Station != "code" {
		t.Fatalf("AC2: an enforced fault through the local hub: hold %+v lease %+v", it.Hold, it.Lease)
	}
	if _, err := store.run("claude", hub.Command{Op: "fault.record", Item: faulted, Gate: "scope", Station: "done"}); !errors.Is(err, hub.ErrMalformed) {
		t.Fatalf("AC2: a fault naming a station through the local hub: %v", err)
	}
	if _, err := store.run("bob", hub.Command{Op: factory.OpResume, Item: faulted, Evidence: "why", To: "done"}); !errors.Is(err, hub.ErrMalformed) {
		t.Fatalf("AC6: a resume naming a station through the local hub: %v", err)
	}
}
