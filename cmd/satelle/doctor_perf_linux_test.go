//go:build perf

package main

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
)

func (w *world) growsLarge() {
	w.t.Helper()
	w.grow(func(g *grown, b *engine.Book) {
		g.notes(b, "old", 500, strings.Repeat("z", 8<<10), true)
		g.adds(35000-len(g.events), "host.checked", "", "", strings.Repeat("x", 2000))
	})
}

func (w *world) checksAgents() {
	w.t.Helper()
	w.serve()
	w.until("every agent is checked", func() bool {
		return !slices.ContainsFunc(w.status().Agents, func(a cloud.Agent) bool { return a.State != cloud.Working })
	})
	w.stop()
}

func TestDoctorEndsInTimeWhateverDoesNotAnswer(t *testing.T) {
	silentAgent := aSilentAgent()
	for name, c := range map[string]struct {
		silence
		looks bool
		most  time.Duration
	}{
		"a ledger that is read for long": {aSilentLedger(), false, 10 * time.Second},
		"a large ledger with a kept state": {silence{func(w *world) {
			w.growsLarge()
			w.ok("status")
		}, []string{"sign-in"}}, true, 10 * time.Second},
		"a large ledger without a kept state": {silence{func(w *world) {
			w.growsLarge()
			w.losesItsState()
		}, []string{"sign-in"}}, false, 10 * time.Second},
		"a large ledger and an agent": {silence{func(w *world) {
			w.growsLarge()
			w.ok("status")
			silentAgent.does(w)
		}, silentAgent.missed}, true, 30 * time.Second},
	} {
		t.Run(name, func(t *testing.T) {
			w := newNoted(t)
			if c.most == 10*time.Second {
				w.checksAgents()
			}
			w.meets(c.silence)
			asked := w.read("checks")
			began := time.Now()
			out, err := w.run("doctor")
			took := time.Since(began)
			t.Logf("doctor took %s", took)
			if took >= c.most {
				t.Errorf("doctor took %s, and may take %s", took, c.most)
			}
			w.tellsOf(c.silence, out, err)
			if c.most == 10*time.Second && w.read("checks") != asked {
				t.Errorf("doctor asked an agent:\n%s", out)
			}
			if c.looks && (strings.Contains(out, "ledger (") || !strings.Contains(out, "\nthe files of the factory: nothing is wrong\n")) {
				t.Errorf("doctor did not look at the ledger:\n%s", out)
			}
		})
	}
}
