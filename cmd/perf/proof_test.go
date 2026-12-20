package main

import (
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

func proof(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile("testdata/proof/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestAC2AC3TheRecordedRunUnderLoadPassedThreeTimesBesideHalfTheCoresWithinTenMinutes(t *testing.T) {
	log := proof(t, "ac2-under-load-against-51d1fee4.txt")
	head := regexp.MustCompile(`beside (\d+) CPU-bound processes on (\d+) cores, within (\d+)s`).FindStringSubmatch(log)
	if head == nil {
		t.Fatalf("AC2: the record names no load:\n%s", log)
	}
	load, _ := strconv.Atoi(head[1])
	cores, _ := strconv.Atoi(head[2])
	limit, _ := strconv.Atoi(head[3])
	if load < 1 || load > cores/2 || limit > 600 {
		t.Errorf("AC3: the recorded load was %d processes on %d cores within %ds", load, cores, limit)
	}
	if n := strings.Count(log, "perf: pass against BASE 51d1fee4"); n != 3 {
		t.Errorf("AC2: %d recorded runs passed against 51d1fee4, want 3", n)
	}
	took := regexp.MustCompile(`perf-under-load: 0 of 3 runs failed in (\d+)s`).FindStringSubmatch(log)
	if took == nil || !strings.Contains(log, "\nexit=0\n") {
		t.Fatalf("AC2: the recorded run did not pass:\n%s", log)
	}
	if s, _ := strconv.Atoi(took[1]); s > 600 {
		t.Errorf("AC2: the three runs took %ds, over ten minutes", s)
	}
	if strings.Contains(log, "FAIL") {
		t.Errorf("AC2: a recorded run named a failing test")
	}
}

func TestAC4TheRecordedRunOfAFullStateLoadPerCommandFailedAndNamedTheTests(t *testing.T) {
	diff := proof(t, "ac4-full-state-load.diff")
	if !strings.Contains(diff, "-\t\treturn h.hold()") || !strings.Contains(diff, " \ts, head, err := loadFull(store)") {
		t.Fatalf("AC4: the recorded revision does not restore a full state load per command:\n%s", diff)
	}
	log := proof(t, "ac4-full-state-load-against-51d1fee4.txt")
	if !strings.Contains(log, "perf: fail against BASE 51d1fee4") || !strings.Contains(log, "\nexit=1\n") {
		t.Fatalf("AC4: the recorded run did not fail against 51d1fee4:\n%s", log)
	}
	for _, test := range []string{"TestCommandCostDoesNotGrowWithTheLedger", "TestACommandMarshalsNoWholeStateToDecideOrToSeal"} {
		if !strings.Contains(log, "perf: FAIL "+test+" ") {
			t.Errorf("AC4: the recorded run does not name %s", test)
		}
	}
}
