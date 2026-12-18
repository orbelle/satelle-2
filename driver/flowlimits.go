package driver

import (
	"slices"

	"github.com/orbelle/satelle/v2/factory"
)

type flowLimitStop int

const (
	flowLimitsRecorded flowLimitStop = iota
	flowLimitsOffline
	flowLimitsFenced
)

func (d *Driver) recordFlowLimits(s *factory.State) flowLimitStop {
	var ids []string
	for _, b := range s.FlowBreaches(d.Factory.Now()) {
		if !slices.Contains(ids, b.Item) {
			ids = append(ids, b.Item)
		}
	}
	for _, id := range ids {
		wrote, err := d.primaryLedger().RecordFlowLimits(id)
		switch {
		case d.noteHub(err):
			return flowLimitsOffline
		case d.fencedOut(err):
			return flowLimitsFenced
		case err != nil:
			d.logf("%s: flow limit: %v", id, err)
			continue
		}
		for _, b := range wrote {
			d.logf("andon: %s", b.Line())
		}
	}
	return flowLimitsRecorded
}
