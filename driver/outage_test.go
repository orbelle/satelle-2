package driver

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/hub"
	remote "github.com/orbelle/satelle/v2/pool"
)

func TestAC1AC7BackgroundHubErrorsNeitherRaceTheSweepNorAdvanceItsBackoff(t *testing.T) {
	control := t.TempDir()
	if err := os.MkdirAll(filepath.Join(control, ".satelle", "runtime"), 0o755); err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	at := time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC)
	now := func() time.Time { mu.Lock(); defer mu.Unlock(); return at }
	pass := func(d time.Duration) { mu.Lock(); at = at.Add(d); mu.Unlock() }
	down := fmt.Errorf("%w: connection refused", hub.ErrUnreachable)
	d := &Driver{Control: control, Log: &bytes.Buffer{}, Clock: now, Hub: func() error { return down }}

	var wg sync.WaitGroup
	stop := make(chan struct{})
	for range 4 {
		wg.Go(func() {
			for {
				select {
				case <-stop:
					return
				default:
					d.noteHub(down)
				}
			}
		})
	}
	var waits []time.Duration
	for range 6 {
		if ok, err := d.reachable(context.Background()); ok || err != nil {
			t.Fatalf("AC1: reachable %v %v while the hub does not answer", ok, err)
		}
		if ok, _ := d.reachable(context.Background()); ok {
			t.Fatal("AC1: reachable inside the backoff")
		}
		d.mu.Lock()
		wait := d.outage.next.Sub(now())
		d.mu.Unlock()
		waits = append(waits, wait)
		pass(wait)
	}
	close(stop)
	wg.Wait()
	want := []time.Duration{5 * time.Second, 10 * time.Second, 20 * time.Second, 40 * time.Second, time.Minute, time.Minute}
	if fmt.Sprint(waits) != fmt.Sprint(want) {
		t.Fatalf("AC1: the sweep's backoff ran %v with background errors, want %v", waits, want)
	}
}

func TestAC5A403OnAnyCommandStopsEverySweepAfterIt(t *testing.T) {
	d := &Driver{Control: t.TempDir(), Log: &bytes.Buffer{}, Hub: func() error { return nil }}
	refused := fmt.Errorf("claim: %w", remote.RemoteError{StatusCode: http.StatusForbidden, Message: "principal lacks role driver"})
	if !d.noteHub(refused) || !d.fencedOut(refused) {
		t.Fatal("AC5: a 403 on a command is not taken as a refusal")
	}
	if ok, err := d.reachable(context.Background()); ok || err == nil {
		t.Fatalf("AC5: a sweep after a 403 runs on: %v %v", ok, err)
	}
	if got := d.Log.(*bytes.Buffer).String(); bytes.Count([]byte(got), []byte("serve stops")) != 1 {
		t.Fatalf("AC5: the stop is not said once:\n%s", got)
	}
}

type blobRefusingLedger struct {
	Ledger
	err error
}

func (l blobRefusingLedger) PutBlob([]byte) (string, error) { return "", l.err }

func TestAC5A403OnABlobIsReturnedNotHeld(t *testing.T) {
	d := &Driver{Control: t.TempDir(), Log: &bytes.Buffer{}, Hub: func() error { return nil }}
	refused := fmt.Errorf("blob: %w", remote.RemoteError{StatusCode: http.StatusForbidden, Message: "principal lacks role driver"})
	h := &holdingLedger{Ledger: blobRefusingLedger{err: refused}, d: d}
	if _, err := h.PutBlob([]byte("prompt")); err == nil {
		t.Fatal("AC5: a 403 on a blob was swallowed as held")
	}
	if len(h.blobs) != 0 {
		t.Fatalf("AC5: a refused blob was held for reconnection: %d", len(h.blobs))
	}
	if d.revocation() == nil {
		t.Fatal("AC5: a 403 on a blob does not stop serve")
	}

	down := fmt.Errorf("%w: connection refused", hub.ErrUnreachable)
	o := &Driver{Control: t.TempDir(), Log: &bytes.Buffer{}, Hub: func() error { return nil }}
	held := &holdingLedger{Ledger: blobRefusingLedger{err: down}, d: o}
	if _, err := held.PutBlob([]byte("prompt")); err != nil || len(held.blobs) != 1 {
		t.Fatalf("AC4: a blob put while the hub is unreachable is not held: %v %d", err, len(held.blobs))
	}
}
