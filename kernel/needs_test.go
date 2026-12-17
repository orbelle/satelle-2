package kernel

import (
	"slices"
	"strings"
	"testing"
)

func needsProcess(needs map[string][]string) Process {
	return Process{GateDeclarations: GateDeclarations{
		Gates: map[string]Gate{
			"script-safety": {Kind: "check", Command: "script-safety"},
			"lint":          {Kind: "check", Command: "lint"},
		},
		Needs: needs,
	}}
}

func TestAC3NeedsNamingAnUndeclaredGateIsRefused(t *testing.T) {
	ds := needsProcess(map[string][]string{"script-safty": {"shellcheck"}}).diagnoseNeeds()
	requireDiagnostics(t, ds, `needs names undeclared gate "script-safty"`)
	if !ds.HasErrors() || ds[0].File != gateFile || ds[0].Location != "needs.script-safty" {
		t.Fatalf("diagnostic: %+v", ds)
	}
}

func TestAC3NeedsOfDeclaredGatesValidate(t *testing.T) {
	if ds := needsProcess(map[string][]string{"script-safety": {"shellcheck"}, "lint": {"shellcheck", "/usr/bin/jq"}}).diagnoseNeeds(); len(ds) != 0 {
		t.Fatalf("valid needs refused: %v", ds)
	}
}

func TestAC3NeedsRefusesAnEmptyListAndAProgramThatIsNotOneWord(t *testing.T) {
	ds := needsProcess(map[string][]string{"lint": {}, "script-safety": {"shellcheck -x", ""}}).diagnoseNeeds()
	requireDiagnostics(t, ds, "empty needs list", `invalid program "shellcheck -x"`, `invalid program ""`)
	if len(ds) != 3 {
		t.Fatalf("diagnostics: %v", ds)
	}
}

func TestAC1ProgramsNeededNamesEveryGateOfAProgram(t *testing.T) {
	got := needsProcess(map[string][]string{"script-safety": {"shellcheck"}, "lint": {"shellcheck", "jq", "jq"}}).ProgramsNeeded()
	if g := strings.Join(got["shellcheck"], ","); g != "lint,script-safety" {
		t.Fatalf("shellcheck needed by %q", g)
	}
	if !slices.Equal(got["jq"], []string{"lint"}) || len(got) != 2 {
		t.Fatalf("programs: %v", got)
	}
}
