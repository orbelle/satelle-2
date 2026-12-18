package integration

import (
	"strings"
	"testing"
)

const applyWaitWorkflow = `name = "delivery"
kind = "story"
prefix = "sto"
version = 1
start = "code"

[stations]
code = { role = "developer", task = "code", worktree = true, next = "update" }
update = { command = "unit", next = "apply" }
apply = { action = "apply", next = "done" }
done = { terminal = true }
`

func TestAC3TheDriversWaitAtAnApplyStationNamesTheOrchestratorsAndTheOwnersCommand(t *testing.T) {
	t.Parallel()
	x := rebaseRepoWith(t, applyWaitWorkflow, nil, nil)
	id, rev := x.coded("a process change", map[string]string{"change.txt": "x\n"})
	if err := x.f.RecordLanding("bob", id, 0, rev); err != nil {
		t.Fatal(err)
	}
	x.sweep()
	it := x.state().Items[id]
	if it.Station != "apply" || it.CheckWait == nil {
		t.Fatalf("AC3: %s at %s with wait %+v\n%s", id, it.Station, it.CheckWait, x.log)
	}
	cause := it.CheckWait.Cause
	for _, want := range []string{"an orchestrator", "a person with role owner", "SATELLE_ITEM=" + id + " satelle policy apply " + rev + " --when-clear"} {
		if !strings.Contains(cause, want) {
			t.Errorf("AC3: the wait %q does not name %q", cause, want)
		}
	}
}
