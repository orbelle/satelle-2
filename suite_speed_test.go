package satelle

import (
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

func TestAC1MakeCheckRunsNoRaceDetectorAndFinishesWithinFifteenMinutes(t *testing.T) {
	t.Parallel()
	b, err := os.ReadFile("Makefile")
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
}
