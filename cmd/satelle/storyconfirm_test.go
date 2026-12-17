package main

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/frame"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/tui"
)

func confirmingRepo(t *testing.T) *factory.Factory {
	t.Helper()
	f, _, _ := flowRepo(t, 10)
	for name, p := range map[string]kernel.Principal{
		"carol": {Roles: []string{factory.IntakeRole}, Person: true},
		"scout": {Roles: []string{factory.IntakeRole}},
		"orch":  {Roles: []string{factory.OrchestratorRole}},
		"op":    {Roles: []string{factory.IntakeRole, factory.OperatorRole}, Person: true},
	} {
		if err := f.AddPrincipal("bob", name, p); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("SATELLE_ITEM", "")
	return f
}

func raiseAs(t *testing.T, f *factory.Factory, actor, title, origin string) string {
	t.Helper()
	r, err := f.NewStory(actor, factory.StoryFile{Title: title, Origin: origin,
		Body: "## Description\n" + title + "\n\n## Acceptance criteria\n1. Given a, when b, then c."})
	if err != nil {
		t.Fatal(err)
	}
	return r.ID
}

func itemOf(t *testing.T, f *factory.Factory, id string) *factory.Item {
	t.Helper()
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	return s.Items[id]
}

func eventsNamed(t *testing.T, f *factory.Factory, op, id string) []factory.Event {
	t.Helper()
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	var out []factory.Event
	for _, e := range s.Events {
		if e.Operation == op && e.Subject == id {
			out = append(out, e)
		}
	}
	return out
}

func confirmCommand(t *testing.T, f *factory.Factory, actor string, args ...string) (string, error) {
	t.Helper()
	g := globals{dir: f.Dir, actor: actor}
	return stdout(t, func() error { return storyCommand(context.Background(), append([]string{"confirm"}, args...), g) })
}

func TestStoryConfirmAC1IntakeOnlyAndAgentImprovementStoriesWaitUnconfirmedAndAreNotClaimed(t *testing.T) {
	f := confirmingRepo(t)
	raised := map[string]string{
		"carol": raiseAs(t, f, "carol", "Intake person's story", ""),
		"scout": raiseAs(t, f, "scout", "Intake agent's story", ""),
		"orch":  raiseAs(t, f, "orch", "Orchestrator's improvement", factory.OriginImprovement),
	}
	for by, id := range raised {
		it := itemOf(t, f, id)
		if it.Station != "" || it.InboxState() != factory.InboxUnconfirmed || it.Unconfirmed == nil || it.Unconfirmed.RaisedBy != by {
			t.Errorf("AC1: %s raised by %s is not unconfirmed in the inbox: %+v", id, by, it)
		}
		news := eventsNamed(t, f, "story.new", id)
		if len(news) != 1 || !strings.Contains(news[0].Evidence, `"unconfirmed":true`) {
			t.Errorf("AC1: story.new of %s does not record it unconfirmed: %+v", id, news)
		}
		if _, err := f.Claim("bob", factory.Claim{Item: id, Interactive: true}); err == nil || !strings.Contains(err.Error(), "waits unconfirmed") {
			t.Errorf("AC1: %s was claimable: %v", id, err)
		}
	}
	if _, err := f.Claim("bob", factory.Claim{Interactive: true}); !errors.Is(err, factory.ErrIdle) {
		t.Fatalf("AC1: a claim of the next work took an unconfirmed story: %v", err)
	}
}

func TestStoryConfirmAC2OperatorAndOrchestratorStoriesAreConfirmedByRaisingThem(t *testing.T) {
	f := confirmingRepo(t)
	for _, by := range []string{"bob", "op", "orch"} {
		id := raiseAs(t, f, by, "Raised by "+by, "")
		it := itemOf(t, f, id)
		if it.Unconfirmed != nil || it.Station != "backlog" {
			t.Errorf("AC2: %s raised by %s is not queued: %+v", id, by, it)
		}
		if news := eventsNamed(t, f, "story.new", id); len(news) != 1 || strings.Contains(news[0].Evidence, "unconfirmed") {
			t.Errorf("AC2: story.new of %s: %+v", id, news)
		}
	}
	id := raiseAs(t, f, "op", "An operator's improvement", factory.OriginImprovement)
	if it := itemOf(t, f, id); it.Unconfirmed != nil || it.Station != "backlog" {
		t.Errorf("AC2: an improvement raised by a person with role operator is not queued: %+v", it)
	}
}

func TestStoryConfirmAC3ConfirmRecordsWhoAndQueuesForOperatorOrOrchestratorOnly(t *testing.T) {
	f := confirmingRepo(t)
	first := raiseAs(t, f, "carol", "First", "")
	second := raiseAs(t, f, "scout", "Second", "")
	for _, actor := range []string{"carol", "scout"} {
		if _, err := confirmCommand(t, f, actor, first); !errors.Is(err, errRefused) || !strings.Contains(err.Error(), "lacks role operator or orchestrator") {
			t.Errorf("AC3: intake principal %s confirmed: %v", actor, err)
		}
	}
	out, err := confirmCommand(t, f, "op", first)
	if err != nil || !strings.Contains(out, first+" confirmed by op: queued at backlog") {
		t.Fatalf("AC3: %q %v", out, err)
	}
	confirms := eventsNamed(t, f, factory.OpStoryConfirm, first)
	if len(confirms) != 1 || confirms[0].Actor != "op" || !strings.Contains(confirms[0].Evidence, `"confirmed_by":"op"`) ||
		!strings.Contains(confirms[0].Evidence, `"raised_by":"carol"`) {
		t.Fatalf("AC3: story.confirm %+v", confirms)
	}
	if it := itemOf(t, f, first); it.Unconfirmed != nil || it.Station != "backlog" {
		t.Fatalf("AC3: the confirmed story is not queued: %+v", it)
	}
	if _, err := confirmCommand(t, f, "op", first); !errors.Is(err, errRefused) || !strings.Contains(err.Error(), "already confirmed") {
		t.Fatalf("AC3: a second confirm: %v", err)
	}
	t.Setenv("SATELLE_ITEM", first)
	if _, err := confirmCommand(t, f, "op", second); !errors.Is(err, errRefused) || !strings.Contains(err.Error(), "runs outside a lease") {
		t.Fatalf("AC3: a session's confirm: %v", err)
	}
	if n := len(eventsNamed(t, f, factory.OpStoryConfirm, second)); n != 0 {
		t.Fatalf("AC3: refused confirms recorded %d events", n)
	}
	t.Setenv("SATELLE_ITEM", "")
	if out, err := confirmCommand(t, f, "orch", second); err != nil || !strings.Contains(out, second+" confirmed by orch") {
		t.Fatalf("AC3: the orchestrator outside a lease: %q %v", out, err)
	}
	if it := itemOf(t, f, second); it.Station != "backlog" {
		t.Fatalf("AC3: %+v", it)
	}
}

func TestStoryConfirmAC4RevisionKeepsAStoryUnconfirmedAndConfirmingFreezesIt(t *testing.T) {
	f := confirmingRepo(t)
	id := raiseAs(t, f, "carol", "Before revision", "")
	revised := factory.StoryFile{ID: id, Title: "After revision",
		Body: "## Description\nAfter revision\n\n## Acceptance criteria\n1. Given x, when y, then z."}
	if _, err := f.ReviseStory("carol", revised, "sharper criterion"); err != nil {
		t.Fatal(err)
	}
	it := itemOf(t, f, id)
	if it.Unconfirmed == nil || it.Station != "" || it.InboxState() != factory.InboxUnconfirmed || it.InboxRevision() != 2 {
		t.Fatalf("AC4: the revised story is not unconfirmed: %+v", it)
	}
	if _, err := f.ConfirmStory("bob", id); err != nil {
		t.Fatal(err)
	}
	if it := itemOf(t, f, id); it.Station != "backlog" || it.Fields["title"] != "After revision" || !strings.Contains(it.Fields["body"], "Given x") {
		t.Fatalf("AC4: the confirmed story is not placed with its revised criteria: %+v", it)
	}
	revised.Title = "After confirmation"
	if _, err := f.ReviseStory("carol", revised, "too late"); !errors.Is(err, factory.ErrFrozen) {
		t.Fatalf("AC4: a confirmed story was revised: %v", err)
	}
}

func TestStoryConfirmAC6ListAndTUIShowWhoRaisedAnUnconfirmedStoryAndWhen(t *testing.T) {
	f := confirmingRepo(t)
	waiting := raiseAs(t, f, "carol", "Waits for a go-ahead", "")
	queued := raiseAs(t, f, "bob", "Already queued", "")
	rows := listedRows(t, f, "--state", frame.Unconfirmed)
	if len(rows) != 1 || rows[0].ID != waiting || rows[0].State != frame.Unconfirmed || rows[0].RaisedBy != "carol" || rows[0].Raised == "" ||
		rows[0].Unconfirmed == nil || rows[0].Unconfirmed.RaisedBy != "carol" {
		t.Fatalf("AC6: --state unconfirmed rows %+v", rows)
	}
	out, err := stdout(t, func() error { return storyList([]string{"--state", "unconfirmed"}, globals{dir: f.Dir, actor: "bob"}) })
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "RAISED BY") || !strings.Contains(out, "RAISED ") || !strings.Contains(out, waiting) ||
		!strings.Contains(out, "carol") || !strings.Contains(out, rows[0].Raised) || strings.Contains(out, queued) {
		t.Fatalf("AC6: story list --state unconfirmed:\n%s", out)
	}
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	fr := frame.Build(s, frame.Settings{Now: time.Now()})
	raw, _ := json.Marshal(fr.Counts)
	if fr.Counts.Inbox == nil || fr.Counts.Inbox.Unconfirmed != 1 {
		t.Fatalf("AC6: frame counts %s", raw)
	}
	at, err := time.Parse(time.RFC3339Nano, s.Items[waiting].Unconfirmed.At)
	if err != nil {
		t.Fatal(err)
	}
	when := at.UTC().Format("2006-01-02 15:04 UTC")
	lines := tui.Render(fr, tui.View{}, 80, 0)
	text := strings.Join(lines, "\n")
	for _, want := range []string{waiting + " unconfirmed rev 1 Waits for a go-ahead", "raised by carol at " + when, "1 unconfirmed"} {
		if !strings.Contains(text, want) {
			t.Fatalf("AC6: the TUI at 80 columns lacks %q:\n%s", want, text)
		}
	}
	for _, line := range lines {
		if len([]rune(line)) > 80 {
			t.Fatalf("AC6: a TUI line exceeds 80 columns: %q", line)
		}
	}
	var details string
	for i := range 2 {
		details += strings.Join(tui.Render(fr, tui.View{Detail: true, Selected: i}, 80, 0), "\n")
	}
	if want := "Unconfirmed: raised by carol at " + when; !strings.Contains(details, want) {
		t.Fatalf("AC6: the TUI detail lacks %q:\n%s", want, details)
	}
}

func TestStoryConfirmAC3ConfirmRunsTheFieldsOnlyStartGatesLikeStoryNew(t *testing.T) {
	f, repo, apply := gatedRepo(t)
	apply()
	t.Setenv("SATELLE_ITEM", "")
	intake := globals{dir: f.Dir, actor: "coder"}
	gatedStory(t, filepath.Join(repo, "stories/ready.md"), "title = \"ready story\"\nworkflow = \"delivery\"\n", "ready to start")
	gatedStory(t, filepath.Join(repo, "stories/draft.md"), "title = \"draft story\"\nworkflow = \"delivery\"\n", "a draft")
	ready := submit(t, intake, filepath.Join(repo, "stories/ready.md"))
	draft := submit(t, intake, filepath.Join(repo, "stories/draft.md"))
	for _, id := range []string{ready, draft} {
		if it := stationOf(t, f, id); !it.AwaitsConfirmation() || it.Station != "" {
			t.Fatalf("AC3: %s raised by an intake principal is not unconfirmed: %+v", id, it)
		}
	}
	if out, err := confirmCommand(t, f, "bob", ready); err != nil || !strings.Contains(out, ready+" confirmed by bob: queued at backlog") {
		t.Fatalf("AC3: %q %v", out, err)
	}
	if it := stationOf(t, f, ready); it.Station != "code" {
		t.Fatalf("AC3: story confirm did not run the start gates of the station it queued at: %+v", it)
	}
	var out string
	errOut, err := stderr(t, func() error {
		var err error
		out, err = confirmCommand(t, f, "bob", draft)
		return err
	})
	if err != nil {
		t.Fatalf("AC3: %q %v", out, err)
	}
	if it := stationOf(t, f, draft); it.InboxState() != factory.InboxReturned {
		t.Fatalf("AC3: a confirmed story failing its start gates was not returned to the inbox: %+v", it)
	}
	if !strings.Contains(errOut, draft+" returned to the inbox") {
		t.Fatalf("AC3: story confirm did not report the start-gate return:\n%s", errOut)
	}
}

func TestStoryConfirmAC4CLIRevisionReportsTheStoryStaysUnconfirmed(t *testing.T) {
	f, repo, apply := gatedRepo(t)
	apply()
	t.Setenv("SATELLE_ITEM", "")
	if err := f.AddPrincipal("bob", "carol", kernel.Principal{Roles: []string{factory.IntakeRole}, Person: true}); err != nil {
		t.Fatal(err)
	}
	intake := globals{dir: f.Dir, actor: "carol"}
	path := filepath.Join(repo, "stories/unconfirmed.md")
	gatedStory(t, path, "title = \"unconfirmed story\"\nworkflow = \"delivery\"\n", "a draft")
	id := submit(t, intake, path)
	exported := filepath.Join(repo, "stories/exported.md")
	if _, err := stdout(t, func() error {
		return storyCommand(context.Background(), []string{"export", id, "--out", exported}, intake)
	}); err != nil {
		t.Fatal(err)
	}
	reviseStoryFile(t, exported, "a draft", "ready to start")
	out, err := stdout(t, func() error {
		return storyCommand(context.Background(), []string{"revise", exported, "--why", "description sharpened"}, intake)
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, id+" stays unconfirmed in the inbox") || strings.Contains(out, "no applied workflow") {
		t.Fatalf("AC4: story revise of an unconfirmed story reported:\n%s", out)
	}
	if it := stationOf(t, f, id); !it.AwaitsConfirmation() || it.InboxRevision() != 2 {
		t.Fatalf("AC4: the revised story is not unconfirmed at revision 2: %+v", it)
	}
}
