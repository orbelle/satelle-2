package integration

import (
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

func TestAMessageFromAStandbyMachineReachesTheMachinesItIsForAlsoAfterTheLeadMoves(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	first, second := w.shared(w.newer, "")
	w.await("the second machine stands by", func() bool { s := second.status(); return s.Serving && len(s.Joined.Hosts) == 2 && !s.prime() })
	named := map[bool]string{}
	for _, h := range second.status().Joined.Hosts {
		named[h.This] = fmt.Sprintf("machine %d", h.ID)
	}
	for _, to := range [][]string{{"--role", "lead"}, {"--role", "worker"}, {"--all"}, {"--machine", named[true]}, {"--machine", named[false]}} {
		second.ok(append(append([]string{"message", "tell"}, to...), "--until", "2099-01-01T15:00", "to "+strings.Join(to, " "))...)
	}

	words := regexp.MustCompile(`(?m)^    (to .*)$`)
	fetches := func(m *machine) (got []string) {
		t.Helper()
		script := filepath.Join(m.home, "fetches")
		writeFile(t, script, "#!/bin/sh\nset -eu\nsatelle message fetch\n")
		run := m.command()
		run.Path, run.Args = "/bin/sh", []string{"/bin/sh", script}
		for _, e := range run.Env {
			if name, _, _ := strings.Cut(e, "="); strings.HasPrefix(name, "CLAUDE") || strings.HasPrefix(name, "GROK") || strings.HasPrefix(name, "GEMINI") {
				t.Fatalf("the script has %s of an agent program, and the test shows nothing", name)
			}
		}
		out, err := run.CombinedOutput()
		if err != nil {
			t.Fatalf("on %s the script ends with %v\n%s", m.name, err, out)
		}
		for _, line := range words.FindAllStringSubmatch(string(out), -1) {
			got = append(got, line[1])
		}
		return got
	}
	given := func(when string, lead, worker *machine) {
		t.Helper()
		for m, role := range map[*machine]string{lead: "lead", worker: "worker"} {
			want := []string{"to --role " + role, "to --all", "to --machine " + named[m == second]}
			w.await(when+" a script on "+m.name+" is given what is for the "+role+", for all and for it", func() bool { return slices.Equal(fetches(m), want) })
		}
	}
	given("while the first machine leads", first, second)
	second.ok("lead", named[true])
	w.await("the second machine leads", func() bool { return second.status().prime() && !first.status().prime() })
	given("once the second machine leads", second, first)
}
