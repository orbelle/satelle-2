package driver

import (
	"context"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/hub"
)

const notStartedUnread = "did not start: the hub accepted its launch and could not be read back"

const hubReadRetry = 5 * time.Second

func (d *Driver) recordLaunch(ctx context.Context, k *keeper, id string, epoch uint64, record func() error) error {
	err := record()
	if !hub.AcceptedUnread(err) || !hub.Unreachable(err) || d.Pull == nil {
		return err
	}
	d.logf("%s: epoch %d: the session is waiting for the hub (%v); retrying the read", id, epoch, err)
	retry := min(d.tick(), hubReadRetry)
	for attempt := 1; ; attempt++ {
		if k.lost() || k.lapsed() || ctx.Err() != nil {
			return err
		}
		pull, cancel := context.WithTimeout(ctx, 30*time.Second)
		read := d.Pull(pull)
		cancel()
		switch {
		case read == nil && d.startable(k, id, epoch):
			d.logf("%s: epoch %d: the hub answered after %d retries; the session starts under its accepted launch", id, epoch, attempt)
			return nil
		case read == nil:
			d.logf("%s: epoch %d: the hub answered and the accepted launch no longer holds its lease; the session does not start", id, epoch)
			return err
		case !hub.Unreachable(read):
			d.logf("%s: epoch %d: the hub's read failed (%v); the session does not start", id, epoch, read)
			return err
		}
		select {
		case <-ctx.Done():
		case <-k.gone:
		case <-k.expired:
		case <-time.After(retry):
		}
	}
}

func (k *keeper) lapsed() bool {
	if k.expired == nil {
		return false
	}
	select {
	case <-k.expired:
		return true
	default:
		return false
	}
}

func (d *Driver) startable(k *keeper, id string, epoch uint64) bool {
	if k.lost() || k.lapsed() {
		return false
	}
	s, err := d.Factory.Snapshot()
	if err != nil || s.Items[id] == nil {
		return false
	}
	it := s.Items[id]
	l, r := it.Lease, it.Run
	return l != nil && l.Epoch == epoch && l.Until > d.Factory.Now().UnixMilli() &&
		r != nil && r.Epoch == epoch && r.State == factory.RunStarting
}

func (d *Driver) gaveUpOnHub(ctx context.Context, k *keeper, id string, epoch uint64, err error, abandon func(cause, why string, extra map[string]any)) {
	if !d.setRun(id, epoch, factory.RunStopped, 0, notStartedUnread) {
		d.logf("%s: epoch %d: the session that waited for the hub is left starting; it is recorded as not started once its lease lapses", id, epoch)
	}
	switch {
	case ctx.Err() != nil:
	case k.lapsed():
		k.stop()
		d.noteExpired(id)
		d.logf("%s: lease epoch %d reached its cached expiry while the session waited for the hub; it did not start", id, epoch)
	case k.lost() || d.Factory.Now().UnixMilli() >= d.cachedUntil(id, epoch):
		if d.fate(id, epoch) == fateExpired {
			abandon(factory.LapseExpired, "the lease expired while the session waited for the hub", nil)
		}
	default:
		abandon(factory.LapseEnded, "the session waited for the hub and did not start: "+err.Error(), nil)
	}
}
