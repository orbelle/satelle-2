package policy

import (
	"strings"
	"testing"
	"testing/fstest"
)

func TestAC1AC2GatesTomlDeclaresAResourceCapacity(t *testing.T) {
	files := fstest.MapFS{
		"satelle.toml": {Data: []byte("name=\"box\"\n[members.self.commands]\ntest=\"go test ./...\"\nupdate=\"go test ./...\"\n")},
		"gates.toml": {Data: []byte(`[gates]
unit={kind="check", command="test", resource="go-test", capacity=4}
update={kind="check", command="update", resource="go-test", capacity=2}`)},
	}
	p, err := LoadFS(files)
	if err != nil {
		t.Fatal(err)
	}
	if g := p.Gates["unit"]; g.Capacity == nil || *g.Capacity != 4 || g.Slots() != 4 || g.Resource != "go-test" {
		t.Fatalf("AC1: unit read as %+v", g)
	}
	err = p.Diagnose(nil).Errors()
	if err == nil || !strings.Contains(err.Error(), "gates unit and update") || !strings.Contains(err.Error(), "gates.update.capacity") {
		t.Fatalf("AC2: validation of different capacities on go-test: %v", err)
	}
}

func TestAC3GatesTomlCapacityZeroFailsValidation(t *testing.T) {
	for gate, want := range map[string]string{
		`{kind="check", command="test", resource="go-test", capacity=0}`: "capacity 0 is out of range",
		`{kind="check", command="test", capacity=0}`:                     "capacity without a resource",
		`{kind="check", builtin="scope", capacity=0}`:                    "capacity on a gate that takes no slot",
	} {
		files := fstest.MapFS{
			"satelle.toml": {Data: []byte("name=\"box\"\n[members.self.commands]\ntest=\"go test ./...\"\n")},
			"gates.toml":   {Data: []byte("[gates]\nunit=" + gate + "\n")},
		}
		p, err := LoadFS(files)
		if err != nil {
			t.Fatal(err)
		}
		err = p.Diagnose(nil).Errors()
		if err == nil || !strings.Contains(err.Error(), "gates.unit.capacity") || !strings.Contains(err.Error(), want) {
			t.Errorf("AC3: %s validated as %v, want %q", gate, err, want)
		}
	}
}
