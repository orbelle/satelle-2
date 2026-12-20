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
	if !hub.AcceptedUnread(err) || d.Pull == nil {
		return err
	}
	d.logf("%s: epoch %d: the session is waiting for the hub (%v); retrying the read", id, epoch, err)
	retry := min(d.tick(), hubReadRetry)
	for attempt := 1; ; attempt++ {
		pull, cancel := context.WithTimeout(ctx, 30*time.Second)
		read := d.Pull(pull)
		cancel()
		if read == nil {
			d.logf("%s: epoch %d: the hub answered after %d retries; the session starts under its accepted launch", id, epoch, attempt)
			return nil
		}
		select {
		case <-ctx.Done():
			return err
		case <-k.gone:
			return err
		case <-time.After(retry):
		}
	}
}

func (d *Driver) gaveUpOnHub(ctx context.Context, k *keeper, id string, epoch uint64, err error, abandon func(cause, why string, extra map[string]any)) {
	d.setRun(id, epoch, factory.RunStopped, 0, notStartedUnread)
	if ctx.Err() != nil {
		return
	}
	if k.lost() {
		if d.fate(id, epoch) == fateExpired {
			abandon(factory.LapseExpired, "the lease expired while the session waited for the hub", nil)
		}
		return
	}
	abandon(factory.LapseEnded, "the session waited for the hub and did not start: "+err.Error(), nil)
}
