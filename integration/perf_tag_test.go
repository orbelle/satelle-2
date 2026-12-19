package integration

import (
	"go/build"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

var measures = regexp.MustCompile(strings.Join([]string{`time\.Since\(`, `time\.Now\(\)\.Sub\(`, `runtime\.ReadMem` + `Stats`, `Get` + `rusage`,
	`testing\.AllocsPerRun`, `testing\.Benchmark\(`, `"github\.com/orbelle/satelle/v2/internal/` + `perf"`}, "|"))

func untaggedMeasures(dir, name string, src []byte) ([]string, error) {
	ok, err := build.Default.MatchFile(dir, name)
	if err != nil || !ok {
		return nil, err
	}
	var found []string
	for i, line := range strings.Split(string(src), "\n") {
		if m := measures.FindString(line); m != "" {
			found = append(found, name+":"+strconv.Itoa(i+1)+": "+m)
		}
	}
	return found, nil
}

func TestAC1NoTestBuiltWithoutThePerfTagMeasuresWallTimeCPUTimeOrAllocation(t *testing.T) {
	t.Parallel()
	root := ".."
	var found []string
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if name := d.Name(); path != root && (strings.HasPrefix(name, ".") || name == "testdata") {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, "_test.go") {
			return nil
		}
		src, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		lines, err := untaggedMeasures(filepath.Dir(path), d.Name(), src)
		for _, l := range lines {
			found = append(found, filepath.Join(filepath.Dir(path), l))
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range found {
		t.Errorf("AC1: %s measures in a test go test runs without the perf tag; move it behind //go:build perf and report it with internal/perf", f)
	}
}

func TestAC1TheMeasureCheckFlagsAnUntaggedTestAndSparesAPerfTaggedOne(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	body := "\nimport \"time\"\n\nfunc TestX(t *testing.T) {\n\tstart := time.Now()\n\t_ = time." + "Since(start)\n}\n"
	for _, c := range []struct {
		name, src string
		flagged   bool
	}{
		{"cost_test.go", "package x\n" + body, true},
		{"cost_linux_test.go", "package x\n" + body, true},
		{"cost_perf_test.go", "//go:build perf\n\npackage x\n" + body, false},
		{"cost_linux_perf_test.go", "//go:build linux && perf\n\npackage x\n" + body, false},
		{"alloc_test.go", "package x\n\nfunc f() { runtime.ReadMem" + "Stats(&ms) }\n", true},
		{"report_test.go", "package x\n\nimport \"github.com/orbelle/satelle/v2/internal/" + "perf\"\n", true},
		{"clock_test.go", "package x\n\nfunc f() { at = at.Add(time.Second) }\n", false},
	} {
		if err := os.WriteFile(filepath.Join(dir, c.name), []byte(c.src), 0o644); err != nil {
			t.Fatal(err)
		}
		got, err := untaggedMeasures(dir, c.name, []byte(c.src))
		if err != nil {
			t.Fatal(err)
		}
		if (len(got) > 0) != c.flagged {
			t.Errorf("AC1: %s flagged %v, want %v", c.name, got, c.flagged)
		}
	}
}
