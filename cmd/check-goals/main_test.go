package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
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

// TestReportsEveryProblem covers AC1-AC4: check names every skipped and failed
// package and test in one run, sorted by package with the count, keeps the
// PASS and MISSING report for a clean stream, and reports problems and
// MISSING lines together.
func TestReportsEveryProblem(t *testing.T) {
	const unit = `{"Action":"pass","Package":"github.com/orbelle/satelle/v2/kernel","Test":"TestRule"}` + "\n"
	const integration = `{"Action":"pass","Package":"github.com/orbelle/satelle/v2/integration","Test":"TestFlow"}` + "\n"
	const goal = `{"Action":"pass","Package":"github.com/orbelle/satelle/v2/acceptance","Test":"TestG01"}` + "\n"
	const all = unit + integration + goal
	skip := func(pkg string) string {
		return `{"Action":"skip","Package":"github.com/orbelle/satelle/v2/` + pkg + `"}` + "\n"
	}
	fail := func(pkg, test string) string {
		return `{"Action":"fail","Package":"github.com/orbelle/satelle/v2/` + pkg + `","Test":"` + test + `"}` + "\n"
	}
	for _, tc := range []struct {
		name, input string
		wantErr     []string // lines the error must hold, in order
		wantReport  []string // lines the report must hold, in order
		ok          bool
	}{
		{
			// AC1, AC4 multi-skip: three skipped packages and one failed test, all listed.
			name:  "multi-skip",
			input: all + skip("intake") + fail("kernel", "TestRule") + skip("cmd/satelle-hub") + skip("forge"),
			wantErr: []string{
				"4 skipped or failed:",
				"skip: github.com/orbelle/satelle/v2/cmd/satelle-hub",
				"skip: github.com/orbelle/satelle/v2/forge",
				"skip: github.com/orbelle/satelle/v2/intake",
				"fail: github.com/orbelle/satelle/v2/kernel TestRule",
			},
			wantReport: []string{"PASS unit", "PASS integration", "PASS TestG01"},
		},
		{
			// AC4 multi-fail: every failed test and package is listed, sorted by package then test.
			name:  "multi-fail",
			input: all + fail("store", "TestWrite") + fail("kernel", "TestB") + fail("kernel", "TestA") + fail("kernel", ""),
			wantErr: []string{
				"4 skipped or failed:",
				"fail: github.com/orbelle/satelle/v2/kernel",
				"fail: github.com/orbelle/satelle/v2/kernel TestA",
				"fail: github.com/orbelle/satelle/v2/kernel TestB",
				"fail: github.com/orbelle/satelle/v2/store TestWrite",
			},
		},
		{
			// AC2, AC4 clean: no fail or skip, all required results pass.
			name:       "clean",
			input:      all,
			ok:         true,
			wantReport: []string{"PASS unit", "PASS integration", "PASS TestG01"},
		},
		{
			// AC2 clean but incomplete: the MISSING lines and error are as before.
			name:       "clean missing",
			input:      unit + integration,
			wantErr:    []string{"1 required results missing"},
			wantReport: []string{"PASS unit", "PASS integration", "MISSING TestG01"},
		},
		{
			// AC3: skips, failures and MISSING results all reported in the same run.
			name:  "skips and missing",
			input: unit + skip("intake") + fail("kernel", "TestRule"),
			wantErr: []string{
				"2 skipped or failed:",
				"skip: github.com/orbelle/satelle/v2/intake",
				"fail: github.com/orbelle/satelle/v2/kernel TestRule",
				"2 required results missing",
			},
			wantReport: []string{"PASS unit", "MISSING integration", "MISSING TestG01"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var report bytes.Buffer
			err := check([]string{"G01"}, strings.NewReader(tc.input), &report)
			if tc.ok {
				if err != nil {
					t.Fatalf("expected success, got %v", err)
				}
			} else {
				if err == nil {
					t.Fatal("expected an error")
				}
				if got := strings.Split(err.Error(), "\n"); strings.Join(got, "\n") != strings.Join(tc.wantErr, "\n") {
					t.Fatalf("error:\n%s\nwant:\n%s", err, strings.Join(tc.wantErr, "\n"))
				}
			}
			if tc.wantReport != nil {
				if got := strings.TrimSpace(report.String()); got != strings.Join(tc.wantReport, "\n") {
					t.Fatalf("report:\n%s\nwant:\n%s", got, strings.Join(tc.wantReport, "\n"))
				}
			}
		})
	}
}

const greenStream = `{"Action":"pass","Package":"github.com/orbelle/satelle/v2/kernel","Test":"TestRule"}
{"Action":"pass","Package":"github.com/orbelle/satelle/v2/integration","Test":"TestFlow"}
{"Action":"pass","Package":"github.com/orbelle/satelle/v2/acceptance","Test":"TestG01"}
{"Action":"run","Package":"github.com/orbelle/satelle/v2/factory","Test":"TestAC3SQLiteCommitHelper"}
{"Action":"pass","Package":"github.com/orbelle/satelle/v2/factory","Test":"TestAC3SQLiteCommitHelper"}
{"Action":"pass","Package":"github.com/orbelle/satelle/v2/factory","Test":"TestAC6ImportCrashHelper"}
{"Action":"pass","Package":"github.com/orbelle/satelle/v2/factory"}
`

func noTestFilesPackage(pkg string) string {
	path := "github.com/orbelle/satelle/v2/" + pkg
	return `{"Action":"start","Package":"` + path + `"}
{"Action":"output","Package":"` + path + `","Output":"?   \t` + path + `\t[no test files]\n"}
{"Action":"skip","Package":"` + path + `","Elapsed":0}
`
}

func TestAC1GreenRunWithPackagesWithoutTestFilesPasses(t *testing.T) {
	input := greenStream + noTestFilesPackage("internal/flowfixture") + noTestFilesPackage("server/ledgerpg") + noTestFilesPackage("server/intake")
	var report bytes.Buffer
	if err := check([]string{"G01"}, strings.NewReader(input), &report); err != nil {
		t.Fatalf("a green run blocked: %v\n%s", err, report.String())
	}
}

func TestAC1HelpersPassWithoutTheirParentEnvironment(t *testing.T) {
	cmd := exec.Command("go", "test", "-count=1", "-json", "-run", "^(TestAC3SQLiteCommitHelper|TestAC6ImportCrashHelper)$", "../../factory")
	cmd.Env = append(os.Environ(), "SATELLE_SQLITE_CHILD=", "SATELLE_IMPORT_CRASH=")
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("go test: %v\n%s", err, out)
	}
	passed := map[string]bool{}
	dec := json.NewDecoder(bytes.NewReader(out))
	for dec.More() {
		var e struct{ Action, Test string }
		if err := dec.Decode(&e); err != nil {
			t.Fatal(err)
		}
		if e.Action == "skip" {
			t.Fatalf("a helper skipped: %s\n%s", e.Test, out)
		}
		if e.Action == "pass" && e.Test != "" {
			passed[e.Test] = true
		}
	}
	if !passed["TestAC3SQLiteCommitHelper"] || !passed["TestAC6ImportCrashHelper"] {
		t.Fatalf("helpers did not pass: %v\n%s", passed, out)
	}
}

func TestAC2SkippedTestForAMissingDependencyBlocks(t *testing.T) {
	input := greenStream + noTestFilesPackage("server/intake") +
		`{"Action":"output","Package":"github.com/orbelle/satelle/v2/store","Test":"TestPostgres","Output":"    store_test.go:12: no database\n"}
{"Action":"skip","Package":"github.com/orbelle/satelle/v2/store","Test":"TestPostgres"}
{"Action":"pass","Package":"github.com/orbelle/satelle/v2/store"}
`
	err := check([]string{"G01"}, strings.NewReader(input), io.Discard)
	if err == nil {
		t.Fatal("a skipped test did not block")
	}
	if want := "1 skipped or failed:\nskip: github.com/orbelle/satelle/v2/store TestPostgres"; err.Error() != want {
		t.Fatalf("error:\n%v\nwant:\n%s", err, want)
	}
}

func TestAC2PackageSkipWithoutNoTestFilesStillBlocks(t *testing.T) {
	input := greenStream + `{"Action":"skip","Package":"github.com/orbelle/satelle/v2/forge"}` + "\n"
	err := check([]string{"G01"}, strings.NewReader(input), io.Discard)
	if err == nil || !strings.Contains(err.Error(), "skip: github.com/orbelle/satelle/v2/forge") {
		t.Fatalf("an unexplained package skip: %v", err)
	}
}

func TestAC3FailedTestBlocksAndIsNamed(t *testing.T) {
	input := greenStream + noTestFilesPackage("server/intake") +
		`{"Action":"fail","Package":"github.com/orbelle/satelle/v2/kernel","Test":"TestRule"}
{"Action":"fail","Package":"github.com/orbelle/satelle/v2/kernel"}
`
	err := check([]string{"G01"}, strings.NewReader(input), io.Discard)
	want := "2 skipped or failed:\nfail: github.com/orbelle/satelle/v2/kernel\nfail: github.com/orbelle/satelle/v2/kernel TestRule"
	if err == nil || err.Error() != want {
		t.Fatalf("error:\n%v\nwant:\n%s", err, want)
	}
}
