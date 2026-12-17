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

// AC5 (sto_b1a7c304): make check runs the suite under the race detector with
// a timeout of 15 minutes or less, and docs/RUN.md says the train may use
// make check as is.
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
	if !strings.Contains(" "+run+" ", " -race ") {
		t.Fatalf("AC5: make check's go test does not run -race: %q", run)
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

// AC1 (sto_b1a7c304): docs/SUITE-TIMING.md records the before and after
// totals of go test -race -count=1 ./... (after under 10 minutes) and the
// ten slowest tests before and after, and docs/RUN.md points to it.
func TestSuiteTimingIsRecorded(t *testing.T) {
	t.Parallel()
	b, err := os.ReadFile(filepath.Join("..", "docs", "SUITE-TIMING.md"))
	if err != nil {
		t.Fatal(err)
	}
	doc := string(b)
	total := regexp.MustCompile("(?m)^\\| wall clock, `go test -race -count=1 \\./\\.\\.\\.` \\| (\\d+) s \\| (\\d+) s \\|$").FindStringSubmatch(doc)
	if total == nil {
		t.Fatal("AC1: no before and after wall-clock totals")
	}
	if after, _ := strconv.Atoi(total[2]); after >= 600 {
		t.Fatalf("AC1: the recorded run took %d s, not under 10 minutes", after)
	}
	row := regexp.MustCompile(`^\| \d+\.\d+ s \| [a-z]+\.Test\w+ \|$`)
	for _, heading := range []string{"## Ten slowest tests before", "## Ten slowest tests after"} {
		_, section, ok := strings.Cut(doc, heading+"\n")
		if !ok {
			t.Fatalf("AC1: no %q section", heading)
		}
		section, _, _ = strings.Cut(section, "\n## ")
		rows := 0
		for _, line := range strings.Split(section, "\n") {
			if row.MatchString(line) {
				rows++
			}
		}
		if rows != 10 {
			t.Fatalf("AC1: %q lists %d tests, want 10", heading, rows)
		}
	}
	run, err := os.ReadFile(filepath.Join("..", "docs", "RUN.md"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(run), "(SUITE-TIMING.md)") {
		t.Fatal("AC1: docs/RUN.md does not point to SUITE-TIMING.md")
	}
}
