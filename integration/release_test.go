package integration

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/internal/testutil"
)

// Run the actual checker against a throwaway module. Its synthetic passing
// tests exercise the tool only; they never count as product acceptance.
func TestReleaseChecker(t *testing.T) {
	t.Parallel()
	root := testutil.TempDir(t)
	bin := testutil.Executable(root, "check-goals")
	if out, err := exec.Command("go", "build", "-o", bin, "../cmd/check-goals").CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	write := func(name, content string) {
		t.Helper()
		path := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0644); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"go.mod", "docs/GOALS.md"} {
		data, err := os.ReadFile("../" + name)
		if err != nil {
			t.Fatal(err)
		}
		write(name, string(data))
	}
	run := func(wantPass bool, message string, args ...string) {
		t.Helper()
		cmd := exec.Command(bin, args...)
		cmd.Dir = root
		cmd.Env = append(os.Environ(), "GOWORK=off")
		out, err := cmd.CombinedOutput()
		if (err == nil) != wantPass || !strings.Contains(string(out), message) {
			t.Fatalf("expected pass=%v and %q, got %v\n%s", wantPass, message, err, out)
		}
	}
	const header = "package fixture\nimport \"testing\"\n"
	for _, path := range []string{"unit_test.go", "integration/flow_test.go"} {
		write(path, header+"func TestExample(t *testing.T) {}\n")
	}
	run(false, "MISSING TestG01")
	var cases strings.Builder
	cases.WriteString(header)
	for i := 1; i <= 13; i++ {
		fmt.Fprintf(&cases, "func TestG%02d(t *testing.T) {}\n", i)
	}
	write("acceptance/goals_test.go", cases.String())
	run(true, "PASS TestG13")

	// Pre-captured go test -json output passed as a file argument passes
	// without re-running go test (even when PATH has no go binary).
	capture := exec.Command("go", "test", "-count=1", "-json", "./...")
	capture.Dir = root
	capture.Env = append(os.Environ(), "GOWORK=off")
	jsonOut, err := capture.Output()
	if err != nil {
		t.Fatalf("capture go test -json: %v", err)
	}
	jsonFile := filepath.Join(root, "results.json")
	if err := os.WriteFile(jsonFile, jsonOut, 0o600); err != nil {
		t.Fatal(err)
	}
	fileCmd := exec.Command(bin, jsonFile)
	fileCmd.Dir = root
	fileCmd.Env = []string{"PATH="}
	if out, err := fileCmd.CombinedOutput(); err != nil || !strings.Contains(string(out), "PASS TestG13") {
		t.Fatalf("check-goals <file> without go on PATH: %v\n%s", err, out)
	}

	write("acceptance/goals_test.go", strings.Replace(cases.String(), "{}", "{t.Skip()}", 1))
	run(false, "skip:")
	write("acceptance/goals_test.go", strings.Replace(cases.String(), "{}", "{t.Fail()}", 1))
	run(false, "test suite failed")
}
