package gate

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/kernel"
)

const flakyTestFile = `package flaky

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSteady(t *testing.T) {}

func TestOnce(t *testing.T) {
	t.Run("postgres", func(t *testing.T) {
		t.Run("refresh concurrent", func(t *testing.T) {
			marker := filepath.Join(os.Getenv("FLAKE_DIR"), "ran")
			if _, err := os.Stat(marker); err != nil {
				os.WriteFile(marker, nil, 0o600)
				t.Fatal("first run under load")
			}
		})
	})
}
`

const brokenTestFile = `package broken

import "testing"

func TestAlways(t *testing.T) {
	for i := 1; i <= 50; i++ {
		t.Logf("row %02d", i)
	}
	t.Fatal("always broken")
}
`

func goModule(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	for name, text := range map[string]string{
		"go.mod":                "module example.org/fixture\n\ngo 1.22\n",
		"flaky/flaky_test.go":   flakyTestFile,
		"broken/broken_test.go": brokenTestFile,
	} {
		path := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("FLAKE_DIR", t.TempDir())
	t.Setenv("GOWORK", "off")
	t.Setenv("GOFLAGS", "")
	return dir
}

const rerunCommand = `go test -count=1 -run "$SATELLE_TEST_RUN" "$SATELLE_TEST_PACKAGE"`

func unitCheck(command, rerun string) check {
	return check{name: "unit", command: command, rerunCommand: rerun, timeout: 5 * time.Minute,
		definition: kernel.Gate{Kind: "check", Command: "test", Rerun: map[bool]string{true: "test-rerun"}[rerun != ""]}}
}

func TestAC1AFailedTestThatPassesAloneIsAFlakeAndPasses(t *testing.T) {
	dir := goModule(t)
	r := factory.CheckResult{Gate: "unit"}
	out := unitCheck("go test -count=1 ./flaky/...", rerunCommand).runCommand(t.Context(), dir, "", nil, &r, nil)
	if r.Result != "pass" || r.Exit != 0 || len(r.Findings) != 1 {
		t.Fatalf("AC1: %+v\n%s", r, out)
	}
	f := r.Findings[0]
	if !f.Flake || f.ID != "unit:flake" || f.Location != "example.org/fixture/flaky" || f.Test != "TestOnce/postgres/refresh_concurrent" {
		t.Fatalf("AC1: flake finding %+v", f)
	}
	if !strings.Contains(string(out), "SATELLE-RERUN example.org/fixture/flaky TestOnce/postgres/refresh_concurrent") ||
		strings.Count(string(out), "SATELLE-RERUN ") != 1 {
		t.Fatalf("AC1: only the failed test runs again, alone:\n%s", out)
	}
}

func TestAC2ATestFailingAgainAloneRejectsWithItsName(t *testing.T) {
	dir := goModule(t)
	r := factory.CheckResult{Gate: "unit"}
	out := unitCheck("go test -count=1 ./...", rerunCommand).runCommand(t.Context(), dir, "", nil, &r, nil)
	if r.Result != "reject" || r.Exit != 1 {
		t.Fatalf("AC2: %+v\n%s", r, out)
	}
	byTest := map[string]factory.Finding{}
	for _, f := range r.Findings {
		byTest[f.Test] = f
	}
	broken, flaky := byTest["TestAlways"], byTest["TestOnce/postgres/refresh_concurrent"]
	if len(r.Findings) != 2 || broken.ID != "unit:test" || broken.Flake || broken.Location != "example.org/fixture/broken" ||
		!strings.Contains(broken.Text, "failed again when run alone") || !flaky.Flake {
		t.Fatalf("AC2: findings %+v", r.Findings)
	}
}

func TestAC3ARejectedCheckNamesEachFailedTestWithItsLastLines(t *testing.T) {
	dir := goModule(t)
	r := factory.CheckResult{Gate: "unit"}
	out := unitCheck("go test -count=1 ./broken/...", "").runCommand(t.Context(), dir, "", nil, &r, nil)
	if r.Result != "reject" || len(r.Findings) != 1 {
		t.Fatalf("AC3: %+v\n%s", r, out)
	}
	f := r.Findings[0]
	lines := strings.Split(f.Text, "\n")
	if f.Test != "TestAlways" || f.Location != "example.org/fixture/broken" || !strings.HasPrefix(f.Text, "TestAlways failed") ||
		len(lines) != FailureLines+1 || !strings.Contains(f.Text, "row 50") || !strings.Contains(f.Text, "always broken") ||
		!strings.Contains(f.Text, "row 12") || strings.Contains(f.Text, "row 11") {
		t.Fatalf("AC3: finding %q", f.Text)
	}
	if strings.Contains(string(out), "SATELLE-RERUN") {
		t.Fatalf("AC3: a check with no rerun command ran tests again:\n%s", out)
	}
}

func TestAC3DeclaredFindingsStayBesideTestFindings(t *testing.T) {
	r := factory.CheckResult{Gate: "unit"}
	output := "SATELLE-FINDING lint AC2 unused import\n--- FAIL: TestX (0.00s)\n    x_test.go:3: boom\nFAIL\nFAIL\texample.org/m/x\t0.01s\n"
	declared := classifyExit(&r, 1, output)
	testFindings(&r, parseTests(output), declared)
	if len(r.Findings) != 2 || r.Findings[0].ID != "lint" || r.Findings[1].Test != "TestX" || !strings.Contains(r.Findings[1].Text, "boom") {
		t.Fatalf("AC3: %+v", r.Findings)
	}
}

func TestAC1ParseTestsPlainAndJSON(t *testing.T) {
	plain := strings.Join([]string{
		"ok  \texample.org/m/a\t0.10s",
		"--- FAIL: TestStoreContract (0.50s)",
		"    --- FAIL: TestStoreContract/postgres (0.00s)",
		"        --- FAIL: TestStoreContract/postgres/refresh_concurrent (0.40s)",
		"            store_test.go:270: AC3: 0 rotations",
		"    --- PASS: TestStoreContract/files (0.00s)",
		"--- FAIL: TestTimeoutAndQueue (0.41s)",
		"    check_test.go:66: queue",
		"FAIL",
		"FAIL\texample.org/m/auth\t46.241s",
		"?   \texample.org/m/none\t[no test files]",
	}, "\n")
	rep := parseTests(plain)
	if !rep.rerunnable() || len(rep.Tests) != 2 || rep.Tests[0].Name != "TestStoreContract/postgres/refresh_concurrent" ||
		rep.Tests[1].Name != "TestTimeoutAndQueue" || rep.Tests[0].Package != "example.org/m/auth" ||
		strings.Join(rep.Tests[1].Lines, "|") != "--- FAIL: TestTimeoutAndQueue (0.41s)|    check_test.go:66: queue" {
		t.Fatalf("AC1: plain %+v", rep)
	}
	json := strings.Join([]string{
		`{"Action":"run","Package":"example.org/m/auth","Test":"TestA"}`,
		`{"Action":"output","Package":"example.org/m/auth","Test":"TestA","Output":"    a_test.go:9: boom\n"}`,
		`{"Action":"fail","Package":"example.org/m/auth","Test":"TestA","Elapsed":0.1}`,
		`{"Action":"fail","Package":"example.org/m/auth","Elapsed":0.2}`,
	}, "\n")
	rep = parseTests(json)
	if !rep.rerunnable() || len(rep.Tests) != 1 || rep.Tests[0].Name != "TestA" || rep.Tests[0].Package != "example.org/m/auth" ||
		rep.Tests[0].Lines[0] != "    a_test.go:9: boom" {
		t.Fatalf("AC1: json %+v", rep)
	}
	if RunPattern("TestStoreContract/postgres/refresh.x") != `^TestStoreContract$/^postgres$/^refresh\.x$` {
		t.Fatalf("AC1: pattern %s", RunPattern("TestStoreContract/postgres/refresh.x"))
	}
}

func TestAC2FailuresNoRerunTellsApartAreNotRunAgain(t *testing.T) {
	many := ""
	for i := range MaxReruns + 1 {
		many += fmt.Sprintf("--- FAIL: TestN%d (0.00s)\n", i)
	}
	for name, output := range map[string]string{
		"build failed":             "FAIL\texample.org/m/integration [build failed]\n",
		"package panic":            "panic: test timed out after 10m0s\nFAIL\texample.org/m/integration\t600.032s\n",
		"data race":                "WARNING: DATA RACE\n--- FAIL: TestX (0.00s)\n    testing.go:1490: race detected during execution of test\nFAIL\nFAIL\texample.org/m/x\t0.1s\n",
		"unnamed beside named":     "--- FAIL: TestX (0.00s)\nFAIL\nFAIL\texample.org/m/x\t0.1s\nFAIL\texample.org/m/y [build failed]\n",
		"too many":                 many + "FAIL\nFAIL\texample.org/m/x\t0.1s\n",
		"timeout beside a failure": "--- FAIL: TestX (0.00s)\npanic: test timed out after 10m0s\n\trunning tests:\n\t\tTestY (10m0s)\nFAIL\texample.org/m/x\t600.0s\n",
		"json timeout": `{"Action":"output","Package":"example.org/m/x","Output":"panic: test timed out after 10m0s\n"}` + "\n" +
			`{"Action":"fail","Package":"example.org/m/x","Test":"TestX"}` + "\n",
		"none": "check exited 1\n",
	} {
		if parseTests(output).rerunnable() {
			t.Errorf("AC2: %s is run again", name)
		}
	}
}

func TestAC3FailureLinesAttachWhenFailEventsPrecedeTheirOutput(t *testing.T) {
	output := strings.Join([]string{
		"CHECK FAILED: go test",
		"failed tests and packages:",
		`{"Time":"2026-12-17T10:00:00Z","Action":"fail","Package":"example.org/m/auth","Test":"TestA","Elapsed":0.1}`,
		`{"Time":"2026-12-17T10:00:00Z","Action":"fail","Package":"example.org/m/auth","Elapsed":0.2}`,
		"failure output:",
		`{"Time":"2026-12-17T10:00:00Z","Action":"output","Package":"example.org/m/auth","Test":"TestA","Output":"--- FAIL: TestA (0.10s)\n"}`,
		`{"Time":"2026-12-17T10:00:00Z","Action":"output","Package":"example.org/m/auth","Test":"TestA","Output":"    a_test.go:9: boom\n"}`,
		`{"Time":"2026-12-17T10:00:00Z","Action":"output","Package":"example.org/m/auth","Test":"TestA","Output":"    a_test.go:12: a long message cut by the che\u00`,
		`{"Time":"2026-12-17T10:00:00Z","Action":"output","Package":"example.org/m/auth","Test":"TestA","Output":"    a_test.go:14: ends in an escape \\\`,
	}, "\n")
	rep := parseTests(output)
	if len(rep.Tests) != 1 || rep.Tests[0].Name != "TestA" || rep.Tests[0].Package != "example.org/m/auth" ||
		strings.Join(rep.Tests[0].Lines, "|") != "--- FAIL: TestA (0.10s)|    a_test.go:9: boom|    a_test.go:12: a long message cut by the che|    a_test.go:14: ends in an escape \\" {
		t.Fatalf("AC3: %+v", rep)
	}
	r := factory.CheckResult{Gate: "unit"}
	testFindings(&r, rep, classifyExit(&r, 1, output))
	if len(r.Findings) != 1 || !strings.Contains(r.Findings[0].Text, "a_test.go:9: boom") {
		t.Fatalf("AC3: findings %+v", r.Findings)
	}
}

func TestAC3VerboseOutputKeepsTheLinesBeforeTheFailHeader(t *testing.T) {
	output := strings.Join([]string{
		"=== RUN   TestA",
		"    a_test.go:9: setup",
		"=== RUN   TestA/sub",
		"    a_test.go:12: boom",
		"=== RUN   TestB",
		"    b_test.go:3: fine",
		"=== NAME  TestA/sub",
		"    a_test.go:13: still boom",
		"--- FAIL: TestA (0.10s)",
		"    --- FAIL: TestA/sub (0.05s)",
		"--- PASS: TestB (0.00s)",
		"FAIL",
		"FAIL\texample.org/m/a\t0.2s",
	}, "\n")
	rep := parseTests(output)
	if !rep.rerunnable() || len(rep.Tests) != 1 || rep.Tests[0].Name != "TestA/sub" ||
		strings.Join(rep.Tests[0].Lines, "|") != "    a_test.go:12: boom|    a_test.go:13: still boom|    --- FAIL: TestA/sub (0.05s)" {
		t.Fatalf("AC3: %+v", rep)
	}
}

func TestAC2DeclaredFindingsAreNotRerunAway(t *testing.T) {
	dir := goModule(t)
	r := factory.CheckResult{Gate: "unit"}
	out := unitCheck("echo 'SATELLE-FINDING lint unused import'; go test -count=1 ./flaky/...", rerunCommand).runCommand(t.Context(), dir, "", nil, &r, nil)
	if r.Result != "reject" || len(r.Findings) != 2 || r.Findings[0].ID != "lint" || r.Findings[1].Test != "TestOnce/postgres/refresh_concurrent" {
		t.Fatalf("AC2: %+v\n%s", r, out)
	}
	if strings.Contains(string(out), "SATELLE-RERUN") {
		t.Fatalf("AC2: a check with declared findings ran tests again:\n%s", out)
	}
}
