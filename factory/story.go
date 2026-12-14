package factory

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/orbelle/satelle.2/kernel"
)

var storyActions = []string{"intake", "plan", "code", "unit", "propose", "approve", "done"}
var storyID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]*$`)

// DefaultConfig supplies delivery standard work, not additional authority.
// The forge must already exist; commissioning never guesses a destination.
func DefaultConfig(name, absoluteForgeDir string) Config {
	stations := map[string]kernel.Station{
		"hold": {Action: "hold"},
	}
	for i, action := range storyActions {
		st := kernel.Station{Action: action}
		if i < len(storyActions)-1 {
			st.Next, st.Failure, st.Role = storyActions[i+1], "hold", "worker"
		}
		if action == "approve" {
			st.Role = "reviewer"
		}
		if action == "intake" {
			st.Checks = []kernel.Check{{Field: "intent", Op: "present"}}
		}
		stations[action] = st
	}
	return Config{
		Name:         name,
		Flow:         kernel.Flow{Start: "intake", Required: append(append([]string{}, storyActions...), "hold"), Stations: stations},
		Repositories: map[string]string{"self": absoluteForgeDir},
		Policies:     map[string]Policy{},
		Own:          "self", LeaseSeconds: 300,
	}
}

// validateStory prevents a syntactically valid graph from bypassing a delivery
// obligation. Station labels and field checks remain factory declarations.
func validateStory(cfg Config) error {
	if err := kernel.Validate("config.Flow", cfg.Flow); err != nil {
		return err
	}
	if strings.TrimSpace(cfg.Name) == "" {
		return fmt.Errorf("config.Name: a factory name is required")
	}
	if cfg.LeaseSeconds < 0 {
		return fmt.Errorf("config.LeaseSeconds: cannot be negative")
	}
	station := cfg.Flow.Start
	for i, action := range storyActions {
		st, ok := cfg.Flow.Stations[station]
		if !ok || st.Action != action {
			return fmt.Errorf("config.Flow.Stations[%q].Action: expected %q; repair the normal route to preserve every delivery gate", station, action)
		}
		if i == len(storyActions)-1 {
			if st.Next != "" {
				return fmt.Errorf("config.Flow.Stations[%q].Next: done must be terminal", station)
			}
			break
		}
		if st.Role == "" {
			return fmt.Errorf("config.Flow.Stations[%q].Role: %s requires an explicitly authorised role", station, action)
		}
		failure, err := kernel.NextStation("config.Flow", cfg.Flow, station, kernel.RouteFailure)
		if err != nil {
			return err
		}
		hold := cfg.Flow.Stations[failure]
		if hold.Action != "hold" && !(hold.Action == "" && hold.Next == "" && hold.Role == "") {
			return fmt.Errorf("config.Flow.Stations[%q].Failure: must enter a hold", station)
		}
		next, err := kernel.NextStation("config.Flow", cfg.Flow, station, kernel.RouteNormal)
		if err != nil {
			return err
		}
		station = next
	}
	for name, path := range cfg.Repositories {
		if !storyID.MatchString(name) {
			return fmt.Errorf("config.Repositories[%q]: invalid logical repository name", name)
		}
		if !filepath.IsAbs(path) || filepath.Clean(path) != path {
			return fmt.Errorf("config.Repositories[%q]: forge must be a clean absolute local directory", name)
		}
	}
	// Deliberately allow an uncommissioned factory to exist.
	if cfg.Own != "" {
		if _, ok := cfg.Repositories[cfg.Own]; !ok {
			return fmt.Errorf("config.Own: %q is not a registered repository; an admin must explicitly select a real local forge", cfg.Own)
		}
	}
	return nil
}

func realForge(path string) error {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return fmt.Errorf("forge must be a clean absolute local directory: %q", path)
	}
	info, err := os.Lstat(path)
	if err != nil {
		return fmt.Errorf("verify forge %q: %w", path, err)
	}
	if !info.IsDir() {
		return fmt.Errorf("forge %q is not a real local directory", path)
	}
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil || resolved != path {
		return fmt.Errorf("forge %q must not traverse symlinks", path)
	}
	return nil
}

func storyScope(s *State, item *Item) string {
	return digest(struct {
		Name, Own, Repo, Destination string
		Flow                         kernel.Flow
	}{s.Config.Name, s.Config.Own, item.Repo, s.Config.Repositories[item.Repo], s.Config.Flow})
}

func storyReady(s *State, item *Item) error {
	if s.Config.Own == "" {
		return fmt.Errorf("config.Own: own publishing repository is missing; admin must verify and explicitly configure the binding")
	}
	if err := realForge(s.Config.Repositories[s.Config.Own]); err != nil {
		return fmt.Errorf("config.Own: admin must correct the verified publishing destination: %w", err)
	}
	if item.Repo == "" {
		item.Repo = s.Config.Own
	}
	path, exists := s.Config.Repositories[item.Repo]
	if !exists {
		return fmt.Errorf("repository %q is not registered; admin configuration is required", item.Repo)
	}
	return realForge(path)
}

func copyStoryFields(fields map[string]string) map[string]string {
	out := make(map[string]string, len(fields))
	for key, value := range fields {
		out[key] = value
	}
	return out
}

func mergeStoryFields(old, update map[string]string) map[string]string {
	out := copyStoryFields(old)
	for key, value := range update {
		out[key] = value
	}
	return out
}

func (f *Factory) story(s *State, actor string, c Command) (Result, error) {
	if c.Op == "submit" {
		if !storyID.MatchString(c.ID) {
			return Result{}, fmt.Errorf("submit: a safe, nonempty item ID is required")
		}
		if s.Items[c.ID] != nil {
			return Result{}, fmt.Errorf("item %q already exists", c.ID)
		}
		if len(c.Files) != 0 || c.Revision != "" {
			return Result{}, fmt.Errorf("submit: files and revisions belong to the code station")
		}
		st := s.Config.Flow.Stations[s.Config.Flow.Start]
		if err := kernel.Require(s.Authority, actor, st.Role); err != nil {
			return Result{}, err
		}
		item := &Item{ID: c.ID, Repo: c.Repo, Station: s.Config.Flow.Start, Fields: copyStoryFields(c.Fields)}
		if s.Items == nil {
			s.Items = map[string]*Item{}
		}
		s.Items[c.ID] = item
		s.record(actor, "submit", item.ID, item.Station, digest(c.Fields))
		if err := storyReady(s, item); err != nil {
			return storyHold(s, actor, item, "commission", err.Error(), "admin", "configure the verified own repository, then resume")
		}
		item.WorkflowScope = storyScope(s, item)
		if err := kernel.CheckFields(st.Checks, item.Fields); err != nil {
			return storyHold(s, actor, item, "fields", err.Error(), st.Role, "correct the input and resume")
		}
		return passStoryStation(s, actor, item, digest(item.Fields))
	}
	item := s.Items[c.ID]
	if item == nil {
		return Result{}, fmt.Errorf("item %q does not exist", c.ID)
	}
	if c.Op == "cancel" {
		if err := kernel.Require(s.Authority, actor, "admin"); err != nil {
			return Result{}, err
		}
		item.Cancelled = true
		clearStoryApproval(item)
		s.record(actor, "cancel", item.ID, item.Station, c.Evidence)
		return Result{ID: item.ID, Item: item, Message: "cancelled"}, nil
	}
	if item.Cancelled {
		return Result{}, fmt.Errorf("item %q is cancelled", item.ID)
	}
	st, ok := s.Config.Flow.Stations[item.Station]
	if !ok {
		return Result{}, fmt.Errorf("item station %q is absent from configuration; restore the route before recovery", item.Station)
	}
	if c.Op == "resume" && st.Action == "done" && item.WorkflowScope != storyScope(s, item) {
		st = s.Config.Flow.Stations[s.Config.Flow.Start]
	}
	if err := kernel.Require(s.Authority, actor, st.Role); err != nil {
		return Result{}, err
	}
	switch c.Op {
	case "fault":
		if strings.TrimSpace(c.Evidence) == "" {
			return Result{}, fmt.Errorf("fault: exact failure evidence is required")
		}
		if item.Hold != nil {
			return Result{}, fmt.Errorf("item %q is already held", item.ID)
		}
		return storyHold(s, actor, item, "fault", c.Evidence, st.Role, "correct the cause and resume with rechecked input")
	case "resume":
		return resumeStory(s, actor, item, c)
	case "advance":
		return advanceStory(s, actor, item, c)
	default:
		return Result{}, fmt.Errorf("unknown story operation %q", c.Op)
	}
}

func storyHold(s *State, actor string, item *Item, obligation, evidence, role, recovery string) (Result, error) {
	if _, err := kernel.NextStation("config.Flow", s.Config.Flow, item.Station, kernel.RouteFailure); err != nil {
		return Result{}, err
	}
	item.Hold = &Hold{Station: item.Station, Obligation: obligation, Evidence: evidence, Role: role, Recovery: recovery}
	clearStoryApproval(item)
	s.record(actor, "hold", item.ID, item.Station, evidence)
	return Result{ID: item.ID, Item: item}, blocked(fmt.Errorf("item %s held at %s: %s", item.ID, item.Station, evidence))
}

func clearStoryApproval(item *Item) {
	item.ApprovedBy, item.ApprovalScope = "", ""
}

func passStoryStation(s *State, actor string, item *Item, evidence string) (Result, error) {
	old := item.Station
	next, err := kernel.NextStation("config.Flow", s.Config.Flow, old, kernel.RouteNormal)
	if err != nil {
		return Result{}, err
	}
	// Terminal declarations still have obligations, even though no worker is
	// dispatched there. Check them before crossing the final producing gate.
	if terminal := s.Config.Flow.Stations[next]; terminal.Action == "done" {
		if err := kernel.CheckFields(terminal.Checks, item.Fields); err != nil {
			return storyHold(s, actor, item, "fields", "terminal gate: "+err.Error(), s.Config.Flow.Stations[old].Role, "supply and recheck the terminal obligation")
		}
	}
	item.Completed = append(item.Completed, old)
	item.Station, item.Hold = next, nil
	s.record(actor, "advance", item.ID, old, evidence)
	return Result{ID: item.ID, Item: item, Message: next}, nil
}

// completedStory checks a continuous route, not a collection of status flags.
func completedStory(s *State, item *Item, recheck bool) error {
	station := s.Config.Flow.Start
	for _, completed := range item.Completed {
		if station != completed {
			return fmt.Errorf("workflow gate %q has no continuous proof; restart at intake", station)
		}
		st := s.Config.Flow.Stations[station]
		if err := kernel.Require(s.Authority, storyGateActor(s, item.ID, station), st.Role); err != nil {
			return fmt.Errorf("previous gate %s has no currently authorised performer: %w", station, err)
		}
		if recheck {
			if err := kernel.CheckFields(st.Checks, item.Fields); err != nil {
				return fmt.Errorf("previous gate %s: %w", station, err)
			}
		}
		next, err := kernel.NextStation("config.Flow", s.Config.Flow, station, kernel.RouteNormal)
		if err != nil {
			return err
		}
		station = next
	}
	if station != item.Station {
		return fmt.Errorf("station %q does not follow its proven workflow gates", item.Station)
	}
	return nil
}

func storyGateActor(s *State, id, station string) string {
	for i := len(s.Events) - 1; i >= 0; i-- {
		event := s.Events[i]
		if event.Subject == id && event.Station == station && event.Operation == "advance" {
			return event.Actor
		}
	}
	return ""
}

func resumeStory(s *State, actor string, item *Item, c Command) (Result, error) {
	if item.Station == s.Config.Flow.Start && item.Hold != nil {
		for name, p := range s.Config.Policies {
			if _, supplied := c.Fields[p.Field]; p.Field != "" && supplied && strings.TrimSpace(item.Fields[p.Field]) == "" {
				return Result{}, fmt.Errorf("use resolve with %q for this declared remedy", name)
			}
		}
	}
	if item.Hold == nil && item.WorkflowScope == storyScope(s, item) {
		return Result{}, fmt.Errorf("item %q is not held", item.ID)
	}
	if len(c.Files) != 0 || c.Revision != "" {
		return Result{}, fmt.Errorf("resume cannot replace code or certify a revision")
	}
	if item.Hold != nil && item.Hold.Obligation == "fault" && strings.TrimSpace(c.Evidence) == "" {
		return Result{}, fmt.Errorf("resume: a reported fault requires exact correction/verification evidence")
	}
	wasUnit := item.Hold != nil && item.Hold.Obligation == "unit" && s.Config.Flow.Stations[item.Station].Action == "unit"
	item.Fields = mergeStoryFields(item.Fields, c.Fields)
	if err := storyReady(s, item); err != nil {
		return storyHold(s, actor, item, "commission", err.Error(), "admin", "configure the verified own repository, then resume")
	}
	expected := s.Config.Flow.Start
	for i, station := range item.Completed {
		if station != expected {
			break // completedStory below diagnoses changed topology.
		}
		st := s.Config.Flow.Stations[station]
		if err := kernel.Require(s.Authority, storyGateActor(s, item.ID, station), st.Role); err != nil {
			item.Completed = append([]string(nil), item.Completed[:i]...)
			item.Station = station
			item.Proposal, item.UnitRevision, item.UnitEvidence = "", "", ""
			return storyHold(s, actor, item, "authority", "prior gate must be performed under its current authority: "+err.Error(), st.Role, "the currently authorised role must resume and perform this gate")
		}
		expected = st.Next
	}
	if err := completedStory(s, item, true); err != nil {
		// Changed topology cannot inherit status from the old workflow.
		item.Completed = nil
		item.Station = s.Config.Flow.Start
		item.Proposal, item.UnitRevision, item.UnitEvidence = "", "", ""
		return storyHold(s, actor, item, "workflow", err.Error(), s.Config.Flow.Stations[item.Station].Role, "correct and recheck intake")
	}
	st := s.Config.Flow.Stations[item.Station]
	if err := kernel.CheckFields(st.Checks, item.Fields); err != nil {
		return storyHold(s, actor, item, "fields", err.Error(), st.Role, "correct the input and resume")
	}
	newScope := storyScope(s, item)
	if item.WorkflowScope != newScope {
		item.Proposal, item.UnitRevision, item.UnitEvidence = "", "", ""
		// Previous execution evidence cannot certify changed governing policy.
		for i, completed := range item.Completed {
			if s.Config.Flow.Stations[completed].Action == "unit" {
				item.Completed = item.Completed[:i]
				item.Station = completed
				break
			}
		}
	}
	item.WorkflowScope, item.Hold = newScope, nil
	clearStoryApproval(item)
	if wasUnit {
		if err := rewindStoryToCode(s, item); err != nil {
			return Result{}, err
		}
	}
	s.record(actor, "resume", item.ID, item.Station, digest(struct {
		Fields   map[string]string
		Evidence string
	}{item.Fields, c.Evidence}))
	if st.Action == "intake" {
		return passStoryStation(s, actor, item, digest(item.Fields))
	}
	return Result{ID: item.ID, Item: item, Message: "rechecked; ready at " + item.Station}, nil
}

func advanceStory(s *State, actor string, item *Item, c Command) (Result, error) {
	if item.Hold != nil {
		return Result{}, fmt.Errorf("item %q is held at %s: %s", item.ID, item.Hold.Station, item.Hold.Evidence)
	}
	if c.Station != item.Station {
		return Result{}, fmt.Errorf("advance expected station %q, got %q", item.Station, c.Station)
	}
	st := s.Config.Flow.Stations[item.Station]
	if st.Action == "done" || st.Action == "hold" {
		return Result{}, fmt.Errorf("station %q cannot advance", item.Station)
	}
	if err := storyReady(s, item); err != nil {
		return storyHold(s, actor, item, "commission", err.Error(), "admin", "correct the verified configuration and resume")
	}
	if item.WorkflowScope != storyScope(s, item) {
		return storyHold(s, actor, item, "workflow", "governing configuration changed; prior checks must be revalidated", st.Role, "resume to recheck the current and preceding gates")
	}
	if err := completedStory(s, item, false); err != nil {
		return storyHold(s, actor, item, "workflow", err.Error(), st.Role, "resume and revalidate the workflow")
	}
	if st.Action != "code" && len(c.Files) != 0 {
		return Result{}, fmt.Errorf("only the configured code station can replace files")
	}
	if st.Action != "approve" && c.Revision != "" {
		return Result{}, fmt.Errorf("only approval accepts an asserted revision")
	}
	if st.Action == "approve" && (len(c.Fields) != 0 || len(c.Files) != 0) {
		return Result{}, fmt.Errorf("approval cannot modify the proposed subject")
	}
	item.Fields = mergeStoryFields(item.Fields, c.Fields)
	if err := completedStory(s, item, true); err != nil {
		return storyHold(s, actor, item, "fields", err.Error(), st.Role, "restore the input and recheck preceding gates")
	}
	if err := kernel.CheckFields(st.Checks, item.Fields); err != nil {
		return storyHold(s, actor, item, "fields", err.Error(), st.Role, "correct the input and resume")
	}
	evidence := c.Evidence
	switch st.Action {
	case "plan":
		evidence = digest(struct {
			Fields   map[string]string
			Evidence string
		}{item.Fields, c.Evidence})
	case "code":
		if len(c.Files) == 0 {
			return storyHold(s, actor, item, "revision", "code requires the complete nonempty change", st.Role, "supply corrected files at code")
		}
		for path := range c.Files {
			if !deliverySafePath(path) {
				return Result{}, fmt.Errorf("unsafe revision path %q", path)
			}
		}
		item.Files = copyStoryFields(c.Files)
		item.Revision, item.Performer = digest(item.Files), actor
		item.Proposal, item.UnitRevision, item.UnitEvidence = "", "", ""
		clearStoryApproval(item)
		evidence = item.Revision
	case "unit":
		if c.Fields["result"] != "pass" || strings.TrimSpace(c.Evidence) == "" {
			return storyHold(s, actor, item, "unit", "unit requires an explicit pass and exact test evidence: "+c.Evidence, st.Role, "correct the cause; resume and rerun the unit command")
		}
		if item.Revision == "" || item.Revision != digest(item.Files) {
			return storyHold(s, actor, item, "revision", "unit input does not match the recorded code revision", st.Role, "return to code and rebuild the revision")
		}
		item.UnitRevision, item.UnitEvidence = item.Revision, c.Evidence
	case "propose":
		if item.UnitRevision != item.Revision || item.UnitEvidence == "" || item.Revision != digest(item.Files) {
			return storyHold(s, actor, item, "unit", "proposal requires unit evidence for this exact revision", st.Role, "rerun code and unit checks")
		}
		data, err := storyProposal(s, item)
		if err != nil {
			return Result{}, err
		}
		path, err := storyProposalPath(s, item, true)
		if err != nil {
			return storyHold(s, actor, item, "publication", err.Error(), "admin", "repair the local forge and resume")
		}
		if err := publishOnce(path, data); err != nil {
			return storyHold(s, actor, item, "publication", err.Error(), st.Role, "restore exact immutable proposal bytes and resume")
		}
		item.Proposal = digest(data)
		evidence = item.Proposal
	case "approve":
		if actor == item.Performer {
			return Result{}, fmt.Errorf("the code performer cannot review its own revision")
		}
		if c.Revision == "" || c.Revision != item.Revision {
			return Result{}, fmt.Errorf("approval must identify the exact proposed revision")
		}
		if !storyProposed(s, item) {
			return storyHold(s, actor, item, "proposal", "proposal or unit evidence does not match the exact revision and configuration", st.Role, "restore proposal proof before approval")
		}
		evidence = c.Revision
	}
	result, err := passStoryStation(s, actor, item, evidence)
	if err == nil && st.Action == "approve" {
		item.ApprovedBy = actor
		item.ApprovalScope = storyApprovalScope(s, item)
		s.record(actor, "approve", item.ID, c.Station, item.ApprovalScope)
	}
	return result, err
}

type storyProposalRecord struct {
	Item, Repo, Revision, Performer, WorkflowScope, UnitEvidence string
	Files                                                        map[string]string
}

func storyProposal(s *State, item *Item) ([]byte, error) {
	return json.Marshal(storyProposalRecord{item.ID, item.Repo, item.Revision, item.Performer, storyScope(s, item), item.UnitEvidence, item.Files})
}

func storyProposalPath(s *State, item *Item, create bool) (string, error) {
	root := s.Config.Repositories[item.Repo]
	if err := realForge(root); err != nil {
		return "", err
	}
	if !storyID.MatchString(item.ID) || !storyID.MatchString(item.Revision) {
		return "", fmt.Errorf("invalid proposal identity")
	}
	for _, component := range []string{"proposals", item.ID} {
		root = filepath.Join(root, component)
		if create {
			if err := os.Mkdir(root, 0700); err != nil && !os.IsExist(err) {
				return "", err
			}
		}
		info, err := os.Lstat(root)
		if err != nil {
			return "", err
		}
		if !info.IsDir() {
			return "", fmt.Errorf("proposal directory %q is not a real directory", root)
		}
	}
	// Governing changes and new unit evidence produce distinct immutable proofs.
	return filepath.Join(root, item.Revision+"-"+digest(struct{ Scope, Evidence, Performer string }{storyScope(s, item), item.UnitEvidence, item.Performer})+".json"), nil
}

func storyProposed(s *State, item *Item) bool {
	if item.Hold != nil || item.Cancelled || item.Revision == "" || item.UnitRevision != item.Revision ||
		item.UnitEvidence == "" || item.Revision != digest(item.Files) || item.WorkflowScope != storyScope(s, item) {
		return false
	}
	data, err := storyProposal(s, item)
	if err != nil || item.Proposal != digest(data) {
		return false
	}
	path, err := storyProposalPath(s, item, false)
	if err != nil {
		return false
	}
	actual, err := os.ReadFile(path)
	return err == nil && bytes.Equal(data, actual)
}

func storyApprovalScope(s *State, item *Item) string {
	// Repeating a withdrawn approval is a new input to shared delivery,
	// even when identical source bytes and unit output are resubmitted.
	var gate uint64
	for i := len(s.Events) - 1; i >= 0; i-- {
		if e := s.Events[i]; e.Subject == item.ID && e.Operation == "advance" {
			gate = e.Sequence
			break
		}
	}
	return digest(struct {
		Workflow, Revision, Proposal, Performer, Reviewer, UnitEvidence string
		Completed                                                       []string
		Fields                                                          map[string]string
		Gate                                                            uint64
	}{storyScope(s, item), item.Revision, item.Proposal, item.Performer, item.ApprovedBy, item.UnitEvidence, item.Completed, item.Fields, gate})
}

func approved(s *State, item *Item) bool {
	if item == nil || !storyProposed(s, item) || item.ApprovedBy == "" || item.ApprovedBy == item.Performer {
		return false
	}
	if s.Config.Flow.Stations[item.Station].Action != "done" || completedStory(s, item, false) != nil {
		return false
	}
	for _, station := range item.Completed {
		st := s.Config.Flow.Stations[station]
		if st.Action == "approve" {
			if kernel.Require(s.Authority, item.ApprovedBy, st.Role) != nil {
				return false
			}
			return item.ApprovalScope == storyApprovalScope(s, item)
		}
	}
	return false
}

// rewindStoryToCode is used only after delivery has proved the culprit. Lease
// invalidation belongs to the enclosing transaction, never to this substrate.
func rewindStoryToCode(s *State, item *Item) error {
	if item == nil || item.Cancelled {
		return fmt.Errorf("cannot rework a missing or cancelled story")
	}
	for i, station := range item.Completed {
		if s.Config.Flow.Stations[station].Action == "code" {
			item.Completed = append([]string(nil), item.Completed[:i]...)
			item.Station, item.Hold = station, nil
			item.Proposal, item.UnitRevision, item.UnitEvidence = "", "", ""
			clearStoryApproval(item)
			return nil
		}
	}
	// A repeated isolation is harmless when the story is already at code.
	if s.Config.Flow.Stations[item.Station].Action == "code" {
		item.Proposal, item.UnitRevision, item.UnitEvidence = "", "", ""
		clearStoryApproval(item)
		return nil
	}
	return fmt.Errorf("story %q has no completed code gate to rework", item.ID)
}
