package driver

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/kernel"
)

func TestAC3StoriesAtALandStationKeepTheirQueueOrderWhenHostPressurePutsReworkFirst(t *testing.T) {
	pol := routePolicy()
	pol.Workflows["process"] = kernel.Flow{Name: "process", Kind: "story", Start: "code", Stations: map[string]kernel.Station{
		"code":  {Task: "code", Worktree: true, Next: "land"},
		"land":  {Action: "land", Command: "land", Failure: "code", Next: "apply"},
		"apply": {Action: "apply", Failure: "land", Next: "done"},
		"done":  {Terminal: true}}}
	first := routed("sto_1", "process", "land", false)
	second := routed("sto_2", "process", "land", false)
	second.Rejections = map[string]int{"apply": 1}
	reworked := routed("sto_3", "delivery", "code", false)
	reworked.Rejections = map[string]int{"unit": 1}
	queue := []*factory.Item{first, second, reworked}
	reworkFirst(&pol.Process, routeState(first, second, reworked), queue)
	var landing []string
	for _, it := range queue {
		if it.Workflow == "process" {
			landing = append(landing, it.ID)
		}
	}
	if len(landing) != 2 || landing[0] != "sto_1" || landing[1] != "sto_2" {
		t.Fatalf("AC3: stories at land are ordered %v under host pressure, want the queue order sto_1, sto_2", landing)
	}
	if queue[0] != reworked {
		t.Fatalf("AC3: the reworked story at code is %s, want it first as before", queue[0].ID)
	}
}

func TestAC1TheLandCommandStopsWhenThePrimaryLeaseLapsesWhileItsRenewalHasNotReturned(t *testing.T) {
	d := &Driver{Tick: time.Hour, AtEpoch: func(uint64) Ledger { return nil }}
	asked := time.Now().Add(-factory.LeaseSeconds*time.Second*9/10 + 200*time.Millisecond)
	ctx, stop := d.leadWhile(context.Background(), asked)
	select {
	case <-ctx.Done():
		t.Fatal("AC1: the land command was stopped before its lease lapsed")
	case <-time.After(50 * time.Millisecond):
	}
	select {
	case <-ctx.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("AC1: the land command outlived the primary lease it was granted under")
	}
	if lost := stop(); !errors.Is(lost, errLeadLapsed) {
		t.Fatalf("AC1: the stopped land reports %v, want the lapsed lease", lost)
	}
}
