package web

import (
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/frame"
)

func TestActivityAsTheTUIShowsItAC4(t *testing.T) {
	quota := "unit: quota"
	route := []string{"backlog", "code", "unit", "done"}
	f := frame.Frame{
		Stories: []frame.Story{
			{ID: "sto_run", Title: "Running", State: "running", Station: "code", Route: route, Who: &frame.Who{Agent: "claude", Host: "nuc"}},
			{ID: "sto_wait", Title: "Waiting", State: "waiting", Station: "unit", Route: route, Waiting: &quota},
			{ID: "sto_held", Title: "Held", State: "held", Station: "unit", Route: route, Round: 3, Rejections: 3, Hold: &frame.Hold{Station: "unit", Reason: "rounds; failed tests; round 3/3"}},
			{ID: "sto_parked", Title: "Parked", State: "held", Hold: &frame.Hold{Parked: true, Reason: "later"}},
			{ID: "sto_done", Title: "Done", State: "done"},
			{ID: "sto_inbox", Title: "Inbox", State: "queued", Inbox: "submitted"},
		},
		Approvals: []frame.Approval{{ID: "req_5d1e", Kind: "approval", Item: "sto_wait", Question: "Approve the plan?"}},
		Counts:    frame.Counts{Running: 1, Waiting: 1, Held: 1, Approvals: 1, Parked: 1, Queued: 8, Done: 1},
	}
	for i := range 7 {
		f.Stories = append(f.Stories, frame.Story{ID: fmt.Sprintf("sto_q%d", i), Title: "Queued", State: "queued", Station: "backlog", Route: route})
	}
	f.Stories = append(f.Stories, frame.Story{ID: "sto_returned", Title: "Returned", State: "queued", Station: "code", Route: route, Rejections: 1, Progress: 0.25})
	now := time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC)
	a := ActivityOf(f, "home", now)
	ids := func(rows []StoryRow) []string {
		var out []string
		for _, r := range rows {
			out = append(out, r.ID)
		}
		return out
	}
	if got := ids(a.InProgress); fmt.Sprint(got) != "[sto_run sto_wait]" {
		t.Errorf("AC4: in progress %v", got)
	}
	if got := ids(a.Held); fmt.Sprint(got) != "[sto_held sto_parked]" || a.Held[0].Reason != "rounds; failed tests; round 3/3" || a.Parked != 1 {
		t.Errorf("AC4: held %v %+v", got, a.Held)
	}
	if got := ids(a.Next); fmt.Sprint(got) != "[sto_returned sto_q0 sto_q1 sto_q2 sto_q3]" || a.More != 3 || a.Queued != 8 {
		t.Errorf("AC4: next %v, %d more of %d", got, a.More, a.Queued)
	}
	if len(a.Approvals) != 1 || a.Approvals[0].ID != "req_5d1e" {
		t.Errorf("AC4: approvals %+v", a.Approvals)
	}
	rec := httptest.NewRecorder()
	f.Factory, f.Mode, f.Ledger = "home", "observe", frame.Ledger{Seq: 42, Head: "sha256:abc"}
	Factory(rec, 200, FactoryOf("home", f, now))
	body := rec.Body.String()
	for _, want := range []string{"In progress (2)", "Held and parked (2)", "why: rounds; failed tests; round 3/3", "why: later", "Approvals waiting (1)", "Approve the plan?",
		"Next (5 of 8 queued)", "+3 more queued", "1 running", "1 waiting", "1 held", "1 approvals", "1 parked", "8 queued", "1 done",
		"claude@nuc", "2/4", "r3/3", "unit: quota", "Built at ledger sequence 42, head <code>sha256:abc</code>"} {
		if !strings.Contains(body, want) {
			t.Errorf("AC4: the page lacks %q:\n%s", want, body)
		}
	}
	for _, absent := range []string{"sto_done", "sto_inbox", "sto_q4"} {
		if strings.Contains(body, absent) {
			t.Errorf("AC4: the page lists %s", absent)
		}
	}
}
