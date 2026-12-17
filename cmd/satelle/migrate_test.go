package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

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
