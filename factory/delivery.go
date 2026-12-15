package factory

import (
	"archive/tar"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/orbelle/satelle/v2/kernel"
)

// Runner is provisioned by the authority host, never by a Command. Implementors
// run independently installed checks against Directory, not client commands or
// client-supplied pass flags. An error means unavailable/inconclusive, not failure.
// Implement Identity() string to bind evidence to executable/check configuration.
type Runner interface {
	Run(RunInput) (RunResult, error)
}

type RunInput struct {
	Kind, Directory, Candidate, ArtifactDigest, Goal string
	Objective                                        string
	Requirements                                     []string
}

type RunResult struct {
	Passed    bool
	Evidence  string
	Behaviors []string
}

// Candidate contains the complete integrated artifact, not a list of promises
// to merge later. Artifact is a deterministic tar of logical-repository/path.
type Candidate struct {
	Attempt                            uint64
	ID, BuiltBy, Scope, ArtifactDigest string
	Items                              []string
	Revisions                          map[string]string
	Changes                            map[string]map[string]string
	Files                              map[string]string
	Artifact                           []byte
	Integration                        *DeliveryEvidence
	Runs                               []DeliveryRun
	Hold                               *Hold
	Diagnosis                          string
	Isolated                           []string
	Released                           bool
	ReleasePath                        string
}

type DeliveryRun struct {
	Items          []string
	ArtifactDigest string
	Passed         bool
	Evidence       string
	Error          string
	Behaviors      []string
}

type DeliveryEvidence struct {
	Actor, Scope, Runner, Evidence string
	Sequence                       uint64
	Behaviors                      []string
}

// Goal's original objective, requirements and coverage are immutable. Coverage
// is explicit, so cancellation of the only item covering a behavior is visible.
type Goal struct {
	Attempt                  uint64
	ID, Objective, DefinedBy string
	Requirements, Items      []string
	Coverage                 map[string][]string
	Candidate                string
	Validation               *DeliveryEvidence
	Closed                   bool
}

func (f *Factory) delivery(s *State, actor string, c Command) (Result, error) {
	switch c.Op {
	case "build":
		return f.deliveryBuild(s, actor, c)
	case "integrate":
		return f.deliveryIntegrate(s, actor, c)
	case "release":
		return f.deliveryRelease(s, actor, c)
	case "goal":
		return f.deliveryGoal(s, actor, c)
	case "validate":
		return f.deliveryValidate(s, actor, c)
	case "close":
		return f.deliveryClose(s, actor, c)
	default:
		return Result{}, fmt.Errorf("unknown delivery operation %q", c.Op)
	}
}

func (f *Factory) deliveryBuild(s *State, actor string, c Command) (Result, error) {
	if err := kernel.Require(s.Authority, actor, "scheduler"); err != nil {
		return Result{}, err
	}
	ids, err := deliveryIDs(c.Items)
	if err != nil {
		return Result{}, err
	}
	files, revisions, err := deliveryMerge(s, ids)
	if err != nil {
		return Result{}, err
	}
	artifact, err := deliveryArtifact(files)
	if err != nil {
		return Result{}, err
	}
	scope := deliveryCandidateScope(s, ids)
	id := c.ID
	if id == "" {
		id = "candidate-" + scope[:20]
	}
	candidate := &Candidate{
		ID: id, BuiltBy: actor, Scope: scope, Items: ids, Files: files,
		Revisions: revisions, Artifact: artifact, ArtifactDigest: deliverySHA(artifact),
		Changes: map[string]map[string]string{},
	}
	for _, id := range ids {
		change := map[string]string{}
		for name, content := range s.Items[id].Files {
			change[s.Items[id].Repo+"/"+name] = content
		}
		candidate.Changes[id] = change
	}
	if s.Candidates == nil {
		s.Candidates = map[string]*Candidate{}
	}
	if prior := s.Candidates[id]; prior != nil {
		if prior.Scope != candidate.Scope || prior.ArtifactDigest != candidate.ArtifactDigest {
			return Result{}, errors.New("candidate ID already identifies different inputs; build a new candidate")
		}
		return Result{ID: id, Candidate: prior, Message: "candidate already built"}, nil
	}
	s.Candidates[id] = candidate
	s.record(actor, "build", id, "delivery", candidate.ArtifactDigest)
	return Result{ID: id, Candidate: candidate, Message: "candidate built"}, nil
}

func (f *Factory) beforeIntegrate(s *State, actor string, c Command) error {
	if err := kernel.Require(s.Authority, actor, "tester"); err != nil {
		return err
	}
	candidate, err := deliveryCurrent(s, c.ID)
	if err != nil {
		return err
	}
	if c.Evidence != "" || (c.Revision != "" && c.Revision != candidate.ArtifactDigest) {
		return errors.New("integration accepts only a fresh trusted run of this exact artifact, not supplied evidence")
	}
	if candidate.Released {
		return errors.New("released candidates cannot be retested in place; build a new candidate")
	}
	if actor == candidate.BuiltBy || deliveryContributor(s, candidate, actor) {
		return errors.New("integration must be independent of the builder and story performers")
	}
	return nil
}

func (f *Factory) deliveryIntegrate(s *State, actor string, c Command) (Result, error) {
	if err := f.beforeIntegrate(s, actor, c); err != nil {
		return Result{}, err
	}
	candidate := s.Candidates[c.ID]
	candidate.Integration = nil
	candidate.Hold = nil
	candidate.Isolated = nil
	candidate.Runs = nil
	run := f.deliveryRun(candidate, candidate.Items, nil)
	candidate.Runs = append(candidate.Runs, run)
	if run.Error != "" {
		return deliveryIntegrationHold(s, actor, candidate, "infrastructure", run.Error)
	}
	if run.Passed {
		candidate.Diagnosis = ""
		candidate.Integration = &DeliveryEvidence{
			Actor: actor, Scope: candidate.Scope, Runner: f.deliveryRunnerIdentity(),
			Evidence: run.Evidence, Sequence: s.Sequence + 1,
		}
		s.record(actor, "integrate", candidate.ID, "delivery", run.Evidence)
		return Result{ID: candidate.ID, Candidate: candidate, Message: "integration passed"}, nil
	}

	// A failing full set does not establish a culprit. Check each singleton
	// and then the complement of the sole failing singleton. Every probe
	// uses a newly materialized checkout and its own exact artifact digest.
	var failures []string
	for _, id := range candidate.Items {
		probe := f.deliveryRun(candidate, []string{id}, nil)
		candidate.Runs = append(candidate.Runs, probe)
		if probe.Error != "" {
			return deliveryIntegrationHold(s, actor, candidate, "infrastructure", probe.Error)
		}
		if !probe.Passed {
			failures = append(failures, id)
		}
	}
	if len(failures) != 1 {
		scope := "interaction"
		if len(failures) > 1 {
			scope = "multiple-failures"
		}
		return deliveryIntegrationHold(s, actor, candidate, scope, run.Evidence)
	}
	culprit := failures[0]
	var remainder []string
	for _, id := range candidate.Items {
		if id != culprit {
			remainder = append(remainder, id)
		}
	}
	if len(remainder) > 0 {
		probe := f.deliveryRun(candidate, remainder, nil)
		candidate.Runs = append(candidate.Runs, probe)
		if probe.Error != "" {
			return deliveryIntegrationHold(s, actor, candidate, "infrastructure", probe.Error)
		}
		if !probe.Passed {
			return deliveryIntegrationHold(s, actor, candidate, "interaction", probe.Evidence)
		}
	}
	item := s.Items[culprit]
	if err := rewindStoryToCode(s, item); err != nil {
		return deliveryIntegrationHold(s, actor, candidate, "configuration", err.Error())
	}
	item.Lease = nil
	item.Epoch++
	candidate.Isolated = []string{culprit}
	s.record(actor, "rework", culprit, item.Station, "proven by singleton failure and passing remainder: "+candidate.ID)
	return deliveryIntegrationHold(s, actor, candidate, "isolated", "proven failing story "+culprit+" returned to "+item.Station)
}

func deliveryIntegrationHold(s *State, actor string, candidate *Candidate, diagnosis, evidence string) (Result, error) {
	candidate.Diagnosis = diagnosis
	candidate.Hold = &Hold{
		Station: "integration", Obligation: "fresh successful integration", Evidence: evidence,
		Role: "tester", Recovery: "correct proven source or restore infrastructure; build and retest current approved revisions",
	}
	s.record(actor, "integration-hold", candidate.ID, "delivery", diagnosis+": "+evidence)
	return Result{ID: candidate.ID, Candidate: candidate}, blocked(fmt.Errorf("integration held (%s): %s", diagnosis, evidence))
}

func (f *Factory) deliveryRelease(s *State, actor string, c Command) (Result, error) {
	if err := kernel.Require(s.Authority, actor, "publisher"); err != nil {
		return Result{}, err
	}
	candidate, err := deliveryCurrent(s, c.ID)
	if err != nil {
		return Result{}, err
	}
	if c.Evidence != "" || (c.Revision != "" && c.Revision != candidate.ArtifactDigest) {
		return Result{}, errors.New("release evidence is not for this exact artifact")
	}
	if err := f.deliveryIntegrated(candidate); err != nil {
		return Result{}, err
	}
	matching := 0
	for _, goal := range s.Goals {
		if !deliveryOverlap(goal.Items, candidate.Items) {
			continue
		}
		matching++
		if err := f.deliveryValidated(s, goal, candidate); err != nil {
			return Result{}, fmt.Errorf("objective %s blocks release: %w", goal.ID, err)
		}
	}
	if matching == 0 {
		return Result{}, errors.New("release requires an independently validated original objective covering this candidate")
	}
	path, err := deliveryReleasePath(s, candidate, true)
	if err != nil {
		return Result{}, err
	}
	if err := publishOnce(path, candidate.Artifact); err != nil {
		return Result{}, err
	}
	if candidate.Released {
		return Result{ID: candidate.ID, Candidate: candidate, Message: "artifact already released"}, nil
	}
	candidate.Released = true
	candidate.ReleasePath = path
	s.record(actor, "release", candidate.ID, "delivery", candidate.ArtifactDigest)
	return Result{ID: candidate.ID, Candidate: candidate, Message: "exact tested artifact released"}, nil
}

func (f *Factory) deliveryGoal(s *State, actor string, c Command) (Result, error) {
	if err := kernel.Require(s.Authority, actor, "admin"); err != nil {
		return Result{}, err
	}
	if err := kernel.Require(s.Authority, actor, "operator"); err != nil {
		return Result{}, err
	}
	if !s.Authority[actor].Person {
		return Result{}, errors.New("only the original objective's human authority can define it")
	}
	if c.ID == "" || strings.TrimSpace(c.Fields["objective"]) == "" {
		return Result{}, errors.New("goal requires ID and original objective")
	}
	requirements, err := deliveryIDs(c.Options)
	if err != nil {
		return Result{}, fmt.Errorf("goal requirements: %w", err)
	}
	items, err := deliveryIDs(c.Items)
	if err != nil {
		return Result{}, fmt.Errorf("goal items: %w", err)
	}
	coverage := map[string][]string{}
	for _, requirement := range requirements {
		covered, err := deliveryIDs(strings.Split(c.Files[requirement], ","))
		if err != nil {
			return Result{}, fmt.Errorf("requirement %q needs explicit item coverage", requirement)
		}
		for _, id := range covered {
			if !deliveryContains(items, id) {
				return Result{}, fmt.Errorf("coverage item %q is not associated with this goal", id)
			}
		}
		coverage[requirement] = covered
	}
	for requirement := range c.Files {
		if !deliveryContains(requirements, requirement) {
			return Result{}, fmt.Errorf("unknown coverage requirement %q", requirement)
		}
	}
	if s.Goals == nil {
		s.Goals = map[string]*Goal{}
	}
	if s.Goals[c.ID] != nil {
		return Result{}, errors.New("original objective is immutable; it cannot be overwritten or narrowed")
	}
	goal := &Goal{ID: c.ID, Objective: c.Fields["objective"], DefinedBy: actor, Requirements: requirements, Items: items, Coverage: coverage}
	s.Goals[c.ID] = goal
	s.record(actor, "goal", goal.ID, "objective", digest(goal))
	return Result{ID: goal.ID, Goal: goal, Message: "original objective recorded"}, nil
}

func (f *Factory) beforeValidate(s *State, actor string, c Command) error {
	if err := kernel.Require(s.Authority, actor, "evaluator"); err != nil {
		return err
	}
	goal := s.Goals[c.ID]
	if goal == nil {
		return errors.New("unknown original objective")
	}
	candidate, err := deliveryCurrent(s, c.Revision)
	if err != nil {
		return err
	}
	if err := f.deliveryIntegrated(candidate); err != nil {
		return err
	}
	if c.Evidence != "" {
		return errors.New("objective validation requires independent trusted execution, not supplied evidence")
	}
	if actor == candidate.BuiltBy || actor == candidate.Integration.Actor || deliveryContributor(s, candidate, actor) {
		return errors.New("objective evaluator must be independent of candidate construction, integration and story performance")
	}
	return nil
}

func (f *Factory) deliveryValidate(s *State, actor string, c Command) (Result, error) {
	if err := f.beforeValidate(s, actor, c); err != nil {
		return Result{}, err
	}
	goal, candidate := s.Goals[c.ID], s.Candidates[c.Revision]
	goal.Validation = nil
	goal.Closed = false
	goal.Candidate = candidate.ID
	if err := deliveryCoverage(s, goal, candidate); err != nil {
		s.record(actor, "objective-refused", goal.ID, "objective", err.Error())
		return Result{ID: goal.ID, Goal: goal}, blocked(err)
	}
	run := f.deliveryRun(candidate, candidate.Items, goal)
	if run.Error != "" || !run.Passed {
		evidence := run.Evidence
		if run.Error != "" {
			evidence = run.Error
		}
		s.record(actor, "objective-refused", goal.ID, "objective", evidence)
		return Result{ID: goal.ID, Goal: goal}, blocked(fmt.Errorf("objective not demonstrated: %s", evidence))
	}
	// The trusted runner must name every original behavior, not merely return
	// a global pass for whatever child tests happened to remain.
	return f.deliveryFinishValidation(s, actor, goal, candidate, run)
}

func (f *Factory) deliveryClose(s *State, actor string, c Command) (Result, error) {
	if err := kernel.Require(s.Authority, actor, "evaluator"); err != nil {
		return Result{}, err
	}
	goal := s.Goals[c.ID]
	if goal == nil {
		return Result{}, errors.New("unknown original objective")
	}
	candidate, err := deliveryCurrent(s, goal.Candidate)
	if err != nil {
		return Result{}, err
	}
	if err := f.deliveryValidated(s, goal, candidate); err != nil {
		return Result{}, err
	}
	if !candidate.Released {
		return Result{}, errors.New("objective closure requires publication of the exact validated artifact")
	}
	path, err := deliveryReleasePath(s, candidate, false)
	if err != nil || path != candidate.ReleasePath {
		return Result{}, errors.New("published artifact destination is no longer valid")
	}
	data, err := os.ReadFile(path)
	if err != nil || deliverySHA(data) != candidate.ArtifactDigest {
		return Result{}, errors.New("published artifact is missing or differs from the validated candidate")
	}
	if goal.Closed {
		return Result{ID: goal.ID, Goal: goal, Message: "objective already closed"}, nil
	}
	goal.Closed = true
	s.record(actor, "close", goal.ID, "objective", candidate.ArtifactDigest)
	return Result{ID: goal.ID, Goal: goal, Message: "original objective demonstrated and closed"}, nil
}

func deliveryIDs(ids []string) ([]string, error) {
	if len(ids) == 0 {
		return nil, errors.New("at least one identifier is required")
	}
	out := append([]string(nil), ids...)
	sort.Strings(out)
	for i, id := range out {
		if strings.TrimSpace(id) == "" || strings.TrimSpace(id) != id {
			return nil, errors.New("identifiers cannot be empty or have surrounding whitespace")
		}
		if i > 0 && out[i-1] == id {
			return nil, fmt.Errorf("duplicate identifier %q", id)
		}
	}
	return out, nil
}

func deliveryMerge(s *State, ids []string) (map[string]string, map[string]string, error) {
	files, revisions := map[string]string{}, map[string]string{}
	for _, id := range ids {
		item := s.Items[id]
		if item == nil || item.Cancelled || item.Hold != nil || !approved(s, item) {
			return nil, nil, fmt.Errorf("story %q is not currently approved and eligible", id)
		}
		if !deliverySafeRepo(item.Repo) || s.Config.Repositories[item.Repo] == "" {
			return nil, nil, fmt.Errorf("story %q has an undeclared or unsafe repository", id)
		}
		revisions[id] = item.Revision
		for name, content := range item.Files {
			if !deliverySafePath(name) {
				return nil, nil, fmt.Errorf("unsafe integrated path %q", name)
			}
			path := item.Repo + "/" + name
			if old, exists := files[path]; exists && old != content {
				return nil, nil, fmt.Errorf("conflicting changes at %s; explicit rework is required", path)
			}
			files[path] = content
		}
	}
	if len(files) == 0 {
		return nil, nil, errors.New("candidate has no actual files")
	}
	return files, revisions, nil
}

func deliveryCandidateScope(s *State, ids []string) string {
	type input struct {
		ID, Repo, Revision, ApprovedBy, ApprovalScope string
		Files                                         map[string]string
	}
	inputs := make([]input, 0, len(ids))
	for _, id := range ids {
		item := s.Items[id]
		if item == nil {
			inputs = append(inputs, input{ID: id})
			continue
		}
		inputs = append(inputs, input{item.ID, item.Repo, item.Revision, item.ApprovedBy, item.ApprovalScope, item.Files})
	}
	return digest(struct {
		Inputs           []input
		Flow             kernel.Flow
		Delivery         map[string]Gate
		Own, Destination string
	}{inputs, s.Config.Flow, s.Config.Delivery, s.Config.Own, s.Config.Repositories[s.Config.Own]})
}

func deliveryCurrent(s *State, id string) (*Candidate, error) {
	candidate := s.Candidates[id]
	if candidate == nil {
		return nil, errors.New("unknown candidate")
	}
	files, revisions, err := deliveryMerge(s, candidate.Items)
	if err != nil {
		return nil, fmt.Errorf("candidate is stale: %w", err)
	}
	changes := map[string]map[string]string{}
	for _, id := range candidate.Items {
		change := map[string]string{}
		for name, content := range s.Items[id].Files {
			change[s.Items[id].Repo+"/"+name] = content
		}
		changes[id] = change
	}
	if candidate.Scope != deliveryCandidateScope(s, candidate.Items) || digest(files) != digest(candidate.Files) || digest(revisions) != digest(candidate.Revisions) || digest(changes) != digest(candidate.Changes) {
		return nil, errors.New("candidate inputs, approvals or governing configuration changed; rebuild and retest")
	}
	artifact, err := deliveryArtifact(files)
	if err != nil || !bytes.Equal(artifact, candidate.Artifact) || deliverySHA(artifact) != candidate.ArtifactDigest {
		return nil, errors.New("candidate artifact does not match the integrated files")
	}
	return candidate, nil
}

func (f *Factory) deliveryIntegrated(candidate *Candidate) error {
	if candidate.Hold != nil || candidate.Integration == nil {
		return errors.New("candidate lacks fresh successful integration")
	}
	if f.Runner == nil || candidate.Integration.Scope != candidate.Scope || candidate.Integration.Runner != f.deliveryRunnerIdentity() {
		return errors.New("integration evidence is stale or its trusted runner is unavailable")
	}
	return nil
}

func deliveryContributor(s *State, candidate *Candidate, actor string) bool {
	for _, id := range candidate.Items {
		if item := s.Items[id]; item != nil && (item.Performer == actor || item.ApprovedBy == actor) {
			return true
		}
	}
	return false
}

func deliveryCoverage(s *State, goal *Goal, candidate *Candidate) error {
	for _, requirement := range goal.Requirements {
		covered := false
		for _, id := range goal.Coverage[requirement] {
			item := s.Items[id]
			if deliveryContains(candidate.Items, id) && item != nil && !item.Cancelled && item.Hold == nil && approved(s, item) {
				covered = true
			}
		}
		if !covered {
			return fmt.Errorf("original behavior %q has no included, currently approved covering item; child closure or cancellation cannot waive it", requirement)
		}
	}
	return nil
}

func (f *Factory) deliveryValidated(s *State, goal *Goal, candidate *Candidate) error {
	if err := f.deliveryIntegrated(candidate); err != nil {
		return err
	}
	if err := deliveryCoverage(s, goal, candidate); err != nil {
		return err
	}
	if goal.Candidate != candidate.ID || goal.Validation == nil || goal.Validation.Scope != deliveryGoalScope(goal, candidate) || goal.Validation.Runner != f.deliveryRunnerIdentity() {
		return errors.New("original objective lacks fresh independent evidence for this exact candidate")
	}
	for _, requirement := range goal.Requirements {
		if !deliveryContains(goal.Validation.Behaviors, requirement) {
			return fmt.Errorf("original behavior %q was not independently demonstrated", requirement)
		}
	}
	return nil
}

func deliveryGoalScope(goal *Goal, candidate *Candidate) string {
	return digest(struct {
		ID, Objective       string
		Requirements, Items []string
		Coverage            map[string][]string
		Candidate           string
		Integration         *DeliveryEvidence
	}{goal.ID, goal.Objective, goal.Requirements, goal.Items, goal.Coverage, candidate.Scope, candidate.Integration})
}

func deliveryArtifact(files map[string]string) ([]byte, error) {
	var out bytes.Buffer
	writer := tar.NewWriter(&out)
	names := make([]string, 0, len(files))
	for name := range files {
		if !deliverySafePath(name) {
			return nil, fmt.Errorf("unsafe artifact path %q", name)
		}
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		content := files[name]
		if err := writer.WriteHeader(&tar.Header{Name: name, Mode: 0644, Size: int64(len(content)), Format: tar.FormatPAX}); err != nil {
			return nil, err
		}
		if _, err := writer.Write([]byte(content)); err != nil {
			return nil, err
		}
	}
	if err := writer.Close(); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

func deliverySafeRepo(name string) bool {
	return deliverySafePath(name) && !strings.Contains(name, "/")
}

func deliverySafePath(name string) bool {
	if _, err := filepath.Localize(name); err != nil || name == "." || strings.ContainsAny(name, "\\:") {
		return false
	}
	for _, part := range strings.Split(name, "/") {
		if strings.EqualFold(part, ".git") || strings.HasSuffix(part, ".") || strings.HasSuffix(part, " ") {
			return false
		}
	}
	return true
}

func deliverySHA(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func deliveryContains(items []string, value string) bool {
	for _, item := range items {
		if item == value {
			return true
		}
	}
	return false
}

func deliveryOverlap(a, b []string) bool {
	for _, item := range a {
		if deliveryContains(b, item) {
			return true
		}
	}
	return false
}

func (f *Factory) deliveryRunnerIdentity() string {
	if f.Runner == nil {
		return ""
	}
	if identified, ok := f.Runner.(interface{ Identity() string }); ok {
		return identified.Identity()
	}
	return fmt.Sprintf("%T", f.Runner)
}

func (f *Factory) deliveryFinishValidation(s *State, actor string, goal *Goal, candidate *Candidate, run DeliveryRun) (Result, error) {
	for _, requirement := range goal.Requirements {
		if !deliveryContains(run.Behaviors, requirement) {
			evidence := fmt.Sprintf("trusted outcome run did not demonstrate original behavior %q", requirement)
			s.record(actor, "objective-refused", goal.ID, "objective", evidence)
			return Result{ID: goal.ID, Goal: goal}, blocked(errors.New(evidence))
		}
	}
	goal.Validation = &DeliveryEvidence{
		Actor: actor, Scope: deliveryGoalScope(goal, candidate),
		Runner: f.deliveryRunnerIdentity(), Evidence: run.Evidence,
		Sequence: s.Sequence + 1, Behaviors: append([]string(nil), run.Behaviors...),
	}
	s.record(actor, "validate", goal.ID, "objective", run.Evidence)
	return Result{ID: goal.ID, Goal: goal, Message: "original objective independently demonstrated"}, nil
}

func (f *Factory) deliveryRun(candidate *Candidate, ids []string, goal *Goal) DeliveryRun {
	run := DeliveryRun{Items: append([]string(nil), ids...)}
	if f.Runner == nil {
		run.Error = "trusted runner is not configured"
		return run
	}
	identity := f.deliveryRunnerIdentity()
	if identity == "" {
		run.Error = "trusted runner has an empty identity"
		return run
	}
	files := map[string]string{}
	for _, id := range ids {
		change, exists := candidate.Changes[id]
		if !exists {
			run.Error = "candidate lacks integrated inputs for story " + id
			return run
		}
		for name, content := range change {
			if old, exists := files[name]; exists && old != content {
				run.Error = "conflicting subset inputs at " + name
				return run
			}
			files[name] = content
		}
	}
	artifact, err := deliveryArtifact(files)
	if err != nil {
		run.Error = err.Error()
		return run
	}
	run.ArtifactDigest = deliverySHA(artifact)
	if len(ids) == len(candidate.Items) && run.ArtifactDigest != candidate.ArtifactDigest {
		run.Error = "runner inputs differ from the candidate artifact"
		return run
	}
	dir, err := os.MkdirTemp("", "satelle-delivery-")
	if err != nil {
		run.Error = err.Error()
		return run
	}
	defer os.RemoveAll(dir)
	for name, content := range files {
		path := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			run.Error = err.Error()
			return run
		}
		// On case-insensitive volumes two distinct archive paths may alias.
		// Never silently test a checkout with fewer files than the artifact.
		file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0644)
		if err != nil {
			run.Error = err.Error()
			return run
		}
		_, writeErr := file.WriteString(content)
		if err := errors.Join(writeErr, file.Close()); err != nil {
			run.Error = err.Error()
			return run
		}
	}
	input := RunInput{
		Kind: "integration", Directory: dir, Candidate: candidate.ID,
		ArtifactDigest: run.ArtifactDigest,
	}
	if goal != nil {
		input.Kind = "objective"
		input.Goal = goal.ID
		input.Objective = goal.Objective
		input.Requirements = append([]string(nil), goal.Requirements...)
	}
	result, err := f.Runner.Run(input)
	if err != nil {
		run.Error = err.Error()
		return run
	}
	if f.deliveryRunnerIdentity() != identity {
		run.Error = "trusted runner identity changed during execution"
		return run
	}
	if strings.TrimSpace(result.Evidence) == "" {
		run.Error = "trusted runner returned no observable evidence"
		return run
	}
	// A check that silently edits its inputs has not tested the candidate we
	// intend to publish. Build outputs may be added, but source bytes must stay.
	for name, content := range files {
		path := filepath.Join(dir, filepath.FromSlash(name))
		info, statErr := os.Lstat(path)
		data, readErr := os.ReadFile(path)
		if statErr != nil || readErr != nil || !info.Mode().IsRegular() || string(data) != content {
			run.Error = "trusted runner changed an integrated input: " + name
			return run
		}
	}
	run.Passed = result.Passed
	run.Evidence = result.Evidence
	run.Behaviors = append([]string(nil), result.Behaviors...)
	return run
}

func deliveryReleasePath(s *State, candidate *Candidate, create bool) (string, error) {
	destination := s.Config.Repositories[s.Config.Own]
	if s.Config.Own == "" || destination == "" {
		return "", errors.New("release requires a declared own publishing destination")
	}
	if err := realForge(destination); err != nil {
		return "", err
	}
	directory := filepath.Join(destination, "releases")
	if create {
		if err := os.Mkdir(directory, 0700); err != nil && !errors.Is(err, os.ErrExist) {
			return "", err
		}
	}
	if err := realForge(directory); err != nil {
		return "", err
	}
	path := filepath.Join(directory, candidate.ArtifactDigest+".tar")
	if info, err := os.Lstat(path); err == nil {
		if !info.Mode().IsRegular() {
			return "", errors.New("release artifact must not be a symlink or special file")
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	return path, nil
}
