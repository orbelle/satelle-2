package factory

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/kernel"
)

type hosts struct {
	*leaseFixture
	id string
}

func twoHosts(t *testing.T) hosts {
	t.Helper()
	x := driverFixture(t, "fix", 1)
	for _, d := range []string{"driver-a", "driver-b"} {
		if err := x.f.AddPrincipal("bob", d, kernel.Principal{Roles: []string{DriverRole}}); err != nil {
			t.Fatal(err)
		}
	}
	return hosts{x, x.ids[0]}
}

func (h hosts) on(host string) *Factory {
	f := *h.f
	f.Origin = Origin{Host: host}
	return &f
}

func (h hosts) dispatch(host, driver string) uint64 {
	h.t.Helper()
	f := h.on(host)
	it, err := f.Claim(driver, Claim{Item: h.id, For: "claude", Selection: `{"chosen":"claude"}`})
	if err != nil {
		h.t.Fatalf("%s claims: %v", host, err)
	}
	n := it.Lease.Epoch
	if err := f.RecordLaunch(h.id, n, Run{Session: h.id + "-" + host, Launcher: "headless", Driver: host + ":4242:tok" + host}, nil); err != nil {
		h.t.Fatal(err)
	}
	if _, err := f.SetRunState(h.id, n, RunLive, 4242, ""); err != nil {
		h.t.Fatal(err)
	}
	return n
}

func (h hosts) lapse(epoch uint64) {
	h.t.Helper()
	h.clock = h.clock.Add(LeaseSeconds*time.Second + time.Second)
	if _, err := h.f.Lapse(h.id, epoch, LapseExpired, 3, nil); err != nil {
		h.t.Fatal(err)
	}
}

func TestAC6AnotherHostClaimsPastALapsedSessionAndSupersedesIt(t *testing.T) {
	h := twoHosts(t)
	e := h.dispatch("machine-a", "driver-a")
	h.lapse(e)
	if _, err := h.on("machine-a").Claim("driver-a", Claim{Item: h.id, For: "claude", Selection: "{}"}); err == nil || !strings.Contains(err.Error(), "confirmed stopped") {
		t.Fatalf("AC6: the launching host claimed past its own unconfirmed session: %v", err)
	}
	b, err := h.on("machine-b").Claim("driver-b", Claim{Item: h.id, For: "claude", Selection: "{}"})
	if err != nil || b.Lease.Epoch != e+1 {
		t.Fatalf("AC6: another host could not claim once the lease lapsed: %v", err)
	}
	s := h.state()
	it := s.Items[h.id]
	if it.Run != nil || len(it.Superseded) != 1 || it.Superseded[0].Epoch != e || it.Superseded[0].Host() != "machine-a" {
		t.Fatalf("AC6: the earlier run is not recorded as superseded: run %+v superseded %+v", it.Run, it.Superseded)
	}
	if got := strings.Join(h.ops(h.id), ","); !strings.HasSuffix(got, "lease.lapse,agent.selected,"+OpSuperseded+",claim") {
		t.Fatalf("AC6: history %s", got)
	}
	var superseded Event
	for _, ev := range s.Events {
		if ev.Operation == OpSuperseded {
			superseded = ev
		}
	}
	if superseded.Epoch != e || !strings.Contains(superseded.Evidence, `"host":"machine-a"`) || !strings.Contains(superseded.Evidence, `"by":"machine-b"`) {
		t.Fatalf("AC6: session.superseded %+v", superseded)
	}
	if err := h.on("machine-b").RecordLaunch(h.id, e+1, Run{Session: "b", Launcher: "headless", Driver: "machine-b:1:b"}, nil); err != nil {
		t.Fatalf("AC6: machine B cannot launch beside the superseded run: %v", err)
	}
}

func TestAC6TheLaunchingHostClaimsAgainOnlyOnceItConfirmsItsSupersededRunStopped(t *testing.T) {
	h := twoHosts(t)
	e := h.dispatch("machine-a", "driver-a")
	h.lapse(e)
	b := h.dispatch("machine-b", "driver-b")
	if err := h.on("machine-b").Release("driver-b", h.id, b); err != nil {
		t.Fatal(err)
	}
	if _, err := h.on("machine-b").SetRunState(h.id, b, RunStopped, 0, "ended"); err != nil {
		t.Fatal(err)
	}
	_, err := h.on("machine-a").Claim("driver-a", Claim{Item: h.id, For: "claude", Selection: "{}"})
	if err == nil || !strings.Contains(err.Error(), "superseded") || !strings.Contains(err.Error(), "machine-a") {
		t.Fatalf("AC6: machine A claimed while its own superseded run is unconfirmed: %v", err)
	}
	s := h.state()
	if err := s.SupersededDispatchedBy("driver-b", h.id, e); !errors.Is(err, ErrFenced) {
		t.Fatalf("AC6: another driver may settle machine A's superseded run: %v", err)
	}
	if err := s.SupersededDispatchedBy("driver-a", h.id, e); err != nil {
		t.Fatalf("AC6: machine A may not settle its own superseded run: %v", err)
	}
	if _, err := h.on("machine-a").SetRunState(h.id, e, RunStopping, 0, "fenced"); err != nil {
		t.Fatal(err)
	}
	if _, err := h.on("machine-a").SetRunState(h.id, e, RunStopped, 0, "confirmed stopped"); err != nil {
		t.Fatalf("AC6: machine A cannot confirm its superseded run stopped: %v", err)
	}
	if it := h.state().Items[h.id]; len(it.Superseded) != 0 || it.Run == nil || it.Run.Epoch != b {
		t.Fatalf("AC6: superseded %+v run %+v", it.Superseded, it.Run)
	}
	if a, err := h.on("machine-a").Claim("driver-a", Claim{Item: h.id, For: "claude", Selection: "{}"}); err != nil || a.Lease.Epoch != b+1 {
		t.Fatalf("AC6: machine A cannot claim once it confirmed its run stopped: %v", err)
	}
}

func TestAC6AClaimThatNamesNoHostOrAnInteractiveRunSupersedesNothing(t *testing.T) {
	h := twoHosts(t)
	e := h.dispatch("machine-a", "driver-a")
	h.lapse(e)
	if _, err := h.on("").Claim("driver-b", Claim{Item: h.id, For: "claude", Selection: "{}"}); err == nil || !strings.Contains(err.Error(), "confirmed stopped") {
		t.Fatalf("AC6: a claim naming no host superseded a run: %v", err)
	}
	other := driverFixture(t, "fix", 1)
	if err := other.f.AddPrincipal("bob", "bob", kernel.Principal{Person: true, Roles: []string{"owner", "operator"}}); err != nil {
		t.Fatal(err)
	}
	id := other.ids[0]
	fa := *other.f
	fa.Origin = Origin{Host: "machine-a"}
	open, err := fa.Claim("bob", Claim{Item: id, Interactive: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := fa.LaunchInteractive("bob", id, open.Lease.Epoch, Run{Session: "s", Launcher: "terminal", Driver: "machine-a:1:x"}); err != nil {
		t.Fatal(err)
	}
	other.clock = other.clock.Add(LeaseSeconds*time.Second + time.Second)
	fb := *other.f
	fb.Origin = Origin{Host: "machine-b"}
	if _, err := fb.Claim("bob", Claim{Item: id, Interactive: true}); err == nil || !strings.Contains(err.Error(), "confirmed stopped") {
		t.Fatalf("AC6: another host superseded an operator's interactive session: %v", err)
	}
}
