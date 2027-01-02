package main

import (
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"unsafe"
	"weak"
)

var tiny = map[string]string{
	"go.mod": "module example.com/tiny\n\ngo 1.26\n",
	"part/part.go": `package part

func Both(n int) int {
	if n > 1 {
		return 1
	}
	return 2
}

func Alone() int { return 3 }

func Run() int { return 4 }
`,
	"part/part_test.go": `package part

import (
	"testing"
	"time"
)

func TestBoth(t *testing.T) { Both(1); Both(2) }

func TestHalf(t *testing.T) { Both(1) }

func TestAlone(t *testing.T) {
	t.Run("beside others", func(t *testing.T) {
		t.Parallel()
		time.Sleep(3 * time.Second)
		Alone()
	})
}

func TestRun(t *testing.T) { Run() }
`,
	"cmd/tool/main.go": `package main

import "example.com/tiny/part"

func main() { part.Run() }
`,
	"integration/path_test.go": `package integration

import (
	"os/exec"
	"path/filepath"
	"testing"
)

func TestAPersonRunsTheTool(t *testing.T) {
	tool := filepath.Join(t.TempDir(), "tool")
	if out, err := exec.Command("go", "build", "-o", tool, "example.com/tiny/cmd/tool").CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if out, err := exec.Command(tool).CombinedOutput(); err != nil || len(out) != 0 {
		t.Fatalf("%v\n%s", err, out)
	}
}
`,
}

func listed(t *testing.T, more map[string]string, args ...string) (rows map[string]map[string]string, said string, err error) {
	t.Helper()
	root := t.TempDir()
	files := maps.Clone(tiny)
	maps.Copy(files, more)
	for name, text := range files {
		name = filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(name, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	var out, progress strings.Builder
	err = overlap(t.Context(), root, args, &out, &progress)
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	header := strings.Split(lines[0], "\t")
	rows = map[string]map[string]string{}
	for _, line := range lines[1:] {
		row := map[string]string{}
		for i, field := range strings.Split(line, "\t") {
			row[header[i]] = field
		}
		rows[row["test"]] = row
	}
	return rows, out.String() + progress.String(), err
}

func TestEachTestIsListedWithItsTimeTheTestsThatCoverTheSameAndThePathsThroughIt(t *testing.T) {
	t.Parallel()
	kept := t.TempDir()
	rows, said, err := listed(t, nil, "-to", kept)
	if err != nil {
		t.Fatalf("%v\n%s", err, said)
	}
	for name, want := range map[string]map[string]string{
		"TestBoth":               {"package": "part", "statements": "3", "only here": "1", "covers": "part=3", "covered by": "part.TestHalf=0.6667", "paths": ""},
		"TestHalf":               {"package": "part", "statements": "2", "only here": "0", "covers": "part=2", "covered by": "part.TestBoth", "paths": ""},
		"TestAlone":              {"package": "part", "statements": "1", "only here": "1", "covers": "part=1", "covered by": "", "paths": ""},
		"TestRun":                {"package": "part", "statements": "1", "only here": "0", "covers": "part=1", "covered by": "", "paths": "TestAPersonRunsTheTool=1.00"},
		"TestAPersonRunsTheTool": {"package": "integration", "statements": "2", "only here": "1", "covers": "cmd/tool=1 part=1", "covered by": "part.TestRun=0.5000", "paths": ""},
	} {
		if took, err := strconv.ParseFloat(rows[name]["seconds"], 64); err != nil || name == "TestAlone" && took < 1 {
			t.Errorf("%s takes %q seconds", name, rows[name]["seconds"])
		}
		delete(rows[name], "seconds")
		delete(rows[name], "test")
		if !maps.Equal(rows[name], want) {
			t.Errorf("the row of %s is %v and not %v", name, rows[name], want)
		}
	}
	profile, err := os.ReadFile(filepath.Join(kept, "part.TestHalf.cover"))
	if err != nil || !slices.Contains(strings.Split(string(profile), "\n"), "example.com/tiny/part/part.go:4.11,6.3 1 0") {
		t.Errorf("the profile of TestHalf does not show the line that it leaves out: %v\n%s", err, profile)
	}
}

func TestATestThatFailsAloneIsNamedAndTheCommandFails(t *testing.T) {
	t.Parallel()
	rows, said, err := listed(t, map[string]string{"part/fails_test.go": "package part\n\nimport \"testing\"\n\nfunc TestThatFails(t *testing.T) { t.Fatal(\"it is broken\") }\n"}, "./part")
	if err == nil || !strings.Contains(err.Error(), "part.TestThatFails") || !strings.Contains(said, "it is broken") {
		t.Errorf("the command ends with %v and says\n%s", err, said)
	}
	if rows["TestThatFails"] != nil || rows["TestHalf"] == nil {
		t.Errorf("the table holds the test that fails, or lacks one that passes: %v", rows)
	}
}

func TestTheProfileOfATestIsLetGoOnceTheTestIsMeasured(t *testing.T) {
	t.Parallel()
	m := &measuring{number: map[string]int32{}}
	var tests []*measured
	for _, name := range []string{"TestFirst", "TestSecond"} {
		profile := strings.Clone("mode: set\nexample.com/tiny/part/part.go:3.20,4.11 1 1\nexample.com/tiny/part/" + name + ".go:1.1,2.2 2 1\n")
		held := weak.Make(unsafe.StringData(profile))
		one := &measured{pkg: "part", name: name}
		if err := m.join(one, []string{profile}); err != nil {
			t.Fatal(err)
		}
		tests = append(tests, one)
		runtime.GC()
		if held.Value() != nil {
			t.Errorf("the text of the profile of %s is still held", name)
		}
	}
	var out strings.Builder
	m.table(&out, tests)
	if !strings.Contains(out.String(), "part\tTestSecond\t\t3\t2\t") {
		t.Errorf("the table lacks what was kept of a test:\n%s", out.String())
	}
}
