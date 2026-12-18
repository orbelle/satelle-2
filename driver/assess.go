package driver

import (
	"cmp"
	"context"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/judge"
	"github.com/orbelle/satelle/v2/policy"
)

func (d *Driver) assess(ctx context.Context, pol *policy.Policy, it *factory.Item) {
	d.mu.Lock()
	if d.reviewing == nil {
		d.reviewing = map[string]bool{}
	}
	if d.reviewing[it.ID] || d.draining || ctx.Err() != nil {
		d.mu.Unlock()
		return
	}
	if w := it.CheckWait; w != nil && d.Factory.Now().Before(revisit(w, d.tried[it.ID], cmp.Or(d.RetryWait, time.Minute))) {
		d.mu.Unlock()
		return
	}
	d.reviewing[it.ID] = true
	d.mu.Unlock()
	d.logf("%s: assessing its risk at raise", it.ID)
	l := d.primaryLedger()
	d.wg.Add(1)
	go func() {
		defer d.wg.Done()
		res, err := judge.Runner{Launcher: reviewLauncher{d: d, pol: pol}, Sessions: &d.sessions}.Assess(ctx, l, d.Control, it.ID)
		d.mu.Lock()
		delete(d.reviewing, it.ID)
		if d.tried == nil {
			d.tried = map[string]time.Time{}
		}
		d.tried[it.ID] = time.Now()
		d.mu.Unlock()
		a := res.Assessment
		switch {
		case err != nil:
			d.logf("%s: risk assessment: %v", it.ID, err)
		case a.Level == "":
			d.logf("%s: risk assessment waits for roster of gate %s", it.ID, a.Gate)
		default:
			d.logf("%s: assessed %s at raise by %s", it.ID, a.Level, a.Judge)
		}
	}()
}
