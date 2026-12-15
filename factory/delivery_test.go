package factory

import (
	"archive/tar"
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/internal/testutil"
)

type deliveryTestRunner struct {
	identity string
	run      func(RunInput) (RunResult, error)
	calls    int
}

func (r *deliveryTestRunner) Identity() string { return r.identity }
func (r *deliveryTestRunner) Run(input RunInput) (RunResult, error) {
	r.calls++
	if r.run != nil {
		return r.run(input)
	}
	return RunResult{Passed: true, Evidence: "independent checks executed", Behaviors: []string{"feature"}}, nil
}

func deliveryTestFactory(t *testing.T) (*Factory, *deliveryTestRunner) {
	t.Helper()
	f, err := Create(filepath.Join(testutil.TempDir(t), "factory"), DefaultConfig("delivery-unit", testutil.TempDir(t)), DefaultAuthority())
	if err != nil {
		t.Fatal(err)
	}
	runner := &deliveryTestRunner{identity: "trusted-v1"}
	f.Runner = runner
	return f, runner
}

func deliveryTestDo(t *testing.T, f *Factory, actor string, c Command) Result {
	t.Helper()
	result, err := f.Do(actor, c)
	if err != nil {
		t.Fatalf("%s %s(%s): %v", actor, c.Op, c.ID, err)
	}
	return result
}

func deliveryTestApproved(t *testing.T, f *Factory, id, name, content string) {
	t.Helper()
	deliveryTestDo(t, f, "worker", Command{Op: "submit", ID: id, Fields: map[string]string{"intent": "unit delivery fixture"}})
	deliveryTestDo(t, f, "worker", Command{Op: "advance", ID: id, Station: "plan"})
	deliveryTestDo(t, f, "worker", Command{Op: "advance", ID: id, Station: "code", Files: map[string]string{name: content}})
	deliveryTestDo(t, f, "worker", Command{Op: "advance", ID: id, Station: "unit", Fields: map[string]string{"result": "pass"}, Evidence: "fixture unit proof"})
	deliveryTestDo(t, f, "worker", Command{Op: "advance", ID: id, Station: "propose"})
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	deliveryTestDo(t, f, "reviewer", Command{Op: "advance", ID: id, Station: "approve", Revision: s.Items[id].Revision})
}

func deliveryTestGoal(t *testing.T, f *Factory) {
	t.Helper()
	deliveryTestDo(t, f, "operator", Command{
		Op: "goal", ID: "original", Fields: map[string]string{"objective": "demonstrate original feature"},
		Items: []string{"story"}, Options: []string{"feature"}, Files: map[string]string{"feature": "story"},
	})
}

func deliveryTestReady(t *testing.T) (*Factory, *deliveryTestRunner, *Candidate) {
	t.Helper()
	f, runner := deliveryTestFactory(t)
	deliveryTestApproved(t, f, "story", "input.txt", "original bytes")
	deliveryTestGoal(t, f)
	candidate := deliveryTestDo(t, f, "scheduler", Command{Op: "build", ID: "candidate", Items: []string{"story"}}).Candidate
	deliveryTestDo(t, f, "tester", Command{Op: "integrate", ID: candidate.ID})
	deliveryTestDo(t, f, "evaluator", Command{Op: "validate", ID: "original", Revision: candidate.ID})
	return f, runner, candidate
}

func TestDeliveryDeterministicArtifact(t *testing.T) {
	longName := "self/" + strings.Repeat("nested/", 40) + "résumé.txt"
	a, err := deliveryArtifact(map[string]string{"self/z": "last", longName: "unicode", "self/a": "first"})
	if err != nil {
		t.Fatal(err)
	}
	b, err := deliveryArtifact(map[string]string{"self/a": "first", "self/z": "last", longName: "unicode"})
	if err != nil || !bytes.Equal(a, b) {
		t.Fatal("artifact depends on insertion order", err)
	}
	reader := tar.NewReader(bytes.NewReader(a))
	for range 3 {
		header, err := reader.Next()
		if err != nil {
			t.Fatal(err)
		}
		if header.Mode != 0644 || header.Uid != 0 || header.Gid != 0 || header.ModTime.Unix() != 0 {
			t.Fatalf("artifact contains ambient metadata: %+v", header)
		}
		if _, err := io.ReadAll(reader); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := reader.Next(); !errors.Is(err, io.EOF) {
		t.Fatal("unexpected archive entry", err)
	}
	for _, path := range []string{"../escape", "/absolute", "self/../escape", "self/.git/config", `self\escape`, ".", "self//duplicate",
		"C:/absolute", "self/file:stream", "self/.GIT/config", "self/alias.", "self/alias "} {
		if _, err := deliveryArtifact(map[string]string{path: "bad"}); err == nil {
			t.Fatalf("unsafe artifact path %q accepted", path)
		}
	}
}

func TestDeliveryBuildEligibilityAndConflicts(t *testing.T) {
	f, _ := deliveryTestFactory(t)
	deliveryTestApproved(t, f, "first", "same.txt", "one")
	deliveryTestApproved(t, f, "second", "same.txt", "two")
	for _, command := range []Command{
		{Op: "build", ID: "empty"},
		{Op: "build", ID: "unknown", Items: []string{"missing"}},
		{Op: "build", ID: "duplicates", Items: []string{"first", "first"}},
		{Op: "build", ID: "conflict", Items: []string{"first", "second"}},
	} {
		if _, err := f.Do("scheduler", command); err == nil {
			t.Fatalf("invalid build accepted: %+v", command)
		}
	}
	candidate := deliveryTestDo(t, f, "scheduler", Command{Op: "build", ID: "one", Items: []string{"first"}}).Candidate
	again := deliveryTestDo(t, f, "scheduler", Command{Op: "build", ID: "one", Items: []string{"first"}}).Candidate
	if candidate.Scope != again.Scope || candidate.ArtifactDigest != again.ArtifactDigest {
		t.Fatal("build retries are nondeterministic")
	}
	if _, err := f.Do("scheduler", Command{Op: "build", ID: "one", Items: []string{"second"}}); err == nil {
		t.Fatal("candidate identity was overwritten")
	}
	deliveryTestDo(t, f, "operator", Command{Op: "cancel", ID: "first"})
	if _, err := f.Do("tester", Command{Op: "integrate", ID: candidate.ID}); err == nil {
		t.Fatal("cancelled approved story entered integration")
	}
}

func TestDeliveryTrustedRunnerFailsClosed(t *testing.T) {
	for _, scenario := range []string{"absent", "error", "empty-evidence", "mutated-source", "changed-identity"} {
		t.Run(scenario, func(t *testing.T) {
			f, runner := deliveryTestFactory(t)
			deliveryTestApproved(t, f, "story", "input.txt", "original")
			candidate := deliveryTestDo(t, f, "scheduler", Command{Op: "build", ID: "candidate", Items: []string{"story"}}).Candidate
			switch scenario {
			case "absent":
				f.Runner = nil
			case "error":
				runner.run = func(RunInput) (RunResult, error) { return RunResult{}, errors.New("offline") }
			case "empty-evidence":
				runner.run = func(RunInput) (RunResult, error) { return RunResult{Passed: true}, nil }
			case "mutated-source":
				runner.run = func(input RunInput) (RunResult, error) {
					if err := os.WriteFile(filepath.Join(input.Directory, "self", "input.txt"), []byte("different"), 0600); err != nil {
						return RunResult{}, err
					}
					return RunResult{Passed: true, Evidence: "modified checkout"}, nil
				}
			case "changed-identity":
				runner.run = func(RunInput) (RunResult, error) {
					runner.identity = "trusted-v2"
					return RunResult{Passed: true, Evidence: "changed checker"}, nil
				}
			}
			if _, err := f.Do("tester", Command{Op: "integrate", ID: candidate.ID, Fields: map[string]string{"result": "pass"}}); err == nil {
				t.Fatal("unverifiable integration passed")
			}
			s, err := f.Snapshot()
			if err != nil {
				t.Fatal(err)
			}
			if s.Candidates[candidate.ID].Integration != nil || s.Items["story"].Station != "done" {
				t.Fatal("inconclusive evidence was accepted or arbitrarily blamed a story")
			}
			if _, err := f.Do("publisher", Command{Op: "release", ID: candidate.ID}); err == nil {
				t.Fatal("unverified candidate released")
			}
		})
	}
}

func TestDeliveryRunnerChecksExactTemporaryCheckout(t *testing.T) {
	f, runner := deliveryTestFactory(t)
	deliveryTestApproved(t, f, "story", "nested/input.txt", "literal source")
	candidate := deliveryTestDo(t, f, "scheduler", Command{Op: "build", ID: "candidate", Items: []string{"story"}}).Candidate
	var directory string
	runner.run = func(input RunInput) (RunResult, error) {
		directory = input.Directory
		data, err := os.ReadFile(filepath.Join(directory, "self", "nested", "input.txt"))
		if err != nil || string(data) != "literal source" || input.ArtifactDigest != candidate.ArtifactDigest {
			t.Fatalf("trusted runner did not receive exact integrated inputs: %+v, %q, %v", input, data, err)
		}
		return RunResult{Passed: true, Evidence: "read exact checked-out source"}, nil
	}
	deliveryTestDo(t, f, "tester", Command{Op: "integrate", ID: candidate.ID})
	if directory == "" {
		t.Fatal("runner was not executed")
	}
	if _, err := os.Stat(directory); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("temporary checkout was not removed")
	}
}

func TestDeliveryStaleEvidenceAndObjectiveCannotBypass(t *testing.T) {
	t.Run("runner-change", func(t *testing.T) {
		f, runner, candidate := deliveryTestReady(t)
		runner.identity = "trusted-v2"
		for _, command := range []Command{
			{Op: "release", ID: candidate.ID},
			{Op: "close", ID: "original"},
		} {
			actor := "publisher"
			if command.Op == "close" {
				actor = "evaluator"
			}
			if _, err := f.Do(actor, command); err == nil {
				t.Fatal("old runner evidence was accepted")
			}
		}
	})
	t.Run("fresh-integration-invalidates-objective", func(t *testing.T) {
		f, _, candidate := deliveryTestReady(t)
		deliveryTestDo(t, f, "tester", Command{Op: "integrate", ID: candidate.ID})
		if _, err := f.Do("publisher", Command{Op: "release", ID: candidate.ID}); err == nil {
			t.Fatal("old objective verdict survived a new integration execution")
		}
		deliveryTestDo(t, f, "evaluator", Command{Op: "validate", ID: "original", Revision: candidate.ID})
		deliveryTestDo(t, f, "publisher", Command{Op: "release", ID: candidate.ID})
	})
	t.Run("pass-with-missing-behaviors", func(t *testing.T) {
		f, runner, candidate := deliveryTestReady(t)
		runner.run = func(RunInput) (RunResult, error) {
			return RunResult{Passed: true, Evidence: "unrelated tests passed"}, nil
		}
		if _, err := f.Do("evaluator", Command{Op: "validate", ID: "original", Revision: candidate.ID}); err == nil {
			t.Fatal("a global pass replaced original behavior evidence")
		}
		if _, err := f.Do("publisher", Command{Op: "release", ID: candidate.ID}); err == nil {
			t.Fatal("a failed repeated validation retained its old verdict")
		}
	})
	t.Run("no-original-objective", func(t *testing.T) {
		f, _ := deliveryTestFactory(t)
		deliveryTestApproved(t, f, "story", "input.txt", "source")
		candidate := deliveryTestDo(t, f, "scheduler", Command{Op: "build", ID: "candidate", Items: []string{"story"}}).Candidate
		deliveryTestDo(t, f, "tester", Command{Op: "integrate", ID: candidate.ID})
		if _, err := f.Do("publisher", Command{Op: "release", ID: candidate.ID}); err == nil {
			t.Fatal("release bypassed original objective registration")
		}
	})
}

func TestDeliveryAuthorityAndIndependentEvaluator(t *testing.T) {
	f, _, candidate := deliveryTestReady(t)
	for _, command := range []Command{
		{Op: "build", ID: "unauthorized", Items: []string{"story"}},
		{Op: "integrate", ID: candidate.ID},
		{Op: "release", ID: candidate.ID},
		{Op: "goal", ID: "waived", Fields: map[string]string{"objective": "waive"}},
		{Op: "validate", ID: "original", Revision: candidate.ID},
		{Op: "close", ID: "original"},
	} {
		if _, err := f.Do("worker", command); err == nil {
			t.Fatalf("worker bypassed role for %s", command.Op)
		}
	}
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	for _, actor := range []string{"tester", "reviewer", "worker", "scheduler"} {
		principal := s.Authority[actor]
		principal.Roles = append(append([]string(nil), principal.Roles...), "evaluator")
		s.Authority[actor] = principal
		if _, err := f.delivery(s, actor, Command{Op: "validate", ID: "original", Revision: candidate.ID}); err == nil || !strings.Contains(err.Error(), "independent") {
			t.Fatalf("contributor %s validated its own candidate", actor)
		}
	}
}

func TestDeliveryReleaseDestinationAndClosure(t *testing.T) {
	t.Run("symlink-directory", func(t *testing.T) {
		f, _, candidate := deliveryTestReady(t)
		s, _ := f.Snapshot()
		escape := testutil.TempDir(t)
		if err := os.Symlink(escape, filepath.Join(s.Config.Repositories[s.Config.Own], "releases")); err != nil {
			t.Fatal(err)
		}
		if _, err := f.Do("publisher", Command{Op: "release", ID: candidate.ID}); err == nil {
			t.Fatal("publication escaped through a symlink")
		}
		entries, err := os.ReadDir(escape)
		if err != nil || len(entries) != 0 {
			t.Fatal("refused publication wrote outside destination", err)
		}
	})
	t.Run("tampered-artifact", func(t *testing.T) {
		f, _, candidate := deliveryTestReady(t)
		released := deliveryTestDo(t, f, "publisher", Command{Op: "release", ID: candidate.ID}).Candidate
		deliveryTestDo(t, f, "evaluator", Command{Op: "close", ID: "original"})
		if err := os.WriteFile(released.ReleasePath, []byte("tampered"), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := f.Do("evaluator", Command{Op: "close", ID: "original"}); err == nil {
			t.Fatal("closure trusted a missing or changed external artifact")
		}
		if _, err := f.Do("publisher", Command{Op: "release", ID: candidate.ID}); err == nil {
			t.Fatal("retry overwrote a conflicting external artifact")
		}
	})
}

func TestDeliveryPendingChecksFenceReleaseAndCancelledResults(t *testing.T) {
	for _, operation := range []string{"integrate", "validate"} {
		t.Run(operation, func(t *testing.T) {
			f, runner, candidate := deliveryTestReady(t)
			entered := make(chan struct{})
			finish := make(chan struct{})
			var once sync.Once
			release := func() { once.Do(func() { close(finish) }) }
			defer release()
			runner.run = func(input RunInput) (RunResult, error) {
				close(entered)
				<-finish
				return RunResult{Passed: true, Evidence: "late successful check", Behaviors: []string{"feature"}}, nil
			}
			actor := "tester"
			command := Command{Op: "integrate", ID: candidate.ID}
			if operation == "validate" {
				actor = "evaluator"
				command = Command{Op: "validate", ID: "original", Revision: candidate.ID}
			}
			result := make(chan error, 1)
			go func() {
				_, err := f.Do(actor, command)
				result <- err
			}()
			select {
			case <-entered:
			case <-time.After(5 * time.Second):
				t.Fatal("trusted check never started")
			}
			if _, err := f.Do("publisher", Command{Op: "release", ID: candidate.ID}); err == nil {
				t.Fatal("old evidence authorized publication during a pending check")
			}
			progress := make(chan error, 1)
			go func() {
				_, err := f.Do("worker2", Command{Op: "submit", ID: "unrelated", Fields: map[string]string{"intent": "independent work"}})
				progress <- err
			}()
			select {
			case err := <-progress:
				if err != nil {
					t.Fatal(err)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("external checker held the write lock and blocked unrelated work")
			}
			deliveryTestDo(t, f, "operator", Command{Op: "cancel", ID: "story", Evidence: "cancel while check runs"})
			release()
			select {
			case err := <-result:
				if err == nil {
					t.Fatal("late success overrode cancellation")
				}
			case <-time.After(5 * time.Second):
				t.Fatal("cancelled check did not return")
			}
			s, err := f.Snapshot()
			if err != nil {
				t.Fatal(err)
			}
			if s.Candidates[candidate.ID].Integration != nil || s.Goals["original"].Validation != nil || s.Goals["original"].Closed {
				t.Fatal("cancelled work retained current success evidence")
			}
		})
	}
}
