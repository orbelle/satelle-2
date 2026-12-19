//go:build !race

package integration

import (
	"encoding/json"
	"fmt"
	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/frame"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestAC1AC2AC4AC5TwoJoinedHostsShareEightStoriesFourEachAndAHostThatStopsReportingHandsItsShareOver(t *testing.T) {
	t.Parallel()
	j := balancedHub(t)
	a, b := j.leased(j.machine(t, "machine-a")), j.leased(j.machine(t, "machine-b"))
	logs := func() string { return a.log.String() + "\n--- machine B\n" + b.log.String() }
	a.sweep(t, t.Context())
	fa, fb := a.follow(t), b.follow(t)
	within(t, 60*time.Second, "both hosts' driver reports", logs, func() bool { return len(j.state(t).Hosts(j.now().UnixMilli())) == 2 })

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
		for _, f := range []*follower{fa, fb} {
			select {
			case <-f.done:
			default:
				f.halt()
			}
		}
		a.d.Wait()
		b.d.Wait()
	}()

	queued := func(s *factory.State) bool {
		for _, id := range stories {
			if s.Items[id].Station != "code" {
				return false
			}
		}
		return true
	}
	var reached time.Time
	within(t, 90*time.Second, "four sessions on each host", logs, func() bool {
		s := j.state(t)
		now := j.now().UnixMilli()
		by := sessionsByHost(s, now)
		if d := len(by[a.name]) - len(by[b.name]); (d > 1 || d < -1) && len(by[a.name]) < 4 && len(by[b.name]) < 4 {
			t.Fatalf("AC1: machine A runs %d sessions and machine B %d while both have free slots\n%s", len(by[a.name]), len(by[b.name]), logs())
		}
		if reached.IsZero() && queued(s) {
			reached = time.Now()
		}
		return len(by[a.name]) == 4 && len(by[b.name]) == 4
	})
	if took := time.Since(reached); took > balanceInterval {
		t.Fatalf("AC5: four sessions each took %s once all eight stories were queued, more than one sweep interval (%s)\n%s", took, balanceInterval, logs())
	}

	var fr frame.Frame
	if err := json.Unmarshal([]byte(j.x.c.expect(0, j.x.repo, "status", "--json")), &fr); err != nil {
		t.Fatal(err)
	}
	want := []factory.HostLoad{{Host: a.name, Running: 4, MaxParallel: 4, Primary: true, Ready: true}, {Host: b.name, Running: 4, MaxParallel: 4, Ready: true}}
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
	within(t, 60*time.Second, "the two left-over stories queued at code", logs, func() bool {
		s := j.state(t)
		return s.Items[extra[0]].Station == "code" && s.Items[extra[1]].Station == "code"
	})
	fa.halt()

	by := sessionsByHost(j.state(t), j.now().UnixMilli())
	release(by[a.name]...)
	within(t, 60*time.Second, "machine A's sessions presented", logs, func() bool {
		return len(sessionsByHost(j.state(t), j.now().UnixMilli())[a.name]) == 0
	})
	release(by[b.name]...)
	within(t, 60*time.Second, "machine B's claim of one left-over story", logs, func() bool {
		s := j.state(t)
		return s.Items[extra[0]].Lease != nil || s.Items[extra[1]].Lease != nil
	})
	within(t, 30*time.Second, "machine B holding the other left-over story back for machine A", logs, func() bool {
		return strings.Contains(b.log.String(), "balance: host machine-b runs 1 session(s), more than host machine-a's 0 of 4")
	})
	s := j.state(t)
	if got := sessionsByHost(s, j.now().UnixMilli())[b.name]; len(got) != 1 {
		t.Fatalf("AC1: while machine A reports with no session, machine B runs %v, want one\n%s", got, logs())
	}

	j.skew.Add(int64(factory.HostLive + time.Second))
	within(t, 30*time.Second, "machine B's claim of machine A's share", logs, func() bool {
		s := j.state(t)
		return s.Items[extra[0]].Lease != nil && s.Items[extra[1]].Lease != nil
	})
	s = j.state(t)
	now := j.now().UnixMilli()
	if got := sessionsByHost(s, now)[b.name]; len(got) != 2 {
		t.Fatalf("AC5: once machine A stopped reporting, machine B runs %v, want both left-over stories\n%s", got, logs())
	}
	within(t, 30*time.Second, "machine B alone among the live hosts, running two sessions", logs, func() bool {
		hosts := j.state(t).Hosts(j.now().UnixMilli())
		return len(hosts) == 1 && hosts[0].Host == b.name && hosts[0].Running == 2
	})
	for _, id := range extra {
		if claims := hubEvents(s, id, factory.OpClaim); len(claims) != 1 || claims[0].Actor != b.principal {
			t.Fatalf("AC5: %s claims %+v, want one by machine B", id, claims)
		}
	}
}
