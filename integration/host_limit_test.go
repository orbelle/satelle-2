package integration

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/driver"
	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/frame"
	"github.com/orbelle/satelle/v2/policy"
	"github.com/orbelle/satelle/v2/replica"
)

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

func hostLimitHub(t *testing.T, policyMax int) *joinedHub {
	t.Helper()
	return joinedHubOver(t, driverRepoTuned(t, false, func(project string) {
		for file, from := range map[string]string{"satelle.toml": "max_parallel = 2\n", "agents.toml": "max_parallel = 2\nlaunch"} {
			path := filepath.Join(project, file)
			b, err := os.ReadFile(path)
			if err != nil || !strings.Contains(string(b), from) {
				t.Fatalf("%s does not hold %q: %v", file, from, err)
			}
			to := fmt.Sprintf("max_parallel = %d\n", policyMax)
			if file == "agents.toml" {
				to = "launch"
			}
			writeFile(t, path, strings.Replace(string(b), from, to, 1))
		}
	}))
}

func hostLimit(t *testing.T, m *machine, n int) {
	t.Helper()
	writeFile(t, filepath.Join(m.dir, ".satelle", policy.HostFile), fmt.Sprintf("[driver]\nmax_parallel = %d\n", n))
	host, err := policy.LoadHostSettings(m.dir)
	if err != nil {
		t.Fatal(err)
	}
	m.d.HostDriver = host.Driver
}

func statusHosts(t *testing.T, j *joinedHub) ([]factory.HostLoad, string) {
	t.Helper()
	var fr frame.Frame
	if err := json.Unmarshal([]byte(j.x.c.expect(0, j.x.repo, "status", "--json")), &fr); err != nil {
		t.Fatal(err)
	}
	return fr.Hosts, j.x.c.expect(0, j.x.repo, "status")
}

func TestAC1AC4AHostsOwnMaxParallelHoldsItToTwoSessionsWhileTheOtherKeepsThePolicysThree(t *testing.T) {
	t.Parallel()
	j := hostLimitHub(t, 3)
	a, b := j.leased(j.machine(t, "machine-a")), j.leased(j.machine(t, "machine-b"))
	hostLimit(t, b, 2)
	logs := func() string { return a.log.String() + "\n--- machine B\n" + b.log.String() }
	a.sweep(t, t.Context())
	fa, fb := a.follow(t), b.follow(t)
	within(t, 60*time.Second, "both hosts' driver reports", logs, func() bool { return len(j.state(t).Hosts(j.now().UnixMilli())) == 2 })

	var stories []string
	for i := range 6 {
		stories = append(stories, j.x.story(t, fmt.Sprintf("limited %d", i), "await"))
	}
	defer func() {
		for _, id := range stories {
			writeFile(t, filepath.Join(j.x.agentDir, "go-"+id), "")
		}
		fa.halt()
		fb.halt()
		a.d.Wait()
		b.d.Wait()
	}()

	check := func() map[string][]string {
		by := sessionsByHost(j.state(t), j.now().UnixMilli())
		if len(by[b.name]) > 2 || len(by[a.name]) > 3 {
			t.Fatalf("AC1: machine A runs %d sessions (limit 3) and machine B %d (host.local.toml limit 2)\n%s", len(by[a.name]), len(by[b.name]), logs())
		}
		return by
	}
	within(t, 90*time.Second, "three sessions on machine A and two on machine B", logs, func() bool {
		by := check()
		return len(by[a.name]) == 3 && len(by[b.name]) == 2
	})
	for range 10 {
		check()
		time.Sleep(sweepInterval)
	}

	hosts, out := statusHosts(t, j)
	want := []factory.HostLoad{{Host: a.name, Running: 3, MaxParallel: 3, Primary: true, Ready: true}, {Host: b.name, Running: 2, MaxParallel: 2, Ready: true}}
	for i := range hosts {
		if hosts[i].Pressure == nil {
			t.Fatalf("AC2: host %s reports no pressure", hosts[i].Host)
		}
		hosts[i].Pressure = nil
	}
	if len(hosts) != 2 || hosts[0] != want[0] || hosts[1] != want[1] {
		t.Fatalf("AC4: status --json hosts %+v, want %+v", hosts, want)
	}
	if !strings.Contains(out, "hosts: machine-a 3/3 sessions (primary), machine-b 2/2 sessions") {
		t.Fatalf("AC4: status does not show each host's sessions against its own limit:\n%s", out)
	}
}

type countedTrain struct {
	driver.Ledger
	passes *atomic.Int32
}

func (c countedTrain) Snapshot() (*factory.State, error) {
	c.passes.Add(1)
	return c.Ledger.Snapshot()
}

func TestAC2AHostWithMaxParallelZeroStartsNoSessionYetRunsTheGatesReviewsAndTrainAsPrimary(t *testing.T) {
	t.Parallel()
	j := newJoinedHub(t)
	a, b := j.leased(j.machine(t, "machine-a")), j.leased(j.machine(t, "machine-b"))
	hostLimit(t, a, 0)
	var passes atomic.Int32
	a.d.AtEpoch = func(n uint64) driver.Ledger { return countedTrain{Ledger: a.store.AtDriverEpoch(n), passes: &passes} }
	a.d.Train = &driver.Train{Ledger: a.store, Actor: a.principal, Control: a.dir, Log: a.log, Tick: time.Second, Bin: j.x.c.bin}
	id := j.x.story(t, "zero sessions here", "work")
	a.sweep(t, t.Context())
	if !a.d.Primary() {
		t.Fatalf("AC2: machine A does not hold the driver lease:\n%s", a.log.String())
	}
	j.sweepUntil(t, a, id+" at code", func(s *factory.State) bool { return s.Items[id].Station == "code" })
	for range 3 {
		a.sweep(t, t.Context())
		time.Sleep(sweepInterval)
	}
	if s := j.state(t); s.Items[id].Lease != nil || len(hubEvents(s, id, factory.OpClaim)) != 0 {
		t.Fatalf("AC2: machine A with max_parallel = 0 started a performer session: %+v\n%s", s.Items[id].Lease, a.log.String())
	}
	hosts, out := statusHosts(t, j)
	if len(hosts) != 1 || hosts[0].Host != a.name || hosts[0].MaxParallel != 0 || hosts[0].Running != 0 {
		t.Fatalf("AC2, AC4: status hosts %+v, want machine-a at 0 of 0", hosts)
	}
	if !strings.Contains(out, "hosts: machine-a 0/0 sessions (primary)") {
		t.Fatalf("AC4: status does not show machine A against its own limit of 0:\n%s", out)
	}

	j.sweepUntil(t, b, id+" presented by machine B's session", presentedAt(id, 1))
	if claims := hubEvents(j.state(t), id, factory.OpClaim); len(claims) != 1 || claims[0].Actor != b.principal {
		t.Fatalf("AC2: the claims are %+v, want machine B's only", claims)
	}
	s := j.sweepUntil(t, a, id+" at approval", func(s *factory.State) bool { return s.Items[id].Station == "approval" })
	within(t, 60*time.Second, "machine A's review at approval", a.log.String, func() bool {
		a.sweep(t, t.Context())
		return strings.Contains(a.log.String(), id+": reviewed at approval")
	})
	if strings.Contains(b.log.String(), "reviewing at approval") {
		t.Fatalf("AC2: machine B reviewed, not the primary:\n%s", b.log.String())
	}
	for _, gate := range []string{"scope", "unit"} {
		got := gateResults(t, s, id, gate)
		if len(got) == 0 || got[0].Host != a.name {
			t.Fatalf("AC2: the %s gate results %+v, want them from machine A, the primary at max_parallel 0", gate, got)
		}
	}
	a.d.Wait()
	if passes.Load() == 0 {
		t.Fatalf("AC2: machine A at max_parallel 0 ran no train pass as primary:\n%s", a.log.String())
	}
}

func TestAC3AHostLimitAboveThePolicysIsRefusedByValidateAndServeNamingBothValues(t *testing.T) {
	t.Parallel()
	x := driverRepo(t, false)
	want := "max_parallel = 3 is above the policy's [driver] max_parallel = 2"
	writeFile(t, filepath.Join(x.project, policy.HostFile), "[driver]\nmax_parallel = 3\n")
	if out := x.c.expect(0, x.repo, "validate"); !strings.Contains(out, want) {
		t.Fatalf("AC3: validate does not refuse the host's max_parallel naming both values:\n%s", out)
	}
	if got, out, errOut := x.c.exec(x.repo, "", nil, "serve", "--once", "--adopt-existing"); got == 0 || !strings.Contains(out+errOut, want) {
		t.Fatalf("AC3: serve exit %d, want a refusal naming both values:\n%s%s", got, out, errOut)
	}
	writeFile(t, filepath.Join(x.project, policy.HostFile), "[driver]\nmax_parallel = 2\n")
	if out := x.c.expect(0, x.repo, "validate"); strings.Contains(out, "max_parallel") {
		t.Fatalf("AC3: validate refuses a host limit equal to the policy's:\n%s", out)
	}
}
