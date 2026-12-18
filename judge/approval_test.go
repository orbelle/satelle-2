package judge

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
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

func TestAC1FileEvidenceCountsEveryLineAndAGateMustHaveAResultNotItsOwnNorAWait(t *testing.T) {
	dir := t.TempDir()
	run := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-c", "user.name=Test", "-c", "user.email=test@example.org"}, args...)...)
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatal(err, string(out))
		}
		return strings.TrimSpace(string(out))
	}
	run("init", "-q", "-b", "main")
	run("commit", "-q", "--allow-empty", "-m", "base")
	base := run("rev-parse", "HEAD")
	for name, text := range map[string]string{"empty.go": "", "padded.go": "\n\npackage x\n\n\n", "unterminated.go": "a\nb"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	run("add", ".")
	run("commit", "-q", "-m", "change")
	rev := run("rev-parse", "HEAD")
	past := func(c factory.CheckResult) factory.Event {
		body, err := json.Marshal(c)
		if err != nil {
			t.Fatal(err)
		}
		return factory.Event{Operation: factory.OpGateResult, Subject: "sto_1", Evidence: string(body)}
	}
	state := &factory.State{Items: map[string]*factory.Item{}, Events: []factory.Event{
		past(factory.CheckResult{Gate: "approve", Kind: "approval", Revision: rev, Result: "wait"}),
		past(factory.CheckResult{Gate: "approve", Kind: "approval", Revision: rev, Result: "reject"}),
		past(factory.CheckResult{Gate: "review", Kind: "approval", Revision: rev, Result: "wait"}),
		past(factory.CheckResult{Gate: "cold", Kind: "approval", Revision: rev, Result: "pass"}),
	}}
	x := &suite{state: state, item: &factory.Item{ID: "sto_1"}}
	r := &review{result: factory.CheckResult{Gate: "approve", Kind: "approval", Revision: rev, Base: base},
		checks: []factory.CheckResult{{Gate: "unit", Kind: "check", Revision: rev, Result: "pass"}, {Gate: "lint", Kind: "check", Revision: rev, Result: "wait"}}}
	check := x.evidence(dir, r)
	for ref, ok := range map[string]bool{
		"empty.go:1": false, "padded.go:1": true, "padded.go:5": true, "padded.go:6": false,
		"unterminated.go:2": true, "unterminated.go:3": false,
		"gate:unit": true, "gate:approve": false, "gate:review": false, "gate:lint": false, "gate:cold": true,
	} {
		if err := check(ref); (err == nil) != ok {
			t.Fatalf("%s: %v, want valid %v", ref, err, ok)
		}
	}
}
