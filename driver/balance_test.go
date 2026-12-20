package driver

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
)

func hostsState(now int64) *factory.State {
	lease := func(host string, train, interactive bool) *factory.Item {
		return &factory.Item{Lease: &factory.Lease{Owner: "agent:a", Epoch: 1, Until: now + 60_000, Host: host, Dispatched: !interactive,
			Train: train, Interactive: interactive}}
	}
	return &factory.State{
		DriverLease: &factory.DriverLease{Epoch: 1, Host: "home", Until: now + 60_000},
		Drivers: map[string]*factory.DriverReport{
			"home":  {Host: "home", MaxParallel: 4, Ready: true, At: now - 1_000},
			"nuc":   {Host: "nuc", MaxParallel: 4, Ready: true, At: now - 1_000},
			"stale": {Host: "stale", MaxParallel: 4, Ready: true, At: now - factory.HostLive.Milliseconds()},
		},
		Items: map[string]*factory.Item{
			"sto_1": lease("home", false, false),
			"sto_2": lease("home", true, false),
			"sto_3": lease("home", false, true),
			"sto_4": lease("nuc", false, false),
			"sto_5": lease("nuc", false, false),
			"sto_6": {Station: "approval"},
		},
	}
}

func TestAC1AHostClaimsOnlyWhileItRunsNoMoreSessionsThanTheLeastLoadedLiveHost(t *testing.T) {
	others := []factory.HostLoad{{Host: "nuc", Running: 2, MaxParallel: 4, Ready: true}, {Host: "spare", Running: 3, MaxParallel: 4, Ready: true}}
	for running, held := range map[int]bool{0: false, 1: false, 2: false, 3: true, 4: true} {
		least, got := lessLoaded(others, running)
		if got != held || held && least.Host != "nuc" {
			t.Fatalf("AC1: running %d against nuc's 2: held %v by %q, want held %v by nuc", running, got, least.Host, held)
		}
	}
	a, b := 0, 0
	for range 8 {
		for _, turn := range []*int{&a, &b} {
			other := b
			if turn == &b {
				other = a
			}
			if _, held := lessLoaded([]factory.HostLoad{{Host: "other", Running: other, MaxParallel: 4, Ready: true}}, *turn); !held && *turn < 4 {
				*turn++
			}
			if a-b > 1 || b-a > 1 {
				t.Fatalf("AC1: the hosts run %d and %d sessions, more than one apart", a, b)
			}
		}
	}
	if a != 4 || b != 4 {
		t.Fatalf("AC1: the hosts end with %d and %d sessions, want four each", a, b)
	}
}

func TestAC2AHostAtItsMaxParallelOrNotLiveIsNotWaitedFor(t *testing.T) {
	if _, held := lessLoaded([]factory.HostLoad{{Host: "nuc", Running: 4, MaxParallel: 4, Ready: true}}, 4); held {
		t.Fatal("AC2: a host at its max_parallel holds the other back")
	}
	if _, held := lessLoaded([]factory.HostLoad{{Host: "nuc", Running: 0, MaxParallel: 4}}, 3); held {
		t.Fatal("AC2: a host that can start none of the queued stories holds the other back")
	}
	now := time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC).UnixMilli()
	hosts := hostsState(now).Hosts(now)
	for _, h := range hosts {
		if h.Host == "stale" {
			t.Fatalf("AC2: a host with no driver report within two minutes is live: %+v", hosts)
		}
	}
	if least, held := lessLoaded(otherHosts(hosts, "nuc"), 1); held {
		t.Fatalf("AC2: host %s holds back a host running one session", least.Host)
	}
}

func TestAC3ThePrimarysGateRunsReviewsAndTrainsAreNoSessionsForTheBalance(t *testing.T) {
	now := time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC).UnixMilli()
	hosts := hostsState(now).Hosts(now)
	want := []factory.HostLoad{
		{Host: "home", Running: 1, MaxParallel: 4, Primary: true, Ready: true},
		{Host: "nuc", Running: 2, MaxParallel: 4, Ready: true},
	}
	if len(hosts) != 2 || hosts[0] != want[0] || hosts[1] != want[1] {
		t.Fatalf("AC3: hosts %+v, want %+v", hosts, want)
	}
	if _, held := lessLoaded(otherHosts(hosts, "nuc"), 2); !held {
		t.Fatal("AC3: the primary's train lease, interactive lease and review counted as its sessions")
	}
}

func TestAC1AHeldBackHostLogsTheBalanceOnceAndSweepsAgainSooner(t *testing.T) {
	var log bytes.Buffer
	d := &Driver{Log: &log}
	least := factory.HostLoad{Host: "nuc", Running: 1, MaxParallel: 4, Ready: true}
	d.noteBalance("sto_1", "home", 2, least)
	d.noteBalance("sto_1", "home", 2, least)
	d.setHeldBack(true)
	if n := strings.Count(log.String(), "balance: host home runs 2 session(s), more than host nuc's 1 of 4"); n != 1 || !d.HeldBack() {
		t.Fatalf("AC1: logged %d times, held back %v:\n%s", n, d.HeldBack(), log.String())
	}
	if balanceWait(4*time.Second) >= 4*time.Second {
		t.Fatal("AC1: a held-back host waits a whole interval for its next sweep")
	}
	d.setHeldBack(false)
	d.noteBalance("sto_1", "home", 2, least)
	if n := strings.Count(log.String(), "balance: host home"); n != 2 || d.HeldBack() {
		t.Fatalf("AC1: after the hold ended the next hold is not logged again:\n%s", log.String())
	}
}

func TestAC2AFullHostRunningFewerSessionsDoesNotHoldBackAHostWithFreeSlots(t *testing.T) {
	full := factory.HostLoad{Host: "nuc", Running: 2, MaxParallel: 2, Ready: true}
	if _, held := lessLoaded([]factory.HostLoad{full}, 3); held {
		t.Fatal("AC2: host nuc at its max_parallel of 2 holds back a host running 3 of 4")
	}
	free := factory.HostLoad{Host: "nuc", Running: 2, MaxParallel: 3, Ready: true}
	if _, held := lessLoaded([]factory.HostLoad{free}, 3); !held {
		t.Fatal("AC2: host nuc with a free slot and fewer sessions does not hold back a host running 3 of 4")
	}
}

func reportingDriver(t *testing.T, once bool) (*Driver, *factory.Factory) {
	t.Helper()
	f, _, _, _ := trainAtCheck(t)
	if _, err := f.ClaimDriver(driverActor, factory.DriverClaim{Host: "home"}); err != nil {
		t.Fatal(err)
	}
	d := &Driver{Factory: f, Host: "nuc", Once: once, AtEpoch: func(n uint64) Ledger { return f.AtDriverEpoch(n) }}
	return d, f
}

func TestAC1AC2AC4AStandbySweepsAgainWhenItsDriverReportFallsDue(t *testing.T) {
	d, f := reportingDriver(t, false)
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	if !s.DriverLease.Live(f.Now().UnixMilli()) || s.DriverLease.Host != "home" {
		t.Fatalf("the driver lease is not home's: %+v", s.DriverLease)
	}
	unreported := d.Next()
	if time.Until(unreported) < factory.HostLive {
		t.Fatalf("a standby that has not reported wakes at %v, before its primary's lease ends", unreported)
	}
	before := time.Now()
	d.report(s, 4, 2, true, nil, f.Now().UnixMilli())
	after := time.Now()
	s, err = f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	if r := s.Drivers["nuc"]; r == nil || r.MaxParallel != 4 || !r.Ready {
		t.Fatalf("the standby's driver report is %+v", r)
	}
	next := d.Next()
	if next.Before(before.Add(factory.HostReportEvery-time.Second)) || next.After(after.Add(factory.HostReportEvery+time.Second)) {
		t.Fatalf("AC4: a standby that reported at %v next sweeps at %v, not when its report falls due %s later", before, next, factory.HostReportEvery)
	}
	if factory.HostReportEvery >= factory.HostLive {
		t.Fatalf("AC4: reports every %s keep no host live within %s", factory.HostReportEvery, factory.HostLive)
	}
}

func TestAC1AC2AC4ServeOnceRecordsNoDriverReport(t *testing.T) {
	d, f := reportingDriver(t, true)
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	d.report(s, 4, 2, true, nil, f.Now().UnixMilli())
	if s, err = f.Snapshot(); err != nil {
		t.Fatal(err)
	}
	if r := s.Drivers["nuc"]; r != nil {
		t.Fatalf("AC4: satelle serve --once left a driver report that lists its exited host as live: %+v", r)
	}
	if hosts := s.Hosts(f.Now().UnixMilli()); len(hosts) != 0 {
		t.Fatalf("AC1: the hosts the others balance against include a --once sweep: %+v", hosts)
	}
	if _, due := d.reportDue(s); due {
		t.Fatal("AC4: satelle serve --once schedules a driver report")
	}
}
