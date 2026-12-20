package driver

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/kernel"
)

func TestAC4AGateHostRunsNoChecksWhileARecordTheStationReadsIsMissingOrUnreadable(t *testing.T) {
	now := time.Date(2026, 12, 20, 9, 0, 0, 0, time.UTC)
	p := gateHostsPolicy(map[string][]string{"unit": {"agents"}})
	st := kernel.Station{Gates: []string{"unit"}, Reads: []string{"plan"}}
	d := &Driver{Host: "agents"}
	it := &factory.Item{ID: "sto_1", Station: "unit"}
	s := &factory.State{
		Items:   map[string]*factory.Item{"sto_1": it},
		Drivers: map[string]*factory.DriverReport{"agents": {Host: "agents", At: now.UnixMilli()}},
	}
	body := []byte("the plan")
	served := func(string) ([]byte, error) { return body, nil }
	if d.runsHostChecks(p, s, served, it, st, now) {
		t.Fatal("AC4: a gate host runs checks while the plan the station reads is missing")
	}
	rec, err := json.Marshal(factory.Record{Name: "plan", SHA256: factory.BlobDigest(body), Size: int64(len(body)), Station: "code", Round: 1})
	if err != nil {
		t.Fatal(err)
	}
	s.Events = []factory.Event{{Sequence: 1, Subject: "sto_1", Operation: factory.OpRecordAttached, Evidence: string(rec)}}
	unreadable := func(string) ([]byte, error) { return nil, errors.New("blob store unreachable") }
	if d.runsHostChecks(p, s, unreadable, it, st, now) {
		t.Fatal("AC4: a gate host runs checks while the plan the station reads cannot be read")
	}
	if !d.runsHostChecks(p, s, served, it, st, now) {
		t.Fatal("AC4: a gate host runs no checks once the plan is held and readable")
	}
	if cause := RecordsCause(s, unreadable, it, st); !strings.Contains(cause, "cannot read its records") {
		t.Fatalf("AC4: %s", cause)
	}
}
