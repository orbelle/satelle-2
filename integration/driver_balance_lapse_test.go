package integration

import (
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
)

const lapseSlots = 3

type lapseHosts struct {
	j       *joinedHub
	a, b    *machine
	w       *sweeps
	stories []string
}

func twoHostsWithSixStories(t *testing.T, bSweeps bool) *lapseHosts {
	t.Helper()
	j := balancedHubOf(t, lapseSlots)
	j.pin(aheadOfWall)
	a, b := j.leased(j.machine(t, "machine-a")), j.leased(j.machine(t, "machine-b"))
	for _, m := range []*machine{a, b} {
		m.patient(t)
	}
	logs := func() string {
		return a.log.String() + a.sessionLogs() + "\n--- machine B\n" + b.log.String() + b.sessionLogs()
	}
	w := &sweeps{j: j, hosts: []*machine{a, b}, logs: logs}
	w.until(t, 2, "both hosts' driver reports", func(s *factory.State) bool { return len(s.Hosts(j.now().UnixMilli())) == 2 })
	if !bSweeps {
		w.hosts = []*machine{a}
	}
	h := &lapseHosts{j: j, a: a, b: b, w: w}
	for i := range 6 {
		h.stories = append(h.stories, j.x.story(t, fmt.Sprintf("deferred %d", i), "await"))
	}
	t.Cleanup(func() {
		for _, id := range h.stories {
			writeFile(t, filepath.Join(j.x.agentDir, "go-"+id), "")
		}
		a.d.Wait()
		b.d.Wait()
	})
	w.until(t, 3, "the six stories queued at code", func(s *factory.State) bool {
		for _, id := range h.stories {
			if it := s.Items[id]; it.Station != "code" {
				return false
			}
		}
		return true
	})
	return h
}

func (h *lapseHosts) runningOn(t *testing.T, m *machine) []string {
	t.Helper()
	return sessionsByHost(h.j.state(t), h.j.now().UnixMilli())[m.name]
}

var deferredLine = regexp.MustCompile(`balance: host machine-a runs \d+ session\(s\), more than host machine-b's \d+ of \d+; (\S+) and the stories after it wait`)

func lapsedLine(id string) string {
	return fmt.Sprintf("balance: %s waited one sweep for host machine-b, which did not start it; the deferral lapsed, so host machine-a starts it in its free slot", id)
}

func TestAC1AC3AC4AHostStartsTheStoriesItDeferredWhenTheOtherHostTakesNoneByItsNextSweep(t *testing.T) {
	t.Parallel()
	h := twoHostsWithSixStories(t, false)
	h.w.until(t, 2, "three sessions on machine A", func(s *factory.State) bool {
		return len(sessionsByHost(s, h.j.now().UnixMilli())[h.a.name]) == lapseSlots
	})
	if got := h.runningOn(t, h.b); len(got) != 0 {
		t.Fatalf("AC4: machine B, which never sweeps, runs %v\n%s", got, h.w.logs())
	}
	if hosts := h.j.state(t).Hosts(h.j.now().UnixMilli()); len(hosts) != 2 {
		t.Fatalf("AC4: machine B stopped counting as a live host, so nothing was deferred to it: %+v\n%s", hosts, h.w.logs())
	}
	log := h.a.log.String()
	deferred := deferredLine.FindStringSubmatch(log)
	if deferred == nil {
		t.Fatalf("AC1: machine A never deferred a story to machine B\n%s", h.w.logs())
	}
	if !slices.Contains(h.runningOn(t, h.a), deferred[1]) {
		t.Fatalf("AC1: machine A deferred %s to machine B and does not run it a sweep later: it runs %v\n%s", deferred[1], h.runningOn(t, h.a), h.w.logs())
	}
	if !strings.Contains(log, lapsedLine(deferred[1])) {
		t.Fatalf("AC3: machine A's log does not name %s and that its deferral lapsed (%q)\n%s", deferred[1], lapsedLine(deferred[1]), h.w.logs())
	}
}

func TestAC2AHostDoesNotStartADeferredStoryTheOtherHostStartedBeforeItsNextSweep(t *testing.T) {
	t.Parallel()
	h := twoHostsWithSixStories(t, true)
	h.w.until(t, 2, "every slot of both hosts in use", func(s *factory.State) bool {
		by := sessionsByHost(s, h.j.now().UnixMilli())
		return len(by[h.a.name]) == lapseSlots && len(by[h.b.name]) == lapseSlots
	})
	s := h.j.state(t)
	log := h.a.log.String()
	taken := 0
	for _, m := range deferredLine.FindAllStringSubmatch(log, -1) {
		id := m[1]
		if !slices.Contains(sessionsByHost(s, h.j.now().UnixMilli())[h.b.name], id) {
			continue
		}
		taken++
		for _, c := range hubEvents(s, id, factory.OpClaim) {
			if c.Actor != h.b.principal {
				t.Fatalf("AC2: %s, which machine A deferred and machine B started, was claimed by %s\n%s", id, c.Actor, h.w.logs())
			}
		}
		if strings.Contains(log, lapsedLine(id)) {
			t.Fatalf("AC2: machine A started %s after machine B had\n%s", id, h.w.logs())
		}
	}
	if taken == 0 {
		t.Fatalf("AC2: machine B started none of the stories machine A deferred\n%s", h.w.logs())
	}
}
