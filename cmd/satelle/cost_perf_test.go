//go:build linux && perf

package main

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/engine"
)

func TestEachReadOfALedgerOf35000EventsTakesAtMostAFifthOfASecondOfTheProcessor(t *testing.T) {
	w := newNoted(t)
	w.grow(func(g *grown, b *engine.Book) {
		g.notes(b, "old", 500, strings.Repeat("z", 8<<10), true)
		g.notes(b, "sto", 60, strings.Repeat("z", 8<<10), false)
		g.adds(35000-len(g.events), "host.checked", "", "", strings.Repeat("x", 2000))
	})
	for _, args := range reads("sto_00000001") {
		var took []time.Duration
		for range 6 {
			cmd := w.command(args...)
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("%v: %v\n%s", args, err, out)
			}
			took = append(took, cmd.ProcessState.UserTime()+cmd.ProcessState.SystemTime())
		}
		first := took[0]
		slices.Sort(took[1:])
		t.Logf("%v: %s, and %s the first time", args, took[3], first)
		if took[3] > 200*time.Millisecond {
			t.Errorf("%v takes %s of the processor", args, took[3])
		}
	}
}
