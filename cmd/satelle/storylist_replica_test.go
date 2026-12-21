package main

import (
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/replica"
)

func TestAC4StoryListOnAReplicaFreshWithinItsReadBudgetReadsTheReplicaAndSendsNoSnapshotRequest(t *testing.T) {
	x := newFollowedHub(t)
	raised, err := x.f.NewStory("bob", factory.StoryFile{Title: "Listed from the replica"})
	if err != nil {
		t.Fatal(err)
	}
	_, runtime := x.joined(t)
	x.take()
	if age, ok := openedAge(t, runtime); !ok || age >= readBudget {
		t.Fatalf("AC4: the joined replica is %s old (verified %v), not fresh within the %s read budget", age, ok, readBudget)
	}
	out, err := stdout(t, func() error { return storyList([]string{"--json"}, globals{dir: runtime}) })
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, raised.ID) {
		t.Fatalf("AC4: story list does not list %s from the replica:\n%s", raised.ID, out)
	}
	requests, _ := x.take()
	for _, r := range requests {
		if strings.Contains(r, "/v1/snapshot") {
			t.Fatalf("AC4: story list sent %s to the hub", r)
		}
	}
	if len(requests) != 0 {
		t.Fatalf("AC4: story list on a fresh replica sent %v to the hub", requests)
	}
}

func openedAge(t *testing.T, runtime string) (time.Duration, bool) {
	t.Helper()
	s, err := replica.Open(runtime)
	if err != nil {
		t.Fatal(err)
	}
	return s.Age()
}
