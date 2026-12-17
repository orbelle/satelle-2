package policy

import "testing"

func TestAC1GatesDeclareARerunCommand(t *testing.T) {
	p, err := LoadFiles(map[string][]byte{
		"satelle.toml": []byte("name = \"app\"\n[members.self.commands]\ntest = \"go test ./...\"\ntest-rerun = 'go test -run \"$SATELLE_TEST_RUN\" \"$SATELLE_TEST_PACKAGE\"'\n"),
		"gates.toml":   []byte("[gates]\nunit = { kind = \"check\", command = \"test\", rerun = \"test-rerun\" }\n"),
	}, "")
	if err != nil {
		t.Fatal(err)
	}
	if g := p.Gates["unit"]; g.Rerun != "test-rerun" || g.Command != "test" {
		t.Fatalf("AC1: %+v", g)
	}
}
