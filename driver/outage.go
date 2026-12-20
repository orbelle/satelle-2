package driver

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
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

type offlineHold struct {
	epoch uint64
	past  bool
}

func UnreachableSince(runtime string) (time.Time, bool) {
	b, err := os.ReadFile(filepath.Join(runtime, UnreachableFile))
	if err != nil {
		return time.Time{}, false
	}
	first, _, _ := strings.Cut(string(b), "\n")
	t, err := time.Parse(time.RFC3339, strings.TrimSpace(first))
	return t, err == nil
}

func HeldThroughOutage(runtime string) []string {
	b, err := os.ReadFile(filepath.Join(runtime, UnreachableFile))
	if err != nil {
		return nil
	}
	_, rest, _ := strings.Cut(string(b), "\n")
	return strings.Fields(rest)
}

func (d *Driver) writeUnreachable() {
	d.mu.Lock()
	if d.outage == nil {
		d.mu.Unlock()
		return
	}
	lines := []string{d.outage.since.UTC().Format(time.RFC3339)}
	for _, id := range slices.Sorted(maps.Keys(d.holding)) {
		lines = append(lines, id)
	}
	d.mu.Unlock()
	_ = os.WriteFile(filepath.Join(d.runtime(), UnreachableFile), []byte(strings.Join(lines, "\n")+"\n"), 0o600)
}

func (d *Driver) holdOffline(id string, epoch uint64, until int64) {
	past := until > 0 && d.Factory.Now().UnixMilli() >= until
	d.mu.Lock()
	if d.holding == nil {
		d.holding = map[string]offlineHold{}
	}
	was, known := d.holding[id]
	d.holding[id] = offlineHold{epoch: epoch, past: was.past || past}
	since := "now"
	if d.outage != nil {
		since = d.outage.since.UTC().Format(time.RFC3339)
	}
	d.mu.Unlock()
	d.writeUnreachable()
	if !known {
		d.logf("%s: held, hub unreachable since %s: the renewal of epoch %d was not answered; the session keeps running, its acts are kept on this host until the hub answers, and the renewal is sent again each tick",
			id, since, epoch)
	}
	if past && !was.past {
		d.logf("%s: held, hub unreachable since %s: lease epoch %d passed its cached expiry %s; the session is not stopped, and this host holds %s until the hub answers or refuses the epoch",
			id, since, epoch, time.UnixMilli(until).UTC().Format(time.RFC3339), id)
	}
}

func (d *Driver) heldAgain(id string, epoch uint64) {
	d.mu.Lock()
	_, known := d.holding[id]
	delete(d.holding, id)
	d.mu.Unlock()
	if known {
		d.writeUnreachable()
		d.logf("%s: the hub accepted the renewal of epoch %d: this host held it through the outage under the same epoch", id, epoch)
	}
}

func (d *Driver) unholdOffline(id string) {
	d.mu.Lock()
	_, known := d.holding[id]
	delete(d.holding, id)
	d.mu.Unlock()
	if known {
		d.writeUnreachable()
	}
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
	case hub.Unreachable(err):
		failed()
		d.unreachable(err, nil)
		return true
	}
	return false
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
	d.writeUnreachable()
	d.logf("hub unreachable since %s: this host claims nothing and starts no new item, gate run or other new work, and nothing is queued; a free slot waits for the hub; the items it holds continue and their sessions keep running past their cached lease expiry; asking again after %s, doubling to %s (%v)",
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
	held := d.held
	d.held = nil
	d.mu.Unlock()
	if len(held) == 0 {
		return
	}
	for id, h := range held {
		if d.offline() {
			d.keepResults(id, h)
			continue
		}
		err := h.send()
		switch {
		case hub.Unreachable(err) && d.noteHub(err):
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
	if hub.Unreachable(err) && h.d.noteHub(err) {
		h.d.keepResults(id, held)
		return fmt.Errorf("%w: %w", errHeld, err)
	}
	return err
}
