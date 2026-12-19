package kernel

import "testing"

func TestAC1AnApprovalGateReviewsOnlyWhenItNamesASkillAndNoJudgeSharesItsStation(t *testing.T) {
	var p Process
	p.Gates = map[string]Gate{
		"cold-review": {Kind: "judge", Skill: "code-review"},
		"approve":     {Kind: "approval", Skill: "approve"},
		"role-only":   {Kind: "approval", Role: "reviewer"},
	}
	for _, c := range []struct {
		gate  string
		gates []string
		want  bool
	}{
		{"approve", []string{"approve"}, true},
		{"approve", []string{"cold-review", "approve"}, false},
		{"role-only", []string{"role-only"}, false},
		{"cold-review", []string{"cold-review"}, false},
	} {
		if got := p.ReviewingApproval(Station{Gates: c.gates}, p.Gates[c.gate]); got != c.want {
			t.Errorf("AC1: %s on %v reviews %v, want %v", c.gate, c.gates, got, c.want)
		}
	}
}
