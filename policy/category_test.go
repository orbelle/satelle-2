package policy

import (
	"strings"
	"testing"
	"testing/fstest"

	"github.com/orbelle/satelle/v2/kernel"
)

func TestAC1AWorkflowFileDeclaresAStationCategoryThatValidateChecks(t *testing.T) {
	workflow := func(category string) fstest.MapFS {
		return fstest.MapFS{
			"satelle.toml": {Data: []byte("name=\"box\"\n[members.self]\n")},
			"workflows/release.toml": {Data: []byte(`name="release"
kind="candidate"
prefix="cnd"
version=1
start="integration-tests"
[stations]
integration-tests={next="done", category="` + category + `"}
done={terminal=true, category="release"}`)},
		}
	}
	p, err := LoadFS(workflow("integration test"))
	if err != nil {
		t.Fatal(err)
	}
	if got := p.Workflows["release"].Category("integration-tests"); got != kernel.CategoryIntegrationTest {
		t.Fatalf("AC1: the declared category reads %q", got)
	}
	for _, d := range p.Diagnose(nil) {
		if strings.Contains(d.Location, "category") {
			t.Fatalf("AC1: a declared category is diagnosed: %v", d)
		}
	}
	p, err = LoadFS(workflow("deploy"))
	if err != nil {
		t.Fatal(err)
	}
	errs := p.Diagnose(nil).Errors()
	if !strings.Contains(errs.Error(), `.satelle/workflows/release.toml:flow.stations["integration-tests"].category: unknown category "deploy"`) {
		t.Fatalf("AC1: an unknown category is not refused: %v", errs)
	}
}
