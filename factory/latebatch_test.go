package factory

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestAC3ABatchOfLateObservationsKeepsItsOrderAndOriginsAndARetryIsRecordedOnce(t *testing.T) {
	eachLogStore(t, testABatchOfLateObservationsKeepsItsOrderAndOrigins)
}

func testABatchOfLateObservationsKeepsItsOrderAndOrigins(t *testing.T, store string) {
	f, id := appliedLedgerIn(t, store)
	at := time.Date(2026, 12, 19, 10, 46, 0, 0, time.UTC)
	late := func(obs, op, item, session, evidence string) LateObservation {
		return LateObservation{Origin: Origin{Host: "nuc", Session: session},
			Observation: Observation{ID: obs, Op: op, Item: item, At: at, Evidence: json.RawMessage(evidence)}}
	}
	batch := []LateObservation{
		late("OBS1", OpTripwire, id, "nuc-1", `{"harness":"claude","path":"a"}`),
		late("OBS2", OpSessionSeen, "nuc-2", "nuc-2", `{"harness":"claude"}`),
		late("OBS3", OpWouldRefuse, id, "nuc-1", `{"command":"commit","rule":"outside-scope"}`),
		late("OBS1", OpTripwire, id, "nuc-1", `{"harness":"claude","path":"a"}`),
		late("OBS4", OpHookGap, "nuc-3", "nuc-3", `{"harness":"claude","gap":"x"}`),
		late("OBS5", OpSessionSeen, "nuc-2", "nuc-2", `{"harness":"claude"}`),
	}
	for range 2 {
		check(t, f.RecordLateBatch("bob", batch))
	}
	lines := logLines(t, f)
	var got []string
	for _, l := range lines {
		got = append(got, l.ID+"@"+l.Session+"@"+l.Host)
	}
	if want := "OBS1@nuc-1@nuc OBS2@nuc-2@nuc OBS4@nuc-3@nuc"; strings.Join(got, " ") != want {
		t.Fatalf("AC3: the log holds %v, want %s", got, want)
	}
	for _, l := range lines {
		if !strings.Contains(string(l.Evidence), `"late":true`) || !strings.Contains(string(l.Evidence), `"observation_id":"`+l.ID+`"`) {
			t.Fatalf("AC3: line %s is not recorded as late: %s", l.ID, l.Evidence)
		}
	}
	wr := chainOps(mustState(t, f), OpWouldRefuse)
	if len(wr) != 1 || wr[0].Session != "nuc-1" || !strings.Contains(wr[0].Evidence, `"observation_id":"OBS3"`) {
		t.Fatalf("AC3: the commit's would_refuse is in the chain %d times: %+v", len(wr), wr)
	}
	if err := f.RecordLateBatch("mallory", batch[:1]); err == nil || !strings.Contains(err.Error(), "unknown principal") {
		t.Fatalf("AC3: a batch from an unknown principal: %v", err)
	}
}
