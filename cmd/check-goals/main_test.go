package main

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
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

func TestRunFromFile(t *testing.T) {
	dir := t.TempDir()
	doc, err := os.ReadFile("../../docs/GOALS.md")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "docs"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "docs", "GOALS.md"), doc, 0o600); err != nil {
		t.Fatal(err)
	}
	var events strings.Builder
	events.WriteString(`{"Action":"pass","Package":"github.com/orbelle/satelle/v2/kernel","Test":"TestRule"}` + "\n")
	events.WriteString(`{"Action":"pass","Package":"github.com/orbelle/satelle/v2/integration","Test":"TestFlow"}` + "\n")
	for i := 1; i <= 13; i++ {
		fmt.Fprintf(&events, "{\"Action\":\"pass\",\"Package\":\"github.com/orbelle/satelle/v2/acceptance\",\"Test\":\"TestG%02d\"}\n", i)
	}
	jsonPath := filepath.Join(dir, "results.json")
	if err := os.WriteFile(jsonPath, []byte(events.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)
	var report bytes.Buffer
	if err := run([]string{jsonPath}, &report); err != nil {
		t.Fatalf("run from file: %v\n%s", err, report.String())
	}
	if !strings.Contains(report.String(), "PASS TestG13") {
		t.Fatalf("unexpected report:\n%s", report.String())
	}
	// Extra arguments and missing files are refused.
	if err := run([]string{jsonPath, "extra"}, io.Discard); err == nil {
		t.Fatal("accepted extra arguments")
	}
	if err := run([]string{filepath.Join(dir, "missing.json")}, io.Discard); err == nil {
		t.Fatal("accepted missing file")
	}
	// A failing event in the JSON file fails check-goals.
	badPath := filepath.Join(dir, "bad.json")
	if err := os.WriteFile(badPath, []byte(events.String()+`{"Action":"fail","Package":"github.com/orbelle/satelle/v2/kernel","Test":"TestRule"}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := run([]string{badPath}, io.Discard); err == nil || !strings.Contains(err.Error(), "fail:") {
		t.Fatalf("expected fail error, got %v", err)
	}
}
