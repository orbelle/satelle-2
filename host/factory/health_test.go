package factory_test

import (
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
)

func TestTheLaterOfTwoLimitsStands(t *testing.T) {
	now := time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)
	a := factory.Agent{Program: "claude", Model: "m", Limit: engine.Duration(30 * time.Minute)}
	soon, late := now.Add(time.Hour), now.Add(2*time.Hour)
	for _, c := range []struct {
		kept, ledger time.Time
		reason       string
	}{{late, soon, "kept"}, {soon, late, "ledger"}} {
		kept := factory.ResultOf("coder", a, engine.Report{Verdict: engine.Cannot, Reason: "kept", Limit: &engine.Limit{Until: c.kept}}, now)
		if n := factory.StateOf("coder", a, kept, engine.Limit{Until: c.ledger, Reason: "ledger"}, now); n.State != cloud.AtLimit || !n.Until.Equal(late) || n.Reason != c.reason {
			t.Errorf("of %v and %v this stands: %+v", c.kept, c.ledger, n)
		}
	}
}

func TestAnOldAnswerOfAnAgentIsShownAsNotChecked(t *testing.T) {
	start := time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)
	a := factory.Agent{Program: "claude", Model: "m", Limit: engine.Duration(30 * time.Minute)}
	passed := factory.ResultOf("coder", a, engine.Report{Verdict: engine.Passed, Reason: "ok"}, start)
	failed := factory.ResultOf("coder", a, engine.Report{Verdict: engine.Cannot, Reason: "no sign-in"}, start)
	limited := factory.ResultOf("coder", a, engine.Report{Verdict: engine.Cannot, Reason: "enough", Limit: &engine.Limit{Until: start.Add(time.Hour)}}, start)
	const good, bad = 12*time.Hour + 30*time.Minute, time.Hour
	for _, c := range []struct {
		name    string
		kept    cloud.Agent
		after   time.Duration
		state   string
		reason  string
		checked time.Time
	}{
		{"works", passed, time.Minute, cloud.Working, "", start},
		{"works, at the last moment", passed, good - 1, cloud.Working, "", start},
		{"an old result", passed, good, cloud.Unchecked, "", start},
		{"failed", failed, time.Minute, cloud.Failing, "no sign-in", start},
		{"failed, at the last moment", failed, bad - 1, cloud.Failing, "no sign-in", start},
		{"an old failure", failed, bad, cloud.Unchecked, "", start},
		{"not checked yet", cloud.Agent{}, time.Minute, cloud.Unchecked, "", time.Time{}},
		{"a limit that has ended", limited, time.Hour, cloud.Unchecked, "", start},
	} {
		n := factory.StateOf("coder", a, c.kept, engine.Limit{}, start.Add(c.after))
		if n.State != c.state || n.Reason != c.reason || !n.Checked.Equal(c.checked) || !n.Until.IsZero() {
			t.Errorf("%s: %+v", c.name, n)
		}
	}
}
