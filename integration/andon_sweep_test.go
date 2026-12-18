package integration

import (
	"path/filepath"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/internal/testutil"
)

func TestTransitionsAC2TheSweepSkipsAnItemWaitingOnARequestUntilItIsAnswered(t *testing.T) {
	t.Parallel()
	x := driverRepo(t, false)
	writeFile(t, filepath.Join(x.project, "requests.toml"), "[policies]\npaid-service = { mode = \"decision\", role = \"operator\", version = 1 }\n")
	commit(t, x.repo, "andon")
	x.c.expect(0, x.repo, "policy", "apply", "main")
	id := x.story(t, "waits on a person", "")
	ask := filepath.Join(testutil.TempDir(t), "ask.toml")
	writeFile(t, ask, `kind = "decision"
policy = "paid-service"
question = "Pay for the lookup API?"
why_unsettled = "The free tier is not enough."
[[options]]
id = "pay"
label = "Pay"
consequence = "About USD 40 a month."
[[options]]
id = "stop"
label = "Stop"
consequence = "Acceptance 2 stays unmet."
`)
	req := firstLine(x.c.expect(0, x.repo, "ask", "--file", ask, "--item", id))
	for range 2 {
		x.serve(t)
		s := snapshotOf(t, x.project)
		if n := claimsOf(s, id); n != 0 {
			t.Fatalf("the sweep claimed %s %d times while it waits on %s", id, n, req)
		}
		if w := s.Items[id].CheckWait; w == nil || w.Gate != "andon" || w.Cause != req {
			t.Fatalf("the andon wait ended without an answer: %+v", w)
		}
	}
	x.c.expectTTY(0, x.repo, "answer", req, "pay")
	s, log := x.until(t, 6, func(s *factory.State) bool { return claimsOf(s, id) > 0 })
	if it := s.Items[id]; it.CheckWait != nil && it.CheckWait.Gate == "andon" {
		t.Fatalf("still waiting after the answer: %+v\n%s", it.CheckWait, log)
	}
}
