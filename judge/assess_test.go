package judge

import (
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/kernel"
)

var riskSkill = kernel.SkillRisk{Levels: []string{"normal", "high"}, Factors: []string{"blast", "testing"}}

func TestAssessAC4AVerdictRecordsLevelFactorsAndFindings(t *testing.T) {
	v, findings := parseAssessment([]byte("RISK normal contained change\nblast normal one package\ntesting normal unit tests beside it\nFINDING keep the CLI flag out\n"), riskSkill)
	if v.Level != "normal" || v.Reason != "contained change" || v.Defect != "" || len(v.Factors) != 2 || v.Factors[1].Reason != "unit tests beside it" {
		t.Fatalf("%+v", v)
	}
	if len(findings) != 1 || findings[0] != "keep the CLI flag out" {
		t.Fatalf("findings %v", findings)
	}
}

func TestAssessAC5ADefectiveVerdictIsTheHighestDeclaredLevel(t *testing.T) {
	for name, raw := range map[string]string{
		"no RISK line":       "blast normal a\ntesting normal b\n",
		"undeclared level":   "RISK medium\nblast normal a\ntesting normal b\n",
		"undeclared factor":  "RISK normal\nblast normal a\ntesting normal b\nreach normal c\n",
		"missing factor":     "RISK normal\nblast normal a\n",
		"garbled text":       "RISK normal\nblast normal a\ntesting normal b\n???\n",
		"factor level wrong": "RISK normal\nblast low a\ntesting normal b\n",
		"binary":             "RISK normal\x00",
	} {
		v, _ := parseAssessment([]byte(raw), riskSkill)
		if v.Level != "high" || v.Defect == "" {
			t.Errorf("%s: %+v", name, v)
		}
	}
}

func TestAssessAC8ApprovalRiskLineDecidesAndAMissingOneIsHighest(t *testing.T) {
	body, v := splitApprovalRisk([]byte("RISK normal tested in depth\nAPPROVED\n"), riskSkill)
	if v == nil || v.Level != "normal" || v.Reason != "tested in depth" || v.Defect != "" || strings.TrimSpace(string(body)) != "APPROVED" {
		t.Fatalf("%+v %q", v, body)
	}
	if f, err := parseVerdict(body, nil); err != nil || len(f) != 0 {
		t.Fatalf("verdict after the RISK line: %v %v", f, err)
	}
	body, v = splitApprovalRisk([]byte("APPROVED\n"), riskSkill)
	if v.Level != "high" || v.Defect != "no RISK line" || string(body) != "APPROVED\n" {
		t.Fatalf("%+v %q", v, body)
	}
	if _, v = splitApprovalRisk([]byte("RISK extreme\nAPPROVED"), riskSkill); v.Level != "high" || v.Defect == "" {
		t.Fatalf("%+v", v)
	}
	if body, v = splitApprovalRisk([]byte("APPROVED"), kernel.SkillRisk{}); v != nil || string(body) != "APPROVED" {
		t.Fatalf("a skill without levels changed the verdict: %+v", v)
	}
}
