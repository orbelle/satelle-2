package frame

import (
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
)

var workersNow = time.Date(2026, 12, 20, 9, 0, 0, 0, time.UTC)

func workersState() *factory.State {
	ago := func(d time.Duration) int64 { return workersNow.Add(-d).UnixMilli() }
	until := workersNow.Add(time.Minute).UnixMilli()
	return &factory.State{
		DriverLease: &factory.DriverLease{Epoch: 3, Holder: "satelle", Host: "nuc", Version: "2.2.150", Until: until},
		Drivers: map[string]*factory.DriverReport{
			"nuc":     {Host: "nuc", MaxParallel: 3, At: ago(20 * time.Second)},
			"home":    {Host: "home", Version: "2.2.150", MaxParallel: 2, At: ago(90 * time.Second)},
			"late":    {Host: "late", Version: "2.2.150", MaxParallel: 1, At: ago(3 * time.Minute)},
			"old":     {Host: "old", Version: "2.2.149", MaxParallel: 4, At: ago(30 * time.Second)},
			"gone":    {Host: "gone", Version: "2.2.150", MaxParallel: 2, At: ago(12 * time.Minute)},
			"unknown": {Host: "unknown", MaxParallel: 1, At: ago(10 * time.Second)},
		},
		Items: map[string]*factory.Item{
			"sto_a": {Lease: &factory.Lease{Owner: "claude", Epoch: 1, Until: until, Host: "nuc"}},
			"sto_b": {Lease: &factory.Lease{Owner: "claude", Epoch: 1, Until: until, Host: "nuc"}},
			"sto_c": {Lease: &factory.Lease{Owner: "claude", Epoch: 1, Until: until, Host: "home"}},
			"sto_d": {Lease: &factory.Lease{Owner: "claude", Epoch: 1, Until: until, Host: "home", Interactive: true}},
			"sto_e": {Lease: &factory.Lease{Owner: "claude", Epoch: 1, Until: workersNow.Add(-time.Second).UnixMilli(), Host: "home"}},
		},
	}
}

func workerNamed(t *testing.T, ws []Worker, host string) Worker {
	t.Helper()
	for _, w := range ws {
		if w.Host == host {
			return w
		}
	}
	t.Fatalf("no worker %s in %+v", host, ws)
	return Worker{}
}

func TestAC1WorkersListEachJoinedHostWithReportAgeVersionSessionsAndLease(t *testing.T) {
	ws := WorkersOf(workersState(), workersNow)
	var hosts []string
	for _, w := range ws {
		hosts = append(hosts, w.Host)
	}
	if strings.Join(hosts, ",") != "gone,home,late,nuc,old,unknown" {
		t.Fatalf("AC1: the workers are %v", hosts)
	}
	nuc := workerNamed(t, ws, "nuc")
	if nuc.Age != "20s" || nuc.Reported != "2026-12-20T08:59:40Z" || nuc.Version != "2.2.150" || nuc.Running != 2 || nuc.MaxParallel != 3 || !nuc.Lease {
		t.Errorf("AC1: the primary's worker is %+v", nuc)
	}
	home := workerNamed(t, ws, "home")
	if home.Age != "1m" || home.Version != "2.2.150" || home.Running != 1 || home.MaxParallel != 2 || home.Lease {
		t.Errorf("AC1: a joined host's worker is %+v", home)
	}
	s := workersState()
	s.DriverLease.Released = true
	if w := workerNamed(t, WorkersOf(s, workersNow), "nuc"); w.Lease {
		t.Errorf("AC1: a released lease is still held: %+v", w)
	}
}

func TestAC2AHostReportingWithinTwoIntervalsAtThePrimarysVersionIsGreen(t *testing.T) {
	ws := WorkersOf(workersState(), workersNow)
	for _, host := range []string{"nuc", "home"} {
		w := workerNamed(t, ws, host)
		if w.Colour != WorkerGreen || w.Connection != WorkerReporting || w.Why != "" {
			t.Errorf("AC2: %s is %+v", host, w)
		}
	}
}

func TestAC3ALateReportOrADifferentVersionIsYellowAndNamesWhy(t *testing.T) {
	ws := WorkersOf(workersState(), workersNow)
	for host, why := range map[string]string{
		"late":    "no report within two report intervals (2m): last report 3m ago",
		"old":     "runs 2.2.149, the primary on nuc runs 2.2.150",
		"unknown": "runs no version reported, the primary on nuc runs 2.2.150",
	} {
		w := workerNamed(t, ws, host)
		if w.Colour != WorkerYellow || w.Connection != WorkerAttention || w.Why != why {
			t.Errorf("AC3: %s is %+v, want why %q", host, w, why)
		}
	}
}

func TestAC4AHostWithNoReportWithinTheDriverLeaseIsRedAndNamesItsAge(t *testing.T) {
	w := workerNamed(t, WorkersOf(workersState(), workersNow), "gone")
	if w.Colour != WorkerRed || w.Connection != WorkerNotReporting || w.Why != "no report within the driver lease of 5m: last report 12m ago" {
		t.Errorf("AC4: gone is %+v", w)
	}
}

func TestAC5EachWorkerColourIsStatedInWords(t *testing.T) {
	want := map[string]string{"nuc": "green: reporting", "late": "yellow: reporting, needs attention", "gone": "red: not reporting"}
	ws := WorkersOf(workersState(), workersNow)
	for host, words := range want {
		if got := workerNamed(t, ws, host).Words(); got != words {
			t.Errorf("AC5: %s reads %q, want %q", host, got, words)
		}
	}
}

func TestAC1TheFrameCarriesTheWorkers(t *testing.T) {
	s := workersState()
	s.Blank = true
	f := Build(s, Settings{Now: workersNow, Host: "nuc"})
	if len(f.Connections) != 6 {
		t.Fatalf("AC1: the frame carries %+v", f.Connections)
	}
}

func workerAged(t *testing.T, age time.Duration) Worker {
	t.Helper()
	s := workersState()
	s.Drivers = map[string]*factory.DriverReport{"edge": {Host: "edge", Version: "2.2.150", MaxParallel: 1, At: workersNow.Add(-age).UnixMilli()}}
	return workerNamed(t, WorkersOf(s, workersNow), "edge")
}

func TestAC2AC3AC4WorkerColoursChangeAtTwoReportIntervalsAndAtTheDriverLease(t *testing.T) {
	for _, c := range []struct {
		age    time.Duration
		colour string
		why    string
	}{
		{WorkerFresh - time.Millisecond, WorkerGreen, ""},
		{WorkerFresh, WorkerYellow, "no report within two report intervals (2m): last report 2m ago"},
		{WorkerFresh + 41*time.Second, WorkerYellow, "no report within two report intervals (2m): last report 2m41s ago"},
		{WorkerLapsed - time.Millisecond, WorkerYellow, "no report within two report intervals (2m): last report 4m59s ago"},
		{WorkerLapsed, WorkerRed, "no report within the driver lease of 5m: last report 5m ago"},
		{WorkerLapsed + 7*time.Second, WorkerRed, "no report within the driver lease of 5m: last report 5m7s ago"},
	} {
		if w := workerAged(t, c.age); w.Colour != c.colour || w.Why != c.why {
			t.Errorf("AC2 AC3 AC4: a report %s old is %s with %q, want %s with %q", c.age, w.Colour, w.Why, c.colour, c.why)
		}
	}
}
