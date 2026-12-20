package integration

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/frame"
)

func balancedHub(t *testing.T) *joinedHub {
	t.Helper()
	return balancedHubOf(t, hostSlots)
}

func balancedHubOf(t *testing.T, slots int) *joinedHub {
	t.Helper()
	return joinedHubOver(t, driverRepoTuned(t, false, func(project string) {
		for file, from := range map[string]string{"satelle.toml": "max_parallel = 2\n", "agents.toml": "max_parallel = 2\nlaunch"} {
			path := filepath.Join(project, file)
			b, err := os.ReadFile(path)
			if err != nil || !strings.Contains(string(b), from) {
				t.Fatalf("%s does not hold %q: %v", file, from, err)
			}
			to := fmt.Sprintf("max_parallel = %d\n", slots)
			if file == "agents.toml" {
				to = "launch"
			}
			writeFile(t, path, strings.Replace(string(b), from, to, 1))
		}
	}))
}

const (
	sweepTick   = time.Second
	hostSlots   = 4
	shareSweeps = 3
	hubPatience = 5 * time.Minute
	aheadOfWall = 2 * time.Hour
)

type sweeps struct {
	j       *joinedHub
	hosts   []*machine
	logs    func() string
	waiting func(*factory.State) []string
	idle    idleHosts
}

func (w *sweeps) round(t *testing.T) {
	t.Helper()
	for _, m := range w.hosts {
		before := len(sessionsByHost(w.j.state(t), w.j.now().UnixMilli())[m.name])
		m.sweep(t, t.Context())
		if w.waiting == nil {
			continue
		}
		s := w.j.state(t)
		after := len(sessionsByHost(s, w.j.now().UnixMilli())[m.name])
		if fault := w.idle.note(m.name, before, after, len(w.waiting(s))); fault != "" {
			t.Fatalf("%s\n%s", fault, w.logs())
		}
	}
	w.j.skew.Add(int64(sweepTick))
}

func (w *sweeps) reportAfresh(t *testing.T) {
	t.Helper()
	w.j.skew.Add(int64(factory.HostReportEvery))
	for _, m := range w.hosts {
		m.sweep(t, t.Context())
	}
	if hosts := w.j.state(t).Hosts(w.j.now().UnixMilli()); len(hosts) != len(w.hosts) {
		t.Fatalf("after a report interval every host reports, but the live hosts are %+v\n%s", hosts, w.logs())
	}
}

func (m *machine) patient(t *testing.T) {
	t.Helper()
	settings := filepath.Join(m.dir, ".satelle", "hub.local.toml")
	b, err := os.ReadFile(settings)
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, settings, string(b)+fmt.Sprintf("timeout = %q\n", hubPatience))
	m.store.Timeout = hubPatience
}

type idleHosts map[string]int

func (idle idleHosts) note(host string, before, after, waiting int) string {
	if after >= hostSlots || after > before || waiting == 0 {
		idle[host] = 0
		return ""
	}
	idle[host]++
	if n := idle[host]; n > 1 {
		return fmt.Sprintf("AC3: host %s had %d free slot(s) and claimed none of %d waiting stories for %d sweeps in a row", host, hostSlots-after, waiting, n)
	}
	return ""
}

func (w *sweeps) until(t *testing.T, bound int, what string, cond func(*factory.State) bool) int {
	t.Helper()
	for n := 1; n <= bound; n++ {
		w.round(t)
		if cond(w.j.state(t)) {
			return n
		}
	}
	t.Fatalf("AC1: %s not reached within %d sweeps of each host (sessions by host %v)\n%s",
		what, bound, sessionsByHost(w.j.state(t), w.j.now().UnixMilli()), w.logs())
	return 0
}

func sessionsByHost(s *factory.State, now int64) map[string][]string {
	out := map[string][]string{}
	for id, it := range s.Items {
		if it.HoldsPerformerSlot(now) {
			out[it.SessionHost()] = append(out[it.SessionHost()], id)
		}
	}
	return out
}

func TestAC1AC2AC4AC5TwoJoinedHostsShareEightStoriesFourEachAndAHostThatStopsReportingHandsItsShareOver(t *testing.T) {
	t.Parallel()
	j := balancedHub(t)
	j.pin(aheadOfWall)
	a, b := j.leased(j.machine(t, "machine-a")), j.leased(j.machine(t, "machine-b"))
	for _, m := range []*machine{a, b} {
		m.patient(t)
	}
	logs := func() string {
		return a.log.String() + a.sessionLogs() + "\n--- machine B\n" + b.log.String() + b.sessionLogs()
	}
	w := &sweeps{j: j, hosts: []*machine{a, b}, logs: logs, idle: idleHosts{}}
	w.until(t, 2, "both hosts' driver reports", func(s *factory.State) bool { return len(s.Hosts(j.now().UnixMilli())) == 2 })

	var stories []string
	for i := range 8 {
		stories = append(stories, j.x.story(t, fmt.Sprintf("shared %d", i), "await"))
	}
	release := func(ids ...string) {
		for _, id := range ids {
			writeFile(t, filepath.Join(j.x.agentDir, "go-"+id), "")
		}
	}
	defer func() {
		release(stories...)
		a.d.Wait()
		b.d.Wait()
	}()

	atCode := func(s *factory.State, ids ...string) bool {
		for _, id := range ids {
			if s.Items[id].Station != "code" {
				return false
			}
		}
		return true
	}
	unclaimed := func(s *factory.State) []string {
		var out []string
		for _, id := range stories {
			if it := s.Items[id]; it.Station == "code" && it.Lease == nil && (it.Git == nil || it.Git.Presented == nil) {
				out = append(out, id)
			}
		}
		return out
	}
	w.waiting = unclaimed
	queued := w.until(t, 3, "the eight stories queued at code", func(s *factory.State) bool { return atCode(s, stories...) })
	shared := func(s *factory.State) bool {
		by := sessionsByHost(s, j.now().UnixMilli())
		if d := len(by[a.name]) - len(by[b.name]); (d > 1 || d < -1) && len(by[a.name]) < hostSlots && len(by[b.name]) < hostSlots {
			t.Fatalf("AC1: machine A runs %d sessions and machine B %d while both have free slots\n%s", len(by[a.name]), len(by[b.name]), logs())
		}
		return len(by[a.name]) == hostSlots && len(by[b.name]) == hostSlots
	}
	took := 0
	if !shared(j.state(t)) {
		took = w.until(t, shareSweeps, "four sessions on each host", shared)
	}
	t.Logf("queued after %d sweeps, four each %d sweeps later", queued, took)
	w.waiting = nil
	w.reportAfresh(t)

	var fr frame.Frame
	if err := json.Unmarshal([]byte(j.x.c.expect(0, j.x.repo, "status", "--json")), &fr); err != nil {
		t.Fatal(err)
	}
	want := []factory.HostLoad{{Host: a.name, Running: 4, MaxParallel: 4, Primary: true, Ready: true}, {Host: b.name, Running: 4, MaxParallel: 4, Ready: true}}
	for i := range fr.Hosts {
		if fr.Hosts[i].Pressure == nil {
			t.Fatalf("AC2: host %s reports no pressure", fr.Hosts[i].Host)
		}
		fr.Hosts[i].Pressure = nil
	}
	if len(fr.Hosts) != 2 || fr.Hosts[0] != want[0] || fr.Hosts[1] != want[1] {
		t.Fatalf("AC4: status --json hosts %+v, want %+v", fr.Hosts, want)
	}
	if out := j.x.c.expect(0, j.x.repo, "tui", "--once"); !strings.Contains(out, "hosts: machine-a 4/4 sessions (primary), machine-b 4/4 sessions") {
		t.Fatalf("AC4: tui --once does not show each host's load:\n%s", out)
	}
	if out := j.x.c.expect(0, j.x.repo, "status"); !strings.Contains(out, "hosts: machine-a 4/4 sessions (primary), machine-b 4/4 sessions") {
		t.Fatalf("AC4: status does not show each host's load:\n%s", out)
	}

	extra := []string{j.x.story(t, "left over 1", "await"), j.x.story(t, "left over 2", "await")}
	stories = append(stories, extra...)
	w.until(t, 3, "the two left-over stories queued at code", func(s *factory.State) bool { return atCode(s, extra...) })
	w.hosts = []*machine{b}

	by := sessionsByHost(j.state(t), j.now().UnixMilli())
	settle := func(m *machine) {
		release(by[m.name]...)
		m.d.Wait()
		if got := sessionsByHost(j.state(t), j.now().UnixMilli())[m.name]; len(got) != 0 {
			t.Fatalf("%s's sessions ended but %v still hold a slot\n%s", m.name, got, logs())
		}
	}
	settle(a)
	settle(b)
	waiting := unclaimed(j.state(t))
	if len(waiting) < len(extra) {
		t.Fatalf("with both hosts idle, %v wait at code, want at least the two left-over stories\n%s", waiting, logs())
	}
	for _, id := range waiting {
		if err := os.Remove(filepath.Join(j.x.agentDir, "go-"+id)); err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
	}
	runsOnB := func(n int) func(*factory.State) bool {
		return func(s *factory.State) bool { return len(sessionsByHost(s, j.now().UnixMilli())[b.name]) >= n }
	}
	w.until(t, 1, "machine B's claim of one waiting story", runsOnB(1))
	if line := "balance: host machine-b runs 1 session(s), more than host machine-a's 0 of 4"; !strings.Contains(b.log.String(), line) {
		t.Fatalf("AC1: machine B does not log that it holds the other waiting stories back for machine A (%q)\n%s", line, logs())
	}
	s := j.state(t)
	if got := sessionsByHost(s, j.now().UnixMilli())[b.name]; len(got) != 1 {
		t.Fatalf("AC1: while machine A reports with no session, machine B runs %v, want one\n%s", got, logs())
	}

	j.skew.Add(int64(factory.HostLive + time.Second))
	share := min(hostSlots, len(waiting))
	w.until(t, 1, "machine B's claim of machine A's share", runsOnB(share))
	s = j.state(t)
	now := j.now().UnixMilli()
	got := sessionsByHost(s, now)[b.name]
	if len(got) != share {
		t.Fatalf("AC5: once machine A stopped reporting, machine B runs %v, want %d of the waiting stories %v\n%s", got, share, waiting, logs())
	}
	if hosts := s.Hosts(now); len(hosts) != 1 || hosts[0].Host != b.name || hosts[0].Running != share {
		t.Fatalf("AC5: the live hosts are %+v, want machine B alone running %d sessions\n%s", hosts, share, logs())
	}
	for _, id := range got {
		claims := hubEvents(s, id, factory.OpClaim)
		if !slices.Contains(waiting, id) || len(claims) == 0 || claims[len(claims)-1].Actor != b.principal {
			t.Fatalf("AC5: machine B runs %s, claimed by %+v, want a story of %v claimed by machine B", id, claims, waiting)
		}
	}
}

func TestAC3AHostLeftIdleWithFreeSlotsForMoreThanOneSweepFailsNamingTheHostAndTheSweepCount(t *testing.T) {
	idle := idleHosts{}
	if fault := idle.note("machine-b", 0, 0, 6); fault != "" {
		t.Fatalf("AC3: one idle sweep is a fault: %s", fault)
	}
	if fault := idle.note("machine-a", 1, 2, 6); fault != "" {
		t.Fatalf("AC3: a host that claimed is a fault: %s", fault)
	}
	fault := idle.note("machine-b", 0, 0, 6)
	if !strings.Contains(fault, "host machine-b") || !strings.Contains(fault, "for 2 sweeps in a row") {
		t.Fatalf("AC3: a second idle sweep of machine-b reports %q, want the host and the sweep count", fault)
	}
	if fault := idle.note("machine-a", 4, 4, 6); fault != "" {
		t.Fatalf("AC3: a full host is a fault: %s", fault)
	}
	if fault := idle.note("machine-a", 2, 2, 0); fault != "" {
		t.Fatalf("AC3: a host with nothing waiting is a fault: %s", fault)
	}
}
