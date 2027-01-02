//go:build perf

package main

import (
	"testing"
	"time"
)

func TestDoctorEndsInTimeWhateverDoesNotAnswer(t *testing.T) {
	for name, c := range map[string]struct {
		silence
		most time.Duration
	}{
		"a ledger that is read for long": {aSilentLedger(), 10 * time.Second},
		"an agent":                       {aSilentAgent(), 30 * time.Second},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			w.meets(c.silence)
			began := time.Now()
			out, err := w.run("doctor")
			took := time.Since(began)
			t.Logf("doctor took %s", took)
			if took >= c.most {
				t.Errorf("doctor took %s, and may take %s", took, c.most)
			}
			w.tellsOf(c.silence, out, err)
		})
	}
}
