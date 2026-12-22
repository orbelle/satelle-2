package integration

import (
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

func TestAC1MakeCheckRunsNoRaceDetectorAndFinishesWithinFifteenMinutes(t *testing.T) {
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
