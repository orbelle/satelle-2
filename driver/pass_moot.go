package driver

import (
	"context"
	"strings"

	"github.com/orbelle/satelle/v2/factory"
)

type MootLedger interface {
	CloseMootRequests(current []string) ([]string, error)
}

var _ = registerSweepPass(sweepPass{Name: "moot-requests", New: func(d *Driver) func(context.Context, sweepStep) {
	return func(_ context.Context, step sweepStep) {
		if step.Primary {
			d.closeMootRequests(step.State)
		}
	}
}})

func (d *Driver) currentSpells() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	if sp := d.alarm.spell; sp != nil {
		return []string{rfc3339(sp.since)}
	}
	return nil
}

func (d *Driver) closeMootRequests(s *factory.State) {
	if s == nil {
		return
	}
	current := d.currentSpells()
	if len(s.MootRequests(current)) == 0 {
		return
	}
	l, ok := d.primaryLedger().(MootLedger)
	if !ok {
		return
	}
	closed, err := l.CloseMootRequests(current)
	switch {
	case d.noteHub(err):
	case err != nil:
		d.logf("closing requests whose condition no longer holds: %v", err)
	case len(closed) > 0:
		d.logf("closed %s: the condition each was raised for no longer holds", strings.Join(closed, ", "))
	}
}
