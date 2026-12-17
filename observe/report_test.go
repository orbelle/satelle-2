package observe

import (
	"testing"

	"github.com/orbelle/satelle/v2/factory"
)

func TestHookRunsByHarnessAndLatestClassification(t *testing.T) {
	events := []factory.Event{
		{Sequence: 1, Subject: "story", Operation: factory.OpHookRun, Evidence: `{"harness":"claude","checks":["outside","protected"]}`},
		{Sequence: 2, Subject: "story", Operation: factory.OpWouldRefuse, Evidence: `{"harness":"claude","checks":["outside","protected"],"rule":"protected"}`},
		{Sequence: 3, Subject: "other", Operation: factory.OpWouldRefuse, Evidence: `{"harness":"pi","rule":"protected"}`},
		{Sequence: 4, Subject: "story", Operation: factory.OpClassify, Evidence: `{"event":2,"class":"fp"}`},
		{Sequence: 5, Subject: "story", Operation: factory.OpClassify, Evidence: `{"event":2,"class":"tp"}`},
	}
	all := Report(factory.AsObserved(events), "")
	if len(all) != 3 || len(all[0].Runs) != 2 || len(all[1].Runs) != 2 || all[1].Refusals[0].Class != "tp" || all[2].Refusals[0].Class != "unclassified" {
		t.Fatalf("%+v", all)
	}
	if len(Report(factory.AsObserved(events), "story")) != 2 {
		t.Fatal("ignored subject filter")
	}
}

// AC1: an enforce refusal is a run of its rule (result refused), not observe
// evidence to classify.
func TestRefusedIsARunNotAWouldRefuse(t *testing.T) {
	events := []factory.Event{
		{Sequence: 1, Subject: "s", Operation: factory.OpRefused, Evidence: `{"harness":"claude","checks":["outside-checkout","protected-path"],"rule":"protected-path"}`},
	}
	all := Report(factory.AsObserved(events), "")
	if len(all) != 2 || all[1].Rule != "protected-path" || all[1].Runs[0].Result != "refused" || len(all[1].Refusals) != 0 || all[0].Runs[0].Result != "pass" {
		t.Fatalf("%+v", all)
	}
}
