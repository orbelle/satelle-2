package tui

import (
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/frame"
)

func TestAC1AFindingOfAnyLengthTakesOneLineCutToTheWidthAndEnterShowsItWhole(t *testing.T) {
	long := "ready: field \"description\" must match ^As an? .+, I want .+, so that .+\\.$\n" + strings.Repeat("the description of the story goes on and on ", 20) + "THE-END"
	story := frame.Story{ID: "sto_00000001", Title: "Long finding", State: "queued", Station: "backlog",
		Route: []string{"backlog", "done"}, Findings: []string{long}}
	inboxed := frame.Story{ID: "sto_00000002", Title: "Inbox finding", Inbox: "returned", Findings: []string{long}}
	const width = 80
	f := frame.Frame{Stories: []frame.Story{story, inboxed}}
	lines := Render(f, View{}, width, 0)
	var found []string
	for _, l := range lines {
		if strings.Contains(l, "finding: ") {
			found = append(found, l)
		}
		if len([]rune(l)) > width {
			t.Fatalf("AC1: line wider than %d: %q", width, l)
		}
	}
	if len(found) != 2 {
		t.Fatalf("AC1: want one finding line per story, got %d:\n%s", len(found), strings.Join(lines, "\n"))
	}
	for _, l := range found {
		if !strings.HasSuffix(l, "~") || strings.Contains(strings.Join(lines, "\n"), "THE-END") {
			t.Fatalf("AC1: the finding is not cut to the width:\n%s", strings.Join(lines, "\n"))
		}
	}
	for i := range 2 {
		whole := strings.Join(Render(f, View{Detail: true, Selected: i}, width, 0), "")
		if !strings.Contains(whole, "THE-END") || !strings.Contains(whole, "must match ^As an? .+, I want") {
			t.Fatalf("AC1: Enter on story %d does not show the finding whole:\n%s", i, whole)
		}
	}
}

func TestAC2EachRequestIsOneLineWithKindItemAskerAgeAndQuestionNewestFirstWithCountsPerKind(t *testing.T) {
	f := frame.Frame{At: "2026-12-19T12:00:00Z", Approvals: []frame.Approval{
		{ID: "req_1", Kind: "decision", Item: "sto_aaaaaaaa", Asker: "orc", Raised: "2026-12-17T11:00:00Z",
			Question: "Which plan should the factory pay for?", Options: []string{"free", "paid"},
			Evidence: []string{"raw evidence one", "raw evidence two"}},
		{ID: "req_2", Kind: "action", Item: "sto_bbbbbbbb", Asker: "claude", Raised: "2026-12-19T09:00:00Z",
			Question: "Add the driver principal?", Act: []string{"principal", "add", "driver"}, Why: "a grant is a person's act",
			Evidence: []string{"raw evidence three"}},
		{ID: "req_3", Kind: "approval", Item: "sto_cccccccc", Asker: "gemini", Raised: "2026-12-19T11:55:00Z",
			Question: "Approve the spend?"},
		{ID: "req_4", Kind: "notice", Asker: "driver", Raised: "2026-12-19T11:59:30Z",
			Question: "The nightly backup ran late " + strings.Repeat("and the reason is long ", 10)},
	}}
	const width = 80
	lines := Render(f, View{Requests: true}, width, 0)
	text := strings.Join(lines, "\n")
	head := slices.Index(lines, "Needs you (4):  2 decide  1 to do  1 FYI")
	if head < 0 {
		t.Fatalf("AC2: no header with a count per kind:\n%s", text)
	}
	want := []struct{ kind, item, asker, age, question string }{
		{"FYI", "-", "driver", "30s", "The nightly backup ran late"},
		{"decide", "sto_cccccccc", "gemini", "5m", "Approve the spend?"},
		{"to do", "sto_bbbbbbbb", "claude", "3h", "Add the driver principal?"},
		{"decide", "sto_aaaaaaaa", "orc", "2d", "Which plan should the factory pay for?"},
	}
	for i, w := range want {
		line := lines[head+1+i]
		fields := []string{w.kind, w.item, w.asker, w.age, w.question}
		at := 0
		for _, field := range fields {
			j := strings.Index(line[at:], field)
			if j < 0 {
				t.Fatalf("AC2: line %d %q lacks %q in order (kind, item, asker, age, question):\n%s", i, line, field, text)
			}
			at += j + len(field)
		}
		if len([]rune(line)) > width {
			t.Fatalf("AC2: line %q is wider than %d", line, width)
		}
	}
	if !strings.HasPrefix(lines[head+1], "> FYI") {
		t.Fatalf("AC2: the newest request is not first and selected:\n%s", text)
	}
	for _, raw := range []string{"raw evidence one", "raw evidence two", "raw evidence three"} {
		if strings.Contains(text, raw) {
			t.Fatalf("AC2: the list shows raw evidence %q:\n%s", raw, text)
		}
	}
	detail := strings.Join(Render(f, View{Requests: true, Selected: 3, Detail: true}, width, 0), "\n")
	for _, w := range []string{"req_1", "Asked by orc", "raw evidence one", "raw evidence two"} {
		if !strings.Contains(detail, w) {
			t.Fatalf("AC2: Enter on a request lacks %q:\n%s", w, detail)
		}
	}
}

func TestAC2NoRequestsSaysSo(t *testing.T) {
	text := strings.Join(Render(frame.Frame{}, View{Requests: true}, 80, 0), "\n")
	if !strings.Contains(text, "No pending requests") || strings.Contains(text, "Needs you") {
		t.Fatalf("AC2:\n%s", text)
	}
}
