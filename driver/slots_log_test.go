package driver

import (
	"testing"

	"github.com/orbelle/satelle/v2/factory"
)

func TestAC4TheServeLogNamesAQueueWaitsResourceAndBusySlots(t *testing.T) {
	results := []factory.CheckResult{
		{Gate: "shape", Result: "pass"},
		{Gate: "unit", Result: "wait", Cause: "queue", Slots: &factory.Slots{Resource: "go-test", Busy: 4, Capacity: 4}},
		{Gate: "update", Result: "wait", Cause: "queue", Slots: &factory.Slots{Busy: 1, Capacity: 1}},
		{Gate: "review", Result: "wait", Cause: "quota"},
	}
	want := " shape=pass unit=wait (queue on go-test, 4 of 4 slots busy) update=wait (queue on the default slot, 1 of 1 slots busy) review=wait"
	if got := gatesSummary(results); got != want {
		t.Fatalf("AC4: serve log summary\n got %q\nwant %q", got, want)
	}
}
