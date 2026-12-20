package policy

import (
	"io/fs"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/orbelle/satelle/v2/kernel"
)

func TestAC2ThePublishPackRunsRegressionPublishVerifyAndUpdateInThatOrder(t *testing.T) {
	auth := kernel.Authority{
		"claude": {Roles: []string{"planner", "developer"}},
		"grok":   {Roles: []string{"reviewer"}},
	}
	p, err := LoadPacks("publish")
	if err != nil {
		t.Fatal(err)
	}
	if errs := p.Diagnose(auth).Errors(); len(errs) != 0 {
		t.Fatalf("AC2: the publish pack does not validate: %v", errs)
	}
	flow, ok := p.Workflows["publish"]
	if !ok || flow.Kind != "publish" {
		t.Fatalf("AC2: no publish workflow of kind publish: %+v", flow)
	}
	var path []string
	for at := flow.Start; !flow.Stations[at].Terminal; at = flow.Stations[at].Next {
		path = append(path, at)
		if len(path) > len(flow.Stations) {
			t.Fatalf("AC2: the publish workflow loops: %v", path)
		}
	}
	if !slices.Equal(path, []string{"regression", "publish", "verify", "update"}) {
		t.Fatalf("AC2: the publish item passes %v", path)
	}
	st := flow.Stations
	if st["regression"].Action != "run" || st["regression"].Actions != "regression.yml" ||
		st["publish"].Action != "run" || st["publish"].Actions != "release.yml" || st["update"].Action != "update" {
		t.Fatalf("AC2: the stations do not run Regression, Release and the update: %+v", st)
	}
	if g := p.Gates[st["verify"].Gates[0]]; g.Kind != "check" || g.Command != "verify" || g.Mode != kernel.Enforce {
		t.Fatalf("AC2: verify does not check the servers: %+v", g)
	}
	for name, s := range st {
		if s.Performed() {
			t.Fatalf("AC2: station %s dispatches an agent; publishing is never agent commands", name)
		}
	}
	script, err := fs.ReadFile(Packs, "packs/publish/scripts/verify.sh")
	if err != nil || !strings.Contains(string(script), "/healthz") || !strings.Contains(string(script), "fly-force-instance-id") ||
		!strings.Contains(string(script), "Satelle-Commit") && !strings.Contains(string(script), "[Ss]atelle-[Cc]ommit") {
		t.Fatalf("AC2: verify.sh does not read every machine's /healthz: %v", err)
	}
}

func TestAC5ThePublishPackSchedulesAPublishItemWhenMainMoves(t *testing.T) {
	data, err := fs.ReadFile(Packs, "packs/publish/satelle.toml")
	if err != nil {
		t.Fatal(err)
	}
	flow, err := fs.ReadFile(Packs, "packs/publish/workflows/publish.toml")
	if err != nil {
		t.Fatal(err)
	}
	p, err := LoadFS(fstest.MapFS{"satelle.toml": {Data: data}, "workflows/publish.toml": {Data: flow}})
	if err != nil {
		t.Fatal(err)
	}
	if sch := p.Schedules["publish"]; sch.Workflow != "publish" || !sch.Moved || sch.Every == "" {
		t.Fatalf("AC5: the example schedule %+v", sch)
	}
	for _, d := range p.Diagnose(nil) {
		if strings.HasPrefix(d.Location, "schedules.") {
			t.Fatalf("AC5: a moved schedule of a publish workflow does not validate: %s", d.Message)
		}
	}
}
