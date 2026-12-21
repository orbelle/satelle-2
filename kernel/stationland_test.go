package kernel

import (
	"fmt"
	"strings"
	"testing"
)

func landStationErrors(p Process) Diagnostics {
	var out Diagnostics
	for _, d := range p.Diagnose(nil).Errors() {
		if strings.Contains(fmt.Sprint(d), `stations["land"]`) {
			out = append(out, d)
		}
	}
	return out
}

func landActionProcess(land Station) Process {
	return Process{
		Repository: Repository{Name: "demo", Members: map[string]Member{"self": {Commands: map[string]string{"land": "sh land.sh"}}}},
		Workflows: map[string]Flow{"substrate": {Name: "substrate", Kind: "story", Prefix: "sto", Version: 1, Start: "code", Stations: map[string]Station{
			"code":  {Wait: "rework", Next: "land"},
			"land":  land,
			"apply": {Action: "apply", Next: "done"},
			"done":  {Terminal: true},
		}}},
	}
}

func TestAC1ALandActionOutsideATrainFollowedByApplyValidates(t *testing.T) {
	for name, land := range map[string]Station{
		"without return": {Action: "land", Command: "land", Next: "apply"},
		"with return":    {Action: "land", Command: "land", Failure: "code", Rounds: 2, Next: "apply"},
	} {
		t.Run(name, func(t *testing.T) {
			if errs := landStationErrors(landActionProcess(land)); len(errs) > 0 {
				t.Fatalf("a land station outside a train failed validation: %v", errs)
			}
		})
	}
}

func TestAC1ALandActionOutsideATrainIsRefusedWhenItCannotLandTheControlRepository(t *testing.T) {
	for name, tc := range map[string]struct {
		land Station
		want string
	}{
		"not followed by apply": {Station{Action: "land", Command: "land", Next: "done"}, `land station "land" stands outside a train and is followed by "done", which is not an apply station`},
		"no command":            {Station{Action: "land", Next: "apply"}, `land station "land" names no command`},
		"gates":                 {Station{Action: "land", Command: "land", Gates: []string{"unit"}, Next: "apply"}, `outside a train takes no agent, task, worktree or gates`},
		"return without rounds": {Station{Action: "land", Command: "land", Failure: "code", Next: "apply"}, `declares return "code" without positive rounds`},
	} {
		t.Run(name, func(t *testing.T) {
			requireDiagnostics(t, landStationErrors(landActionProcess(tc.land)), tc.want)
		})
	}
}
