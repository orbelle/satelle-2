package frame_test

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/frame"
	"github.com/orbelle/satelle/v2/internal/flowfixture"
	"github.com/orbelle/satelle/v2/tui"
)

func TestAC4AC7StatusAndTuiShowVelocityOpenWorkStaleAndComplexity(t *testing.T) {
	now := time.Now().UTC()
	s := flowfixture.Ledger(now, "10d", "5d", 50)
	f := frame.Build(s, frame.Settings{Now: now})
	data, err := json.Marshal(f)
	if err != nil {
		t.Fatal(err)
	}
	var j struct {
		Flow struct {
			Window   string                   `json:"window"`
			Open     int                      `json:"open"`
			Limit    int                      `json:"limit"`
			Active   int                      `json:"active"`
			Backlog  int                      `json:"backlog"`
			Oldest   struct{ ID, Age string } `json:"oldest_in_progress"`
			Backlogd struct{ ID, Age string } `json:"oldest_in_backlog"`
			Velocity struct {
				Done          int                  `json:"done"`
				Raised        int                  `json:"raised"`
				DonePerDay    float64              `json:"done_per_day"`
				RaisedPerDay  float64              `json:"raised_per_day"`
				MedianSeconds float64              `json:"median_raise_to_done_seconds"`
				Complexity    []factory.Complexity `json:"complexity"`
			} `json:"velocity"`
			StaleAge string              `json:"stale_age"`
			Stale    []factory.StaleItem `json:"stale"`
		} `json:"flow"`
	}
	if err := json.Unmarshal(data, &j); err != nil {
		t.Fatal(err)
	}
	fl, v := j.Flow, j.Flow.Velocity
	if fl.Window != "10d" || v.Done != 3 || v.Raised != 4 || v.DonePerDay != 0.3 || v.RaisedPerDay != 0.4 || v.MedianSeconds != 4*24*3600 {
		t.Fatalf("AC4: status --json velocity %+v (window %q)", v, fl.Window)
	}
	if fl.Open != 1 || fl.Limit != 50 || fl.Active != 2 || fl.Backlog != 1 || fl.Oldest.ID != "sto_f" || fl.Oldest.Age != "14d0h" ||
		fl.Backlogd.ID != "sto_d" || fl.Backlogd.Age != "6d0h" {
		t.Fatalf("AC4: status --json open work %+v", fl)
	}
	if fl.StaleAge != "5d" || len(fl.Stale) != 2 || fl.Stale[0].ID != "sto_f" || fl.Stale[1].ID != "sto_d" || len(v.Complexity) != 3 ||
		v.Complexity[1].ID != "sto_a" || v.Complexity[1].ReworkRounds != 1 {
		t.Fatalf("AC7: status --json stale %+v, complexity %+v", fl.Stale, v.Complexity)
	}
	text := strings.ReplaceAll(strings.Join(tui.Status(f, 80), "\n"), "\n      ", " ")
	for _, want := range []string{
		"open work: 1 of 50 not started ([flow] open_limit), below the limit",
		"  2 active, 1 in backlog; oldest in progress sto_f 14d0h (at code); oldest in backlog sto_d 6d0h",
		"velocity over 10d: 0.30 done/day (3), 0.40 raised/day (4), median raise to done 4d0h",
		"complexity over 10d: median 0.0 rework rounds, 1 of 3 done stories revisited a station",
		"  sto_a  1 rework, revisited code,unit",
		"stale (older than 5d): 2",
		"  sto_f in progress 14d0h at code: resume it (satelle resume sto_f --why REASON) or recover its session (satelle open sto_f)",
		"  sto_d backlog 6d0h at backlog: cancel it (satelle story cancel sto_d) or park it in backlog (satelle park sto_d)",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("AC4/AC7: status and tui lack %q:\n%s", want, text)
		}
	}
}

func TestAC4FlowGivesEachStationsWaitDwellReturnsAndSlotWaiters(t *testing.T) {
	now := time.Now().UTC()
	s := flowfixture.Ledger(now, "10d", "", 0)
	s.Items["sto_e"].CheckWait = &factory.CheckWait{Gate: "unit", Cause: "queue", Since: now.Add(-2 * time.Hour),
		Slots: &factory.Slots{Resource: "go-test", Busy: 1, Capacity: 1}}
	r, err := frame.FlowReportOf(s, now, "")
	if err != nil {
		t.Fatal(err)
	}
	byStation := map[string]frame.StationFlow{}
	for _, st := range r.Stations {
		byStation[st.Station] = st
	}
	code, unit, backlog := byStation["code"], byStation["unit"], byStation["backlog"]
	if code.Waiting != 2 || code.OldestWait == nil || code.OldestWait.ID != "sto_f" || code.Visits != 3 || code.MedianDwell != "24h0m" {
		t.Fatalf("AC4: code %+v", code)
	}
	if unit.Waiting != 0 || unit.Visits != 4 || len(unit.Returns) != 1 || unit.Returns[0] != (factory.GateCount{Gate: "unit", Count: 1}) {
		t.Fatalf("AC4: unit %+v", unit)
	}
	if backlog.Waiting != 1 || backlog.MedianDwell != "18h0m" {
		t.Fatalf("AC4: backlog %+v", backlog)
	}
	if len(r.Slots) != 1 || r.Slots[0].Resource != "go-test" || len(r.Slots[0].Waiters) != 1 || r.Slots[0].Waiters[0].Item != "sto_e" ||
		r.Slots[0].Waiters[0].Waited != "2h0m" {
		t.Fatalf("AC4: slots %+v", r.Slots)
	}
	text := strings.Join(r.Lines(), "\n")
	for _, want := range []string{
		"  delivery/code: 2 waiting, oldest sto_f 14d0h; median dwell 24h0m over 3 visits",
		"  delivery/unit: 0 waiting; median dwell 24h0m over 4 visits; returns unit 1",
		"    waiting sto_e at code gate unit for 2h0m",
		"not started 1 (no limit): 2 active, 1 in backlog; oldest in progress sto_f 14d0h; oldest in backlog sto_d 6d0h",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("AC4: satelle flow lacks %q:\n%s", want, text)
		}
	}
	since, err := frame.FlowReportOf(s, now, flowfixture.Revision[:7])
	if err != nil {
		t.Fatal(err)
	}
	p := since.Since
	if p == nil || p.Before.Raised != 3 || p.Before.Done != 2 || p.After.Raised != 1 || p.After.Done != 1 {
		t.Fatalf("AC4: --since %+v", p)
	}
	if text := strings.Join(since.Lines(), "\n"); !strings.Contains(text, "since "+flowfixture.Revision[:7]) || !strings.Contains(text, "  delivery/code: dwell") {
		t.Fatalf("AC4: --since lines:\n%s", text)
	}
}

func TestAC8WithNoFlowKeysTheFrameShowsNoFlow(t *testing.T) {
	now := time.Now().UTC()
	if f := frame.Build(flowfixture.Ledger(now, "", "", 0), frame.Settings{Now: now}); f.Flow != nil {
		t.Fatalf("AC8: a flow with nothing declared: %+v", f.Flow)
	}
}

func TestAC4FlowTextShowsNoneWhenNothingIsOpen(t *testing.T) {
	now := time.Now().UTC()
	s := &factory.State{Blank: true, Items: map[string]*factory.Item{}}
	r, err := frame.FlowReportOf(s, now, "")
	if err != nil {
		t.Fatal(err)
	}
	if text := strings.Join(r.Lines(), "\n"); !strings.Contains(text, "not started 0 (no limit): 0 active, 0 in backlog; oldest in progress none; oldest in backlog none") {
		t.Fatalf("AC4: flow with nothing open:\n%s", text)
	}
}

func TestAC4FlowTextNamesEachKindOfSlotHolder(t *testing.T) {
	r := frame.FlowReport{Slots: []factory.SlotFlow{{Resource: "go-test", Holders: []factory.SlotHolder{
		{Key: "sto_x abc", Class: "train", PID: 7, Since: "2026-12-17T00:00:00Z", Held: "2h0m"},
		{Class: "story", PID: 9, Since: "2026-12-17T01:00:00Z", Held: "1h0m"},
		{},
	}}}}
	text := strings.Join(r.Lines(), "\n")
	for _, want := range []string{
		"    held by sto_x abc (train class) for 2h0m",
		"    held by an unkeyed holder (pid 9) (story class) for 1h0m",
		"    held by an unrecorded holder for an unknown time",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("AC4: flow lacks %q:\n%s", want, text)
		}
	}
}
