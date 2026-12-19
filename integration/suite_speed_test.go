package integration

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// AC5 (sto_b1a7c304): make check runs the suite with a timeout of 15 minutes
// or less, and docs/RUN.md says the train may use make check as is; AC1
// (sto_76dac636): without the race detector.
func TestMakeCheckRunsTheRaceDetectorWithinFifteenMinutes(t *testing.T) {
	t.Parallel()
	b, err := os.ReadFile(filepath.Join("..", "Makefile"))
	if err != nil {
		t.Fatal(err)
	}
	recipe := string(b)
	if i := strings.Index(recipe, "\ncheck:"); i >= 0 {
		recipe = recipe[i:]
	} else {
		t.Fatal("no check target in the Makefile")
	}
	run := regexp.MustCompile(`go test [^\n>]*`).FindString(recipe)
	if run == "" || strings.Contains(" "+run+" ", " -race ") {
		t.Fatalf("AC1: make check runs no go test, or runs it under the race detector: %q", run)
	}
	m := regexp.MustCompile(`-timeout (\d+)m\b`).FindStringSubmatch(run)
	if m == nil {
		t.Fatalf("AC5: make check's go test has no -timeout in minutes: %q", run)
	}
	if n, _ := strconv.Atoi(m[1]); n > 15 {
		t.Fatalf("AC5: make check's timeout is %dm, over 15m", n)
	}
	doc, err := os.ReadFile(filepath.Join("..", "docs", "RUN.md"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.Join(strings.Fields(string(doc)), " "), "The train may use `make check` as is") {
		t.Fatal("AC5: docs/RUN.md does not say the train may use make check as is")
	}
}

// AC3 (sto_b1a7c304): no test sleeps a fixed 100ms or more without a comment
// saying why (a poll on the condition is the rule; a fixed wait is kept only
// where nothing can be polled, such as a window in which something must NOT
// happen).
func TestNoUncommentedLongSleepInTests(t *testing.T) {
	t.Parallel()
	sleep := regexp.MustCompile(`time\.Sleep\((\d+) \* time\.(Millisecond|Second)\)|time\.Sleep\(time\.Second\)`)
	root := ".."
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
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		lines := strings.Split(string(b), "\n")
		for i, line := range lines {
			m := sleep.FindStringSubmatch(line)
			if m == nil {
				continue
			}
			ms := 1000
			if m[1] != "" {
				n, _ := strconv.Atoi(m[1])
				ms = n
				if m[2] == "Second" {
					ms = n * 1000
				}
			}
			if ms < 100 {
				continue
			}
			commented := strings.Contains(line, "//")
			for j := max(0, i-4); j < i && !commented; j++ {
				commented = strings.HasPrefix(strings.TrimSpace(lines[j]), "//")
			}
			if !commented {
				t.Errorf("AC3: %s:%d sleeps %dms with no comment saying why it is not a poll", path, i+1, ms)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// AC1 (sto_b1a7c304): docs/RUN.md records the race run's time before and
// after the integration suite ran in parallel, the after under 10 minutes.
func TestSuiteTimingIsRecorded(t *testing.T) {
	t.Parallel()
	run, err := os.ReadFile(filepath.Join("..", "docs", "RUN.md"))
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`the race run took (\d+) seconds, against (\d+) seconds before`).FindStringSubmatch(strings.Join(strings.Fields(string(run)), " "))
	if m == nil {
		t.Fatal("AC1: docs/RUN.md does not record the race run's time before and after")
	}
	after, _ := strconv.Atoi(m[1])
	before, _ := strconv.Atoi(m[2])
	if after >= 600 || after >= before {
		t.Fatalf("AC1: the recorded run took %d s against %d s before, not under 10 minutes and faster", after, before)
	}
}
