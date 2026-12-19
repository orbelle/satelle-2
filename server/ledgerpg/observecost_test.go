package ledgerpg

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/hub"
)

type headLoads struct {
	*Store
	loads atomic.Int64
}

func (h *headLoads) LoadHead() (factory.Head, *factory.State, error) {
	h.loads.Add(1)
	return h.Store.LoadHead()
}

func TestAC1AHubOnPostgresRecordsAThousandObservationsLoadingTheHeadAtMostOnce(t *testing.T) {
	db, _ := newDB(t)
	store, f := initFactory(t, db)
	grant(t, f, "nuc")
	counted := &headLoads{Store: store}
	hosted := &factory.Factory{Dir: f.Dir, Store: factory.NewCachedLedger(counted)}
	token, err := hub.AddToken(hosted, "bob", "nuc")
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(hub.NewHandler(hosted))
	t.Cleanup(srv.Close)
	c, err := hub.NewClient(srv.URL, token)
	if err != nil {
		t.Fatal(err)
	}
	head, err := store.ProbeHead()
	if err != nil {
		t.Fatal(err)
	}
	loads := counted.loads.Load()
	const n = 1000
	for i := range n {
		o := factory.Observation{ID: fmt.Sprintf("obs_nuc_%d", i), Op: []string{factory.OpTripwire, factory.OpHookGap}[i%2], Item: "sess-nuc",
			At: time.Now(), Evidence: json.RawMessage(`{"harness":"claude","path":"/home/nuc/outside"}`)}
		if _, err := c.Command(t.Context(), hub.Command{Op: "observe", Observation: &o, Origin: factory.Origin{Host: "nuc", Session: "sess-nuc"}}); err != nil {
			t.Fatalf("observation %d: %v", i, err)
		}
	}
	if got := counted.loads.Load() - loads; got > 1 {
		t.Errorf("AC1: %d observations at an unchanged head loaded the head (SELECT seq, hash, state FROM hub_heads) %d times, more than once", n, got)
	}
	lines, err := factory.ScanAll(store, factory.ObsMatch{})
	if err != nil || len(lines) != n {
		t.Fatalf("AC1: the observation log holds %d lines, want %d: %v", len(lines), n, err)
	}
	if now, err := store.ProbeHead(); err != nil || now != head {
		t.Errorf("AC1: the observations moved the head to %v from %v: %v", now, head, err)
	}
}

func TestAC3FiveThousandObservationsReachAHubOnPostgresInBatchesWithinTheCommandTimeout(t *testing.T) {
	const commandTimeout = 10 * time.Second
	db, _ := newDB(t)
	store, f := initFactory(t, db)
	grant(t, f, "nuc")
	hosted := &factory.Factory{Dir: f.Dir, Store: factory.NewCachedLedger(store)}
	token, err := hub.AddToken(hosted, "bob", "nuc")
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(hub.NewHandler(hosted))
	t.Cleanup(srv.Close)
	c, err := hub.NewClient(srv.URL, token)
	if err != nil {
		t.Fatal(err)
	}
	const queued = 5000
	var batches [][]factory.LateObservation
	for i := range queued {
		if i%hub.MaxObservationBatch == 0 {
			batches = append(batches, nil)
		}
		o := factory.Observation{ID: fmt.Sprintf("obs_nuc_%d", i), Op: []string{factory.OpTripwire, factory.OpHookGap}[i%2], Item: "sess-nuc",
			At: time.Now(), Evidence: json.RawMessage(`{"harness":"claude","path":"/home/nuc/outside"}`)}
		last := len(batches) - 1
		batches[last] = append(batches[last], factory.LateObservation{Origin: factory.Origin{Host: "nuc", Session: fmt.Sprintf("sess-%d", i%3)}, Observation: o})
	}
	ctx, cancel := context.WithTimeout(t.Context(), commandTimeout)
	defer cancel()
	start := time.Now()
	for i, b := range batches {
		if _, err := c.Command(ctx, hub.Command{Op: hub.OpObserveBatch, Observations: b}); err != nil {
			t.Fatalf("AC3: batch %d of %d failed after %v: %v", i+1, len(batches), time.Since(start), err)
		}
	}
	took := time.Since(start)
	t.Logf("AC3: %d observations in %d batches on Postgres, %v", queued, len(batches), took)
	if took >= commandTimeout {
		t.Errorf("AC3: %d observations took %v, beyond the client's command timeout of %v", queued, took, commandTimeout)
	}
	if _, err := c.Command(t.Context(), hub.Command{Op: hub.OpObserveBatch, Observations: batches[0]}); err != nil {
		t.Fatalf("AC3: a retried batch: %v", err)
	}
	lines, err := factory.ScanAll(store, factory.ObsMatch{})
	if err != nil || len(lines) != queued {
		t.Fatalf("AC3: the observation log holds %d lines after a retried batch, want %d: %v", len(lines), queued, err)
	}
	for i, l := range lines {
		if l.ID != fmt.Sprintf("obs_nuc_%d", i) || l.Session != fmt.Sprintf("sess-%d", i%3) || l.Host != "nuc" {
			t.Fatalf("AC3: line %d is %s from %s on %s, not the batch's observation in order with its own origin", i, l.ID, l.Session, l.Host)
		}
	}
	s, err := hosted.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	if n, err := s.VerifyObservations(); err != nil || n != queued {
		t.Fatalf("AC3: the observation log verifies %d lines: %v", n, err)
	}
}
