package integration

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/frame"
	"github.com/orbelle/satelle/v2/replica"
)

const balanceInterval = 30 * time.Second

func balancedHub(t *testing.T) *joinedHub {
	t.Helper()
	return joinedHubOver(t, driverRepoTuned(t, false, func(project string) {
		for file, from := range map[string]string{"satelle.toml": "max_parallel = 2\n", "agents.toml": "max_parallel = 2\nlaunch"} {
			path := filepath.Join(project, file)
			b, err := os.ReadFile(path)
			if err != nil || !strings.Contains(string(b), from) {
				t.Fatalf("%s does not hold %q: %v", file, from, err)
			}
			to := "max_parallel = 4\n"
			if file == "agents.toml" {
				to = "launch"
			}
			writeFile(t, path, strings.Replace(string(b), from, to, 1))
		}
	}))
}

type follower struct {
	stop chan struct{}
	done chan struct{}
}

func (m *machine) follow(t *testing.T) *follower {
	t.Helper()
	f := &follower{stop: make(chan struct{}), done: make(chan struct{})}
	ctx, cancel := context.WithCancel(t.Context())
	moved := make(chan struct{}, 1)
	go m.store.Follow(ctx, func(r replica.Followed) {
		if r.Moved {
			select {
			case moved <- struct{}{}:
			default:
			}
		}
	})
	go func() {
		defer close(f.done)
		defer cancel()
		for {
			if err := m.d.Sweep(t.Context()); err != nil && t.Context().Err() == nil {
				m.d.Log.Write([]byte("sweep: " + err.Error() + "\n"))
			}
			var due <-chan time.Time
			if next := m.d.Next(); !next.IsZero() {
				due = time.After(time.Until(next))
			}
			select {
			case <-f.stop:
				return
			case <-t.Context().Done():
				return
			case <-moved:
			case <-due:
			}
		}
	}()
	return f
}

func (f *follower) halt() {
	close(f.stop)
	<-f.done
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

type balancedEight struct {
	j       *joinedHub
	a, b    *machine
	fa, fb  *follower
	logs    func() string
	stories []string
}

func shareEightStories(t *testing.T, queued func()) *balancedEight {
	t.Helper()
	j := balancedHub(t)
	a, b := j.leased(j.machine(t, "machine-a")), j.leased(j.machine(t, "machine-b"))
	e := &balancedEight{j: j, a: a, b: b, logs: func() string { return a.log.String() + "\n--- machine B\n" + b.log.String() }}
	a.sweep(t, t.Context())
	e.fa, e.fb = a.follow(t), b.follow(t)
	t.Cleanup(func() {
		for _, id := range e.stories {
			writeFile(t, filepath.Join(j.x.agentDir, "go-"+id), "")
		}
		for _, f := range []*follower{e.fa, e.fb} {
			select {
			case <-f.done:
			default:
				f.halt()
			}
		}
		a.d.Wait()
		b.d.Wait()
	})
	within(t, 60*time.Second, "both hosts' driver reports", e.logs, func() bool { return len(j.state(t).Hosts(j.now().UnixMilli())) == 2 })

	for i := range 8 {
		e.stories = append(e.stories, j.x.story(t, fmt.Sprintf("shared %d", i), "await"))
	}
	atCode := func(s *factory.State) bool {
		for _, id := range e.stories {
			if s.Items[id].Station != "code" {
				return false
			}
		}
		return true
	}
	seen := false
	within(t, 90*time.Second, "four sessions on each host", e.logs, func() bool {
		s := j.state(t)
		now := j.now().UnixMilli()
		by := sessionsByHost(s, now)
		if d := len(by[a.name]) - len(by[b.name]); (d > 1 || d < -1) && len(by[a.name]) < 4 && len(by[b.name]) < 4 {
			t.Fatalf("AC1: machine A runs %d sessions and machine B %d while both have free slots\n%s", len(by[a.name]), len(by[b.name]), e.logs())
		}
		if !seen && atCode(s) {
			seen = true
			if queued != nil {
				queued()
			}
		}
		return len(by[a.name]) == 4 && len(by[b.name]) == 4
	})
	return e
}

func TestAC1AC2AC4AC5TwoJoinedHostsShareEightStoriesFourEachAndAHostThatStopsReportingHandsItsShareOver(t *testing.T) {
	t.Parallel()
	e := shareEightStories(t, nil)
	j, a, b, fa, logs := e.j, e.a, e.b, e.fa, e.logs
	release := func(ids ...string) {
		for _, id := range ids {
			writeFile(t, filepath.Join(j.x.agentDir, "go-"+id), "")
		}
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
	e.stories = append(e.stories, extra...)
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
