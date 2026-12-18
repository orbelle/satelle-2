package integration

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/driver"
	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/gitx"
	"github.com/orbelle/satelle/v2/hub"
)

type outageClock struct{ at atomic.Int64 }

func (c *outageClock) now() time.Time       { return time.UnixMilli(c.at.Load()) }
func (c *outageClock) pass(d time.Duration) { c.at.Add(d.Milliseconds()) }
func (c *outageClock) stamp() string        { return c.now().UTC().Format(time.RFC3339) }

type outageMachine struct {
	*machine
	clock   *outageClock
	reaches atomic.Int32
}

func (j *joinedHub) outageMachine(t *testing.T, name string) *outageMachine {
	t.Helper()
	o := &outageMachine{machine: j.machine(t, name), clock: &outageClock{}}
	o.clock.at.Store(time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC).UnixMilli())
	o.d.Clock = o.clock.now
	o.d.Hub = func() error { o.reaches.Add(1); return o.store.Reach() }
	o.d.AtEpoch = func(n uint64) driver.Ledger { return o.store.AtDriverEpoch(n) }
	t.Cleanup(func() {
		o.d.Drain()
		o.d.Stop(30 * time.Second)
	})
	return o
}

func (o *outageMachine) offlineSweep(t *testing.T) {
	t.Helper()
	if err := o.d.Sweep(t.Context()); err != nil {
		t.Fatalf("%s: a sweep while the hub does not answer: %v\n%s", o.name, err, o.log.String())
	}
}

func (o *outageMachine) answer() {
	o.front.down.Store(false)
	o.clock.pass(driver.OutageRetryLast)
}

func (o *outageMachine) status(t *testing.T) string {
	t.Helper()
	cmd := exec.Command(o.bin, "status")
	cmd.Dir, cmd.Env = o.dir, commandEnv(t, o.env...)
	var out bytes.Buffer
	cmd.Stdout = &out
	if err := cmd.Run(); err != nil {
		t.Fatalf("satelle status: %v\n%s", err, out.String())
	}
	return out.String()
}

func killPidFile(t *testing.T, path string) {
	t.Cleanup(func() {
		if b, err := os.ReadFile(path); err == nil {
			for _, f := range strings.Fields(string(b)) {
				var pid int
				if _, err := fmt.Sscan(f, &pid); err == nil && pid > 0 {
					_ = syscall.Kill(-pid, syscall.SIGKILL)
				}
			}
		}
	})
}

func opsSince(s *factory.State, from int, id string) []string {
	var out []string
	for _, e := range s.Events[from:] {
		if e.Subject == id {
			out = append(out, e.Operation)
		}
	}
	return out
}

func TestAC1AHubThatStopsAnsweringStopsNewWorkLogsItOnceBacksOffAndShowsInStatus(t *testing.T) {
	t.Parallel()
	j := newJoinedHub(t)
	m := j.outageMachine(t, "machine-a")
	id := j.x.story(t, "offline", "hang")
	killPidFile(t, filepath.Join(j.x.agentDir, "pid-"+id+"-1"))
	if err := m.store.Sync(t.Context(), false); err != nil {
		t.Fatal(err)
	}
	before := len(j.state(t).Events)
	station := j.state(t).Items[id].Station

	m.front.down.Store(true)
	since := m.clock.stamp()
	var waits []time.Duration
	for i := range 7 {
		m.offlineSweep(t)
		m.offlineSweep(t)
		if got := m.reaches.Load(); got != int32(i+1) {
			t.Fatalf("AC1: %d asks of the hub after %d backoffs; a sweep inside the backoff asked again", got, i+1)
		}
		wait := time.Until(m.d.Next()).Round(time.Second)
		waits = append(waits, wait)
		m.clock.pass(wait)
	}
	want := []time.Duration{5 * time.Second, 10 * time.Second, 20 * time.Second, 40 * time.Second, time.Minute, time.Minute, time.Minute}
	if fmt.Sprint(waits) != fmt.Sprint(want) {
		t.Fatalf("AC1: the driver retried after %v, want %v", waits, want)
	}
	s := j.state(t)
	if ops := opsSince(s, before, id); len(ops) != 0 || s.Items[id].Station != station {
		t.Fatalf("AC1: the hub recorded %v for %s during the outage (station %s, was %s)", ops, id, s.Items[id].Station, station)
	}
	if n := len(s.Events) - before; n != 0 {
		t.Fatalf("AC1: the hub recorded %d events during the outage", n)
	}
	logged := "hub unreachable since " + since
	if n := strings.Count(m.log.String(), "hub unreachable since "); n != 1 || !strings.Contains(m.log.String(), logged) {
		t.Fatalf("AC1: %q logged %d times, want once:\n%s", logged, n, m.log.String())
	}
	if out := m.status(t); !strings.Contains(out, "hub unreachable since "+since) {
		t.Fatalf("AC1: satelle status does not show the hub unreachable since %s:\n%s", since, out)
	}

	m.answer()
	j.sweepUntil(t, m.machine, id+" claimed once the hub answers", func(s *factory.State) bool { return claimsOf(s, id) == 1 })
	if !strings.Contains(m.log.String(), "hub answers again") {
		t.Fatalf("AC1: the reconnection is not logged:\n%s", m.log.String())
	}
	if out := m.status(t); strings.Contains(out, "unreachable since") {
		t.Fatalf("AC1: satelle status still shows the hub unreachable after it answered:\n%s", out)
	}
}

func TestAC2ASessionRidesOutAnOutageShorterThanItsLeaseAndItsNextRenewalSucceeds(t *testing.T) {
	t.Parallel()
	j := newJoinedHub(t)
	m := j.outageMachine(t, "machine-a")
	id := j.x.story(t, "short outage", "await")
	pidFile := filepath.Join(j.x.agentDir, "pid-"+id+"-1")
	killPidFile(t, pidFile)
	j.sweepUntil(t, m.machine, id+"'s live session", func(s *factory.State) bool {
		_, err := os.Stat(pidFile)
		return err == nil && s.Items[id].Run != nil && s.Items[id].Run.State == factory.RunLive
	})
	pid := pidOf(t, pidFile)

	m.front.down.Store(true)
	j.skew.Add(int64(150 * time.Second))
	within(t, 30*time.Second, "a renewal the hub does not answer", m.log.String, func() bool {
		return strings.Contains(m.log.String(), fmt.Sprintf("%s: renewal of epoch 1: the hub did not answer", id))
	})
	m.offlineSweep(t)
	before := len(j.state(t).Events)

	m.answer()
	within(t, 30*time.Second, "the next renewal at the hub", m.log.String, func() bool {
		for _, e := range j.state(t).Events[before:] {
			if e.Subject == id && e.Operation == factory.OpRenew && e.Epoch == 1 {
				return true
			}
		}
		return false
	})
	m.sweep(t, t.Context())
	s := j.state(t)
	if lapses := hubEvents(s, id, factory.OpLapse); len(lapses) != 0 {
		t.Fatalf("AC2: a lapse was recorded for the outage: %+v\n%s", lapses, m.log.String())
	}
	if !running(pid) || s.Items[id].Lease == nil || s.Items[id].Lease.Epoch != 1 || claimsOf(s, id) != 1 {
		t.Fatalf("AC2: the session did not keep running under epoch 1 (running %v, lease %+v)\n%s", running(pid), s.Items[id].Lease, m.log.String())
	}
	if strings.Contains(m.log.String(), "cached expiry") {
		t.Fatalf("AC2: the session was stopped at its cached expiry:\n%s", m.log.String())
	}
}

func TestAC3AnOutageBeyondTheCachedExpiryStopsTheSessionKeepsItsTreeAndNamesItsOrphanAtTheNextDispatch(t *testing.T) {
	t.Parallel()
	j := newJoinedHub(t)
	m := j.outageMachine(t, "machine-a")
	id := j.x.story(t, "long outage", "unpushed-hang")
	pidFile := filepath.Join(j.x.agentDir, "pid-"+id+"-1")
	killPidFile(t, pidFile)
	killPidFile(t, filepath.Join(j.x.agentDir, "pid-"+id+"-2"))
	j.sweepUntil(t, m.machine, id+"'s session", func(*factory.State) bool { _, err := os.Stat(pidFile); return err == nil })
	pid := pidOf(t, pidFile)
	tree := filepath.Join(m.dir+"-wt", id)
	unpushed, err := gitx.Commit(tree, "HEAD")
	if err != nil {
		t.Fatal(err)
	}

	m.front.down.Store(true)
	j.lapseEveryLease()
	within(t, 30*time.Second, "the session stopped at its cached expiry", m.log.String, func() bool {
		return strings.Contains(m.log.String(), "reached its cached expiry while the hub is unreachable") && !running(pid)
	})
	if _, err := os.Stat(tree); err != nil {
		t.Fatalf("AC3: the worktree was not kept: %v", err)
	}
	if head, _ := gitx.Commit(tree, "HEAD"); head != unpushed {
		t.Fatalf("AC3: the kept worktree is at %s, not the unpushed %s", head, unpushed)
	}
	s := j.state(t)
	if len(hubEvents(s, id, factory.OpLapse)) != 0 || len(hubEvents(s, id, "lease.orphan")) != 0 {
		t.Fatalf("AC3: the hub recorded a lapse or orphan while it did not answer")
	}

	m.answer()
	s = j.sweepUntil(t, m.machine, id+" redispatched after its orphan is kept", func(s *factory.State) bool {
		return len(hubEvents(s, id, "lease.orphan")) > 0 && claimsOf(s, id) == 2
	})
	orphans := hubEvents(s, id, "lease.orphan")
	branch := fmt.Sprintf("orphan/%s-1", id)
	if len(orphans) != 1 || orphans[0].Epoch != 1 {
		t.Fatalf("AC3: lease.orphan %+v\n%s", orphans, m.log.String())
	}
	if ev := evidenceMap(t, orphans[0]); ev["branch"] != branch || ev["revision"] != unpushed {
		t.Fatalf("AC3: the orphan names %v, want %s at %s", ev, branch, unpushed)
	}
	if tip, err := gitx.Commit(m.dir, "refs/heads/"+branch); err != nil || tip != unpushed {
		t.Fatalf("AC3: %s is %q (%v), not the unpushed commit %s", branch, tip, err, unpushed)
	}
	if lapses := hubEvents(s, id, factory.OpLapse); len(lapses) != 1 || lapses[0].Epoch != 1 || lapses[0].Sequence < orphans[0].Sequence {
		t.Fatalf("AC3: lapses %+v, want epoch 1's after its orphan was kept", lapses)
	}
	prompt := filepath.Join(j.x.agentDir, "prompt-"+id+"-2.txt")
	within(t, 60*time.Second, "the next dispatch's context", m.log.String, func() bool { _, err := os.Stat(prompt); return err == nil })
	b, err := os.ReadFile(prompt)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), branch) {
		t.Fatalf("AC3: the next dispatch's context does not name %s:\n%s", branch, b)
	}
	within(t, 60*time.Second, id+"'s second session to end before its checkout is removed", m.log.String, func() bool {
		return !slices.Contains(m.d.Supervised(), id)
	})
}

func (j *joinedHub) gateInFlight(t *testing.T, m *outageMachine) string {
	t.Helper()
	unit := filepath.Join(j.x.agentDir, "unit.sh")
	writeFile(t, unit, fmt.Sprintf("#!/bin/sh\ntouch %[1]s/unit-started\nwhile [ ! -e %[1]s/unit-release ]; do sleep 0.05; done\nexit 0\n", j.x.agentDir))
	if err := os.Chmod(unit, 0o755); err != nil {
		t.Fatal(err)
	}
	id := j.x.story(t, "gated through an outage", "work")
	started := filepath.Join(j.x.agentDir, "unit-started")
	j.sweepUntil(t, m.machine, id+"'s unit gate running", func(s *factory.State) bool {
		_, err := os.Stat(started)
		return s.Items[id].Station == "unit" && err == nil
	})
	return id
}

func (j *joinedHub) releaseGateOffline(t *testing.T, m *outageMachine, id string) int {
	t.Helper()
	m.front.down.Store(true)
	writeFile(t, filepath.Join(j.x.agentDir, "unit-release"), "")
	within(t, 30*time.Second, "the gate results held", m.log.String, func() bool {
		return strings.Contains(m.log.String(), id+": gate results at unit held")
	})
	m.offlineSweep(t)
	return len(j.state(t).Events)
}

func heldUnitResults(s *factory.State, from int, id string) []factory.Event {
	var out []factory.Event
	for _, e := range s.Events[from:] {
		var r struct{ Gate string }
		if e.Subject == id && e.Operation == factory.OpGateResult && json.Unmarshal([]byte(e.Evidence), &r) == nil && r.Gate == "unit" {
			out = append(out, e)
		}
	}
	return out
}

func TestAC4GateResultsHeldThroughAnOutageAreSentAtReconnectionAndAcceptedUnderTheSameDriverEpoch(t *testing.T) {
	t.Parallel()
	j := newJoinedHub(t)
	m := j.outageMachine(t, "machine-a")
	id := j.gateInFlight(t, m)
	epoch := j.state(t).DriverLease.Epoch
	from := j.releaseGateOffline(t, m, id)
	if n := len(heldUnitResults(j.state(t), 0, id)); n != 0 {
		t.Fatalf("AC4: %d unit results reached the hub while it did not answer", n)
	}

	m.answer()
	s := j.sweepUntil(t, m.machine, id+" past unit", func(s *factory.State) bool { return s.Items[id].Station != "unit" })
	if !strings.Contains(m.log.String(), id+": gate results at unit held through the outage were sent at reconnection and accepted") {
		t.Fatalf("AC4: the held results were not sent at reconnection:\n%s", m.log.String())
	}
	results := heldUnitResults(s, from, id)
	if len(results) != 1 || s.DriverLease.Epoch != epoch {
		t.Fatalf("AC4: %d unit results after reconnection under driver epoch %d (was %d), want the one held result\n%s", len(results), s.DriverLease.Epoch, epoch, m.log.String())
	}
	if strings.Count(m.log.String(), id+": checking at unit") != 1 {
		t.Fatalf("AC4: the unit gate ran again although its held result was accepted:\n%s", m.log.String())
	}
}

func TestAC4GateResultsHeldPastTheDriverEpochAreDiscardedAndTheGateRunsAgain(t *testing.T) {
	t.Parallel()
	j := newJoinedHub(t)
	a := j.outageMachine(t, "machine-a")
	id := j.gateInFlight(t, a)
	epoch := j.state(t).DriverLease.Epoch
	from := j.releaseGateOffline(t, a, id)
	j.lapseEveryLease()
	b := j.outageMachine(t, "machine-b")
	b.sweep(t, t.Context())
	if l := j.state(t).DriverLease; l.Epoch == epoch || l.Host != b.name {
		t.Fatalf("machine B did not take the driver lease from epoch %d: %+v\n%s", epoch, l, b.log.String())
	}

	a.answer()
	a.sweep(t, t.Context())
	if !strings.Contains(a.log.String(), id+": gate results at unit held through the outage were discarded at reconnection") {
		t.Fatalf("AC4: the held results of an earlier driver epoch were not discarded with a log line:\n%s", a.log.String())
	}
	s := j.sweepUntil(t, b.machine, id+" past unit", func(s *factory.State) bool { return s.Items[id].Station != "unit" })
	results := heldUnitResults(s, from, id)
	if len(results) != 1 || results[0].Host != b.name {
		t.Fatalf("AC4: unit results %+v, want the one of the gate run again under machine B's driver epoch\n%s\n%s", results, a.log.String(), b.log.String())
	}
	if !strings.Contains(b.log.String(), id+": checking at unit") {
		t.Fatalf("AC4: the unit gate did not run again:\n%s", b.log.String())
	}
}

func TestAC4GateResultsHeldPastAChangeToTheItemAreDiscardedAndTheGateRunsAgainUnderTheSameDriverEpoch(t *testing.T) {
	t.Parallel()
	j := newJoinedHub(t)
	m := j.outageMachine(t, "machine-a")
	id := j.gateInFlight(t, m)
	epoch := j.state(t).DriverLease.Epoch
	from := j.releaseGateOffline(t, m, id)
	if _, err := j.f.TagStory(j.owner, id, []string{"revisited"}, nil); err != nil {
		t.Fatal(err)
	}

	m.answer()
	m.sweep(t, t.Context())
	if !strings.Contains(m.log.String(), id+": gate results at unit held through the outage were discarded at reconnection") {
		t.Fatalf("AC4: the held results of a changed item were not discarded with a log line:\n%s", m.log.String())
	}
	s := j.sweepUntil(t, m.machine, id+" past unit", func(s *factory.State) bool { return s.Items[id].Station != "unit" })
	results := heldUnitResults(s, from, id)
	if len(results) != 1 || s.DriverLease.Epoch != epoch {
		t.Fatalf("AC4: %d unit results under driver epoch %d (was %d), want the one of the gate run again\n%s", len(results), s.DriverLease.Epoch, epoch, m.log.String())
	}
	if n := strings.Count(m.log.String(), id+": checking at unit"); n != 2 {
		t.Fatalf("AC4: the unit gate ran %d times, want it run again once after its held result was discarded:\n%s", n, m.log.String())
	}
}

func TestAC5ADriverStopsWhenACommandIsRefusedWith403WhileItsEventsStillAnswer(t *testing.T) {
	t.Parallel()
	j := newJoinedHub(t)
	m := j.outageMachine(t, "machine-a")
	m.sweep(t, t.Context())
	if !m.d.Primary() {
		t.Fatalf("the driver did not take the driver lease:\n%s", m.log.String())
	}
	revoked := fault(func(r *http.Request, _ []byte) (int, string) {
		if r.URL.Path == "/v1/command" {
			return http.StatusForbidden, "driver.renew is the driver's act: principal lacks role driver"
		}
		return 0, ""
	})
	m.front.fault.Store(&revoked)
	var err error
	within(t, 30*time.Second, "a sweep stopped by a 403 on a command", m.log.String, func() bool {
		err = m.d.Sweep(t.Context())
		return err != nil
	})
	if !errors.Is(err, driver.ErrRevoked) || !strings.Contains(err.Error(), "role or grant was revoked") {
		t.Fatalf("AC5: a 403 on a command did not stop the driver saying the role or grant was revoked: %v\n%s", err, m.log.String())
	}
	if n := strings.Count(m.log.String(), "serve stops"); n != 1 {
		t.Fatalf("AC5: the driver said it stops %d times, want once:\n%s", n, m.log.String())
	}
	if err := m.d.Sweep(t.Context()); !errors.Is(err, driver.ErrRevoked) {
		t.Fatalf("AC5: a later sweep ran on after the revocation: %v", err)
	}
}

func TestAC5ADriverStopsOnA403AndBecomesAStandbyOnA409FencedAndWaitsOutA503AwaitingOwner(t *testing.T) {
	t.Parallel()
	j := newJoinedHub(t)
	m := j.outageMachine(t, "machine-a")
	m.sweep(t, t.Context())
	if !m.d.Primary() {
		t.Fatalf("the driver did not take the driver lease:\n%s", m.log.String())
	}

	awaiting := fault(func(*http.Request, []byte) (int, string) {
		return http.StatusServiceUnavailable, hub.ErrAwaitingOwner.Error()
	})
	m.front.fault.Store(&awaiting)
	m.offlineSweep(t)
	if !strings.Contains(m.log.String(), "hub unreachable since") || m.d.Next().After(time.Now().Add(driver.OutageRetryFirst+time.Second)) {
		t.Fatalf("AC5: a 503 awaiting owner was not treated as unreachable:\n%s", m.log.String())
	}
	m.front.fault.Store(nil)
	m.clock.pass(driver.OutageRetryLast)
	m.sweep(t, t.Context())

	fenced := fault(func(r *http.Request, body []byte) (int, string) {
		var c hub.Command
		if r.URL.Path == "/v1/command" && json.Unmarshal(body, &c) == nil && c.Op == factory.OpDriverRenew {
			return http.StatusConflict, factory.ErrFenced.Error() + " (" + factory.ErrDriverFenced.Error() + "): the driver lease is at epoch 9"
		}
		return 0, ""
	})
	m.front.fault.Store(&fenced)
	within(t, 30*time.Second, "a standby after a fenced driver.renew", m.log.String, func() bool {
		m.sweep(t, t.Context())
		return strings.Contains(m.log.String(), "is now a "+driver.RoleStandby)
	})

	revoked := fault(func(*http.Request, []byte) (int, string) { return http.StatusForbidden, "unknown principal" })
	m.front.fault.Store(&revoked)
	err := m.d.Sweep(t.Context())
	if err == nil || !strings.Contains(err.Error(), "role or grant was revoked") {
		t.Fatalf("AC5: a 403 did not stop the driver saying the role or grant was revoked: %v\n%s", err, m.log.String())
	}
	if !strings.Contains(m.log.String(), "serve stops") {
		t.Fatalf("AC5: the driver did not say it stops:\n%s", m.log.String())
	}
}
