package kernel

import (
	"strings"
	"testing"
)

func publishProcess(stations map[string]Station) Process {
	p := Process{Workflows: map[string]Flow{"publish": {Name: "publish", Kind: "publish", Prefix: "pub", Version: 1, Start: "regression", Stations: stations}}}
	p.Name, p.Members = "demo", map[string]Member{"self": {Origin: "git@github.com:me/app.git"}}
	return p
}

func publishStations() map[string]Station {
	return map[string]Station{
		"regression": {Action: "run", Actions: "regression.yml", Next: "publish"},
		"publish":    {Action: "run", Actions: "release.yml", Next: "update"},
		"update":     {Action: "update", Next: "done"},
		"done":       {Terminal: true},
	}
}

func messages(ds Diagnostics) string {
	var out []string
	for _, d := range ds.Errors() {
		out = append(out, d.Location+": "+d.Message)
	}
	return strings.Join(out, "\n")
}

func TestAC1ARunStationNamingAGitHubActionsWorkflowValidatesOnAnyWorkflow(t *testing.T) {
	if got := messages(publishProcess(publishStations()).Diagnose(nil)); got != "" {
		t.Fatalf("AC1: a publish workflow of run and update stations: %s", got)
	}
	for name, st := range map[string]Station{
		"command": {Action: "run", Actions: "regression.yml", Command: "publish", Next: "done"},
		"gates":   {Action: "run", Actions: "regression.yml", Gates: []string{"verify"}, Next: "done"},
		"agent":   {Action: "run", Actions: "regression.yml", Agent: "claude", Next: "done"},
		"next":    {Action: "run", Actions: "regression.yml", Next: "nowhere"},
		"shell":   {Action: "run", Actions: "regression.yml; rm -rf /", Next: "done"},
		"action":  {Action: "", Actions: "regression.yml", Next: "done"},
	} {
		stations := publishStations()
		stations["regression"] = st
		if got := messages(publishProcess(stations).Diagnose(nil)); !strings.Contains(got, `stations["regression"]`) {
			t.Errorf("AC1: a run station with a bad %s validates: %q", name, got)
		}
	}
	stations := publishStations()
	stations["update"] = Station{Action: "update", Gates: []string{"verify"}, Next: "done"}
	if got := messages(publishProcess(stations).Diagnose(nil)); !strings.Contains(got, "update station") {
		t.Fatalf("AC4: an update station with gates validates: %q", got)
	}
}

func TestAC6TheGuardRefusesDispatchingRegressionOrReleaseAndSatelleUpdateNamingThePublishWorkflow(t *testing.T) {
	p := publishProcess(publishStations())
	for command, station := range map[string]string{
		"gh workflow run regression.yml --ref main -f commit=abc":          "regression",
		"gh workflow run Regression":                                       "regression",
		"cd /x && gh workflow run --repo me/app release.yml -f commit=abc": "publish",
		"GH_TOKEN=x gh -R me/app workflow run \"Release\"":                 "publish",
		"gh workflow run .github/workflows/release.yml":                    "publish",
		"satelle update":                                               "update",
		"\"$SATELLE_BIN\" update --to 2.2.191":                         "update",
		"/usr/local/bin/satelle -root /f update":                       "update",
		"~/.local/bin/satelle-2 update":                                "update",
		"echo start; env SATELLE_X=1 satelle update && satelle status": "update",
	} {
		g, ok := p.GuardedPublish(command)
		if !ok || g.Workflow != "publish" || g.Station != station {
			t.Errorf("AC6: %q is not refused at station %s of workflow publish: %+v %v", command, station, g, ok)
			continue
		}
		if !strings.Contains(g.Reason(), "workflow publish") || !strings.Contains(g.Instead(), "workflow publish") {
			t.Errorf("AC6: the refusal of %q does not name the publish workflow: %s / %s", command, g.Reason(), g.Instead())
		}
	}
	for _, command := range []string{
		"gh workflow run platforms.yml",
		"gh run list --workflow regression.yml",
		"gh workflow view release.yml",
		"satelle update --check",
		"satelle status",
		"git commit -m 'satelle update'",
		"echo gh workflow run release.yml",
	} {
		if g, ok := p.GuardedPublish(command); ok {
			t.Errorf("AC6: %q is refused as %+v", command, g)
		}
	}
	if _, ok := (Process{}).GuardedPublish("gh workflow run release.yml"); ok {
		t.Fatal("AC6: a factory with no publish workflow refuses gh workflow run")
	}
}
