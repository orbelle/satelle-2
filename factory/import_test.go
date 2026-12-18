package factory

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/kernel"
)

var importShape = kernel.Shape{Criteria: "Acceptance criteria",
	Sections: []kernel.Section{{Heading: "Description"}, {Heading: "Acceptance criteria"}}}

func importProcess() kernel.Process {
	p := process(storyFlow("delivery", "sto"))
	p.Shapes = map[string]kernel.Shape{StoryKind: importShape}
	return p
}

func importLedger(t *testing.T) *Factory {
	t.Helper()
	f := ownedLedger(t)
	for name, p := range map[string]kernel.Principal{
		"dev":   {Roles: []string{"developer", IntakeRole}},
		"alice": {Person: true, Roles: []string{"operator", IntakeRole}},
	} {
		if err := f.AddPrincipal("bob", name, p); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := f.ApplyPolicy("bob", "", source(importProcess(), revA, nil)); err != nil {
		t.Fatal(err)
	}
	return f
}

func v1Import(t *testing.T, f *Factory, v1id, status string) Import {
	t.Helper()
	history, err := f.PutBlob([]byte(`{"format":1,"v1_id":"` + v1id + `"}`))
	if err != nil {
		t.Fatal(err)
	}
	note, err := f.PutBlob([]byte("a 1.x note on " + v1id))
	if err != nil {
		t.Fatal(err)
	}
	return Import{V1ID: v1id, Title: "Imported " + v1id, Body: "## Description\nAs an owner, I want " + v1id + ".",
		Criteria: []string{"Given a, then b.", "Given c, then d."}, Member: "self", Status: status, History: history,
		Attachments: []ImportAttachment{{Name: "note.md", SHA256: note, MediaType: "text/markdown"}}}
}

func TestStoryImportRecordsOneOwnerCommandAC2(t *testing.T) {
	f := importLedger(t)
	in := v1Import(t, f, "PRJ-1", "done")
	for _, actor := range []string{"dev", "alice"} {
		before := mustState(t, f).Sequence
		if _, err := f.ImportStory(actor, in); err == nil {
			t.Fatalf("AC2: %s, not the owner, imported", actor)
		}
		if mustState(t, f).Sequence != before {
			t.Fatalf("AC2: a refused import by %s recorded", actor)
		}
	}
	before := mustState(t, f).Sequence
	r, err := f.ImportStory("bob", in)
	if err != nil {
		t.Fatal(err)
	}
	s := mustState(t, f)
	it := s.Items[r.ID]
	switch {
	case it.Kind != StoryKind || it.Member != "self" || it.Fields["origin"] != OriginV1 || it.Fields["title"] != "Imported PRJ-1":
		t.Fatalf("AC2: item %+v", it)
	case !strings.Contains(it.Fields["body"], "As an owner, I want PRJ-1.") || !strings.Contains(it.Fields["acceptance-criteria"], "Given c, then d."):
		t.Fatalf("AC2: body and criteria: %q", it.Fields)
	case len(it.Criteria) != 2 || it.Criteria[1].ID != "AC2" || it.Criteria[1].Text != "Given c, then d.":
		t.Fatalf("AC2: criteria %+v", it.Criteria)
	}
	events := s.Events[before:]
	if len(events) != 1 || events[0].Operation != OpStoryImport || events[0].Subject != r.ID || events[0].Actor != "bob" {
		t.Fatalf("AC2: one story.import, got %+v", events)
	}
	for _, want := range []string{`"origin":"v1"`, `"v1_id":"PRJ-1"`, `"state":"done"`, `"history":"` + in.History, `"sha256":"` + in.Attachments[0].SHA256} {
		if !strings.Contains(events[0].Evidence, want) {
			t.Errorf("AC2/AC6: the event's evidence lacks %s: %s", want, events[0].Evidence)
		}
	}
	if got := s.Stories(); len(got) != 1 || got[0].ID != r.ID {
		t.Fatalf("an imported story is not listed: %v", got)
	}
}

func TestStoryImportKeepsOnlyALedgerShapedFreeIDAC3(t *testing.T) {
	f := importLedger(t)
	kept, err := f.ImportStory("bob", v1Import(t, f, "sto_1a2b3c4d", "done"))
	if err != nil || kept.ID != "sto_1a2b3c4d" {
		t.Fatalf("AC3: a free id of this ledger's shape was not kept: %v %v", kept.ID, err)
	}
	raised, err := f.NewStory("bob", StoryFile{Title: "native", Body: "## Description\nx"})
	if err != nil {
		t.Fatal(err)
	}
	taken, err := f.ImportStory("bob", v1Import(t, f, raised.ID, "cancelled"))
	if err != nil || taken.ID == raised.ID {
		t.Fatalf("AC3: an id the ledger holds was reused: %v %v", taken.ID, err)
	}
	foreign, err := f.ImportStory("bob", v1Import(t, f, "PRJ-42", "in_progress"))
	if err != nil || foreign.ID == "PRJ-42" || !strings.HasPrefix(foreign.ID, "sto_") {
		t.Fatalf("AC3: another shape was not minted anew: %v %v", foreign.ID, err)
	}
	other, err := f.ImportStory("bob", v1Import(t, f, "bug_1a2b3c4d", "done"))
	if err != nil || !strings.HasPrefix(other.ID, "sto_") {
		t.Fatalf("AC3: another kind's prefix was kept: %v %v", other.ID, err)
	}
	s := mustState(t, f)
	for v1, id := range map[string]string{"sto_1a2b3c4d": kept.ID, raised.ID: taken.ID, "PRJ-42": foreign.ID, "bug_1a2b3c4d": other.ID} {
		if got := s.Items[id].Fields[FieldV1ID]; got != v1 {
			t.Errorf("AC3: %s keeps v1-id %q, want %q", id, got, v1)
		}
		if s.ImportedAs(v1) != id {
			t.Errorf("AC3: %s is not found by its v1-id", v1)
		}
	}
	reopened, err := Open(f.Dir)
	if err != nil {
		t.Fatalf("AC3: the store does not reopen (validateState): %v", err)
	}
	if _, err := reopened.Snapshot(); err != nil {
		t.Fatalf("AC3: %v", err)
	}
}

func TestStoryImportMapsFinishedAndParksOpenAtStartAC4(t *testing.T) {
	f := importLedger(t)
	done, _ := f.ImportStory("bob", v1Import(t, f, "PRJ-1", "done"))
	cancelled, _ := f.ImportStory("bob", v1Import(t, f, "PRJ-2", "Cancelled"))
	before := mustState(t, f).Sequence
	open, err := f.ImportStory("bob", v1Import(t, f, "PRJ-3", "in_progress"))
	if err != nil {
		t.Fatal(err)
	}
	s := mustState(t, f)
	if it := s.Items[done.ID]; !it.Done || it.Cancelled || it.Station != "" {
		t.Fatalf("AC4: done: %+v", it)
	}
	if it := s.Items[cancelled.ID]; !it.Cancelled || it.Done || it.Station != "" {
		t.Fatalf("AC4: cancelled: %+v", it)
	}
	it := s.Items[open.ID]
	if it.Workflow != "delivery" || it.Station != "backlog" || it.Hold == nil || it.Hold.Station != "backlog" ||
		it.Hold.Obligation != Parked || it.Hold.Recovery != "satelle unpark "+open.ID || it.Lease != nil {
		t.Fatalf("AC4: open is not placed and parked at its start: %+v hold %+v", it, it.Hold)
	}
	var ops []string
	for _, e := range s.Events[before:] {
		ops = append(ops, e.Operation+"@"+e.Station)
	}
	if !slices.Equal(ops, []string{OpStoryImport + "@", "item.place@backlog", OpPark + "@backlog"}) {
		t.Fatalf("AC4: one command places then parks before any station work: %v", ops)
	}

	if _, err := f.ApplyPolicy("bob", "", source(importProcess(), revB, nil)); err != nil {
		t.Fatal(err)
	}
	s = mustState(t, f)
	if it := s.Items[open.ID]; it.Station != "backlog" || it.Hold == nil || it.Hold.Obligation != Parked {
		t.Fatalf("AC4: a following policy.apply moved it: %+v", it)
	}
	if _, err := f.Claim("dev", Claim{Item: open.ID}); err == nil {
		t.Fatal("AC4: a parked import was claimed")
	}
	if _, err := f.UnparkItem("bob", open.ID, "still wanted"); err != nil {
		t.Fatal(err)
	}
	s = mustState(t, f)
	if it := s.Items[open.ID]; it.Hold != nil || it.Station != "backlog" || it.Workflow != "delivery" || it.Done || it.Cancelled {
		t.Fatalf("AC4: unpark did not leave it queued at its start: %+v", it)
	}
}

func TestStoryImportRefusesWithoutPolicyOrMemberAC8(t *testing.T) {
	f := ownedLedger(t)
	in := v1Import(t, f, "PRJ-1", "done")
	before := mustState(t, f).Sequence
	if _, err := f.ImportStory("bob", in); err == nil || !strings.Contains(err.Error(), "no policy is applied") {
		t.Fatalf("AC8: imported without a policy: %v", err)
	}
	if _, err := f.ApplyPolicy("bob", "", source(importProcess(), revA, nil)); err != nil {
		t.Fatal(err)
	}
	before = mustState(t, f).Sequence
	in.Member = "elsewhere"
	if _, err := f.ImportStory("bob", in); err == nil || !strings.Contains(err.Error(), `member "elsewhere" is not declared`) {
		t.Fatalf("AC8: imported for an undeclared member: %v", err)
	}
	if mustState(t, f).Sequence != before {
		t.Fatal("AC8: a refused import recorded")
	}
}

func TestStoryImportTwiceRecordsNothingAC7(t *testing.T) {
	f := importLedger(t)
	in := v1Import(t, f, "PRJ-1", "open")
	first, err := f.ImportStory("bob", in)
	if err != nil {
		t.Fatal(err)
	}
	before := mustState(t, f).Sequence
	_, err = f.ImportStory("bob", in)
	var dup ImportedError
	if !errors.As(err, &dup) || dup.ID != first.ID || dup.V1ID != "PRJ-1" {
		t.Fatalf("AC7: a second import: %v", err)
	}
	if mustState(t, f).Sequence != before {
		t.Fatal("AC7: a second import recorded")
	}
}

func TestStoryImportMarksUnverifiedAC5(t *testing.T) {
	f := importLedger(t)
	in := v1Import(t, f, "PRJ-9", "done")
	in.Unverified = true
	r, err := f.ImportStory("bob", in)
	if err != nil {
		t.Fatal(err)
	}
	s := mustState(t, f)
	e := s.Events[len(s.Events)-1]
	if e.Subject != r.ID || !strings.Contains(e.Evidence, `"unverified":true`) {
		t.Fatalf("AC5: not marked unverified: %+v", e)
	}
	in.V1ID, in.History = "PRJ-10", "not a digest"
	if _, err := f.ImportStory("bob", in); err == nil {
		t.Fatal("an import without a history blob was recorded")
	}
}

func TestImportedState(t *testing.T) {
	for status, want := range map[string]string{"done": StateDone, "DONE": StateDone, "cancelled": StateCancelled,
		"canceled": StateCancelled, "in_progress": StateOpen, "": StateOpen, "backlog": StateOpen} {
		if got := ImportedState(status); got != want {
			t.Errorf("%q maps to %q, want %q", status, got, want)
		}
	}
}

func TestStoryImportKeepsCriteriaWithoutAStoryShapeAC2(t *testing.T) {
	f := ownedLedger(t)
	if _, err := f.ApplyPolicy("bob", "", source(process(storyFlow("delivery", "sto")), revA, nil)); err != nil {
		t.Fatal(err)
	}
	for _, status := range []string{"done", "open"} {
		before := mustState(t, f).Sequence
		r, err := f.ImportStory("bob", v1Import(t, f, "PRJ-"+status, status))
		if err != nil {
			t.Fatal(err)
		}
		s := mustState(t, f)
		it := s.Items[r.ID]
		switch {
		case !strings.Contains(it.Fields["body"], "## Acceptance criteria\n1. Given a, then b.\n2. Given c, then d."):
			t.Fatalf("AC2: %s: criteria dropped from the body: %q", status, it.Fields["body"])
		case len(it.Criteria) != 2 || it.Criteria[0].ID != "AC1" || it.Criteria[1].Text != "Given c, then d.":
			t.Fatalf("AC2: %s: criteria %+v", status, it.Criteria)
		}
		if status != "open" {
			continue
		}
		var placed string
		for _, e := range s.Events[before:] {
			if e.Operation == "item.place" {
				placed = e.Evidence
			}
		}
		if !strings.Contains(placed, `"id":"AC2"`) {
			t.Fatalf("AC2: the placement does not name the criteria: %s", placed)
		}
	}
}

func TestStoryImportIntoTheInboxWaitsUnconfirmedAC2AC3(t *testing.T) {
	f := importLedger(t)
	in := v1Import(t, f, "sto_v1open", "in_progress")
	in.Inbox, in.Summary = true, "1.x story sto_v1open, status in_progress: 4 events."
	out, err := f.ImportStories("bob", []Import{in})
	if err != nil {
		t.Fatal(err)
	}
	s := mustState(t, f)
	it := s.Items[out[0].ID]
	switch {
	case out[0].State != InboxUnconfirmed || out[0].Already:
		t.Fatalf("AC2: outcome %+v", out[0])
	case !it.InInbox() || !it.AwaitsConfirmation() || it.Station != "" || it.Hold != nil:
		t.Fatalf("AC2: the imported story is not unconfirmed in the inbox: %+v", it)
	case it.Fields[FieldV1ID] != "sto_v1open" || !strings.Contains(it.Fields[kernel.SectionField(ImportSummaryHeading)], "status in_progress: 4 events"):
		t.Fatalf("AC2: the story does not carry its 1.x id and history summary: %q", it.Fields)
	}
	e := s.Events[len(s.Events)-1]
	if e.Operation != OpStoryImport || !strings.Contains(e.Evidence, `"unconfirmed":true`) || !strings.Contains(e.Evidence, `"v1_status":"in_progress"`) {
		t.Fatalf("AC2: import event %+v", e)
	}
	again, err := f.ImportStories("bob", []Import{in})
	if err != nil || !again[0].Already || again[0].ID != it.ID {
		t.Fatalf("AC3: a second import %+v %v", again, err)
	}
	if _, err := f.ConfirmStory("bob", it.ID); err != nil {
		t.Fatal(err)
	}
	if it := mustState(t, f).Items[it.ID]; it.Station == "" || it.Unconfirmed != nil || len(it.Criteria) != 2 {
		t.Fatalf("a confirmed import is not placed with its criteria: %+v", it)
	}
}
