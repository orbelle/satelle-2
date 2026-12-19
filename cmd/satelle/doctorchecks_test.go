package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"testing"
)

func registerCheckForTest(t *testing.T, c doctorCheck) {
	t.Helper()
	registerDoctorCheck(c)
	t.Cleanup(func() {
		doctorChecks = slices.DeleteFunc(doctorChecks, func(o doctorCheck) bool { return o.Name == c.Name })
	})
}

func TestAC2ARegisteredDoctorCheckReportsInNameOrderAndItsFailureCounts(t *testing.T) {
	var none bytes.Buffer
	if err := runDoctorChecks(&none, doctorFacts{Repo: "/r"}); err != nil || none.Len() != 0 {
		t.Fatalf("with no check registered: %q %v", none.String(), err)
	}
	broken := errors.New("broken")
	registerCheckForTest(t, doctorCheck{Name: "test-z", Run: func(w io.Writer, r doctorFacts) error {
		fmt.Fprintf(w, "z: %s\n", r.Repo)
		return broken
	}})
	registerCheckForTest(t, doctorCheck{Name: "test-a", Run: func(w io.Writer, r doctorFacts) error {
		fmt.Fprintf(w, "a: %s\n", r.Repo)
		return nil
	}})
	var out bytes.Buffer
	err := runDoctorChecks(&out, doctorFacts{Repo: "/r"})
	if out.String() != "a: /r\nz: /r\n" || !errors.Is(err, broken) || !strings.Contains(err.Error(), "test-z") {
		t.Fatalf("out %q, err %v", out.String(), err)
	}
}
