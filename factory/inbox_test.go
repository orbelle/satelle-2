package factory

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/kernel"
)

func inboxLedger(t *testing.T) *Factory {
	t.Helper()
	f := ownedLedger(t)
	p := process(storyFlow("delivery", "sto"))
	p.Shapes = map[string]kernel.Shape{StoryKind: bddShape}
	if _, err := f.ApplyPolicy("bob", "", source(p, revA, nil)); err != nil {
		t.Fatal(err)
	}
	return f
}

func inboxStory(t *testing.T, criteria ...string) StoryFile {
	t.Helper()
	var list []string
	for i, c := range criteria {
		list = append(list, fmt.Sprintf("%d. %s", i+1, c))
	}
	st, err := ParseStory([]byte("+++\ntitle = \"Inbox story\"\ncategory = \"feature\"\n+++\n## Description\nAs an operator, I want a story, so that it is tested.\n\n## Acceptance criteria\n" + strings.Join(list, "\n") + "\n"))
	if err != nil {
		t.Fatal(err)
	}
	return st
}

func subjectEvents(s *State, op, subject string) []Event {
	var out []Event
	for _, e := range s.Events {
		if e.Operation == op && e.Subject == subject {
			out = append(out, e)
		}
	}
	return out
}

func grantPrincipal(t *testing.T, f *Factory, name string, p kernel.Principal) {
	t.Helper()
	if err := f.update(func(s *State) error {
		s.Authority[name] = p
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestInboxAC1StoryConfirmPlacesInTheSameTransactionWithCriteria(t *testing.T) {
	f := inboxLedger(t)
	r, err := raiseConfirmed(f, "bob", inboxStory(t, "Given a, when b, then c."))
	if err != nil {
		t.Fatal(err)
	}
	s := mustState(t, f)
	it := s.Items[r.ID]
	if it.Station != "backlog" || it.InInbox() || len(it.Criteria) != 1 || it.Criteria[0].ID != "AC1" {
		t.Fatalf("not placed with criteria: %+v", it)
	}
	n := len(s.Events)
	if s.Events[n-2].Operation != OpStoryConfirm || s.Events[n-1].Operation != "item.place" {
		t.Fatalf("story.confirm and item.place are not one transaction: %s, %s", s.Events[n-2].Operation, s.Events[n-1].Operation)
	}
	var placed struct {
		Criteria []map[string]string `json:"criteria"`
	}
	if err := json.Unmarshal([]byte(s.Events[n-1].Evidence), &placed); err != nil || len(placed.Criteria) != 1 ||
		placed.Criteria[0]["id"] != "AC1" || placed.Criteria[0]["sha256"] != digest(it.Criteria[0].Text) {
		t.Fatalf("item.place criteria: %s %v", s.Events[n-1].Evidence, err)
	}
}

func TestInboxAC2ParkedAtSubmissionWaitsUnplacedAndUnparkPlaces(t *testing.T) {
	f := inboxLedger(t)
	st := inboxStory(t, "Given a, when b, then c.")
	st.Park = true
	r, err := raiseConfirmed(f, "bob", st)
	if err != nil {
		t.Fatal(err)
	}
	s := mustState(t, f)
	it := s.Items[r.ID]
	if !it.ParkedInInbox() || it.Station != "" || it.Workflow != "" || it.Criteria != nil || len(subjectEvents(s, "item.place", r.ID)) != 0 {
		t.Fatalf("parked story placed: %+v", it)
	}
	if len(subjectEvents(s, "story.new", r.ID)) != 1 || len(subjectEvents(s, OpPark, r.ID)) != 1 {
		t.Fatal("submission and park not recorded")
	}
	if _, err := f.ApplyPolicy("bob", "", source(process(storyFlow("delivery", "sto")), revB, nil)); err != nil {
		t.Fatal(err)
	}
	if mustState(t, f).Items[r.ID].Station != "" {
		t.Fatal("a policy apply placed a parked inbox story")
	}
	res, err := f.UnparkItem("bob", r.ID, "ready")
	if err != nil {
		t.Fatal(err)
	}
	s = mustState(t, f)
	if it := s.Items[r.ID]; res.Item == nil || it.Station != "backlog" || it.Hold != nil || len(subjectEvents(s, "item.place", r.ID)) != 1 {
		t.Fatalf("unpark did not place: %+v %+v", res, it)
	}
}

func TestInboxAC3ReviseRecordsTheRevisionAndPlaces(t *testing.T) {
	f := inboxLedger(t)
	first := inboxStory(t, "Given a, when b, then c.")
	first.Park = true
	r, err := raiseConfirmed(f, "bob", first)
	if err != nil {
		t.Fatal(err)
	}
	before := mustState(t, f).Items[r.ID]
	second := inboxStory(t, "Given a, when b, then d.")
	second.ID = r.ID
	res, err := f.ReviseStory("bob", second, "criterion was wrong")
	if err != nil {
		t.Fatal(err)
	}
	s := mustState(t, f)
	it := s.Items[r.ID]
	revs := subjectEvents(s, OpStoryRevise, r.ID)
	if len(revs) != 1 || res.Item.InboxRevision() != 2 || it.Station != "" {
		t.Fatalf("revise: %+v %d events", it, len(revs))
	}
	e := revs[0]
	var ev struct {
		Why, Previous, Sha256, Fields string
		Revision                      int
		Body                          string `json:"previous_body"`
	}
	if err := json.Unmarshal([]byte(e.Evidence), &ev); err != nil {
		t.Fatal(err)
	}
	if e.Actor != "bob" || ev.Why != "criterion was wrong" || ev.Revision != 2 || ev.Previous != before.SourceDigest ||
		ev.Sha256 != second.Digest() || ev.Fields != digest(it.Fields) || ev.Previous == ev.Sha256 {
		t.Fatalf("story.revise evidence: %+v by %s", ev, e.Actor)
	}
	body, err := f.Blob(ev.Body)
	if err != nil {
		t.Fatal(err)
	}
	old, err := ParseStory(body)
	if err != nil || !strings.Contains(old.Body, "then c.") || old.ID != r.ID {
		t.Fatalf("previous body blob: %q %v", body, err)
	}
	if !strings.Contains(it.Fields["acceptance-criteria"], "then d.") {
		t.Fatalf("fields not revised: %+v", it.Fields)
	}
	f2 := ownedLedger(t)
	waiting, err := raiseConfirmed(f2, "bob", inboxStory(t, "Given a, when b, then c."))
	if err != nil {
		t.Fatal(err)
	}
	next := inboxStory(t, "Given a, when b, then f.")
	next.ID = waiting.ID
	if _, err := f2.ReviseStory("bob", next, "before any policy"); err != nil {
		t.Fatal(err)
	}
	p := process(storyFlow("delivery", "sto"))
	p.Shapes = map[string]kernel.Shape{StoryKind: bddShape}
	if _, err := f2.ApplyPolicy("bob", "", source(p, revA, nil)); err != nil {
		t.Fatal(err)
	}
	if it := mustState(t, f2).Items[waiting.ID]; it.Station != "backlog" || !strings.Contains(it.Criteria[0].Text, "then f.") {
		t.Fatalf("revised unplaced story not placed by the apply: %+v", it)
	}
	f3 := ownedLedger(t)
	stray := inboxStory(t, "Given a, when b, then c.")
	stray.Member = "gone"
	lost, err := raiseConfirmed(f3, "bob", stray)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f3.ApplyPolicy("bob", "", source(p, revA, nil)); err != nil {
		t.Fatal(err)
	}
	if mustState(t, f3).Items[lost.ID].Station != "" {
		t.Fatal("a story of an undeclared member was placed")
	}
	found := inboxStory(t, "Given a, when b, then g.")
	found.ID = lost.ID
	placed, err := f3.ReviseStory("bob", found, "member fixed")
	if err != nil || placed.Item.Station != "backlog" || placed.Item.Criteria[0].Text != "Given a, when b, then g." {
		t.Fatalf("an unparked revision was not placed: %+v %v", placed.Item, err)
	}
}

func TestInboxAC4RevisingAPlacedStoryIsRefusedAndRecordsNothing(t *testing.T) {
	f := inboxLedger(t)
	r, err := raiseConfirmed(f, "bob", inboxStory(t, "Given a, when b, then c."))
	if err != nil {
		t.Fatal(err)
	}
	head := len(mustState(t, f).Events)
	st := inboxStory(t, "Given a, when b, then d.")
	st.ID = r.ID
	_, err = f.ReviseStory("bob", st, "too late")
	if !errors.Is(err, ErrFrozen) || !strings.Contains(err.Error(), "acceptance is frozen once placed; raise a new story and cancel this one with satelle story cancel ID --superseded-by NEW") {
		t.Fatalf("placed story revised: %v", err)
	}
	if len(mustState(t, f).Events) != head {
		t.Fatal("a refused revision recorded an event")
	}
}

func TestInboxAC5ReviseRefusesAgentsAndAnotherStorysContent(t *testing.T) {
	f := inboxLedger(t)
	grantPrincipal(t, f, "driver", kernel.Principal{Roles: []string{DriverRole, IntakeRole}})
	grantPrincipal(t, f, "reader", kernel.Principal{Roles: []string{"reviewer"}, Person: true})
	grantPrincipal(t, f, "ops", kernel.Principal{Roles: []string{"operator"}, Person: true})
	a, err := raiseConfirmed(f, "bob", func() StoryFile { p := inboxStory(t, "Given a, when b, then c."); p.Park = true; return p }())
	if err != nil {
		t.Fatal(err)
	}
	b, err := raiseConfirmed(f, "bob", func() StoryFile { p := inboxStory(t, "Given x, when y, then z."); p.Park = true; return p }())
	if err != nil {
		t.Fatal(err)
	}
	st := inboxStory(t, "Given a, when b, then d.")
	st.ID = a.ID
	for _, actor := range []string{"driver", "reader"} {
		if _, err := f.ReviseStory(actor, st, "why"); err == nil {
			t.Fatalf("%s revised a story", actor)
		}
	}
	if _, err := f.ReviseStory("ops", st, ""); err == nil {
		t.Fatal("revised without a reason")
	}
	same := inboxStory(t, "Given x, when y, then z.")
	same.ID = a.ID
	if _, err := f.ReviseStory("ops", same, "copy"); err == nil || !strings.Contains(err.Error(), b.ID) {
		t.Fatalf("a revision equal to another story was not refused naming it: %v", err)
	}
	if _, err := f.ReviseStory("ops", st, "operator may revise"); err != nil {
		t.Fatal(err)
	}
}

func TestInboxAC6StoryNewOfAnInboxStorysFileNamesRevise(t *testing.T) {
	f := inboxLedger(t)
	parked, err := raiseConfirmed(f, "bob", func() StoryFile { p := inboxStory(t, "Given a, when b, then c."); p.Park = true; return p }())
	if err != nil {
		t.Fatal(err)
	}
	again := inboxStory(t, "Given a, when b, then d.")
	again.ID = parked.ID
	if _, err := raiseConfirmed(f, "bob", again); err == nil || !strings.Contains(err.Error(), parked.ID) || !strings.Contains(err.Error(), "satelle story revise FILE") {
		t.Fatalf("inbox duplicate: %v", err)
	}
	placed, err := raiseConfirmed(f, "bob", inboxStory(t, "Given x, when y, then z."))
	if err != nil {
		t.Fatal(err)
	}
	again.ID = placed.ID
	if _, err := raiseConfirmed(f, "bob", again); err == nil || !strings.Contains(err.Error(), placed.ID) || strings.Contains(err.Error(), "story revise") {
		t.Fatalf("placed duplicate: %v", err)
	}
}

func TestInboxAC7CitationsResolveToThePlacedText(t *testing.T) {
	f := inboxLedger(t)
	r, err := raiseConfirmed(f, "bob", func() StoryFile {
		p := inboxStory(t, "Given a, when b, then rev1.", "Given c, when d, then rev1.")
		p.Park = true
		return p
	}())
	if err != nil {
		t.Fatal(err)
	}
	var final StoryFile
	for n := 2; n <= 4; n++ {
		final = inboxStory(t, fmt.Sprintf("Given a, when b, then rev%d.", n), fmt.Sprintf("Given c, when d, then rev%d.", n))
		final.ID = r.ID
		if _, err := f.ReviseStory("bob", final, fmt.Sprintf("revision %d", n)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := f.UnparkItem("bob", r.ID, "place it"); err != nil {
		t.Fatal(err)
	}
	late := inboxStory(t, "Given a, when b, then late.", "Given c, when d, then late.")
	late.ID = r.ID
	if _, err := f.ReviseStory("bob", late, "after placement"); !errors.Is(err, ErrFrozen) {
		t.Fatalf("revised after placement: %v", err)
	}
	s := mustState(t, f)
	places := subjectEvents(s, "item.place", r.ID)
	if len(places) != 1 {
		t.Fatalf("placed %d times", len(places))
	}
	var placed struct {
		Criteria []map[string]string `json:"criteria"`
	}
	if err := json.Unmarshal([]byte(places[0].Evidence), &placed); err != nil {
		t.Fatal(err)
	}
	it := s.Items[r.ID]
	want := Criteria(bddShape, final.Fields())
	if len(placed.Criteria) != 2 || len(it.Criteria) != 2 {
		t.Fatalf("criteria: %+v", placed.Criteria)
	}
	for i, c := range placed.Criteria {
		cited := it.Criteria[i]
		if c["id"] != cited.ID || c["sha256"] != digest(cited.Text) || cited.Text != want[i].Text || !strings.Contains(cited.Text, "rev4") {
			t.Fatalf("citation %s does not resolve to the placed text: %+v %q", c["id"], c, cited.Text)
		}
	}
	for _, e := range s.Events {
		if e.Subject == r.ID && e.Sequence > places[0].Sequence && strings.Contains(e.Evidence, "criteria") {
			t.Fatalf("a later event changed the criteria: %s", e.Operation)
		}
	}
}
