package serverload

import (
	"encoding/json"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
)

func TestAC1GeneratedLedgerHoldsTheEventsStateAndSeedAskedFor(t *testing.T) {
	l := Production
	l.Events, l.Stories, l.StateBytes, l.SeedBytes = 1200, 40, 200<<10, 6<<20
	got, err := Generate(t.TempDir(), l)
	if err != nil {
		t.Fatalf("AC1: %v", err)
	}
	if got.Events != l.Events || got.StateBytes < l.StateBytes || got.SeedBytes < l.SeedBytes || len(got.Stories) != l.Stories {
		t.Fatalf("AC1: generated %d events, %d state bytes, %d seed bytes, %d stories; asked for %d, %d, %d, %d",
			got.Events, got.StateBytes, got.SeedBytes, len(got.Stories), l.Events, l.StateBytes, l.SeedBytes, l.Stories)
	}
}

func TestAC4GeneratedLedgerCarriesTheProductionHeaderAndPins(t *testing.T) {
	l := Production
	l.Events, l.Stories, l.StateBytes, l.SeedBytes = 1500, 40, 100<<10, 1<<20
	l.Accepted, l.Pins = 50, 600
	got, err := Generate(t.TempDir(), l)
	if err != nil {
		t.Fatalf("AC4: %v", err)
	}
	s, err := got.Factory.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	header, err := json.Marshal(s.Accepted)
	if err != nil {
		t.Fatal(err)
	}
	if pins := len(factory.Pinned(s)); len(s.Accepted) != l.Accepted || pins < l.Pins || got.Events != l.Events {
		t.Fatalf("AC4: %d accepted advisories, %d pins, %d events; asked for %d, %d, %d", len(s.Accepted), pins, got.Events, l.Accepted, l.Pins, l.Events)
	}
	if len(header) < l.Accepted*100 {
		t.Fatalf("AC4: the accepted advisories encode to %d bytes", len(header))
	}
}
