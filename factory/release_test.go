package factory

import "testing"

func TestAC1ReleaseCommandFollowsTheHoldNotItsRecoveryText(t *testing.T) {
	at := func(station, obligation, evidence string) *Item {
		return &Item{ID: "sto_1", Kind: StoryKind, Station: station,
			Hold: &Hold{Station: station, Obligation: obligation, Evidence: evidence, Recovery: "prose that ends with satelle unpark sto_1"}}
	}
	resume, unpark := "satelle resume sto_1 --why REASON", "satelle unpark sto_1 --why REASON"
	candidate := at("check", "gate-failed", `{"cause":"gate-failed"}`)
	candidate.Kind, candidate.Train = "candidate", &Train{}
	for name, c := range map[string]struct {
		it   *Item
		want string
	}{
		"parked":         {at("code", Parked, "later"), unpark},
		"not-built":      {at("code", NotBuilt, "x is not built"), unpark},
		"launch":         {at("code", LaunchFailed, `{"cause":"launch"}`), unpark},
		"infrastructure": {at("code", Infrastructure, `{"cause":"infrastructure"}`), unpark},
		"containment":    {at("code", Containment, `{"cause":"containment"}`), unpark},
		"candidate":      {candidate, unpark},
		"inbox-rounds":   {at("", InboxRounds, `{"cause":"inbox-rounds"}`), resume},
		"rounds":         {at("code", "unit", `{"cause":"rounds"}`), resume},
		"abandoned":      {at("code", ResumeAbandoned, ""), resume},
		"process":        {at("code", "approval", `{"cause":"process"}`), resume},
		"neither":        {at("code", "gate-failed", `{"cause":"gate-failed"}`), ""},
		"not held":       {&Item{ID: "sto_1", Kind: StoryKind, Station: "code"}, ""},
	} {
		if got := ReleaseCommand(c.it); got != c.want {
			t.Errorf("AC1: %s: %q, want %q", name, got, c.want)
		}
	}
}
