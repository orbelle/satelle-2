package replica

import (
	"bytes"
	"encoding/json"
	"errors"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/hub"
	"github.com/orbelle/satelle/v2/kernel"
)

func observedHub(t *testing.T) (*factory.Factory, string, string, func()) {
	t.Helper()
	f, srv, _ := newHub(t)
	r, err := f.NewStory("bob", factory.StoryFile{Title: "observed"})
	check(t, err)
	f.Origin = factory.Origin{Host: "hub-host", Session: "h1"}
	for _, ev := range []map[string]any{
		{"harness": "claude", "rule": "protected-path"},
		{"harness": "claude", "rule": "outside-checkout"},
	} {
		if _, err := f.Observe(factory.OpWouldRefuse, r.ID, ev, false); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := f.Observe(factory.OpHookRun, r.ID, map[string]any{"harness": "claude", "checks": []string{"protected-path"}}, false); err != nil {
		t.Fatal(err)
	}
	if _, err := f.Observe(factory.OpWouldRefuse, r.ID, map[string]any{"command": "commit", "rule": "outside-scope"}, false); err != nil {
		t.Fatal(err)
	}
	return f, r.ID, srv.URL, srv.Close
}

func reportJSON(t *testing.T, r *hub.ObserveReport) []byte {
	t.Helper()
	b, err := json.Marshal(r)
	check(t, err)
	return b
}

func TestAC5AJoinedMachineReadsTheObserveReportTheHubComputesOverTheChainAndTheLog(t *testing.T) {
	f, id, url, stop := observedHub(t)
	s := join(t, f, url, "bob")
	held, err := s.Snapshot()
	check(t, err)
	if held.HoldsObservationLog() {
		t.Fatal("the replica holds the observation log")
	}
	at, err := f.Snapshot()
	check(t, err)
	for _, item := range []string{"", id} {
		want, err := hub.ReportObservations(at, item)
		check(t, err)
		got, err := s.ObserveReport(t.Context(), item)
		check(t, err)
		if !bytes.Equal(reportJSON(t, got), reportJSON(t, want)) {
			t.Fatalf("AC5: item %q: the joined machine printed\n%s\nthe hub host\n%s", item, reportJSON(t, got), reportJSON(t, want))
		}
		local, err := hub.ReportObservations(held, item)
		check(t, err)
		if bytes.Equal(reportJSON(t, local), reportJSON(t, want)) {
			t.Fatal("AC5: the replica's own chain already gives the hub's report; the test proves nothing")
		}
	}
	got, err := s.ObserveReport(t.Context(), "")
	check(t, err)
	logged := 0
	for _, g := range got.Groups {
		for _, r := range g.Refusals {
			if r.Observation != "" {
				logged++
			}
		}
	}
	if logged != 2 {
		t.Fatalf("AC5: %d would-refuses from the log in the report, want 2: %s", logged, reportJSON(t, got))
	}
	var proc kernel.Process
	proc.Mode = kernel.Enforce
	want := factory.CheckHookPromotion(at, proc)
	if len(want) == 0 || got.HookEvidence("claude").WouldRefuse != 2 || got.HookEvidence("claude").Runs != 3 {
		t.Fatalf("AC5: evidence %+v, hub diagnostics %v", got.HookEvidence("claude"), want)
	}
	if ds := factory.CheckHookPromotionFrom(held.Policy, got.HookEvidence, proc); ds.Error() != want.Error() {
		t.Fatalf("AC5: promotion from the reply:\n%v\nat the hub:\n%v", ds, want)
	}
	stop()
	if _, err := s.ObserveReport(t.Context(), ""); !errors.Is(err, ErrHubUnreachable) {
		t.Fatalf("AC5: offline: %v", err)
	}
}

func TestAC6AJoinedMachineClassifiesALoggedWouldRefuseAtTheHub(t *testing.T) {
	f, _, url, _ := observedHub(t)
	at, err := f.Snapshot()
	check(t, err)
	lines, err := at.ObservationLines(factory.OpWouldRefuse)
	check(t, err)
	if len(lines) != 2 {
		t.Fatalf("lines: %+v", lines)
	}
	agent := join(t, f, url, "agent")
	if err := agent.ClassifyObservation("agent", lines[0].ID, "tp"); err == nil {
		t.Fatal("AC6: an agent without screener classified")
	}
	s := join(t, f, url, "bob")
	check(t, s.ClassifyObservation("bob", lines[1].ID, "fp"))
	after, err := f.Snapshot()
	check(t, err)
	var c factory.Classification
	found := false
	for _, e := range after.Events {
		if e.Operation == factory.OpClassify {
			check(t, json.Unmarshal([]byte(e.Evidence), &c))
			found = e.Actor == "bob"
		}
	}
	if !found || c.Observation != lines[1].ID || c.Hash != lines[1].Hash || c.Class != "fp" || c.Event != 0 {
		t.Fatalf("AC6: classify event %+v", c)
	}
	rep, err := s.ObserveReport(t.Context(), "")
	check(t, err)
	classes := map[string]string{}
	for _, g := range rep.Groups {
		for _, r := range g.Refusals {
			classes[r.Observation] = r.Class
		}
	}
	if classes[lines[1].ID] != "fp" || classes[lines[0].ID] != "unclassified" {
		t.Fatalf("AC6: classes in the report: %v", classes)
	}
}
