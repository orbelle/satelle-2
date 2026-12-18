package factory

import (
	"fmt"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/kernel"
)

func TestAC1AC4AFlakePassSpendsNoRoundAndIsCountedMostFrequentFirst(t *testing.T) {
	f := ownedLedger(t)
	flow := storyFlow("sample", "sto")
	flow.Stations[flow.Start] = kernel.Station{Gates: []string{"unit"}, Next: "done", Failure: flow.Start, Rounds: 3}
	p := process(flow)
	p.Gates = map[string]kernel.Gate{"unit": {Kind: "check", Builtin: "fields", Mode: kernel.Enforce, Fields: []kernel.Check{{Field: "title", Op: "present"}}}}
	if _, err := f.ApplyPolicy("bob", "", source(p, revA, nil)); err != nil {
		t.Fatal(err)
	}
	sum, err := f.PutBlob(nil)
	if err != nil {
		t.Fatal(err)
	}
	flake := func(pkg, test string) Finding {
		return Finding{ID: "unit:flake", Location: pkg, Test: test, Flake: true, Text: test + " failed, then passed when run again alone: a flake"}
	}
	for i, findings := range [][]Finding{
		{flake("m/gate", "TestTimeoutAndQueue")},
		{flake("m/auth", "TestStoreContract/postgres/refresh_concurrent"), flake("m/gate", "TestTimeoutAndQueue")},
		{flake("m/gate", "TestTimeoutAndQueue")},
	} {
		story, err := raiseConfirmed(f, "bob", StoryFile{Title: fmt.Sprintf("story %d", i)})
		if err != nil {
			t.Fatal(err)
		}
		s, err := f.Snapshot()
		if err != nil {
			t.Fatal(err)
		}
		results := []CheckResult{{Kind: "check", Gate: "unit", Mode: kernel.Enforce, Result: "pass", Policy: revA, Output: sum, GateDigest: BlobDigest([]byte("unit")), Findings: findings}}
		if err := f.RecordChecks(s, story.ID, results); err != nil {
			t.Fatal(err)
		}
		s, err = f.Snapshot()
		if err != nil {
			t.Fatal(err)
		}
		if it := s.Items[story.ID]; !it.Done || len(it.Rejections) != 0 || it.Hold != nil {
			t.Fatalf("AC1: a flake pass spent a round or held: %+v", it)
		}
	}
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	window, text := s.FlakeWindow()
	if window != DefaultFlakeWindow || text != "7d" {
		t.Fatalf("AC4: window %s %q", window, text)
	}
	got := s.Flakes(time.Now(), window)
	if len(got) != 2 || got[0].Test != "TestTimeoutAndQueue" || got[0].Count != 3 || got[0].Package != "m/gate" || got[0].Gate != "unit" ||
		got[1].Test != "TestStoreContract/postgres/refresh_concurrent" || got[1].Count != 1 {
		t.Fatalf("AC4: %+v", got)
	}
	if later := s.Flakes(time.Now().Add(8*24*time.Hour), window); len(later) != 0 {
		t.Fatalf("AC4: flakes outside the window counted: %+v", later)
	}
}
