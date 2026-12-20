package serverload

import (
	"testing"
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
