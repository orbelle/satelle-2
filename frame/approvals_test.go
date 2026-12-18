package frame

import (
	"testing"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/kernel"
)

func TestForwardedRequestsAreTheApprovals(t *testing.T) {
	f, err := factory.InitOwned(testutil.TempDir(t), "my-repo", factory.Owner{Name: "bob", OSUser: "bob"})
	if err != nil {
		t.Fatal(err)
	}
	p := kernel.Process{Workflows: map[string]kernel.Flow{
		"delivery": {Name: "delivery", Kind: "story", Prefix: "sto", Version: 1, Start: "backlog",
			Stations: map[string]kernel.Station{"backlog": {Next: "done"}, "done": {Terminal: true}}},
	}}
	p.Members = map[string]kernel.Member{"self": {}}
	p.Policies = map[string]struct {
		Mode, Role string
		Version    int
	}{
		"paid-service":    {Mode: "decision", Role: "operator", Version: 1},
		"scope-extension": {Mode: "delegated", Role: "reviewer", Version: 1},
	}
	p.Screening.OpenCap = 3
	rev := "1111111111111111111111111111111111111111"
	if _, err := f.ApplyPolicy("bob", "", func(kernel.Authority, string) (kernel.Process, string, error) {
		return p, rev, nil
	}); err != nil {
		t.Fatal(err)
	}
	story, err := f.NewStory("bob", factory.StoryFile{Title: "needs a price"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.ConfirmStory("bob", story.ID); err != nil {
		t.Fatal(err)
	}
	older, err := f.Ask("bob", factory.AskFile{Kind: "decision", Policy: "paid-service", Question: "Pay for the API?", Item: story.ID,
		Options: []factory.AndonOption{{ID: "pay", Label: "Pay"}, {ID: "stop", Label: "Stop"}}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.Ask("bob", factory.AskFile{Kind: "decision", Policy: "scope-extension", Question: "Widen it?"}); err != nil {
		t.Fatal(err)
	}
	newer, err := f.Ask("bob", factory.AskFile{Kind: "decision", Policy: "paid-service", Question: "Pay for the cache?",
		Options: []factory.AndonOption{{ID: "pay"}, {ID: "stop"}}})
	if err != nil {
		t.Fatal(err)
	}
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	got := Build(s, Settings{})
	if len(got.Approvals) != 2 || got.Approvals[0].ID != older.ID || got.Approvals[1].ID != newer.ID {
		t.Fatalf("approvals: %+v", got.Approvals)
	}
	a := got.Approvals[0]
	if a.Question != "Pay for the API?" || a.Kind != "decision" || a.Item != story.ID || a.Role != "operator" ||
		len(a.Options) != 2 || a.Options[0] != "pay" || a.Screening == nil || a.Screening.Verdict != "forward" || a.Screening.Screener != "unscreened" {
		t.Fatalf("row: %+v", a)
	}
	if mine := Build(s, Settings{Mine: "bob"}); len(mine.Approvals) != 2 || mine.View != "mine" {
		t.Fatalf("mine: %+v %s", mine.Approvals, mine.View)
	}
	if err := f.AddPrincipal("bob", "claude", kernel.Principal{Roles: []string{"developer"}}); err != nil {
		t.Fatal(err)
	}
	s, err = f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	if hidden := Build(s, Settings{Mine: "claude"}); len(hidden.Approvals) != 0 {
		t.Fatalf("developer mine view: %+v", hidden.Approvals)
	}
}
