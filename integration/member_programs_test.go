package integration

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/internal/testutil"
)

const deployProgram = "satelle-test-deploy-cli"

type programHosts struct {
	j       *joinedHub
	a, b    *machine
	w       *sweeps
	stories []string
}

func hostsNeedingAProgram(t *testing.T, aHasIt bool) *programHosts {
	t.Helper()
	j := joinedHubOver(t, driverRepoTuned(t, false, func(project string) {
		path := filepath.Join(project, "satelle.toml")
		writeFile(t, path, strings.Replace(read(t, path), "[members.self]\n", fmt.Sprintf("[members.self]\nneeds = [%q]\n", deployProgram), 1))
	}))
	j.pin(aheadOfWall)
	a, b := j.leased(j.machine(t, "machine-a")), j.leased(j.machine(t, "machine-b"))
	for _, m := range []*machine{a, b} {
		m.patient(t)
		m.d.Path = testutil.TempDir(t)
	}
	if aHasIt {
		install(t, a)
	}
	h := &programHosts{j: j, a: a, b: b}
	h.w = &sweeps{j: j, hosts: []*machine{b, a}, logs: func() string {
		return a.log.String() + a.sessionLogs() + "\n--- machine B\n" + b.log.String() + b.sessionLogs()
	}}
	h.w.until(t, 2, "both hosts' driver reports", func(s *factory.State) bool { return len(s.Hosts(j.now().UnixMilli())) == 2 })
	for i := range 2 {
		h.stories = append(h.stories, j.x.story(t, fmt.Sprintf("deploy %d", i), "await"))
	}
	t.Cleanup(func() {
		for _, id := range h.stories {
			writeFile(t, filepath.Join(j.x.agentDir, "go-"+id), "")
		}
		a.d.Wait()
		b.d.Wait()
	})
	return h
}

func install(t *testing.T, m *machine) {
	t.Helper()
	program := filepath.Join(m.d.Path, deployProgram)
	writeFile(t, program, "#!/bin/sh\nexit 0\n")
	if err := os.Chmod(program, 0o755); err != nil {
		t.Fatal(err)
	}
}

func TestAC2AC3OnlyTheHostWithEveryProgramTheMemberNeedsClaimsItsStories(t *testing.T) {
	t.Parallel()
	h := hostsNeedingAProgram(t, true)
	h.w.until(t, 6, "both stories running on machine A", func(s *factory.State) bool {
		return len(sessionsByHost(s, h.j.now().UnixMilli())[h.a.name]) == len(h.stories)
	})
	s := h.j.state(t)
	if got := sessionsByHost(s, h.j.now().UnixMilli())[h.b.name]; len(got) != 0 {
		t.Fatalf("AC2: machine B, which lacks %s, runs %v\n%s", deployProgram, got, h.w.logs())
	}
	for _, id := range h.stories {
		claims := hubEvents(s, id, factory.OpClaim)
		if len(claims) == 0 {
			t.Fatalf("AC3: %s was never claimed\n%s", id, h.w.logs())
		}
		for _, c := range claims {
			if c.Actor != h.a.principal {
				t.Fatalf("AC2: %s was claimed by %s, not machine A, the only host with %s\n%s", id, c.Actor, deployProgram, h.w.logs())
			}
		}
	}
	if hosts := s.Hosts(h.j.now().UnixMilli()); len(hosts) != 2 || !hosts[0].Programs[deployProgram] || hosts[1].Programs[deployProgram] {
		t.Fatalf("AC2: the hosts do not report which has %s: %+v", deployProgram, hosts)
	}
}

func TestAC4AStoryNoJoinedHostCanRunWaitsAtBacklogNamingTheProgramAndEachHost(t *testing.T) {
	t.Parallel()
	h := hostsNeedingAProgram(t, false)
	for range 4 {
		h.w.round(t)
	}
	s := h.j.state(t)
	for _, id := range h.stories {
		it := s.Items[id]
		if it.Station != "backlog" || it.Lease != nil {
			t.Fatalf("AC4: %s stands at %s with lease %+v, not waiting at backlog\n%s", id, it.Station, it.Lease, h.w.logs())
		}
		w := it.CheckWait
		if w == nil {
			t.Fatalf("AC4: %s at backlog records no wait\n%s", id, h.w.logs())
		}
		for _, want := range []string{deployProgram, "host machine-a lacks " + deployProgram, "host machine-b lacks " + deployProgram} {
			if !strings.Contains(w.Cause, want) {
				t.Fatalf("AC4: %s's wait %q does not name %q\n%s", id, w.Cause, want, h.w.logs())
			}
		}
	}
	install(t, h.a)
	h.w.until(t, 8, "both stories running on machine A once it has the program", func(s *factory.State) bool {
		return len(sessionsByHost(s, h.j.now().UnixMilli())[h.a.name]) == len(h.stories)
	})
}
