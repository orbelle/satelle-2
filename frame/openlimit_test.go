package frame_test

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/frame"
	"github.com/orbelle/satelle/v2/internal/flowfixture"
	"github.com/orbelle/satelle/v2/tui"
)

func TestAC1StatusShowsTheLimitInForceHowItWasComputedAndTheCount(t *testing.T) {
	now := time.Now().UTC()
	s := flowfixture.Ledger(now, "", "", 1)
	s.Policy.OpenDays = 14
	f := frame.Build(s, frame.Settings{Now: now})
	data, err := json.Marshal(f)
	if err != nil {
		t.Fatal(err)
	}
	var j struct {
		Flow struct {
			Open    int                      `json:"open"`
			Limit   int                      `json:"limit"`
			InForce factory.OpenLimitInForce `json:"limit_in_force"`
			Roles   []string                 `json:"over_limit_roles"`
		} `json:"flow"`
	}
	if err := json.Unmarshal(data, &j); err != nil {
		t.Fatal(err)
	}
	want := factory.OpenLimitInForce{Limit: 4, Floor: 1, Days: 14, Done: 2, Scaled: 4}
	if j.Flow.Open != 1 || j.Flow.Limit != 4 || j.Flow.InForce != want || strings.Join(j.Flow.Roles, ",") != "owner,operator" {
		t.Fatalf("AC1: status --json flow %+v, want limit 4 in force as %+v", j.Flow, want)
	}
	text := strings.ReplaceAll(strings.Join(tui.Status(f, 400), "\n"), "\n      ", " ")
	line := "open work: 1 of 4 not started (limit in force: the larger of [flow] open_limit 1 and open_days 14 times 2 stories done in the last 7 days / 7 (4)), below the limit"
	if !strings.Contains(text, line) {
		t.Fatalf("AC1: status lacks %q:\n%s", line, text)
	}
	s.Policy.OpenDays = 3
	f = frame.Build(s, frame.Settings{Now: now})
	text = strings.Join(tui.Status(f, 400), "\n")
	if !strings.Contains(text, "1 of 1 not started (limit in force: the larger of [flow] open_limit 1 and open_days 3 times 2 stories done in the last 7 days / 7 (1)), at the limit: an agent's story new waits unconfirmed for role owner or operator") {
		t.Fatalf("AC1: status at the limit:\n%s", text)
	}
}
