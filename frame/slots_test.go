package frame

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/kernel"
)

func TestAC4AQueueWaitingStoryNamesItsResourceAndBusySlots(t *testing.T) {
	f, err := factory.InitOwned(testutil.TempDir(t), "my-repo", factory.Owner{Name: "bob", OSUser: "bob"})
	if err != nil {
		t.Fatal(err)
	}
	flow := kernel.Flow{Name: "delivery", Kind: "story", Prefix: "sto", Version: 1, Start: "unit", Stations: map[string]kernel.Station{
		"unit": {Next: "done"}, "done": {Terminal: true}}}
	if _, err := f.ApplyPolicy("bob", "", func(kernel.Authority, string) (kernel.Process, string, error) {
		p := kernel.Process{Workflows: map[string]kernel.Flow{"delivery": flow}}
		p.Members = map[string]kernel.Member{"self": {}}
		return p, strings.Repeat("d0", 20), nil
	}); err != nil {
		t.Fatal(err)
	}
	r, err := f.NewStory("bob", factory.StoryFile{Title: "Waits"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.ConfirmStory("bob", r.ID); err != nil {
		t.Fatal(err)
	}
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	it := s.Items[r.ID]
	it.Station = "unit"
	it.CheckWait = &factory.CheckWait{Gate: "unit", Cause: "queue", Slots: &factory.Slots{Resource: "go-test", Busy: 4, Capacity: 4}}
	for _, st := range Build(s, Settings{}).Stories {
		if st.ID != r.ID {
			continue
		}
		if st.State != "waiting" || st.Waiting == nil || *st.Waiting != "unit: queue on go-test, 4 of 4 slots busy" {
			t.Fatalf("AC4: waiting story %+v", st)
		}
		return
	}
	t.Fatal("AC4: the story is not in the frame")
}

func TestAC4AQueueWaitingCandidateNamesItsResourceAndBusySlots(t *testing.T) {
	f, err := factory.InitOwned(testutil.TempDir(t), "my-repo", factory.Owner{Name: "bob", OSUser: "bob"})
	if err != nil {
		t.Fatal(err)
	}
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	s.Items["cnd_aaaaaaaa"] = &factory.Item{ID: "cnd_aaaaaaaa", Kind: "candidate", Member: "self", Workflow: "release", Station: "integration-tests",
		Train:     &factory.Train{Stories: []string{"sto_one"}},
		CheckWait: &factory.CheckWait{Gate: "integration", Cause: "queue", Slots: &factory.Slots{Resource: "go-test", Busy: 4, Capacity: 4}}}
	s.Events = append(s.Events, factory.Event{Sequence: 100, Operation: factory.OpTrainOpen, Subject: "cnd_aaaaaaaa"})
	fr := Build(s, Settings{})
	if len(fr.Candidates) != 1 || fr.Candidates[0].State != "waiting" || fr.Candidates[0].Waiting != "integration: queue on go-test, 4 of 4 slots busy" {
		t.Fatalf("AC4: waiting candidate %+v", fr.Candidates)
	}
	data, err := json.Marshal(fr)
	if err != nil || !strings.Contains(string(data), `"integration: queue on go-test, 4 of 4 slots busy"`) {
		t.Fatalf("AC4: frame JSON lacks the candidate's slots: %s %v", data, err)
	}
}
