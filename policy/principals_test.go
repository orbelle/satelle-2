package policy

import (
	"slices"
	"testing"
	"testing/fstest"

	"github.com/orbelle/satelle/v2/kernel"
)

func TestAC1SatelleTomlDecodesThePrincipalsTable(t *testing.T) {
	data := `name = "fac"

[principals.claude]
kind = "agent"
roles = ["developer"]

[principals.ada]
kind = "person"
roles = ["reviewer"]
os_user = "ada"
`
	p, err := LoadFS(fstest.MapFS{"satelle.toml": {Data: []byte(data)}})
	if err != nil {
		t.Fatal(err)
	}
	claude, ada := p.Principals["claude"], p.Principals["ada"]
	if claude.Kind != kernel.KindAgent || !slices.Equal(claude.Roles, []string{"developer"}) || ada.Kind != kernel.KindPerson || ada.OSUser != "ada" {
		t.Fatalf("principals: %+v", p.Principals)
	}
	if _, err := LoadFS(fstest.MapFS{"satelle.toml": {Data: []byte("name = \"fac\"\n[principals.claude]\nkind = \"agent\"\nrole = \"developer\"\n")}}); err == nil {
		t.Fatal("an unknown key in a principal was accepted")
	}
}
