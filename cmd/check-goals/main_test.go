package main

import (
	"io"
	"os"
	"strings"
	"testing"
)

func TestContract(t *testing.T) {
	doc, err := os.ReadFile("../../docs/GOALS.md")
	if err != nil {
		t.Fatal(err)
	}
	ids, err := goals(doc)
	if err != nil || len(ids) != 13 || ids[0] != "G01" || ids[12] != "G13" {
		t.Fatalf("release baseline: %v, %v", ids, err)
	}
	if _, err := goals(append(doc, 'x')); err == nil {
		t.Fatal("changed contract accepted")
	}
}

func TestEvidence(t *testing.T) {
	const unit = `{"Action":"pass","Package":"github.com/orbelle/satelle/v2/kernel","Test":"TestRule"}`
	const integration = `{"Action":"pass","Package":"github.com/orbelle/satelle/v2/integration","Test":"TestFlow"}`
	const goal = `{"Action":"pass","Package":"github.com/orbelle/satelle/v2/acceptance","Test":"TestG01"}`
	const all = unit + integration + goal
	for _, tc := range []struct {
		name, input string
		ok          bool
	}{
		{"complete", all, true},
		{"empty", "", false},
		{"no unit", integration + goal, false},
		{"no integration", unit + goal, false},
		{"no goal", unit + integration, false},
		{"wrong package", strings.Replace(all, "/acceptance", "/other", 1), false},
		{"subtest alone", strings.Replace(all, "TestG01", "TestG01/path", 1), false},
		{"skipped child", all + `{"Action":"skip","Test":"TestG01/negative"}`, false},
		{"failure", all + `{"Action":"fail"}`, false},
		{"truncated", all + `{`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := check([]string{"G01"}, strings.NewReader(tc.input), io.Discard)
			if (err == nil) != tc.ok {
				t.Fatalf("expected pass=%v; got %v", tc.ok, err)
			}
		})
	}
}
