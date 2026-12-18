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

func TestAssessAC8AGarbledApprovalRiskLineIsHighestAndTheVerdictStillParses(t *testing.T) {
	for _, raw := range []string{
		"RISK\nAPPROVED\n",
		"RISK: normal ok\nAPPROVED\n",
		"risk normal ok\nAPPROVED\n",
		"RISK normal\nAPPROVED\n",
		"RISK normal ok\n\nAPPROVED\n",
		"\nRISK extreme ok\nAPPROVED\n",
	} {
		body, v := splitApprovalRisk([]byte(raw), riskSkill)
		if _, err := parseVerdict(body, nil); err != nil {
			t.Errorf("%q: the verdict after the RISK line did not parse: %v (%q)", raw, err, body)
		}
		if raw == "RISK normal ok\n\nAPPROVED\n" {
			if v.Level != "normal" || v.Defect != "" {
				t.Errorf("%q: %+v", raw, v)
			}
			continue
		}
		if v.Level != "high" || v.Defect == "" || v.Rank != 1 {
			t.Errorf("%q: %+v", raw, v)
		}
	}
}

func TestAssessAC8ThePointerContractAsksForTheRiskLine(t *testing.T) {
	if c := approvalContract("approval", riskSkill); !strings.Contains(c, "RISK LEVEL REASON") || !strings.Contains(c, "normal, high") {
		t.Fatalf("%s", c)
	}
	if approvalContract("judge", kernel.SkillRisk{}) != verdictContract {
		t.Fatal("a skill without levels changed the contract")
	}
}
