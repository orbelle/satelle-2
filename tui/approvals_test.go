package tui

import (
	"slices"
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
	lines := Render(frame.Build(s, frame.Settings{}), View{Requests: true, Detail: true}, 80, 24)
	text := strings.Join(lines, "\n")
	for _, want := range []string{asked.ID, "Pay for the API?", "satelle answer " + asked.ID + " ANSWER", "pay | stop", "forward unscreened"} {
		if !strings.Contains(text, want) {
			t.Fatalf("missing %q:\n%s", want, text)
		}
	}
}

func TestAC2TheRequestsTabWrapsTheSelectedActToTheWidthSoEveryArgumentShows(t *testing.T) {
	act := []string{"principal", "add", "driver", "--kind", "agent", "--roles", "driver,reviewer,orchestrator", "--why", "the-last-argument"}
	f := frame.Frame{Approvals: []frame.Approval{{ID: "req_1", Kind: "action", Item: "sto_1", Question: "Grant the driver?",
		Why: "only the owner grants a role", Act: act}}}
	const width = 40
	lines := Render(f, View{Requests: true}, width, 40)
	text := strings.Join(lines, "")
	start := slices.IndexFunc(lines, func(l string) bool { return strings.HasPrefix(l, "Act: ") })
	if start < 0 {
		t.Fatalf("AC2: no Act line:\n%s", strings.Join(lines, "\n"))
	}
	end := slices.IndexFunc(lines, func(l string) bool { return strings.HasPrefix(l, "Keys: ") })
	if end < start {
		t.Fatalf("AC2: no Keys line after the act:\n%s", strings.Join(lines, "\n"))
	}
	for _, line := range lines[start : end+1] {
		if len([]rune(line)) > width || strings.HasSuffix(line, "~") {
			t.Fatalf("AC2: line %q is clipped at width %d", line, width)
		}
	}
	if joined := strings.ReplaceAll(text, " ", ""); !strings.Contains(joined, strings.ReplaceAll("satelle "+strings.Join(act, " "), " ", "")) {
		t.Fatalf("AC2: the act is not shown whole:\n%s", strings.Join(lines, "\n"))
	}
}
