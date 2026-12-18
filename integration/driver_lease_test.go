package integration

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/driver"
	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/frame"
	"github.com/orbelle/satelle/v2/gate"
	"github.com/orbelle/satelle/v2/kernel"
)

func (j *joinedHub) leased(m *machine) *machine {
	m.d.AtEpoch = func(n uint64) driver.Ledger { return m.store.AtDriverEpoch(n) }
	m.d.Build = driver.Build{Version: "2.0.0-" + m.name, Commit: "c0ffee" + m.name}
	m.d.RetryWait = 200 * time.Millisecond
	return m
}

func gateResults(t *testing.T, s *factory.State, id, gate string) []factory.Event {
	t.Helper()
	var out []factory.Event
	for _, e := range hubEvents(s, id, factory.OpGateResult) {
		var r factory.CheckResult
		if err := json.Unmarshal([]byte(e.Evidence), &r); err != nil {
			t.Fatal(err)
		}
		if r.Gate == gate && r.Result != "wait" {
			out = append(out, e)
		}
	}
	return out
}

func eventsFromHost(s *factory.State, after uint64, host string) []factory.Event {
	var out []factory.Event
	for _, e := range s.Events[after:] {
		if e.Host == host && e.Operation != factory.OpDriverReport {
			out = append(out, e)
		}
	}
	return out
}

func TestAC1AC2AC9OnePrimaryRunsTheGatesAndTheStandbyDispatchesAgentStationsOnly(t *testing.T) {
	t.Parallel()
	j := newJoinedHub(t)
	a, b := j.leased(j.machine(t, "machine-a")), j.leased(j.machine(t, "machine-b"))
	a.d.Installed = func([]string) bool { return false }
	id := j.x.story(t, "one primary", "work")
	a.sweep(t, t.Context())
	b.sweep(t, t.Context())

	l := j.state(t).DriverLease
	if l == nil || l.Epoch != 1 || l.Holder != a.principal || l.Host != a.name || l.Version != "2.0.0-machine-a" || l.Commit != "c0ffeemachine-a" {
		t.Fatalf("AC1: the driver lease is %+v, want machine A's at epoch 1 with its build", l)
	}
	if !strings.Contains(a.log.String(), "driver lease: primary at epoch 1") {
		t.Fatalf("AC1: machine A does not log primary:\n%s", a.log.String())
	}
	if !strings.Contains(b.log.String(), "driver lease: standby: the driver lease is held by "+a.principal+" on host machine-a at epoch 1;") {
		t.Fatalf("AC1: machine B does not log standby:\n%s", b.log.String())
	}
	if !a.d.Primary() || b.d.Primary() {
		t.Fatalf("AC1: primary on A %v, on B %v", a.d.Primary(), b.d.Primary())
	}

	var fr frame.Frame
	if err := json.Unmarshal([]byte(j.x.c.expect(0, j.x.repo, "status", "--json")), &fr); err != nil {
		t.Fatal(err)
	}
	if p := fr.Primary; p == nil || p.Host != a.name || p.Epoch != 1 || !p.Live || p.Holder != a.principal {
		t.Fatalf("AC9: status --json primary %+v", fr.Primary)
	}
	if out := j.x.c.expect(0, j.x.repo, "tui", "--once"); !strings.Contains(out, "primary: machine-a epoch 1") {
		t.Fatalf("AC9: tui --once does not show the primary's host and epoch:\n%s", out)
	}

	j.sweepUntil(t, a, id+" at code", func(s *factory.State) bool { return s.Items[id].Station == "code" })
	j.sweepUntil(t, b, id+" presented by machine B's session", presentedAt(id, 1))
	if claims := hubEvents(j.state(t), id, factory.OpClaim); len(claims) != 1 || claims[0].Actor != b.principal {
		t.Fatalf("AC1: the standby did not dispatch the agent station: %+v", claims)
	}
	for range 3 {
		b.sweep(t, t.Context())
		time.Sleep(sweepInterval)
	}
	s := j.state(t)
	if got := gateResults(t, s, id, "scope"); len(got) != 0 || s.Items[id].Station != "code" {
		t.Fatalf("AC2: the standby ran the presented station's gates: %+v at %s\n%s", got, s.Items[id].Station, b.log.String())
	}
	s = j.sweepUntil(t, a, id+" past code", func(s *factory.State) bool { return s.Items[id].Station != "code" })
	got := gateResults(t, s, id, "scope")
	if len(got) != 1 || got[0].Host != a.name {
		t.Fatalf("AC2: the scope gate results %+v, want one from the primary", got)
	}
}

const blockingUnit = `#!/bin/sh
touch %[1]s/unit-started-$$
while [ -e %[1]s/unit-hold ]; do sleep 0.05; done
echo "$PWD" >> %[1]s/unit-runs
`

func TestAC3AC4AC5AStoppedPrimaryIsFencedAndTheNewPrimaryRunsTheGateAgainOnTheSameRevision(t *testing.T) {
	t.Parallel()
	j := newJoinedHub(t)
	unit := filepath.Join(j.x.agentDir, "unit.sh")
	writeFile(t, unit, fmt.Sprintf(blockingUnit, j.x.agentDir))
	if err := os.Chmod(unit, 0o755); err != nil {
		t.Fatal(err)
	}
	hold := filepath.Join(j.x.agentDir, "unit-hold")
	writeFile(t, hold, "")
	a, b := j.leased(j.machine(t, "machine-a")), j.leased(j.machine(t, "machine-b"))
	id := j.x.story(t, "fenced gate", "work")
	j.sweepUntil(t, a, id+" at unit", func(s *factory.State) bool { return s.Items[id].Station == "unit" })
	b.sweep(t, t.Context())
	logs := func() string { return a.log.String() + "\n--- machine B\n" + b.log.String() }

	a.sweep(t, t.Context())
	within(t, 60*time.Second, "machine A's unit gate run", logs, func() bool {
		started, _ := filepath.Glob(filepath.Join(j.x.agentDir, "unit-started-*"))
		return len(started) > 0
	})
	presented := gate.ExpectOf(j.state(t), id)
	if presented.Revision == "" {
		t.Fatal("the story presents nothing at unit")
	}

	j.lapseEveryLease()
	b.sweep(t, t.Context())
	if l := j.state(t).DriverLease; l.Epoch != 2 || l.Host != b.name || !strings.Contains(b.log.String(), "driver lease: primary at epoch 2") {
		t.Fatalf("AC3: after 300s the standby holds %+v\n%s", l, logs())
	}
	fence := j.state(t).Sequence

	if err := os.Remove(hold); err != nil {
		t.Fatal(err)
	}
	within(t, 60*time.Second, "machine A's refused gate result", logs, func() bool {
		return strings.Contains(a.log.String(), id+": gate results at unit discarded: refused as fenced")
	})
	if !strings.Contains(a.log.String(), "driver lease: epoch 1 is fenced") || !strings.Contains(a.log.String(), "now a standby") {
		t.Fatalf("AC4: machine A does not log that it is now a standby:\n%s", a.log.String())
	}
	s := j.sweepUntil(t, b, id+" past unit", func(s *factory.State) bool { return s.Items[id].Station != "unit" })
	results := gateResults(t, s, id, "unit")
	if len(results) != 1 || results[0].Host != b.name {
		t.Fatalf("AC5: unit gate results %+v, want one recorded by the new primary", results)
	}
	var r factory.CheckResult
	if err := json.Unmarshal([]byte(results[0].Evidence), &r); err != nil || r.Revision != presented.Revision || r.Result != "pass" {
		t.Fatalf("AC5: the new primary's result %+v is not a pass on the presented revision %s", r, presented.Revision)
	}

	a.sweep(t, t.Context())
	if !strings.Contains(a.log.String(), "driver lease: standby: the driver lease is held by "+b.principal+" on host machine-b at epoch 2;") {
		t.Fatalf("AC4: the old primary does not stay a standby:\n%s", a.log.String())
	}
	if a.d.Primary() {
		t.Fatal("AC4: the old primary still counts itself primary")
	}
	if got := eventsFromHost(j.state(t), fence, a.name); len(got) != 0 {
		t.Fatalf("AC4: the fenced primary recorded %+v", got)
	}
}

func TestAC4AFencedPrimaryKeepsSupervisingAndRenewingTheSessionsItLaunched(t *testing.T) {
	t.Parallel()
	j := newJoinedHub(t)
	a, b := j.leased(j.machine(t, "machine-a")), j.leased(j.machine(t, "machine-b"))
	b.d.Installed = func([]string) bool { return false }
	id := j.x.story(t, "kept session", "hang")
	pidFile := filepath.Join(j.x.agentDir, "pid-"+id+"-1")
	j.sweepUntil(t, a, id+"'s session on machine A", func(*factory.State) bool { _, err := os.Stat(pidFile); return err == nil })
	pid := pidOf(t, pidFile)
	b.sweep(t, t.Context())

	if err := a.store.ReleaseDriver("satelle", factory.DriverClaim{Host: a.name, Epoch: 1}); err != nil {
		t.Fatal(err)
	}
	b.sweep(t, t.Context())
	if l := j.state(t).DriverLease; l.Epoch != 2 || l.Host != b.name {
		t.Fatalf("machine B did not take the driver lease: %+v", l)
	}
	fence := j.state(t).Sequence
	within(t, 30*time.Second, "machine A's demotion at its renewal", a.log.String, func() bool {
		a.sweep(t, t.Context())
		return strings.Contains(a.log.String(), "driver lease: epoch 1 is fenced") && !a.d.Primary()
	})
	within(t, 30*time.Second, "machine A's renewal of its session's lease", a.log.String, func() bool {
		for _, e := range eventsFromHost(j.state(t), fence, a.name) {
			if e.Operation == factory.OpRenew && e.Subject == id && e.Epoch == 1 {
				return true
			}
		}
		return false
	})
	for range 3 {
		b.sweep(t, t.Context())
	}
	s := j.state(t)
	if len(hubEvents(s, id, factory.OpLapse)) != 0 || s.Items[id].Lease == nil || s.Items[id].Lease.Epoch != 1 || !running(pid) {
		t.Fatalf("AC4: machine A's session was not kept: lapses %+v, lease %+v\n%s", hubEvents(s, id, factory.OpLapse), s.Items[id].Lease, b.log.String())
	}
	for _, e := range eventsFromHost(s, fence, a.name) {
		if e.Operation != factory.OpRenew {
			t.Fatalf("AC4: the fenced primary recorded %s", e.Operation)
		}
	}
	if supervised := a.d.Supervised(); len(supervised) != 1 || supervised[0] != id {
		t.Fatalf("AC4: machine A supervises %v", supervised)
	}
}

func TestAC6ServeReleasesTheDriverLeaseOnSIGTERMAndOnDrainAndAStandbyTakesIt(t *testing.T) {
	t.Parallel()
	j := newJoinedHub(t)
	a, b := j.machine(t, "machine-a"), j.leased(j.machine(t, "machine-b"))
	primaryOn := func(host string, epoch uint64, out func() string) {
		t.Helper()
		within(t, 60*time.Second, fmt.Sprintf("the driver lease on %s at epoch %d", host, epoch), out, func() bool {
			l := j.state(t).DriverLease
			return l.Live(j.now().UnixMilli()) && l.Host == host && l.Epoch == epoch
		})
	}

	serve := a.serve(t)
	primaryOn(a.name, 1, serve.out.String)
	b.sweep(t, t.Context())
	if b.d.Primary() {
		t.Fatal("machine B took a held driver lease")
	}
	if err := serve.cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	if err := serve.exit(t, 60*time.Second); err != nil {
		t.Fatalf("machine A's serve: %v\n%s", err, serve.out.String())
	}
	if l := j.state(t).DriverLease; !l.Released || l.Epoch != 1 || !strings.Contains(serve.out.String(), "driver lease: released epoch 1") {
		t.Fatalf("AC6: SIGTERM left the driver lease %+v\n%s", l, serve.out.String())
	}
	b.sweep(t, t.Context())
	if l := j.state(t).DriverLease; l.Epoch != 2 || l.Host != b.name || !b.d.Primary() {
		t.Fatalf("AC6: the standby did not take the released lease at its next sweep: %+v", l)
	}
	b.d.ReleaseLease()

	serve = a.serve(t)
	primaryOn(a.name, 3, serve.out.String)
	drain := exec.Command(a.bin, "serve", "--drain")
	drain.Dir, drain.Env = a.dir, commandEnv(t, a.env...)
	if out, err := drain.CombinedOutput(); err != nil {
		t.Fatalf("serve --drain: %v\n%s", err, out)
	}
	if err := serve.exit(t, 60*time.Second); err != nil {
		t.Fatalf("machine A's drained serve: %v\n%s", err, serve.out.String())
	}
	if l := j.state(t).DriverLease; !l.Released || l.Epoch != 3 || !strings.Contains(serve.out.String(), "driver lease: released epoch 3") {
		t.Fatalf("AC6: --drain left the driver lease %+v\n%s", l, serve.out.String())
	}
	b.sweep(t, t.Context())
	if l := j.state(t).DriverLease; l.Epoch != 4 || l.Host != b.name {
		t.Fatalf("AC6: the standby did not take the drained serve's lease: %+v", l)
	}
}

func TestAC7AServeWhosePrincipalLacksRoleDriverSaysWhichRoleItLacks(t *testing.T) {
	t.Parallel()
	j := newJoinedHub(t)
	c := j.leased(j.machine(t, "machine-c"))
	if err := j.f.AddPrincipal(j.owner, c.principal, kernel.Principal{Roles: []string{"worker"}}); err != nil {
		t.Fatal(err)
	}
	c.sweep(t, t.Context())
	out := c.log.String()
	if !strings.Contains(out, "driver lease: driver.claim refused: remote authority returned 403") ||
		!strings.Contains(out, fmt.Sprintf("principal %q lacks role driver", c.principal)) || c.d.Primary() {
		t.Fatalf("AC7: the serve does not say which role it lacks:\n%s", out)
	}
	if j.state(t).DriverLease != nil {
		t.Fatal("AC7: a refused claim holds the driver lease")
	}
}

func TestAC8ASingleMachinesServeHoldsTheDriverLease(t *testing.T) {
	t.Parallel()
	x := driverRepo(t, false)
	host, _ := os.Hostname()
	if out := x.serve(t); strings.Contains(out, "standby") {
		t.Fatalf("AC8: a single machine's serve --once is not the primary:\n%s", out)
	}
	if l := snapshotOf(t, x.project).DriverLease; l != nil {
		t.Fatalf("AC8: serve --once recorded a driver lease: %+v", l)
	}
	serve := x.startServe(t, "--interval", "200ms", "--tick", "1s")
	within(t, 60*time.Second, "the local serve's driver lease", serve.out.String, func() bool {
		l := snapshotOf(t, x.project).DriverLease
		return l != nil && l.Holder == "satelle" && l.Host == host && l.Epoch == 1 && !l.Released
	})
	within(t, 30*time.Second, "the local serve logging primary", serve.out.String, func() bool {
		return strings.Contains(serve.out.String(), "driver lease: primary at epoch 1")
	})
	var fr frame.Frame
	if err := json.Unmarshal([]byte(x.c.expect(0, x.repo, "status", "--json")), &fr); err != nil {
		t.Fatal(err)
	}
	if p := fr.Primary; p == nil || p.Host != host || p.Epoch != 1 || !p.Live {
		t.Fatalf("AC9: status --json primary %+v", fr.Primary)
	}
	if err := serve.cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	if err := serve.exit(t, 60*time.Second); err != nil {
		t.Fatalf("the local serve: %v\n%s", err, serve.out.String())
	}
	if l := snapshotOf(t, x.project).DriverLease; !l.Released {
		t.Fatalf("AC6: the local serve left the driver lease %+v", l)
	}
}

func TestAC1AC2AStandbyRecordsNoWaitAndReleasesNoLaunchHoldOfThePrimarys(t *testing.T) {
	t.Parallel()
	j := newJoinedHub(t)
	a, b := j.leased(j.machine(t, "machine-a")), j.leased(j.machine(t, "machine-b"))
	a.d.Installed = func([]string) bool { return false }
	b.d.Installed = func([]string) bool { return false }
	id := j.x.story(t, "standby records nothing", "work")
	j.sweepUntil(t, a, id+" at code", func(s *factory.State) bool { return s.Items[id].Station == "code" })
	fence := j.state(t).Sequence
	for range 3 {
		b.sweep(t, t.Context())
	}
	if got := eventsFromHost(j.state(t), fence, b.name); len(got) != 0 {
		t.Fatalf("AC1: the standby that cannot launch an agent recorded %+v\n%s", got, b.log.String())
	}

	if _, err := j.f.LaunchHold(id, "code", "reviewer grok cannot be launched", map[string]any{
		"agents": []string{"grok"}, "depends": "policy an-earlier-revision"}); err != nil {
		t.Fatal(err)
	}
	fence = j.state(t).Sequence
	for range 3 {
		b.sweep(t, t.Context())
	}
	s := j.state(t)
	if h := s.Items[id].Hold; h == nil || h.Obligation != factory.LaunchFailed || len(eventsFromHost(s, fence, b.name)) != 0 {
		t.Fatalf("AC2: the standby touched the primary's launch hold: %+v, %+v\n%s", h, eventsFromHost(s, fence, b.name), b.log.String())
	}
	a.sweep(t, t.Context())
	s = j.state(t)
	released := hubEvents(s, id, factory.OpHoldReleased)
	if s.Items[id].Hold != nil || len(released) != 1 || released[0].Host != a.name {
		t.Fatalf("AC2: the primary did not release the launch hold: %+v %+v\n%s", s.Items[id].Hold, released, a.log.String())
	}
}

const firstReviewHolds = `#!/bin/sh
dir=%[1]s
item=${SATELLE_SESSION%%%%-*}
case "$SATELLE_SESSION" in
*-kaizen-*) echo '{"change": false}'; exit 0 ;;
esac
echo "$SATELLE_AGENT $SATELLE_SESSION" >> "$dir/reviews-$item"
if mkdir "$dir/held-$item" 2>/dev/null; then
	while [ ! -e "$dir/release-$item" ]; do sleep 0.05; done
fi
approved "$1"
`

func TestAC2AC4AC5TheStandbyReviewsNothingAndAFencedVerdictAfterTheStoryMovedOnIsRefused(t *testing.T) {
	t.Parallel()
	j := newJoinedHub(t)
	writeFile(t, filepath.Join(j.x.agentDir, "reviewer.sh"), withApproved(fmt.Sprintf(firstReviewHolds, j.x.agentDir)))
	a, b := j.leased(j.machine(t, "machine-a")), j.leased(j.machine(t, "machine-b"))
	b.d.Installed = func([]string) bool { return false }
	id := j.x.story(t, "fenced verdict", "work")
	logs := func() string { return a.log.String() + "\n--- machine B\n" + b.log.String() }
	j.sweepUntil(t, a, id+" at approval", func(s *factory.State) bool { return s.Items[id].Station == "approval" })
	for range 3 {
		b.sweep(t, t.Context())
		time.Sleep(sweepInterval)
	}
	if strings.Contains(b.log.String(), "reviewing at") {
		t.Fatalf("AC2: the standby reviewed:\n%s", b.log.String())
	}

	reviews := filepath.Join(j.x.agentDir, "reviews-"+id)
	within(t, 60*time.Second, "machine A's review", logs, func() bool {
		a.sweep(t, t.Context())
		_, err := os.Stat(reviews)
		return err == nil
	})
	j.lapseEveryLease()
	s := j.sweepUntil(t, b, id+" past approval on machine B", func(s *factory.State) bool { return s.Items[id].Station != "approval" })
	if l := s.DriverLease; l.Epoch != 2 || l.Host != b.name {
		t.Fatalf("AC3: the driver lease is %+v", l)
	}
	fence := s.Sequence

	writeFile(t, filepath.Join(j.x.agentDir, "release-"+id), "")
	within(t, 60*time.Second, "machine A's refused verdict", logs, func() bool {
		return strings.Contains(a.log.String(), id+": review at approval discarded: refused as fenced")
	})
	if !strings.Contains(a.log.String(), "driver lease: epoch 1 is fenced") || !strings.Contains(a.log.String(), "now a standby") || a.d.Primary() {
		t.Fatalf("AC4: machine A does not log that it is now a standby:\n%s", a.log.String())
	}
	s = j.state(t)
	if got := eventsFromHost(s, fence, a.name); len(got) != 0 {
		t.Fatalf("AC4: the fenced primary recorded %+v", got)
	}
	results := gateResults(t, s, id, "review")
	if len(results) != 1 || results[0].Host != b.name {
		t.Fatalf("AC5: review results %+v, want one recorded by the new primary", results)
	}
}
