package driver

import (
	"context"
	"sync"

	"github.com/orbelle/satelle/v2/factory"
)

type StaleBacklogLedger interface {
	RaiseStaleBacklog(actor string) (string, bool, error)
}

var _ = registerSweepPass(sweepPass{Name: "stale-backlog", New: func(d *Driver) func(context.Context, sweepStep) {
	var mu sync.Mutex
	failed := ""
	return func(_ context.Context, step sweepStep) {
		if !step.Primary {
			return
		}
		mu.Lock()
		defer mu.Unlock()
		failed = d.raiseStaleBacklog(step.State, failed)
	}
}})

func (d *Driver) raiseStaleBacklog(s *factory.State, failed string) string {
	if s == nil || d.Factory == nil {
		return failed
	}
	if after, _ := s.StaleAfterLimit(); after <= 0 || s.OpenStaleRequest() != "" || len(s.StaleUnstarted(d.Factory.Now())) == 0 {
		return ""
	}
	l, ok := d.primaryLedger().(StaleBacklogLedger)
	if !ok {
		return failed
	}
	id, wrote, err := l.RaiseStaleBacklog(driverActor)
	switch {
	case factory.DriverFenced(err), d.noteHub(err):
		return failed
	case err != nil:
		if err.Error() != failed {
			d.logf("stale backlog: the request to the owner is not raised yet: %v; asking again at the next sweep", err)
		}
		return err.Error()
	case wrote:
		d.logf("stale backlog: raised %s to the owner", id)
	}
	return ""
}
