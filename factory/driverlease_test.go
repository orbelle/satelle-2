package factory

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/kernel"
)

func driverEvents(t *testing.T, f *Factory, op string) []map[string]any {
	t.Helper()
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	var out []map[string]any
	for _, e := range s.Events {
		if e.Operation != op {
			continue
		}
		var ev map[string]any
		if err := json.Unmarshal([]byte(e.Evidence), &ev); err != nil {
			t.Fatal(err)
		}
		ev["epoch"], ev["actor"], ev["subject"] = e.Epoch, e.Actor, e.Subject
		out = append(out, ev)
	}
	return out
}

func TestAC1OneServeHoldsTheDriverLeaseRecordingItsBuild(t *testing.T) {
	f, _ := trainLedger(t)
	l, err := f.ClaimDriver("m1", DriverClaim{Host: "machine-a", Version: "2.0.1", Commit: "abc123"})
	if err != nil {
		t.Fatal(err)
	}
	if l.Epoch != 1 || l.Holder != "m1" || l.Host != "machine-a" || l.Version != "2.0.1" || l.Commit != "abc123" {
		t.Fatalf("AC1: the claim holds %+v", l)
	}
	if _, err := f.ClaimDriver("m2", DriverClaim{Host: "machine-b"}); !errors.Is(err, ErrDriverHeld) || !strings.Contains(err.Error(), "machine-a") {
		t.Fatalf("AC1: a second serve's claim: %v", err)
	}
	if _, err := f.RenewDriver("m1", DriverClaim{Host: "machine-a", Version: "2.0.2", Commit: "def456", Epoch: 1}); err != nil {
		t.Fatal(err)
	}
	claims, renewals := driverEvents(t, f, OpDriverClaim), driverEvents(t, f, OpDriverRenew)
	if len(claims) != 1 || claims[0]["epoch"] != uint64(1) || claims[0]["version"] != "2.0.1" || claims[0]["commit"] != "abc123" ||
		claims[0]["host"] != "machine-a" || claims[0]["subject"] != DriverLeaseSubject {
		t.Fatalf("AC1: driver.claim events %v", claims)
	}
	if len(renewals) != 0 {
		t.Fatalf("AC1: driver.renew events %v", renewals)
	}
	if x, err := f.Expiries(); err != nil || x[DriverLeaseSubject].Version != "2.0.2" || x[DriverLeaseSubject].Commit != "def456" {
		t.Fatalf("AC1: the renewal's expiry row %+v %v", x, err)
	}
	s, _ := f.Snapshot()
	if s.DriverLease.Version != "2.0.2" || s.DriverLease.Commit != "def456" || s.DriverLease.Epoch != 1 {
		t.Fatalf("AC1: the renewal did not refresh the build: %+v", s.DriverLease)
	}
}

func TestAC3AnUnrenewedDriverLeaseIsClaimedAtTheNextEpochAfter300s(t *testing.T) {
	f, now := trainLedger(t)
	if _, err := f.ClaimDriver("m1", DriverClaim{Host: "machine-a"}); err != nil {
		t.Fatal(err)
	}
	*now = now.Add(LeaseSeconds*time.Second - time.Second)
	if _, err := f.ClaimDriver("m2", DriverClaim{Host: "machine-b"}); !errors.Is(err, ErrDriverHeld) {
		t.Fatalf("AC3: claimed before the lease lapsed: %v", err)
	}
	*now = now.Add(2 * time.Second)
	l, err := f.ClaimDriver("m2", DriverClaim{Host: "machine-b"})
	if err != nil || l.Epoch != 2 || l.Host != "machine-b" {
		t.Fatalf("AC3: the claim after 300s: %+v %v", l, err)
	}
	if _, err := f.RenewDriver("m1", DriverClaim{Host: "machine-a", Epoch: 1}); !DriverFenced(err) || !errors.Is(err, ErrFenced) {
		t.Fatalf("AC3: the old primary's renewal: %v", err)
	}
}

func TestAC4AWriteAtAStaleDriverEpochIsRefusedAsFencedAndRecordsNothing(t *testing.T) {
	f, now := trainLedger(t)
	if _, err := f.ClaimDriver("m1", DriverClaim{Host: "machine-a"}); err != nil {
		t.Fatal(err)
	}
	if err := f.AtDriverEpoch(1).AddPrincipal("bob", "p1", kernel.Principal{Roles: []string{"developer"}}); err != nil {
		t.Fatalf("AC4: a write at the current driver epoch: %v", err)
	}
	*now = now.Add(LeaseSeconds*time.Second + time.Second)
	if _, err := f.ClaimDriver("m2", DriverClaim{Host: "machine-b"}); err != nil {
		t.Fatal(err)
	}
	before, _ := f.Snapshot()
	err := f.AtDriverEpoch(1).AddPrincipal("bob", "p2", kernel.Principal{Roles: []string{"developer"}})
	if !errors.Is(err, ErrFenced) || !errors.Is(err, ErrDriverFenced) || !strings.Contains(err.Error(), "epoch 2") {
		t.Fatalf("AC4: a write at the stale epoch: %v", err)
	}
	after, _ := f.Snapshot()
	if after.Sequence != before.Sequence {
		t.Fatalf("AC4: a fenced write recorded %d events", after.Sequence-before.Sequence)
	}
	if err := f.AtDriverEpoch(2).AddPrincipal("bob", "p2", kernel.Principal{Roles: []string{"developer"}}); err != nil {
		t.Fatalf("AC4: a write at the new primary's epoch: %v", err)
	}
}

func TestAC4AStaleDriverEpochIsRefusedAsDriverFencedBeforeAnyStaleItemEpoch(t *testing.T) {
	f, now := trainLedger(t)
	if _, err := f.ClaimDriver("m1", DriverClaim{Host: "machine-a"}); err != nil {
		t.Fatal(err)
	}
	*now = now.Add(LeaseSeconds*time.Second + time.Second)
	if _, err := f.ClaimDriver("m2", DriverClaim{Host: "machine-b"}); err != nil {
		t.Fatal(err)
	}
	stale := f.AtDriverEpoch(1)
	stale.Guard = func(*State) error { return fmt.Errorf("%w: the item is at epoch 3, not 1", ErrFenced) }
	err := stale.AddPrincipal("bob", "p3", kernel.Principal{Roles: []string{"developer"}})
	if !DriverFenced(err) || !strings.Contains(err.Error(), "epoch 2") {
		t.Fatalf("AC4: a write at a stale driver epoch and a stale item epoch: %v", err)
	}
}

func TestAC6AReleasedDriverLeaseIsClaimedAtOnce(t *testing.T) {
	f, _ := trainLedger(t)
	if _, err := f.ClaimDriver("m1", DriverClaim{Host: "machine-a"}); err != nil {
		t.Fatal(err)
	}
	if err := f.ReleaseDriver("m2", DriverClaim{Host: "machine-b", Epoch: 1}); !DriverFenced(err) {
		t.Fatalf("AC6: another serve released the lease: %v", err)
	}
	if err := f.ReleaseDriver("m1", DriverClaim{Host: "machine-a", Epoch: 1}); err != nil {
		t.Fatal(err)
	}
	l, err := f.ClaimDriver("m2", DriverClaim{Host: "machine-b"})
	if err != nil || l.Epoch != 2 {
		t.Fatalf("AC6: the claim after release: %+v %v", l, err)
	}
	if ev := driverEvents(t, f, OpDriverClaim)[1]; ev["previous"].(map[string]any)["released"] != true {
		t.Fatalf("AC6: the claim does not name the released lease: %v", ev)
	}
}

func TestAC7DriverClaimWithoutRoleDriverIsRefusedNamingTheRole(t *testing.T) {
	f, _ := trainLedger(t)
	_, err := f.ClaimDriver("dev", DriverClaim{Host: "machine-a"})
	if err == nil || !strings.Contains(err.Error(), `"dev" lacks role driver`) {
		t.Fatalf("AC7: %v", err)
	}
	if _, err := f.ClaimDriver("bob", DriverClaim{Host: "machine-a"}); err == nil || !strings.Contains(err.Error(), "is a person") {
		t.Fatalf("AC7: a person claimed the driver lease: %v", err)
	}
}

func TestAC8TheOneServeOfAHostClaimsItsLeaseAgainAtTheNextEpoch(t *testing.T) {
	f, _ := trainLedger(t)
	if _, err := f.ClaimDriver("satelle", DriverClaim{Host: "factory-host"}); err != nil {
		t.Fatalf("AC8: the local serve's claim: %v", err)
	}
	l, err := f.ClaimDriver("satelle", DriverClaim{Host: "factory-host"})
	if err != nil || l.Epoch != 2 {
		t.Fatalf("AC8: the restarted serve's claim: %+v %v", l, err)
	}
}

func TestAC2TheDriverLeaseKeepsTheDriversLastReport(t *testing.T) {
	f, _ := trainLedger(t)
	at := time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC)
	f.Clock = func() time.Time { return at }
	report := &DriverStatus{Build: "release", Agents: []ReportedAgent{{Agent: "claude", Availability: "available"}, {Agent: "gemini", Availability: "cooling", Until: "2026-12-18T10:00:00Z", Cause: "quota"}}}
	l, err := f.ClaimDriver("m1", DriverClaim{Host: "machine-a", Version: "2.1.0", Commit: "abc123", Report: report})
	if err != nil {
		t.Fatal(err)
	}
	if r := l.Report; r == nil || r.Build != "release" || r.At != at.UnixMilli() || len(r.Agents) != 2 || r.Agents[1].Cause != "quota" {
		t.Fatalf("AC2: the claim's report is %+v", l.Report)
	}
	at = at.Add(30 * time.Second)
	if l, err = f.RenewDriver("m1", DriverClaim{Host: "machine-a", Version: "2.1.0", Commit: "abc123", Epoch: 1}); err != nil {
		t.Fatal(err)
	}
	if l.Report == nil || l.Report.At != at.Add(-30*time.Second).UnixMilli() {
		t.Fatalf("AC2: a renewal without a report changed the last report: %+v", l.Report)
	}
	at = at.Add(time.Minute)
	report.Agents = report.Agents[:1]
	if l, err = f.RenewDriver("m1", DriverClaim{Host: "machine-a", Version: "2.1.1", Commit: "def456", Epoch: 1, Report: report}); err != nil {
		t.Fatal(err)
	}
	if l.Report == nil || l.Report.At != at.UnixMilli() || len(l.Report.Agents) != 1 || l.Version != "2.1.1" {
		t.Fatalf("AC2: a renewal's report: %+v", l)
	}
	if renewals := driverEvents(t, f, OpDriverRenew); len(renewals) != 0 {
		t.Fatalf("AC2: a renewal chained an event: %v", renewals)
	}
	if s, err := f.Snapshot(); err != nil || s.DriverLease.Report == nil || s.DriverLease.Report.Build != "release" || s.DriverLease.Report.At != at.UnixMilli() {
		t.Fatalf("AC2: the renewal does not keep its report: %+v %v", s.DriverLease, err)
	}
	if err := f.ReleaseDriver("m1", DriverClaim{Host: "machine-a", Epoch: 1}); err != nil {
		t.Fatal(err)
	}
	if l, err = f.ClaimDriver("m1", DriverClaim{Host: "machine-a", Version: "2.1.1"}); err != nil || l.Report == nil || l.Report.At != at.UnixMilli() {
		t.Fatalf("AC2: a reclaim on the same host lost the last report: %+v %v", l, err)
	}
}
