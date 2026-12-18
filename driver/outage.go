package driver

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/hub"
)

const (
	OutageRetryFirst = 5 * time.Second
	OutageRetryLast  = 60 * time.Second
	UnreachableFile  = "hub-unreachable"
)

var ErrRevoked = errors.New("the hub refused this driver's credential with 403: its role or grant was revoked")

type outage struct {
	since time.Time
	retry time.Duration
	next  time.Time
}

type heldResults struct {
	ledger  Ledger
	before  *factory.State
	station string
	results []factory.CheckResult
	blobs   [][]byte
}

func UnreachableSince(runtime string) (time.Time, bool) {
	b, err := os.ReadFile(filepath.Join(runtime, UnreachableFile))
	if err != nil {
		return time.Time{}, false
	}
	t, err := time.Parse(time.RFC3339, strings.TrimSpace(string(b)))
	return t, err == nil
}

func nextOutageRetry(last time.Duration) time.Duration {
	return min(max(2*last, OutageRetryFirst), OutageRetryLast)
}

func (d *Driver) reachable(ctx context.Context) (bool, error) {
	if d.Hub == nil {
		return true, nil
	}
	d.mu.Lock()
	down := d.outage
	d.mu.Unlock()
	if down != nil && d.now().Before(down.next) {
		return false, nil
	}
	err := d.Hub()
	switch {
	case hub.Revoked(err):
		d.logf("hub: %v; serve stops, and a person restores the role or grant at the hub before it starts again (%v)", ErrRevoked, err)
		return false, fmt.Errorf("%w: %w", ErrRevoked, err)
	case hub.Unreachable(err):
		d.unreachable(err)
		return false, nil
	}
	if down != nil {
		d.reconnected(ctx, down)
	} else {
		_ = os.Remove(filepath.Join(d.runtime(), UnreachableFile))
	}
	return true, nil
}

func (d *Driver) noteHub(err error) bool {
	if !hub.Unreachable(err) || d.Hub == nil {
		return false
	}
	d.unreachable(err)
	return true
}

func (d *Driver) offline() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.outage != nil
}

func (d *Driver) unreachable(err error) {
	now := d.now()
	d.mu.Lock()
	o := d.outage
	first := o == nil
	if first {
		o = &outage{since: now}
		d.outage = o
	}
	o.retry = nextOutageRetry(o.retry)
	o.next = now.Add(o.retry)
	since := o.since.UTC().Format(time.RFC3339)
	d.mu.Unlock()
	if !first {
		return
	}
	_ = os.WriteFile(filepath.Join(d.runtime(), UnreachableFile), []byte(since+"\n"), 0o600)
	d.logf("hub unreachable since %s: no claim, gate run or other new work starts and nothing is queued; running sessions keep running until their cached lease expiry; asking again after %s, doubling to %s (%v)",
		since, OutageRetryFirst, OutageRetryLast, err)
}

func (d *Driver) retryAt() (time.Time, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.outage == nil {
		return time.Time{}, false
	}
	return time.Now().Add(d.outage.next.Sub(d.now())), true
}

func (d *Driver) reconnected(ctx context.Context, o *outage) {
	d.mu.Lock()
	if d.outage == o {
		d.outage = nil
	}
	d.mu.Unlock()
	_ = os.Remove(filepath.Join(d.runtime(), UnreachableFile))
	d.logf("hub answers again after %s (unreachable since %s)", d.now().Sub(o.since).Round(time.Second), o.since.UTC().Format(time.RFC3339))
	if d.Pull != nil {
		pull, cancel := context.WithTimeout(ctx, 30*time.Second)
		err := d.Pull(pull)
		cancel()
		if err != nil {
			d.logf("hub: the replica could not be refreshed at reconnection: %v", err)
		}
	}
}

func (d *Driver) strand(id string, epoch uint64) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.stranded == nil {
		d.stranded = map[string]uint64{}
	}
	d.stranded[id] = epoch
}

func (d *Driver) keepResults(id string, h heldResults) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.held == nil {
		d.held = map[string]heldResults{}
	}
	d.held[id] = h
}

func (d *Driver) settleOutage() {
	d.mu.Lock()
	stranded, held := d.stranded, d.held
	d.stranded, d.held = nil, nil
	d.mu.Unlock()
	if len(stranded) == 0 && len(held) == 0 {
		return
	}
	s, err := d.Factory.Snapshot()
	if err != nil {
		d.restore(stranded, held)
		return
	}
	now := d.Factory.Now().UnixMilli()
	for id, epoch := range stranded {
		if d.offline() {
			d.strand(id, epoch)
			continue
		}
		if it := s.Items[id]; it != nil && it.Lease != nil && it.Lease.Epoch == epoch && it.Lease.Until > now {
			d.strand(id, epoch)
			continue
		}
		d.setRun(id, epoch, factory.RunStopped, 0, "stopped at its cached lease expiry while the hub was unreachable")
		d.orphan(id, epoch)
	}
	for id, h := range held {
		if d.offline() {
			d.keepResults(id, h)
			continue
		}
		err := h.send(id)
		switch {
		case d.noteHub(err):
			d.keepResults(id, h)
		case err != nil:
			d.logf("%s: gate results at %s held through the outage were discarded at reconnection: %v; the gates run again", id, h.station, err)
		default:
			d.logf("%s: gate results at %s held through the outage were sent at reconnection and accepted:%s", id, h.station, gatesSummary(h.results))
		}
	}
	d.nudge()
}

func (d *Driver) restore(stranded map[string]uint64, held map[string]heldResults) {
	for id, epoch := range stranded {
		d.strand(id, epoch)
	}
	for id, h := range held {
		d.keepResults(id, h)
	}
}

func (d *Driver) holding(id string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	_, ok := d.held[id]
	return ok
}

func (h heldResults) send(id string) error {
	for _, b := range h.blobs {
		if _, err := h.ledger.PutBlob(b); err != nil {
			return err
		}
	}
	return h.ledger.RecordChecks(h.before, id, h.results)
}

type holdingLedger struct {
	Ledger
	d       *Driver
	station string
	mu      sync.Mutex
	blobs   [][]byte
}

func (h *holdingLedger) PutBlob(data []byte) (string, error) {
	sum, err := h.Ledger.PutBlob(data)
	if !h.d.noteHub(err) {
		return sum, err
	}
	h.mu.Lock()
	h.blobs = append(h.blobs, data)
	h.mu.Unlock()
	return factory.BlobDigest(data), nil
}

func (h *holdingLedger) RecordChecks(before *factory.State, id string, results []factory.CheckResult) error {
	err := h.Ledger.RecordChecks(before, id, results)
	if h.d.noteHub(err) {
		h.mu.Lock()
		blobs := h.blobs
		h.mu.Unlock()
		h.d.keepResults(id, heldResults{ledger: h.Ledger, before: before, station: h.station, results: results, blobs: blobs})
	}
	return err
}
