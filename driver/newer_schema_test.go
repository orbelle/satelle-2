package driver

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/kernel"
)

func TestAC2ADriverReexecutesOntoTheNewBuildWhenTheLedgerHasANewerSchema(t *testing.T) {
	f, _, _ := leasedStory(t)
	path := filepath.Join(f.Dir, "state.json")
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	newer := strings.Replace(string(b), `{"Schema":3,`, `{"Schema":4,`, 1)
	if newer == string(b) {
		t.Fatalf("the fixture does not start with schema 3: %.40s", b)
	}
	if err := os.WriteFile(path, []byte(newer), 0o600); err != nil {
		t.Fatal(err)
	}
	var newerErr *factory.NewerSchemaError
	if _, err := f.Snapshot(); !errors.As(err, &newerErr) {
		t.Fatalf("this build reading the newer ledger: %v, want a newer-schema refusal", err)
	}
	bin := filepath.Join(t.TempDir(), "satelle")
	fakeSatelle(t, bin, "2.0.0-old")
	r, err := NewReloader(bin, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	r.Poll = time.Millisecond
	var execs atomic.Int32
	r.Exec = func(string, []string, []string) error { execs.Add(1); return nil }
	var log syncLog
	d := &Driver{Factory: f, Control: t.TempDir(), Log: &log, Reload: r}
	d.setSettings(kernel.Driver{Reload: []string{kernel.ReloadBinary}})
	fakeSatelle(t, bin, "2.0.0-new")
	served := make(chan error, 1)
	go func() { served <- d.Serve(t.Context(), 5*time.Millisecond) }()
	select {
	case <-served:
	case <-time.After(10 * time.Second):
		t.Fatalf("serve did not re-execute onto the new build while the ledger has a newer schema\n%s", log.String())
	}
	if execs.Load() != 1 {
		t.Fatalf("%d execs\n%s", execs.Load(), log.String())
	}
	if strings.Contains(log.String(), "the hub is unreachable") {
		t.Fatalf("a newer schema was taken for an unreachable hub:\n%s", log.String())
	}
	if got, err := os.ReadFile(path); err != nil || string(got) != newer {
		t.Fatalf("the old driver changed the newer ledger: %v", err)
	}
}
