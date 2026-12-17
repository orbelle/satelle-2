package factory

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/orbelle/satelle/v2/internal/hostfs"
)

const (
	legacyAdoptionSchema = 1
	adoptionMarkerName   = ".staged"
	adoptionActor        = "adoption"
	adoptionOperation    = "adoption.stage"
	adoptionStation      = "adoption"
)

// AdoptionIssue reports state that cannot be carried into schema 2 unchanged.
// Severity is "error" for a blocking incompatibility and "warning" otherwise.
type AdoptionIssue struct {
	Severity string
	Field    string
	Message  string
}

// AdoptionPlan is the read-only result of previewing a schema 1 factory.
// State is the exact schema 2 state that StageAdoption will try to create.
type AdoptionPlan struct {
	SourceDir    string
	StageDir     string
	FromSchema   int
	ToSchema     int
	SourceDigest string
	StageDigest  string
	Issues       []AdoptionIssue
	State        *State
}

type adoptionEvidence struct {
	SourceDigest string
	FromSchema   int
	ToSchema     int
}

type adoptionMarker struct {
	Version      int
	SourceDigest string
	StageDigest  string
	FromSchema   int
	ToSchema     int
}

// PreviewAdoption builds a schema 2 staging plan from a representative schema 1
// factory. It reads only state.json and the optional source marker; it never
// creates a lock, marker or staging directory.
func PreviewAdoption(sourceDir, stageDir string) (*AdoptionPlan, error) {
	if err := validateAdoptionDirs(sourceDir, stageDir); err != nil {
		return nil, err
	}
	source, err := ReadStateFile(sourceDir)
	if err != nil {
		return nil, fmt.Errorf("read source snapshot: %w", err)
	}
	return buildAdoptionPlan(sourceDir, stageDir, source)
}

// StageAdoption suspends a schema 1 source factory, then creates a separate
// schema 2 staging directory. The source marker is written under the source
// lock so an old writer that honors the lock and marker cannot diverge.
func StageAdoption(sourceDir, stageDir string) (*Factory, *AdoptionPlan, error) {
	plan, err := PreviewAdoption(sourceDir, stageDir)
	if err != nil {
		return nil, nil, err
	}
	if err := blockingAdoptionIssues(plan.Issues); err != nil {
		return nil, plan, err
	}

	marker := adoptionMarker{
		Version:      1,
		SourceDigest: plan.SourceDigest,
		StageDigest:  plan.StageDigest,
		FromSchema:   plan.FromSchema,
		ToSchema:     plan.ToSchema,
	}
	source := &Factory{Dir: sourceDir}
	if err := source.locked(false, func() error {
		if err := ensureSourceStillStageable(sourceDir, plan.SourceDigest); err != nil {
			return err
		}
		return writeAdoptionMarker(sourceDir, marker)
	}); err != nil {
		return nil, plan, err
	}

	if err := os.Mkdir(stageDir, 0700); err != nil {
		return nil, plan, errors.Join(err, clearAdoptionMarker(sourceDir, marker))
	}
	staged, err := createState(stageDir, plan.State)
	if err != nil {
		// A sync error can follow a successful rename. Never restart the
		// source if a writable stage might already exist.
		if _, statErr := os.Lstat(filepath.Join(stageDir, "state.json")); !errors.Is(statErr, os.ErrNotExist) {
			return nil, plan, fmt.Errorf("check stage before resuming source (marker retained): %w", err)
		}
		return nil, plan, errors.Join(err, clearAdoptionMarker(sourceDir, marker))
	}
	return staged, plan, nil
}

// RollbackAdoption discards an unused staged factory and releases the schema 1
// source. It refuses if either side has moved since staging, because deleting
// the staged directory would otherwise hide divergent work.
func RollbackAdoption(sourceDir, stageDir string) error {
	if err := validateAdoptionDirs(sourceDir, stageDir); err != nil {
		return err
	}
	// Even differently spelled paths may identify the same directory on
	// case-insensitive volumes. Never try to lock the same file twice.
	src, err := os.Stat(filepath.Join(sourceDir, "lock"))
	if err != nil {
		return err
	}
	dst, err := os.Stat(filepath.Join(stageDir, "lock"))
	if err != nil {
		return err
	}
	if os.SameFile(src, dst) {
		return errors.New("source and stage must have independent locks")
	}
	source, stage := &Factory{Dir: sourceDir}, &Factory{Dir: stageDir}
	return source.locked(false, func() error {
		current, err := ReadStateFile(sourceDir)
		if err != nil {
			return fmt.Errorf("read source snapshot: %w", err)
		}
		if current.Schema != legacyAdoptionSchema {
			return fmt.Errorf("source schema %d, need %d for rollback", current.Schema, legacyAdoptionSchema)
		}
		err = stage.locked(false, func() error {
			staged, err := stage.Snapshot()
			if err != nil {
				return fmt.Errorf("read staged snapshot: %w", err)
			}
			marker, err := stagedAdoptionMarker(staged)
			if err != nil {
				return err
			}
			if staged.Sequence != markerEventSequence(staged) {
				return errors.New("staged factory has new work; refusing silent rollback")
			}
			if err := verifySourceMarker(sourceDir, marker); err != nil {
				return err
			}
			if digest(current) != marker.SourceDigest {
				return errors.New("source changed after staging; refusing divergent rollback")
			}
			return removeVerifiedStageState(stageDir)
		})
		if err != nil {
			return err
		}
		// The stage is now unusable. Windows needs the lock handle closed
		// before we can unlink it. Keep the source suspended throughout.
		if err := os.Remove(filepath.Join(stageDir, "lock")); err != nil {
			return err
		}
		if err := os.Remove(stageDir); err != nil {
			return err
		}
		return removeAdoptionMarker(sourceDir)
	})
}

func buildAdoptionPlan(sourceDir, stageDir string, source *State) (*AdoptionPlan, error) {
	migrated, err := cloneState(source)
	if err != nil {
		return nil, err
	}
	sourceDigest := digest(source)
	issues := adoptionIssues(sourceDir, stageDir, source)
	upgradeLegacy(migrated)
	// Sealed before the adoption event, so that event stays the last one and
	// the stage digest is of the state as it will be written (integrity set).
	seal(migrated)
	migrated.record(adoptionActor, adoptionOperation, "schema-1", adoptionStation, mustJSON(adoptionEvidence{
		SourceDigest: sourceDigest,
		FromSchema:   source.Schema,
		ToSchema:     Schema,
	}))
	sealInPlace(migrated, HeadOf(migrated.Events).Hash)
	if err := validateState(migrated); err != nil {
		issues = append(issues, AdoptionIssue{
			Severity: "error",
			Field:    "state",
			Message:  err.Error(),
		})
	}
	return &AdoptionPlan{
		SourceDir:    sourceDir,
		StageDir:     stageDir,
		FromSchema:   source.Schema,
		ToSchema:     Schema,
		SourceDigest: sourceDigest,
		StageDigest:  digest(migrated),
		Issues:       issues,
		State:        migrated,
	}, nil
}

func adoptionIssues(sourceDir, stageDir string, source *State) []AdoptionIssue {
	var issues []AdoptionIssue
	if source.Schema != legacyAdoptionSchema {
		issues = append(issues, AdoptionIssue{
			Severity: "error",
			Field:    "state.Schema",
			Message:  fmt.Sprintf("schema %d cannot be staged; expected schema %d source", source.Schema, legacyAdoptionSchema),
		})
	}
	if _, err := os.Lstat(markerPath(sourceDir)); err == nil {
		issues = append(issues, AdoptionIssue{
			Severity: "error",
			Field:    adoptionMarkerName,
			Message:  "source is already staged",
		})
	} else if !errors.Is(err, os.ErrNotExist) {
		issues = append(issues, AdoptionIssue{
			Severity: "error",
			Field:    adoptionMarkerName,
			Message:  err.Error(),
		})
	}
	if _, err := os.Lstat(stageDir); err == nil {
		issues = append(issues, AdoptionIssue{
			Severity: "error",
			Field:    "stage",
			Message:  "stage directory already exists",
		})
	} else if !errors.Is(err, os.ErrNotExist) {
		issues = append(issues, AdoptionIssue{
			Severity: "error",
			Field:    "stage",
			Message:  err.Error(),
		})
	}
	return issues
}

func blockingAdoptionIssues(issues []AdoptionIssue) error {
	for _, issue := range issues {
		if issue.Severity == "error" {
			return fmt.Errorf("adoption blocked by %s: %s", issue.Field, issue.Message)
		}
	}
	return nil
}

func cloneState(s *State) (*State, error) {
	if s == nil {
		return nil, errors.New("nil state")
	}
	data, err := json.Marshal(s)
	if err != nil {
		return nil, err
	}
	var clone State
	if err := json.Unmarshal(data, &clone); err != nil {
		return nil, err
	}
	return &clone, nil
}

func ensureSourceStillStageable(sourceDir, sourceDigest string) error {
	if _, err := os.Lstat(markerPath(sourceDir)); err == nil {
		return errors.New("source is already staged")
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	current, err := ReadStateFile(sourceDir)
	if err != nil {
		return fmt.Errorf("read source snapshot: %w", err)
	}
	if current.Schema != legacyAdoptionSchema {
		return fmt.Errorf("source schema %d, need %d for staging", current.Schema, legacyAdoptionSchema)
	}
	if digest(current) != sourceDigest {
		return errors.New("source changed after preview; preview again before staging")
	}
	return nil
}

func writeAdoptionMarker(sourceDir string, marker adoptionMarker) error {
	if marker.SourceDigest == "" || marker.StageDigest == "" {
		return errors.New("incomplete adoption marker")
	}
	return install(markerPath(sourceDir), []byte(mustJSON(marker)), false)
}

func clearAdoptionMarker(sourceDir string, marker adoptionMarker) error {
	source := &Factory{Dir: sourceDir}
	return source.locked(false, func() error {
		if err := verifySourceMarker(sourceDir, marker); err != nil {
			return err
		}
		return removeAdoptionMarker(sourceDir)
	})
}

func verifySourceMarker(sourceDir string, marker adoptionMarker) error {
	var found adoptionMarker
	data, err := os.ReadFile(markerPath(sourceDir))
	if err != nil {
		return fmt.Errorf("read source marker: %w", err)
	}
	if err := json.Unmarshal(data, &found); err != nil {
		return fmt.Errorf("read source marker: %w", err)
	}
	if found != marker {
		return errors.New("source marker does not match staged factory")
	}
	return nil
}

func removeAdoptionMarker(sourceDir string) error {
	if err := os.Remove(markerPath(sourceDir)); err != nil {
		return err
	}
	return hostfs.SyncDir(sourceDir)
}

func stagedAdoptionMarker(s *State) (adoptionMarker, error) {
	seq := markerEventSequence(s)
	if seq == 0 {
		return adoptionMarker{}, errors.New("staged factory has no adoption marker event")
	}
	event := s.Events[seq-1]
	var evidence adoptionEvidence
	if err := json.Unmarshal([]byte(event.Evidence), &evidence); err != nil {
		return adoptionMarker{}, fmt.Errorf("invalid adoption evidence: %w", err)
	}
	return adoptionMarker{
		Version:      1,
		SourceDigest: evidence.SourceDigest,
		StageDigest:  digest(s),
		FromSchema:   evidence.FromSchema,
		ToSchema:     evidence.ToSchema,
	}, nil
}

func markerEventSequence(s *State) uint64 {
	if s == nil {
		return 0
	}
	for i := len(s.Events) - 1; i >= 0; i-- {
		if s.Events[i].Operation == adoptionOperation {
			return s.Events[i].Sequence
		}
	}
	return 0
}

func removeVerifiedStageState(stageDir string) error {
	abs, err := filepath.Abs(stageDir)
	if err != nil {
		return err
	}
	if err := realForge(abs); err != nil {
		return fmt.Errorf("stage must be a real directory: %w", err)
	}
	entries, err := os.ReadDir(stageDir)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		name := entry.Name()
		if !entry.Type().IsRegular() || (name != "state.json" && name != "lock") {
			return fmt.Errorf("refusing to remove staged directory with unexpected entry %q", name)
		}
	}
	return os.Remove(filepath.Join(stageDir, "state.json"))
}

func validateAdoptionDirs(sourceDir, stageDir string) error {
	if sourceDir == "" || stageDir == "" {
		return errors.New("source and stage directories are required")
	}
	sourceAbs, err := filepath.Abs(sourceDir)
	if err != nil {
		return err
	}
	stageAbs, err := filepath.Abs(stageDir)
	if err != nil {
		return err
	}
	sourceClean := filepath.Clean(sourceAbs)
	stageClean := filepath.Clean(stageAbs)
	if rel, err := filepath.Rel(sourceClean, stageClean); err == nil && rel == "." {
		return errors.New("source and stage directories must be separate")
	}
	if isParent(sourceClean, stageClean) || isParent(stageClean, sourceClean) {
		return errors.New("source and stage directories must not contain each other")
	}
	if err := realForge(sourceClean); err != nil {
		return fmt.Errorf("invalid adoption source: %w", err)
	}
	if err := realForge(filepath.Dir(stageClean)); err != nil {
		return fmt.Errorf("invalid stage parent: %w", err)
	}
	return nil
}

func isParent(parent, child string) bool {
	rel, err := filepath.Rel(parent, child)
	if err != nil {
		return false
	}
	return rel != "." && filepath.IsLocal(rel)
}

func markerPath(sourceDir string) string {
	return filepath.Join(sourceDir, adoptionMarkerName)
}

func mustJSON(v any) string {
	data, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return string(data)
}
