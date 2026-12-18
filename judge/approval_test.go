package judge

import (
	"errors"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
)

func TestAC1AnApprovalNamesEvidenceForEveryFrozenCriterionInOrder(t *testing.T) {
	item := &factory.Item{Criteria: []factory.Criterion{{ID: "AC1", Text: "a"}, {ID: "AC2", Text: "b"}}}
	exists := func(ref string) error {
		if strings.Contains(ref, "missing") {
			return errors.New("does not exist")
		}
		return nil
	}
	_, ev, err := parseApproval([]byte("APPROVED\nAC1 gate:unit passes\nAC2 cmd/x.go:3\n"), nil, item, exists)
	if err != nil || len(ev) != 2 || ev[0] != (factory.CriterionEvidence{ID: "AC1", Evidence: "gate:unit passes"}) || ev[1].Evidence != "cmd/x.go:3" {
		t.Fatalf("valid approval: %+v %v", ev, err)
	}
	for _, raw := range []string{
		"APPROVED\n",
		"APPROVED\nAC1 gate:unit\n",
		"APPROVED\nAC2 gate:unit\nAC1 gate:unit\n",
		"APPROVED\nAC1 gate:unit\nAC2 missing.go:1\n",
		"APPROVED\nAC1 gate:unit\nAC2 gate:unit\nAC3 gate:unit\n",
		"APPROVED\nAC1\nAC2 gate:unit\n",
	} {
		if _, _, err := parseApproval([]byte(raw), nil, item, exists); err == nil {
			t.Fatalf("invalid approval accepted: %q", raw)
		}
	}
	findings, ev, err := parseApproval([]byte("CHANGES_REQUESTED\nacceptance-unmet a.go:1 AC1 introduced not met\n"), nil, item, exists)
	if err != nil || len(findings) != 1 || ev != nil {
		t.Fatalf("a rejection: %+v %+v %v", findings, ev, err)
	}
	if _, ev, err := parseApproval([]byte("APPROVED"), nil, &factory.Item{}, exists); err != nil || len(ev) != 0 {
		t.Fatalf("an unshaped story's approval: %v", err)
	}
}

func TestAC1EvidenceLocationsParse(t *testing.T) {
	for ref, want := range map[string]bool{"a/b.go:12": true, "a.go:0": false, "a.go": false, ":3": false, "a.go:x": false} {
		if _, _, ok := splitLocation(ref); ok != want {
			t.Fatalf("%s: %v", ref, ok)
		}
	}
}
