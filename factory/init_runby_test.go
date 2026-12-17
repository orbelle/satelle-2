package factory

import (
	"encoding/json"
	"testing"

	"github.com/orbelle/satelle/v2/internal/testutil"
)

func TestAC4InitRecordsWhichPrincipalRanTheCommand(t *testing.T) {
	f, err := InitOwned(testutil.TempDir(t), "app", Owner{Name: "bob", OSUser: "bob", RunBy: "claude", RunByKind: "agent"})
	if err != nil {
		t.Fatal(err)
	}
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	init := s.Events[0]
	var ev map[string]any
	if err := json.Unmarshal([]byte(init.Evidence), &ev); err != nil {
		t.Fatal(err)
	}
	if init.Operation != "init" || init.Actor != "bob" || ev["run_by"] != "claude" || ev["run_by_kind"] != "agent" {
		t.Fatalf("init event: %+v %v", init, ev)
	}
	if p := s.Authority["bob"]; !p.Person || p.Roles[0] != "owner" {
		t.Fatalf("owner: %+v", s.Authority)
	}
	if _, ok := s.Authority["claude"]; ok {
		t.Fatal("the agent that ran init was granted")
	}
}
