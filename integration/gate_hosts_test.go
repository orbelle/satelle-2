package integration

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/driver"
	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/gate"
)

func gateHostsRepo(t *testing.T) *driverFixture {
	t.Helper()
	return driverRepoTuned(t, false, func(project string) {
		edit := func(name, old, new string) {
			path := filepath.Join(project, name)
			b, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(string(b), old) {
				t.Fatalf("%s lacks %q", name, old)
			}
			writeFile(t, path, strings.Replace(string(b), old, new, 1))
		}
		edit("gates.toml", `unit = { kind = "check", command = "unit", mode = "enforce" }`,
			`unit = { kind = "check", command = "unit", mode = "enforce", resource = "unit" }`)
		edit("satelle.toml", "[driver]\nmax_parallel = 2\n", "[driver]\nmax_parallel = 2\ngate_hosts = { unit = [\"nuc\"] }\n")
	})
}

func (x *driverFixture) onHost(t *testing.T, host string) *inProcess {
	t.Helper()
	p := x.inProcess(t, nil)
	p.f.Origin = factory.Origin{Host: host}
	p.d.Host = host
	f := p.f
	p.d.AtEpoch = func(n uint64) driver.Ledger { return f.AtDriverEpoch(n) }
	return p
}

func (p *inProcess) sweepOnce(t *testing.T, ctx context.Context) *factory.State {
	t.Helper()
	if err := p.d.Sweep(ctx); err != nil {
		t.Fatal(err)
	}
	return p.snapshot(t)
}

func unitResultEvents(s *factory.State, id string) []factory.Event {
	var out []factory.Event
	for _, e := range s.Events {
		if e.Operation == factory.OpGateResult && e.Subject == id && e.Station == "unit" {
			out = append(out, e)
		}
	}
	return out
}

func gateHostsAtUnit(t *testing.T) (*driverFixture, string, *inProcess, *inProcess, context.Context) {
	t.Helper()
	x := gateHostsRepo(t)
	id := x.story(t, "gated on the agents host", "")
	home, nuc := x.onHost(t, "home"), x.onHost(t, "nuc")
	nuc.d.Installed = func([]string) bool { return false }
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(func() { cancel(); home.d.Wait(); nuc.d.Wait() })
	home.sweepOnce(t, ctx)
	if s := nuc.sweepOnce(t, ctx); s.Drivers["nuc"] == nil || s.DriverLease == nil || s.DriverLease.Host != "home" {
		t.Fatalf("home is not primary with nuc reported: lease %+v, reports %+v", s.DriverLease, s.Drivers)
	}
	home.sweepUntil(t, ctx, id+" at unit", 90*time.Second, atStation("unit", id))
	return x, id, home, nuc, ctx
}

func TestAC1AUnitGateNamedForALiveHostRunsThereAndIsRecordedWithThatHostAsOrigin(t *testing.T) {
	t.Parallel()
	_, id, home, nuc, ctx := gateHostsAtUnit(t)
	for range 5 {
		s := home.sweepOnce(t, ctx)
		if got := unitResultEvents(s, id); len(got) != 0 {
			t.Fatalf("AC1: the primary ran unit while gate host nuc is live: %+v\n%s", got, home.log.String())
		}
		if w := s.Items[id].CheckWait; w != nil {
			t.Fatalf("AC1: the primary recorded a wait while gate host nuc is live: %+v", w)
		}
		time.Sleep(50 * time.Millisecond)
	}
	s := nuc.sweepUntil(t, ctx, id+" past unit on nuc", 90*time.Second, atStation("approval", id))
	results := unitResultEvents(s, id)
	if len(results) != 1 || results[0].Host != "nuc" {
		t.Fatalf("AC1: unit results %+v, want one recorded with origin host nuc\n%s", results, nuc.log.String())
	}
	if !strings.Contains(results[0].Evidence, `"result":"pass"`) || strings.Contains(results[0].Evidence, "fallback") {
		t.Fatalf("AC1: nuc's unit result is %s", results[0].Evidence)
	}
}

func TestAC2APrimaryRunsAGateWhoseHostWasNotLiveForLongerThanTheWaitBoundAndRecordsWhy(t *testing.T) {
	t.Parallel()
	_, id, home, _, ctx := gateHostsAtUnit(t)
	home.skew.Store(int64(factory.HostLive + gate.QueueWait/2))
	s := home.sweepOnce(t, ctx)
	w := s.Items[id].CheckWait
	if w == nil || w.Cause != driver.GateHostWaitCause("unit", []string{"nuc"}) {
		t.Fatalf("AC2: the story does not wait for its gate host: %+v\n%s", w, home.log.String())
	}
	if got := unitResultEvents(s, id); len(got) != 0 {
		t.Fatalf("AC2: the primary ran unit within the wait bound: %+v", got)
	}
	home.skew.Store(int64(factory.HostLive + gate.QueueWait + 5*time.Second))
	s = home.sweepUntil(t, ctx, id+" past unit on home", 90*time.Second, atStation("approval", id))
	results := unitResultEvents(s, id)
	if len(results) != 1 || results[0].Host != "home" {
		t.Fatalf("AC2: unit results %+v, want one recorded by the primary\n%s", results, home.log.String())
	}
	var r factory.CheckResult
	if err := json.Unmarshal([]byte(results[0].Evidence), &r); err != nil {
		t.Fatal(err)
	}
	why := "no gate host of station unit (nuc) was live for " + gate.QueueWait.String() + ", so primary host home ran its gates"
	if r.Gate != "unit" || r.Result != "pass" || r.Fallback != why {
		t.Fatalf("AC2: the primary's unit result %+v does not record why: want %q", r, why)
	}
	if !strings.Contains(home.log.String(), id+": "+why) {
		t.Fatalf("AC2: the serve log does not say why\n%s", home.log.String())
	}
}

func TestAC3WithoutGateHostsThePrimaryRunsUnitAsToday(t *testing.T) {
	t.Parallel()
	x := driverRepo(t, false)
	id := x.story(t, "gated on the primary", "")
	home, nuc := x.onHost(t, "home"), x.onHost(t, "nuc")
	nuc.d.Installed = func([]string) bool { return false }
	ctx, cancel := context.WithCancel(context.Background())
	defer func() { cancel(); home.d.Wait(); nuc.d.Wait() }()
	home.sweepOnce(t, ctx)
	nuc.sweepOnce(t, ctx)
	s := home.sweepUntil(t, ctx, id+" past unit on home", 90*time.Second, atStation("approval", id))
	results := unitResultEvents(s, id)
	if len(results) != 1 || results[0].Host != "home" || strings.Contains(results[0].Evidence, "fallback") {
		t.Fatalf("AC3: unit results %+v, want one by the primary with no fallback", results)
	}
}
