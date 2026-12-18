package driver

import (
	"context"

	"github.com/orbelle/satelle/v2/factory"
)

func (d *Driver) settleStale(ctx context.Context, s *factory.State, now int64) {
	for _, it := range items(s) {
		if ctx.Err() != nil {
			return
		}
		r := it.Run
		if !orphaned(it, now) || d.foreign(r.Driver) || d.supervising(it.ID) || d.starter(r.Driver) == live {
			continue
		}
		if d.probeOrphan(ctx, it) != absent {
			continue
		}
		why := "absent: its lease lapsed and no process of it remains on this host"
		if it.Finished() != "" {
			why = "absent: its story is " + it.Finished() + " and no process of it remains on this host"
		}
		if d.setRun(it.ID, r.Epoch, factory.RunStopped, 0, why) {
			d.logf("%s: session %s (epoch %d) recorded ended (%s); it holds no performer slot", it.ID, r.Session, r.Epoch, why)
		}
	}
}

func orphaned(it *factory.Item, now int64) bool {
	r, l := it.Run, it.Lease
	if !r.Unresolved() || r.Interactive {
		return false
	}
	return it.Finished() != "" || l == nil || l.Until <= now || l.Epoch != r.Epoch
}

func (d *Driver) probeOrphan(ctx context.Context, it *factory.Item) state {
	r := it.Run
	st := d.probeRun(ctx, r)
	if st != unknown || it.Finished() == "" || r.Group != 0 || r.Pid != 0 || r.State == factory.RunStarting ||
		len(r.Alive) == 0 || isDir(r.Dir) {
		return st
	}
	return probe(ctx, r.Alive, d.Control)
}
