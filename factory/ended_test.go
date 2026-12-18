package factory

import (
	"reflect"
	"testing"
)

func TestAC2TheEndEventListsTheCountAndCommandOfEachProcessEnded(t *testing.T) {
	x := driverFixture(t, "fix", 1)
	id := x.ids[0]
	if _, err := x.f.Claim("claude", Claim{Item: id}); err != nil {
		t.Fatal(err)
	}
	if err := x.f.RecordLaunch(id, 1, Run{Session: id, Launcher: "headless"}, map[string]string{"agent": "claude"}); err != nil {
		t.Fatal(err)
	}
	if _, err := x.f.SetRunState(id, 1, RunLive, 4242, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := x.f.EndRun(id, 1, "exited", RunEnd{Ended: EndedProcesses([]string{"sleep", "satelle"})}); err != nil {
		t.Fatal(err)
	}
	ev := stoppedEvidence(t, x, id, 1)
	got, ok := ev["ended"].(map[string]any)
	if !ok || got["count"] != 2.0 || !reflect.DeepEqual(got["commands"], []any{"sleep", "satelle"}) {
		t.Fatalf("AC2: ended evidence %v", ev)
	}
	if _, set := ev["usage"]; set {
		t.Fatalf("AC2: an end without usage recorded usage: %v", ev)
	}
	if EndedProcesses(nil) != nil {
		t.Fatal("AC2: no process ended yields an ended record")
	}
}
