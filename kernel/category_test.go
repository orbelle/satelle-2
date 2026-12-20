package kernel

import (
	"slices"
	"strings"
	"testing"
)

func categoryFlow(category string) Flow {
	return Flow{Name: "delivery", Kind: "story", Prefix: "sto", Version: 1, Start: "backlog", Stations: map[string]Station{
		"backlog": {Next: "done", Category: category}, "done": {Terminal: true, Category: CategoryRelease}}}
}

func TestAC1ValidateAcceptsTheEightFlowCategoriesAndRejectsAnyOther(t *testing.T) {
	want := []string{"backlog", "plan", "code", "test", "approved", "merge", "integration test", "release"}
	if !slices.Equal(FlowCategories, want) {
		t.Fatalf("AC1: categories %q, want %q", FlowCategories, want)
	}
	for _, category := range want {
		if ds := Diagnose("delivery.toml", categoryFlow(category)); len(ds) != 0 {
			t.Fatalf("AC1: category %q refused: %v", category, ds)
		}
	}
	for _, category := range []string{"deploy", "Backlog", "integration-test", " code"} {
		errs := Diagnose("delivery.toml", categoryFlow(category)).Errors()
		if len(errs) != 1 || errs[0].Location != `flow.stations["backlog"].category` || !strings.Contains(errs[0].Message, "unknown category") ||
			!strings.Contains(errs[0].Suggestion, "backlog, plan, code, test, approved, merge, integration test, release") {
			t.Fatalf("AC1: category %q gives %v", category, errs)
		}
	}
}

func TestAC2StationsWithoutACategoryTakeTheirActionsDefaultAndValidateReportsThemAsAnAdvisory(t *testing.T) {
	delivery := Flow{Name: "delivery", Kind: "story", Prefix: "sto", Version: 1, Start: "backlog", Stations: map[string]Station{
		"backlog":  {Next: "plan"},
		"plan":     {Agent: "claude", Role: "developer", Next: "code"},
		"code":     {Agent: "claude", Role: "developer", Worktree: true, Next: "unit"},
		"unit":     {Gates: []string{"unit"}, Failure: "code", Rounds: 2, Next: "update"},
		"update":   {Action: "rebase", Next: "approved"},
		"approved": {Wait: "candidate", Next: "done"},
		"done":     {Terminal: true},
	}}
	train := Flow{Name: "release", Kind: "candidate", Prefix: "cnd", Version: 1, Start: "approved-prs", Stations: map[string]Station{
		"approved-prs":      {Action: "select", Next: "merge-candidate"},
		"merge-candidate":   {Action: "merge", Next: "integration-tests"},
		"integration-tests": {Action: "isolate", Next: "release"},
		"release":           {Action: "land", Next: "publish"},
		"publish":           {Action: "run", Command: "publish", Next: "announce", Category: CategoryRelease},
		"announce":          {Action: "run", Command: "announce", Next: "done"},
		"done":              {Terminal: true},
	}}
	for flow, want := range map[*Flow]map[string]string{
		&delivery: {"backlog": "backlog", "plan": "plan", "code": "code", "unit": "test", "update": "test", "approved": "approved", "done": "release"},
		&train:    {"approved-prs": "approved", "merge-candidate": "merge", "integration-tests": "integration test", "release": "release", "publish": "release", "announce": "release", "done": "release"},
	} {
		for station, category := range want {
			if got := flow.Category(station); got != category {
				t.Errorf("AC2: %s/%s takes %q, want %q", flow.Name, station, got, category)
			}
		}
	}
	substrate := Flow{Name: "substrate", Kind: "story", Prefix: "sto", Version: 1, Start: "propose", Stations: map[string]Station{
		"propose": {Agent: "claude", Role: "developer", Next: "land"},
		"land":    {Command: "land", Next: "apply"},
		"apply":   {Action: "apply", Next: "done"},
		"check":   {Command: "check", Next: "done"},
		"done":    {Terminal: true},
	}}
	for station, category := range map[string]string{"propose": "plan", "land": "release", "apply": "release", "check": "test", "done": "release"} {
		if got := substrate.Category(station); got != category {
			t.Errorf("AC2: substrate/%s takes %q, want %q", station, got, category)
		}
	}
	p := Process{Workflows: map[string]Flow{"delivery": delivery, "release": train}}
	var advisories []Diagnostic
	for _, d := range p.Diagnose(nil) {
		if d.Code() == "default-category" {
			advisories = append(advisories, d)
		}
	}
	if len(advisories) != 2 {
		t.Fatalf("AC2: default-category advisories %v", advisories)
	}
	for _, d := range advisories {
		if d.Severity != SeverityWarning || d.Location != "stations.category" || d.Key() != "default-category@"+d.File+":stations.category" {
			t.Fatalf("AC2: advisory %+v", d)
		}
	}
	got := advisories[0].Message + "\n" + advisories[1].Message
	for _, want := range []string{`7 stations declare no category`, `backlog "backlog"`, `plan "plan"`, `code "code"`, `unit "test"`, `update "test"`,
		`approved "approved"`, `6 stations declare no category`, `approved-prs "approved"`, `merge-candidate "merge"`,
		`integration-tests "integration test"`, `release "release"`, `announce "release"`} {
		if !strings.Contains(got, want) {
			t.Errorf("AC2: the advisories lack %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "publish") {
		t.Errorf("AC2: a declared category is reported as a default:\n%s", got)
	}
	for name, st := range delivery.Stations {
		st.Category = delivery.Category(name)
		delivery.Stations[name] = st
	}
	for _, d := range (Process{Workflows: map[string]Flow{"delivery": delivery}}).Diagnose(nil) {
		if d.Code() == "default-category" {
			t.Fatalf("AC2: declared categories still advised: %v", d)
		}
	}
}
