package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/help"
	"github.com/orbelle/satelle/v2/migrate"
)

func TestFactoryDoctorReportsCheckoutAwaitingMigrationAC6(t *testing.T) {
	data := t.TempDir()
	t.Setenv("XDG_DATA_HOME", data)
	t.Setenv("HOME", t.TempDir())
	control, awaiting := t.TempDir(), t.TempDir()
	stub, err := json.Marshal(map[string]any{"hooks": map[string]any{"Stop": []any{map[string]any{"hooks": []any{map[string]string{"type": "command", "command": migrate.StubCommand}}}}}})
	if err != nil {
		t.Fatal(err)
	}
	settings := filepath.Join(awaiting, ".claude", "settings.json")
	if err := os.MkdirAll(filepath.Dir(settings), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(settings, stub, 0o644); err != nil {
		t.Fatal(err)
	}
	archive := filepath.Join(migrate.ArchiveRoot(data), "20261217T100000Z")
	if err := os.MkdirAll(archive, 0o700); err != nil {
		t.Fatal(err)
	}
	record, _ := json.Marshal(map[string]any{"archive": archive, "checkouts": []map[string]any{{"path": awaiting, "stubbed": []string{".claude/settings.json"}}}})
	if err := os.WriteFile(migrate.RecordPath(archive), record, 0o600); err != nil {
		t.Fatal(err)
	}
	h := &factoryHost{control: control}
	checks := h.v1Checks()
	if len(checks) != 1 || checks[0].Status != statusWarn || checks[0].Subject != awaiting ||
		!strings.Contains(checks[0].Detail, "awaiting migration") || !strings.Contains(checks[0].Detail, ".claude/settings.json (hook stub)") ||
		!strings.Contains(checks[0].Fix, "cd "+awaiting+" && satelle migrate repo --plan") {
		t.Fatalf("v1 checks: %+v", checks)
	}
	if err := os.Remove(settings); err != nil {
		t.Fatal(err)
	}
	if checks := h.v1Checks(); len(checks) != 1 || checks[0].Status != statusPass {
		t.Fatalf("after migration: %+v", checks)
	}
}

func TestMigrateRepoHasNoAcceptLossAndHelpSaysAnAgentPortsAC6(t *testing.T) {
	t.Setenv("SATELLE_ITEM", "")
	for _, args := range [][]string{{"repo", "--accept-loss", "skills"}, {"repo", "--v1-bin", "/bin/true"}} {
		if err := migrateCommand(args, globals{}); err == nil || !strings.Contains(err.Error(), migrateUsage) {
			t.Fatalf("migrate %v: %v", args, err)
		}
	}
	if strings.Contains(migrateUsage, "accept-loss") {
		t.Fatalf("usage still names --accept-loss: %s", migrateUsage)
	}
	for topic, wants := range map[string][]string{
		"commands": {"satelle migrate repo [--plan] [--json] [--from PATH] [DIR]", "an agent ports the"},
		"start":    {"No command converts a process. An agent ports it", "migrate repo is input tooling only"},
	} {
		h, ok := help.Lookup(topic)
		if !ok {
			t.Fatalf("no help topic %s", topic)
		}
		body := strings.Join(strings.Fields(h.Body), " ")
		for _, want := range wants {
			if !strings.Contains(body, want) {
				t.Errorf("help %s lacks %q", topic, want)
			}
		}
		for _, gone := range []string{"accept-loss", "Removed with no Satelle 2 counterpart", "satelle-2-migration-", "writes the reference packs"} {
			if strings.Contains(body, gone) {
				t.Errorf("help %s still says %q", topic, gone)
			}
		}
	}
	for _, gone := range []string{"Write", "Remove", "MemberRepos", "Accepted", "Branch"} {
		if _, ok := reflect.TypeOf(migrate.RepoPlan{}).FieldByName(gone); ok {
			t.Errorf("migrate.RepoPlan still has %s", gone)
		}
	}
}
