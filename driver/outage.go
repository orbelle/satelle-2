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

var errHeld = errors.New("held until the hub answers")

type outage struct {
	since time.Time
	retry time.Duration
	next  time.Time
}

type heldResults struct {
	ledger  Ledger
	station string
	results []factory.CheckResult
	blobs   [][]byte
	record  func(Ledger) error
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
	if err := d.revocation(); err != nil {
		return false, err
	}
	d.mu.Lock()
	down := d.outage
	var next time.Time
	if down != nil {
		next = down.next
	}
	d.mu.Unlock()
	if down != nil && d.now().Before(next) {
		return false, nil
	}
	asked := d.now()
	err := d.Hub()
	took := d.now().Sub(asked)
	switch {
	case hub.Revoked(err):
		return false, d.revoke(err)
	case hub.Unreachable(err):
		d.hubProbeTimedOut(took)
		d.unreachable(err, down)
		return false, nil
	}
	d.hubProbed(took)
	if down != nil {
		d.reconnected(ctx, down)
	} else {
		_ = os.Remove(filepath.Join(d.runtime(), UnreachableFile))
	}
	return true, nil
}

func (d *Driver) noteHub(err error) bool {
	return d.noteHubFailure(err, d.hubFailed)
}

func (d *Driver) noteHubTook(err error, took time.Duration) bool {
	return d.noteHubFailure(err, func() { d.hubTimedOut(took) })
}

func (d *Driver) noteHubFailure(err error, failed func()) bool {
	if d.Hub == nil {
		return false
	}
	switch {
	case hub.Revoked(err):
		_ = d.revoke(err)
		return true
	case hub.Busy(err):
		// The hub answered: not a failure, but the sweep ends here and
		// waits the Retry-After it named.
		d.shed(err)
		return true
	case hub.Unreachable(err):
		failed()
		d.unreachable(err, nil)
		return true
	}
	return false
}

// shed records a busy hub: until its Retry-After passes the sweep starts no
// command but the driver lease's renewal, and Next waits it.
func (d *Driver) shed(err error) {
	wait, _ := hub.RetryAfter(err)
	wait = max(wait, time.Second)
	now := d.now()
	d.mu.Lock()
	first := !now.Before(d.busyUntil)
	if until := now.Add(wait); until.After(d.busyUntil) {
		d.busyUntil = until
	}
	d.mu.Unlock()
	if first {
		d.logf("hub busy: it shed a command; this sweep ends and no command but the driver lease's renewal starts for %s, as the hub asked (%v)", wait, err)
	}
}

// busy reports whether a busy hub's Retry-After is still running.
func (d *Driver) busy() bool {
	now := d.now()
	d.mu.Lock()
	defer d.mu.Unlock()
	return now.Before(d.busyUntil)
}

// busyAt is when a busy hub asked to be sent the next command, in local time.
func (d *Driver) busyAt() (time.Time, bool) {
	now := d.now()
	d.mu.Lock()
	defer d.mu.Unlock()
	if !now.Before(d.busyUntil) {
		return time.Time{}, false
	}
	return time.Now().Add(d.busyUntil.Sub(now)), true
}

func (d *Driver) revoke(err error) error {
	d.mu.Lock()
	first := d.revoked == nil
	if first {
		d.revoked = fmt.Errorf("%w: %w", ErrRevoked, err)
	}
	revoked := d.revoked
	d.mu.Unlock()
	if first {
		d.logf("hub: %v; serve stops, and a person restores the role or grant at the hub before it starts again (%v)", ErrRevoked, err)
		d.nudge()
	}
	return revoked
}

func (d *Driver) revocation() error {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.revoked
}

func (d *Driver) offline() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.outage != nil
}

func (d *Driver) unreachable(err error, asked *outage) {
	now := d.now()
	d.mu.Lock()
	o := d.outage
	first := o == nil
	switch {
	case first:
		o = &outage{since: now, retry: OutageRetryFirst, next: now.Add(OutageRetryFirst)}
		d.outage = o
	case asked != nil && o == asked:
		o.retry = nextOutageRetry(o.retry)
		o.next = now.Add(o.retry)
	}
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
		err := h.send()
		switch {
		case hub.Busy(err) && d.noteHub(err), hub.Unreachable(err) && d.noteHub(err):
			d.keepResults(id, h)
		case d.fencedOut(err):
			d.logf("%s: gate results at %s held through the outage were discarded at reconnection: refused as fenced (%v); the primary runs the gates again", id, h.station, err)
		case err != nil:
			d.noteHub(err)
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

func (h heldResults) send() error {
	for _, b := range h.blobs {
		if _, err := h.ledger.PutBlob(b); err != nil {
			return err
		}
	}
	return h.record(h.ledger)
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
	if !h.d.noteHub(err) || !hub.Unreachable(err) {
		return sum, err
	}
	h.mu.Lock()
	h.blobs = append(h.blobs, data)
	h.mu.Unlock()
	return factory.BlobDigest(data), nil
}

func (h *holdingLedger) RecordChecks(before *factory.State, id string, results []factory.CheckResult) error {
	return h.hold(id, results, func(l Ledger) error { return l.RecordChecks(before, id, results) })
}

func (h *holdingLedger) RecordReviews(before *factory.State, id string, results []factory.CheckResult) error {
	return h.hold(id, results, func(l Ledger) error { return l.RecordReviews(before, id, results) })
}

func (h *holdingLedger) RecordAssessment(before *factory.State, id string, a factory.Assessment, attempts []factory.ReviewAttempt) error {
	return h.hold(id, nil, func(l Ledger) error { return l.RecordAssessment(before, id, a, attempts) })
}

func (h *holdingLedger) hold(id string, results []factory.CheckResult, record func(Ledger) error) error {
	h.mu.Lock()
	blobs := h.blobs
	h.blobs = nil
	h.mu.Unlock()
	held := heldResults{ledger: h.Ledger, station: h.station, results: results, blobs: blobs, record: record}
	err := held.send()
	// A busy hub answered: the results are held and sent at the next sweep,
	// with no outage noted.
	if (hub.Busy(err) || hub.Unreachable(err)) && h.d.noteHub(err) {
		h.d.keepResults(id, held)
		return fmt.Errorf("%w: %w", errHeld, err)
	}
	return err
}
