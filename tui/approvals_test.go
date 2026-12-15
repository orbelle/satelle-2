package tui

import (
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/frame"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/kernel"
)

func TestApprovalsViewShowsTheAnswerCommand(t *testing.T) {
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
	}{"paid-service": {Mode: "decision", Role: "operator", Version: 1}}
	rev := "1111111111111111111111111111111111111111"
	if _, err := f.ApplyPolicy("bob", "", func(kernel.Authority, string) (kernel.Process, string, error) {
		return p, rev, nil
	}); err != nil {
		t.Fatal(err)
	}
	asked, err := f.Ask("bob", factory.AskFile{Kind: "decision", Policy: "paid-service", Question: "Pay for the API?",
		Options: []factory.AndonOption{{ID: "pay", Label: "Pay"}, {ID: "stop", Label: "Stop"}}})
	if err != nil {
		t.Fatal(err)
	}
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	lines := Render(frame.Build(s, frame.Settings{}), View{Approvals: true, Detail: true}, 80, 24)
	text := strings.Join(lines, "\n")
	for _, want := range []string{asked.ID, "Pay for the API?", "satelle answer " + asked.ID + " ANSWER", "pay | stop", "forward unscreened"} {
		if !strings.Contains(text, want) {
			t.Fatalf("missing %q:\n%s", want, text)
		}
	}
}
