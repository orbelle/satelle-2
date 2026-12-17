package factory

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/ledger"
)

func ownedLedger(t *testing.T) *Factory {
	t.Helper()
	f, err := InitOwned(testutil.TempDir(t), "my-repo", Owner{Name: "bob", OSUser: "bob", Origin: Origin{Host: "nuc", Session: "s-init"}})
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func TestInitRecordsOwnerAndHubOnly(t *testing.T) {
	f := ownedLedger(t)
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	if !s.Blank || s.Schema != ledger.Schema || !strings.HasPrefix(s.HubID, "hub_") {
		t.Fatalf("not a blank schema 3 ledger: %+v", s)
	}
	owner, ok := s.Authority["bob"]
	if !ok || !owner.Person || owner.OSUser != "bob" || strings.Join(owner.Roles, ",") != "owner,operator,intake" || len(s.Authority) != 1 {
		t.Fatalf("owner principal: %+v", s.Authority)
	}
	if len(s.Items)+len(s.Requests)+len(s.Candidates)+len(s.Goals) != 0 || len(s.Config.Flow.Stations)+len(s.Config.Workflows) != 0 {
		t.Fatal("init wrote work or a workflow")
	}
	// The store seals the snapshot to the chain at creation (SPEC 9.4).
	if len(s.Events) != 3 || s.Events[0].Operation != "init" || s.Events[1].Operation != "principal.add" || s.Events[2].Operation != OpSeal {
		t.Fatalf("events: %+v", s.Events)
	}
	if e := s.Events[2]; e.Actor != "satelle" || e.ActorKind != ledger.KindSatelle || s.Integrity == "" {
		t.Fatalf("seal: %+v, integrity %q", e, s.Integrity)
	}
	for _, e := range s.Events[:2] {
		if e.Actor != "bob" || e.ActorKind != ledger.KindPerson || e.Host != "nuc" || e.Session != "s-init" || e.At == "" {
			t.Fatalf("unattributed event: %+v", e)
		}
	}
	if !strings.Contains(s.Events[0].Evidence, s.HubID) {
		t.Fatalf("init does not name the hub: %s", s.Events[0].Evidence)
	}
	plain, err := Init(testutil.TempDir(t))
	if err != nil {
		t.Fatal(err)
	}
	if p, err := plain.Snapshot(); err != nil || p.HubID == "" || p.HubID == s.HubID || p.Sequence != 1 || p.Events[0].Operation != OpSeal || len(p.Authority) != 0 {
		t.Fatalf("explicit -dir init: %+v %v", p, err)
	}
}

func TestCommissionKeepsInitPrincipals(t *testing.T) {
	f := ownedLedger(t)
	if err := f.Commission(DefaultConfig("press", testutil.TempDir(t)), DefaultAuthority()); err != nil {
		t.Fatal(err)
	}
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := s.Authority["bob"]; !ok || s.Authority["worker"].Roles[0] != "worker" {
		t.Fatalf("authority after commission: %+v", s.Authority)
	}
	if e := s.Events[len(s.Events)-1]; e.Actor != "bootstrap" || e.ActorKind != ledger.KindSatelle {
		t.Fatalf("commission event: %+v", e)
	}
}

func TestEventsCarryKindAndEpoch(t *testing.T) {
	f := testLedger(t)
	if _, err := f.Do("worker", Command{Op: "submit", ID: "item", Fields: map[string]string{"intent": "add"}}); err != nil {
		t.Fatal(err)
	}
	r, err := f.Do("worker", Command{Op: "claim"})
	if err != nil {
		t.Fatal(err)
	}
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	claim := s.Events[len(s.Events)-1]
	if claim.Operation != "claim" || claim.ActorKind != ledger.KindAgent || claim.Epoch != r.Item.Lease.Epoch || claim.Host == "" {
		t.Fatalf("claim event: %+v", claim)
	}
}

// writeLegacy rewrites a ledger as v2.1 wrote it: schema 2, no hub ID, no
// integrity digest or store.seal event, and events without hash, link, kind,
// time, session, host or epoch.
func writeLegacy(t *testing.T, dir string) []byte {
	t.Helper()
	path := filepath.Join(dir, "state.json")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var raw map[string]any
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatal(err)
	}
	raw["Schema"] = 2
	delete(raw, "HubID")
	delete(raw, "Integrity")
	delete(raw, "Seal")
	delete(raw, "Manifest")
	var events []any
	for _, e := range raw["Events"].([]any) {
		if e.(map[string]any)["Operation"] == OpSeal {
			continue
		}
		for _, k := range []string{"Prev", "Hash", "At", "ActorKind", "Session", "Host", "Epoch"} {
			delete(e.(map[string]any), k)
		}
		e.(map[string]any)["Sequence"] = len(events) + 1
		events = append(events, e)
	}
	raw["Events"], raw["Sequence"] = events, len(events)
	if data, err = json.Marshal(raw); err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(data, []byte("Hash")) {
		t.Fatal("fixture still chained")
	}
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	return data
}

func TestSchema2RemainsReadableAndUpgradesOnWrite(t *testing.T) {
	f := testLedger(t)
	if _, err := f.Do("worker", Command{Op: "submit", ID: "legacy", Fields: map[string]string{"intent": "add"}}); err != nil {
		t.Fatal(err)
	}
	legacy := writeLegacy(t, f.Dir)
	opened, err := Open(f.Dir)
	if err != nil {
		t.Fatalf("schema 2 unreadable: %v", err)
	}
	s, err := opened.Snapshot()
	if err != nil || s.Schema != Schema || s.Items["legacy"] == nil || len(s.Events) != 3 {
		t.Fatalf("legacy snapshot: %+v %v", s, err)
	}
	if s.Events[0].ActorKind != ledger.KindSatelle || s.Events[1].ActorKind != ledger.KindAgent || s.Events[1].Host != "" {
		t.Fatalf("legacy attribution: %+v", s.Events)
	}
	if raw, err := ReadSnapshot(f.Dir); err != nil || raw.Schema != LegacySchema {
		t.Fatalf("raw read: %+v %v", raw, err)
	}
	if now, _ := os.ReadFile(filepath.Join(f.Dir, "state.json")); !bytes.Equal(now, legacy) {
		t.Fatal("a read rewrote the schema 2 ledger")
	}
	if _, err := opened.Do("worker", Command{Op: "submit", ID: "new", Fields: map[string]string{"intent": "more"}}); err != nil {
		t.Fatal(err)
	}
	after, err := ReadSnapshot(f.Dir)
	if err != nil || after.Schema != Schema || !strings.HasPrefix(after.HubID, "hub_") {
		t.Fatalf("not upgraded on write: %+v %v", after, err)
	}
	if err := ledger.Verify(after.Events); err != nil {
		t.Fatal(err)
	}
	ops := []string{}
	for _, e := range after.Events {
		ops = append(ops, e.Operation)
	}
	if strings.Join(ops, ",") != "create,submit,advance,ledger.upgrade,store.seal,submit,advance" {
		t.Fatalf("history after upgrade: %v", ops)
	}
	old := filepath.Join(testutil.TempDir(t), "old")
	if err := os.Mkdir(old, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(old, "state.json"), []byte(`{"Schema":1}`), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(old); err == nil {
		t.Fatal("opened schema 1 without adoption")
	}
}
