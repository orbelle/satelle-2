package factory

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/kernel"
)

func newStoryTest(t *testing.T) (*Factory, *State) {
	t.Helper()
	cfg := DefaultConfig("story-unit", testutil.TempDir(t))
	s := &State{Schema: Schema, Config: cfg, Authority: DefaultAuthority(), Items: map[string]*Item{}}
	return &Factory{}, s
}

func storyTestDo(t *testing.T, f *Factory, s *State, actor string, c Command) *Item {
	t.Helper()
	r, err := f.story(s, actor, c)
	if err != nil {
		t.Fatal(err)
	}
	return r.Item
}

func storyTestApproved(t *testing.T) (*Factory, *State, *Item) {
	t.Helper()
	f, s := newStoryTest(t)
	storyTestDo(t, f, s, "worker", Command{Op: "submit", ID: "story", Fields: map[string]string{"intent": "a real subject"}})
	storyTestDo(t, f, s, "worker", Command{Op: "advance", ID: "story", Station: "plan"})
	storyTestDo(t, f, s, "worker", Command{Op: "advance", ID: "story", Station: "code", Files: map[string]string{"main.go": "package main\nfunc main() {}\n"}})
	storyTestDo(t, f, s, "worker", Command{Op: "advance", ID: "story", Station: "unit", Fields: map[string]string{"result": "pass"}, Evidence: "$ go test ./...\nok fixture"})
	item := storyTestDo(t, f, s, "worker", Command{Op: "advance", ID: "story", Station: "propose"})
	item = storyTestDo(t, f, s, "reviewer", Command{Op: "advance", ID: "story", Station: "approve", Revision: item.Revision})
	if !approved(s, item) {
		t.Fatal("valid process proof was not approved")
	}
	return f, s, item
}

func TestStoryValidationCannotSkipOrReorderGates(t *testing.T) {
	_, s := newStoryTest(t)
	if err := validateStory(s.Config); err != nil {
		t.Fatal(err)
	}
	plan := s.Config.Flow.Stations["plan"]
	plan.Next = "propose"
	s.Config.Flow.Stations["plan"] = plan
	if err := validateStory(s.Config); err == nil {
		t.Fatal("shortcut around code and unit was accepted")
	}
}

func TestStoryConfigAllowsUncommissionedButRejectsInventedBinding(t *testing.T) {
	_, s := newStoryTest(t)
	s.Config.Own = ""
	if err := validateStory(s.Config); err != nil {
		t.Fatalf("commissioning declaration cannot be corrected: %v", err)
	}
	if err := storyReady(s, &Item{}); err == nil || !strings.Contains(err.Error(), "admin") {
		t.Fatalf("assignment did not identify missing authority: %v", err)
	}
	s.Config.Own = "guessed"
	if err := validateStory(s.Config); err == nil {
		t.Fatal("nonexistent own binding accepted")
	}
}

func TestStoryAuthorityDoesNotComeFromFields(t *testing.T) {
	f, s := newStoryTest(t)
	if _, err := f.story(s, "reviewer", Command{Op: "submit", ID: "forged", Fields: map[string]string{"intent": "x", "role": "worker", "actor": "worker"}}); err == nil {
		t.Fatal("command fields assigned a role")
	}
	if len(s.Items) != 0 {
		t.Fatal("unauthorised submission changed state")
	}
}

func TestStoryExplicitUnitCommandCannotInheritForgedPass(t *testing.T) {
	f, s := newStoryTest(t)
	storyTestDo(t, f, s, "worker", Command{Op: "submit", ID: "forged", Fields: map[string]string{"intent": "x", "result": "pass", "ApprovedBy": "reviewer"}})
	storyTestDo(t, f, s, "worker", Command{Op: "advance", ID: "forged", Station: "plan"})
	storyTestDo(t, f, s, "worker", Command{Op: "advance", ID: "forged", Station: "code", Files: map[string]string{"x": "revision"}})
	if _, err := f.story(s, "worker", Command{Op: "advance", ID: "forged", Station: "unit", Evidence: "claimed success"}); err == nil {
		t.Fatal("unit inherited pass from untrusted input")
	}
	if item := s.Items["forged"]; item.Hold == nil || item.UnitRevision != "" || item.ApprovedBy != "" {
		t.Fatalf("forged fields produced process proof: %#v", item)
	}
}

func TestStoryPreviouslyCheckedFieldsRemainObligations(t *testing.T) {
	f, s := newStoryTest(t)
	storyTestDo(t, f, s, "worker", Command{Op: "submit", ID: "story", Fields: map[string]string{"intent": "valid"}})
	if _, err := f.story(s, "worker", Command{Op: "advance", ID: "story", Station: "plan", Fields: map[string]string{"intent": ""}}); err == nil {
		t.Fatal("a checked intake field was invalidated downstream")
	}
	if s.Items["story"].Station != "plan" || s.Items["story"].Hold == nil {
		t.Fatal("invalid field crossed the producing station")
	}
}

func TestStoryApprovalInvalidatesExactSubjectAndRelevantPolicy(t *testing.T) {
	for _, mutate := range []struct {
		name string
		fn   func(*State, *Item)
	}{
		{"files", func(_ *State, i *Item) { i.Files["main.go"] += "// changed" }},
		{"unit-evidence", func(_ *State, i *Item) { i.UnitEvidence += " altered" }},
		{"unit-revision", func(_ *State, i *Item) { i.UnitRevision = "other" }},
		{"proposal", func(_ *State, i *Item) { i.Proposal = "other" }},
		{"self-review", func(_ *State, i *Item) { i.ApprovedBy = i.Performer }},
		{"broken-gates", func(_ *State, i *Item) { i.Completed = i.Completed[1:] }},
		{"hold", func(_ *State, i *Item) { i.Hold = &Hold{Obligation: "fault"} }},
		{"cancel", func(_ *State, i *Item) { i.Cancelled = true }},
		{"governing-check", func(s *State, _ *Item) {
			st := s.Config.Flow.Stations["intake"]
			st.Checks = append(st.Checks, kernel.Check{Field: "extra", Op: "present"})
			s.Config.Flow.Stations["intake"] = st
		}},
		{"review-authority", func(s *State, _ *Item) { delete(s.Authority, "reviewer") }},
	} {
		t.Run(mutate.name, func(t *testing.T) {
			_, s, item := storyTestApproved(t)
			mutate.fn(s, item)
			if approved(s, item) {
				t.Fatal("stale or forged approval remained current")
			}
		})
	}
	_, s, item := storyTestApproved(t)
	s.Config.Policies = map[string]Policy{"unrelated": {Mode: "delegated", Version: "new"}}
	s.Config.Repositories["unrelated"] = testutil.TempDir(t)
	if !approved(s, item) {
		t.Fatal("unrelated decision policy or repository invalidated story approval")
	}
}

func TestStoryProposalMustStillContainExactPublishedBytes(t *testing.T) {
	_, s, item := storyTestApproved(t)
	path, err := storyProposalPath(s, item, false)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("different bytes"), 0600); err != nil {
		t.Fatal(err)
	}
	if approved(s, item) {
		t.Fatal("approval survived replaced forge evidence")
	}
}

func TestStoryStaleDoneRevisionCanRevalidateWithoutBypass(t *testing.T) {
	f, s, item := storyTestApproved(t)
	st := s.Config.Flow.Stations["intake"]
	st.Checks = append(st.Checks, kernel.Check{Field: "ready", Op: "present"})
	s.Config.Flow.Stations["intake"] = st
	if approved(s, item) {
		t.Fatal("approval survived changed governing checks")
	}
	item = storyTestDo(t, f, s, "worker", Command{Op: "resume", ID: item.ID, Fields: map[string]string{"ready": "yes"}})
	if item.Station != "unit" || item.ApprovedBy != "" || item.Proposal != "" || item.UnitRevision != "" {
		t.Fatalf("revalidation inherited stale execution/approval proof: %#v", item)
	}
}

func TestStoryReviewerMustBeDifferentEvenWithBothRoles(t *testing.T) {
	f, s, item := storyTestApproved(t)
	if err := rewindStoryToCode(s, item); err != nil {
		t.Fatal(err)
	}
	s.Authority["worker"] = kernel.Principal{Roles: []string{"worker", "reviewer"}}
	storyTestDo(t, f, s, "worker", Command{Op: "advance", ID: item.ID, Station: "code", Files: map[string]string{"x": "new change"}})
	storyTestDo(t, f, s, "worker", Command{Op: "advance", ID: item.ID, Station: "unit", Fields: map[string]string{"result": "pass"}, Evidence: "new exact result"})
	item = storyTestDo(t, f, s, "worker", Command{Op: "advance", ID: item.ID, Station: "propose"})
	if _, err := f.story(s, "worker", Command{Op: "advance", ID: item.ID, Station: "approve", Revision: item.Revision}); err == nil {
		t.Fatal("performer certified itself using a second role")
	}
	if _, err := f.story(s, "scheduler", Command{Op: "advance", ID: item.ID, Station: "approve", Revision: item.Revision}); err == nil {
		t.Fatal("scheduler waived review")
	}
}

func TestStoryRewindPreservesLeaseForParentOnly(t *testing.T) {
	_, s, item := storyTestApproved(t)
	item.Lease = &Lease{Owner: "worker", Epoch: 7, Until: 123}
	lease := item.Lease
	if err := rewindStoryToCode(s, item); err != nil {
		t.Fatal(err)
	}
	if item.Station != "code" || len(item.Completed) != 2 || item.Proposal != "" || item.UnitEvidence != "" || item.ApprovedBy != "" || item.Lease != lease {
		t.Fatalf("rework did not preserve the parent-owned lease boundary: %#v", item)
	}
	if err := rewindStoryToCode(s, item); err != nil {
		t.Fatalf("repeated proven isolation was not idempotent: %v", err)
	}
}

func TestStoryRenamedStationsUseDeclaredActions(t *testing.T) {
	f, s := newStoryTest(t)
	renames := map[string]string{}
	for name := range s.Config.Flow.Stations {
		renames[name] = "local-" + name
	}
	newStations := map[string]kernel.Station{}
	for name, st := range s.Config.Flow.Stations {
		if st.Next != "" {
			st.Next = renames[st.Next]
		}
		if st.Failure != "" {
			st.Failure = renames[st.Failure]
		}
		newStations[renames[name]] = st
	}
	s.Config.Flow.Stations = newStations
	s.Config.Flow.Start = renames[s.Config.Flow.Start]
	for i, required := range s.Config.Flow.Required {
		s.Config.Flow.Required[i] = renames[required]
	}
	if err := validateStory(s.Config); err != nil {
		t.Fatal(err)
	}
	item := storyTestDo(t, f, s, "worker", Command{Op: "submit", ID: "renamed", Fields: map[string]string{"intent": "local labels"}})
	if item.Station != "local-plan" {
		t.Fatal("handler hard-coded a station label")
	}
}

func TestStoryForgeRejectsSymlinkAndUnsafeRevisionPath(t *testing.T) {
	dir := testutil.TempDir(t)
	link := filepath.Join(testutil.TempDir(t), "link")
	if err := os.Symlink(dir, link); err != nil {
		t.Fatal(err)
	}
	if err := realForge(link); err == nil {
		t.Fatal("forge symlink accepted")
	}
	f, s := newStoryTest(t)
	storyTestDo(t, f, s, "worker", Command{Op: "submit", ID: "safe", Fields: map[string]string{"intent": "safe"}})
	storyTestDo(t, f, s, "worker", Command{Op: "advance", ID: "safe", Station: "plan"})
	if _, err := f.story(s, "worker", Command{Op: "advance", ID: "safe", Station: "code", Files: map[string]string{"../escape": "bad"}}); err == nil {
		t.Fatal("revision escaped its repository")
	}
}

func TestStoryTerminalChecksCannotBeBypassed(t *testing.T) {
	f, s := newStoryTest(t)
	done := s.Config.Flow.Stations["done"]
	done.Checks = []kernel.Check{{Field: "completion-proof", Op: "present"}}
	s.Config.Flow.Stations["done"] = done
	storyTestDo(t, f, s, "worker", Command{Op: "submit", ID: "story", Fields: map[string]string{"intent": "terminal obligations"}})
	storyTestDo(t, f, s, "worker", Command{Op: "advance", ID: "story", Station: "plan"})
	storyTestDo(t, f, s, "worker", Command{Op: "advance", ID: "story", Station: "code", Files: map[string]string{"x": "change"}})
	storyTestDo(t, f, s, "worker", Command{Op: "advance", ID: "story", Station: "unit", Fields: map[string]string{"result": "pass"}, Evidence: "exact result"})
	item := storyTestDo(t, f, s, "worker", Command{Op: "advance", ID: "story", Station: "propose"})
	if _, err := f.story(s, "reviewer", Command{Op: "advance", ID: item.ID, Station: "approve", Revision: item.Revision}); err == nil {
		t.Fatal("terminal station declaration was bypassed")
	}
	if item.Station != "approve" || item.Hold == nil || approved(s, item) {
		t.Fatal("missing terminal obligation produced approval")
	}
}

func TestStoryChangedGateAuthorityRequiresNewPerformance(t *testing.T) {
	f, s, item := storyTestApproved(t)
	code := s.Config.Flow.Stations["code"]
	code.Role = "operator"
	s.Config.Flow.Stations["code"] = code
	if _, err := f.story(s, "worker", Command{Op: "resume", ID: item.ID}); err == nil {
		t.Fatal("field revalidation silently recertified the old worker under new authority")
	}
	if item.Station != "code" || item.Hold == nil || item.Hold.Obligation != "authority" || len(item.Completed) != 2 || approved(s, item) {
		t.Fatalf("changed authority did not return to its source gate: %#v", item)
	}
	item = storyTestDo(t, f, s, "operator", Command{Op: "resume", ID: item.ID})
	storyTestDo(t, f, s, "operator", Command{Op: "advance", ID: item.ID, Station: "code", Files: map[string]string{"x": "authorised new performance"}})
	if item.Performer != "operator" || item.UnitRevision != "" || item.ApprovedBy != "" {
		t.Fatal("new authority inherited stale proof")
	}
}
