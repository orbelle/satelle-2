package server_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/frame"
	"github.com/orbelle/satelle/v2/internal/v1x"
)

func TestItemPageShowsReadOnly1xHistoryAC6(t *testing.T) {
	data := appliedVolume(t)
	f, err := factory.Open(data)
	if err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 3, 1, 10, 0, 0, 0, time.UTC)
	v1 := v1x.Item{Summary: v1x.Summary{ID: "PRJ-77", Kind: "story", Title: "A 1.x story", Status: "in_progress"},
		Events: []v1x.Event{
			{Seq: 1, ID: "ev1", Kind: "item.created", Actor: "ada@1x", At: at, Payload: json.RawMessage(`{"title":"A 1.x story"}`)},
			{Seq: 2, ID: "ev2", Kind: "item.updated", Actor: "ada@1x", At: at.Add(time.Hour), Payload: json.RawMessage(`{"status":"in_progress"}`)},
		}}
	if err := v1.Seal(); err != nil {
		t.Fatal(err)
	}
	history, err := v1.History(true)
	if err != nil {
		t.Fatal(err)
	}
	historySum, err := f.PutBlob(history)
	if err != nil {
		t.Fatal(err)
	}
	noteSum, err := f.PutBlob([]byte("<script>alert('note')</script> a 1.x review note"))
	if err != nil {
		t.Fatal(err)
	}
	r, err := f.ImportStory("bob", factory.Import{V1ID: "PRJ-77", Title: "A 1.x story", Body: "## Description\nOld work.", Member: "satelle-2",
		Status: "in_progress", History: historySum, Attachments: []factory.ImportAttachment{{Name: "review.md", SHA256: noteSum, MediaType: "text/markdown"}}})
	if err != nil {
		t.Fatal(err)
	}
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	cited := frame.CitedBy(s.Events)
	if !cited[historySum] || !cited[noteSum] {
		t.Fatalf("AC6: frame.Cited does not list the history and attachment: %v", cited)
	}

	e := newEnv(t, data, nil)
	bobS := e.session(bob)
	resp, page := e.get(itemPath(r.ID), nil, bobS)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("AC6: %s", resp.Status)
	}
	for _, want := range []string{"1.x history (read-only)", "Imported from 1.x item <code>PRJ-77</code> (status in_progress, recorded open)",
		"Its 1.x hash chain verified.", "<td>item.created</td>", "<td>ada@1x</td>", `<td class="num">2026-03-01T11:00:00Z</td>`,
		`review.md (text/markdown) <a href="` + blobsPath + blobSum(noteSum) + `">`, `<a href="` + blobsPath + blobSum(historySum) + `">The 1.x events</a>`,
		"story.import history", "story.import attachments"} {
		if !strings.Contains(page, want) {
			t.Errorf("AC6: the item page lacks %q", want)
		}
	}
	if strings.Contains(page, "alert('note')") || strings.Contains(page, "<form") {
		t.Errorf("AC6: the 1.x history is not read-only text")
	}
	for sum, want := range map[string]string{historySum: `"v1_id":"PRJ-77"`, noteSum: "a 1.x review note"} {
		resp, body := e.get(blobsPath+blobSum(sum), nil, bobS)
		if resp.StatusCode != http.StatusOK || !strings.Contains(body, want) {
			t.Errorf("AC6: the cited blob %s: %s", sum, resp.Status)
		}
		blobHeaders(t, "a 1.x blob", resp)
	}
}
