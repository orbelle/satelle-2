package hub

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/kernel"
)

func batchFactory(t *testing.T) *factory.Factory {
	t.Helper()
	f, err := factory.InitOwned(t.TempDir(), "x", factory.Owner{Name: "bob", OSUser: "bob"})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.AddPrincipal("bob", "driver", kernel.Principal{Roles: []string{factory.DriverRole}}); err != nil {
		t.Fatal(err)
	}
	return f
}

func batchReport(limit int, seq int64) *factory.DriverClaim {
	return &factory.DriverClaim{Host: "machine-a", MaxParallel: &limit, Seq: seq}
}

func batchObservation(t *testing.T, id, why string) *factory.Observation {
	t.Helper()
	b, err := json.Marshal(map[string]string{"why": why, "harness": "claude", "rule": "no-lease"})
	if err != nil {
		t.Fatal(err)
	}
	return &factory.Observation{ID: id, Op: factory.OpWouldRefuse, Item: "sess-1", At: time.Now(), Evidence: b}
}

func batchOps(t *testing.T, f *factory.Factory) []string {
	t.Helper()
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range s.Events {
		if e.Operation == factory.OpDriverReport {
			var ev struct {
				MaxParallel int `json:"max_parallel"`
			}
			if err := json.Unmarshal([]byte(e.Evidence), &ev); err != nil {
				t.Fatal(err)
			}
			out = append(out, "report "+string(rune('0'+ev.MaxParallel)))
		}
	}
	lines, err := s.ObservationLines()
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range lines {
		out = append(out, l.ID)
	}
	return out
}

func TestAC1AHostBatchAppliesItsReportsAndObservationsInOrderAndOnce(t *testing.T) {
	f := batchFactory(t)
	batch := Command{Op: OpHostBatch, Batch: []BatchEntry{
		{Report: batchReport(1, 10)},
		{Observation: batchObservation(t, "obs_a", "first")},
		{Report: batchReport(2, 20)},
		{Observation: batchObservation(t, "obs_b", "second")},
	}}
	r, err := batch.Apply(*f, "driver")
	if err != nil || r.Warning != "" {
		t.Fatalf("AC1: host.batch: %v %q", err, r.Warning)
	}
	want := []string{"report 1", "report 2", "obs_a", "obs_b"}
	if got := batchOps(t, f); !slices.Equal(got, want) {
		t.Fatalf("AC1: the batch applied %q, want %q", got, want)
	}
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	if d := s.Drivers["machine-a"]; d == nil || d.MaxParallel != 2 || d.Seq != 20 {
		t.Fatalf("AC1: the host's report after the batch: %+v", d)
	}
	if _, err := batch.Apply(*f, "driver"); err != nil {
		t.Fatalf("AC2: the batch sent again: %v", err)
	}
	if got := batchOps(t, f); !slices.Equal(got, want) {
		t.Fatalf("AC2: the batch sent again applied %q, want %q", got, want)
	}
	if needs := Needs(OpHostBatch); needs != CommandSet {
		t.Fatalf("AC1: host.batch needs command set %d, the hub serves %d", needs, CommandSet)
	}
}

func TestAC1AHostBatchKeepsItsObservationsWhenAReportIsRefused(t *testing.T) {
	f := batchFactory(t)
	r, err := Command{Op: OpHostBatch, Batch: []BatchEntry{
		{Report: batchReport(1, 10)},
		{Observation: batchObservation(t, "obs_a", "kept")},
	}}.Apply(*f, "bob")
	if err != nil {
		t.Fatalf("AC1: a batch whose report was refused: %v", err)
	}
	if !strings.Contains(r.Warning, "machine-a") {
		t.Fatalf("AC1: the refused report is not named: %q", r.Warning)
	}
	if got := batchOps(t, f); !slices.Equal(got, []string{"obs_a"}) {
		t.Fatalf("AC1: the batch applied %q", got)
	}
	for name, c := range map[string]Command{
		"empty": {Op: OpHostBatch},
		"both":  {Op: OpHostBatch, Batch: []BatchEntry{{Report: batchReport(1, 1), Observation: batchObservation(t, "obs_c", "x")}}},
		"none":  {Op: OpHostBatch, Batch: []BatchEntry{{}}},
	} {
		if _, err := c.Apply(*f, "driver"); !errors.Is(err, ErrMalformed) {
			t.Errorf("AC1: a %s batch: %v", name, err)
		}
	}
}

func TestAC1AC2AnUnchangedReportBeforeAChangedOneInTheSameMillisecondLeavesTheChangedOneAndASecondSendAppendsNothing(t *testing.T) {
	f := batchFactory(t)
	now := time.Now()
	f.Clock = func() time.Time { return now }
	reads := func(limit int, seq int64) BatchEntry {
		r := batchReport(limit, seq)
		r.ReadsRows = true
		return BatchEntry{Report: r}
	}
	held := func(limit int, seq int64) {
		t.Helper()
		s, err := f.Snapshot()
		if err != nil {
			t.Fatal(err)
		}
		if d := s.Drivers["machine-a"]; d == nil || d.MaxParallel != limit || d.Seq != seq {
			t.Fatalf("AC1: the host's report reads %+v, want max_parallel %d and seq %d", d, limit, seq)
		}
	}
	apply := func(entries ...BatchEntry) {
		t.Helper()
		if r, err := (Command{Op: OpHostBatch, Batch: entries}).Apply(*f, "driver"); err != nil || r.Warning != "" {
			t.Fatalf("AC1: host.batch: %v %q", err, r.Warning)
		}
	}
	apply(reads(1, 10))
	want := []string{"report 1"}
	batch := []BatchEntry{reads(1, 11), reads(2, 12)}
	for range 2 {
		apply(batch...)
		want := append(want, "report 2")
		if got := batchOps(t, f); !slices.Equal(got, want) {
			t.Fatalf("AC1, AC2: the batch applied %q, want %q", got, want)
		}
		held(2, 12)
	}
	want = append(want, "report 2")
	apply(reads(2, 13))
	held(2, 13)
	for range 2 {
		apply(reads(3, 14))
		if got, want := batchOps(t, f), append(want, "report 3"); !slices.Equal(got, want) {
			t.Fatalf("AC1, AC2: the batch applied %q, want %q", got, want)
		}
		held(3, 14)
	}
}
