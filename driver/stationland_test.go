package driver

import (
	"testing"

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
