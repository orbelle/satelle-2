package acceptance_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/internal/hostfs"
	"github.com/orbelle/satelle/v2/internal/testutil"
)

func TestG13(t *testing.T) {
	root := testutil.TempDir(t)
	sourceDir := filepath.Join(root, "schema1-source")
	stageDir := filepath.Join(root, "schema2-stage")
	writeOldFactory(t, sourceDir, representativeSchema1State(t, filepath.Join(root, "forge")))

	before, err := os.ReadFile(filepath.Join(sourceDir, "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	plan, err := factory.PreviewAdoption(sourceDir, stageDir)
	if err != nil {
		t.Fatal(err)
	}
	requireNoAdoptionErrors(t, plan.Issues)
	if _, err := os.Lstat(filepath.Join(sourceDir, ".staged")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("preview wrote source marker: %v", err)
	}
	if _, err := os.Lstat(stageDir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("preview created stage directory: %v", err)
	}
	after, err := os.ReadFile(filepath.Join(sourceDir, "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != string(before) {
		t.Fatal("preview modified source state")
	}

	_, stagedPlan, err := factory.StageAdoption(sourceDir, stageDir)
	if err != nil {
		t.Fatal(err)
	}
	if stagedPlan.SourceDigest != plan.SourceDigest {
		t.Fatalf("stage used a different source than preview: %s != %s", stagedPlan.SourceDigest, plan.SourceDigest)
	}
	if err := oldResumeHeld(sourceDir, "held"); err == nil || !strings.Contains(err.Error(), "staged") {
		t.Fatalf("old writer was not suspended by stage marker: %v", err)
	}
	staged, err := factory.ReadSnapshot(stageDir)
	if err != nil {
		t.Fatal(err)
	}
	if staged.Schema != factory.Schema {
		t.Fatalf("staged schema = %d, want %d", staged.Schema, factory.Schema)
	}
	assertAdoptionPreservedState(t, staged)

	badSource := filepath.Join(root, "bad-source")
	badStage := filepath.Join(root, "bad-stage")
	bad := representativeSchema1State(t, filepath.Join(root, "bad-forge"))
	bad.Items["active"].Repo = "missing"
	writeOldFactory(t, badSource, bad)
	badPlan, err := factory.PreviewAdoption(badSource, badStage)
	if err != nil {
		t.Fatal(err)
	}
	if !hasAdoptionError(badPlan.Issues, "state") {
		t.Fatalf("expected incompatibility issue for invalid state, got %#v", badPlan.Issues)
	}
	if _, _, err := factory.StageAdoption(badSource, badStage); err == nil {
		t.Fatal("staged incompatible source")
	}

	divergeSource := filepath.Join(root, "diverge-source")
	divergeStage := filepath.Join(root, "diverge-stage")
	writeOldFactory(t, divergeSource, representativeSchema1State(t, filepath.Join(root, "diverge-forge")))
	if _, _, err := factory.StageAdoption(divergeSource, divergeStage); err != nil {
		t.Fatal(err)
	}
	appendStagedWork(t, divergeStage)
	if err := factory.RollbackAdoption(divergeSource, divergeStage); err == nil || !strings.Contains(err.Error(), "new work") {
		t.Fatalf("rollback did not refuse staged work: %v", err)
	}

	if err := factory.RollbackAdoption(sourceDir, stageDir); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(stageDir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("rollback left stage directory: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(sourceDir, ".staged")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("rollback left source marker: %v", err)
	}
	if err := oldResumeHeld(sourceDir, "held"); err != nil {
		t.Fatalf("old factory did not resume after rollback: %v", err)
	}
	resumed, err := factory.ReadSnapshot(sourceDir)
	if err != nil {
		t.Fatal(err)
	}
	if resumed.Schema != 1 || resumed.Items["held"].Hold != nil {
		t.Fatalf("source did not resume as schema 1: schema=%d item=%#v", resumed.Schema, resumed.Items["held"])
	}
	if !eventWithEvidence(resumed.Events, "resume", "corrected fixture evidence") {
		t.Fatalf("resume evidence not recorded: %#v", resumed.Events)
	}
}

func assertAdoptionPreservedState(t *testing.T, s *factory.State) {
	t.Helper()
	if !s.Authority["operator"].Person || s.Authority["worker"].Person {
		t.Fatal("adoption changed personal authority")
	}
	if s.Config.Policies["local-review"].Version != "site-local-v1" {
		t.Fatalf("local policy override not preserved: %#v", s.Config.Policies)
	}
	if s.Items["active"].Station != "code" {
		t.Fatalf("prior active work not preserved: %#v", s.Items["active"])
	}
	held := s.Items["held"]
	if held == nil || held.Hold == nil || !strings.Contains(held.Hold.Evidence, "unit failed with missing fixture") {
		t.Fatalf("hold not preserved: %#v", held)
	}
	if !eventWithEvidence(s.Events, "hold", "unit failed with missing fixture") {
		t.Fatalf("prior evidence not preserved: %#v", s.Events)
	}
	if !eventWithEvidence(s.Events, "adoption.stage", planEvidencePrefix()) {
		t.Fatalf("adoption evidence not recorded: %#v", s.Events)
	}
}

func requireNoAdoptionErrors(t *testing.T, issues []factory.AdoptionIssue) {
	t.Helper()
	for _, issue := range issues {
		if issue.Severity == "error" {
			t.Fatalf("unexpected adoption issue: %#v", issue)
		}
	}
}

func hasAdoptionError(issues []factory.AdoptionIssue, field string) bool {
	for _, issue := range issues {
		if issue.Severity == "error" && issue.Field == field {
			return true
		}
	}
	return false
}

func eventWithEvidence(events []factory.Event, op, evidence string) bool {
	for _, event := range events {
		if event.Operation == op && strings.Contains(event.Evidence, evidence) {
			return true
		}
	}
	return false
}

func planEvidencePrefix() string {
	return `"FromSchema":1`
}

func representativeSchema1State(t *testing.T, forgeDir string) *factory.State {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(forgeDir, "proof"), 0700); err != nil {
		t.Fatal(err)
	}
	proof := filepath.Join(forgeDir, "proof", "unit.txt")
	if err := os.WriteFile(proof, []byte("unit failed with missing fixture\n"), 0600); err != nil {
		t.Fatal(err)
	}
	cfg := factory.DefaultConfig("representative-old", forgeDir)
	cfg.Policies = map[string]factory.Policy{
		"local-review": {Mode: "approval", PerformerRole: "worker", ReviewerRole: "reviewer", Version: "site-local-v1"},
	}
	cfg.LeaseSeconds = 120
	// The predecessor shares the story protocol, with a different storage
	// version and writer. Capture actual gate proofs instead of inventing a
	// station label that no worker could resume.
	f, err := factory.Create(testutil.TempDir(t), cfg, factory.DefaultAuthority())
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"active", "held"} {
		storyDo(t, f, "worker", factory.Command{Op: "submit", ID: id, Fields: map[string]string{"intent": "ship a local check"}})
		storyDo(t, f, "worker", factory.Command{Op: "advance", ID: id, Station: "plan", Fields: map[string]string{"plan": "edit workflow"}})
	}
	storyDo(t, f, "worker", factory.Command{Op: "advance", ID: "held", Station: "code", Files: map[string]string{"fixture": "old"}})
	if _, err := f.Do("worker", factory.Command{Op: "fault", ID: "held", Evidence: "unit failed with missing fixture: " + proof}); err == nil {
		t.Fatal("old fixture failed to stop")
	}
	state := storySnapshot(t, f)
	state.Schema = 1
	return state
}

func writeOldFactory(t *testing.T, dir string, s *factory.State) {
	t.Helper()
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	lock, err := os.OpenFile(filepath.Join(dir, "lock"), os.O_RDWR|os.O_CREATE, 0600)
	if err != nil {
		t.Fatal(err)
	}
	if err := lock.Close(); err != nil {
		t.Fatal(err)
	}
	if err := writeStateAtomically(dir, s); err != nil {
		t.Fatal(err)
	}
}

func oldResumeHeld(dir, id string) error {
	return oldUpdate(dir, func(s *factory.State) error {
		item := s.Items[id]
		if item == nil {
			return fmt.Errorf("missing item %s", id)
		}
		if item.Hold == nil {
			return fmt.Errorf("item %s is not held", id)
		}
		if item.Fields == nil {
			item.Fields = map[string]string{}
		}
		item.Fields["result"] = "pass"
		item.Fields["evidence"] = "corrected fixture evidence"
		item.Station = item.Hold.Station
		item.Hold = nil
		item.Epoch++
		s.Sequence++
		s.Events = append(s.Events, factory.Event{
			Sequence:  s.Sequence,
			Actor:     "worker",
			Operation: "resume",
			Subject:   id,
			Station:   item.Station,
			Evidence:  "corrected fixture evidence",
		})
		return nil
	})
}

func appendStagedWork(t *testing.T, dir string) {
	t.Helper()
	f, err := factory.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.Do("worker", factory.Command{Op: "advance", ID: "held", Station: "unit", Fields: map[string]string{"result": "pass"}, Evidence: "ignore old hold"}); err == nil {
		t.Fatal("staging bypassed the prior hold")
	}
	item := storyDo(t, f, "worker", factory.Command{Op: "advance", ID: "active", Station: "code", Files: map[string]string{"change": "continued"}})
	if item.Station != "unit" || item.Revision == "" {
		t.Fatal("active work could not continue on staged factory")
	}
}

func oldUpdate(dir string, fn func(*factory.State) error) error {
	return locked(dir, func() error {
		if _, err := os.Lstat(filepath.Join(dir, ".staged")); err == nil {
			return errors.New("old factory is staged for adoption")
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}
		s, err := factory.ReadSnapshot(dir)
		if err != nil {
			return err
		}
		if s.Schema != 1 {
			return fmt.Errorf("old factory expected schema 1, got %d", s.Schema)
		}
		if err := fn(s); err != nil {
			return err
		}
		return writeStateAtomically(dir, s)
	})
}

func locked(dir string, fn func() error) error {
	lock, err := os.OpenFile(filepath.Join(dir, "lock"), os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err := hostfs.Lock(lock); err != nil {
		return err
	}
	return fn()
}

func writeStateAtomically(dir string, s *factory.State) error {
	data, err := json.Marshal(s)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".old-state-")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := hostfs.Replace(tmp.Name(), filepath.Join(dir, "state.json")); err != nil {
		return err
	}
	return hostfs.SyncDir(dir)
}
