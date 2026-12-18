package driver

import (
	"slices"

	"github.com/orbelle/satelle/v2/factory"
)

func (d *Driver) recordFlowLimits(s *factory.State) {
	var ids []string
	for _, b := range s.FlowBreaches(d.Factory.Now()) {
		if !slices.Contains(ids, b.Item) {
			ids = append(ids, b.Item)
		}
	}
	for _, id := range ids {
		wrote, err := d.primaryLedger().RecordFlowLimits(id)
		if err != nil {
			d.logf("%s: flow limit: %v", id, err)
			continue
		}
		for _, b := range wrote {
			d.logf("andon: %s", b.Line())
		}
	}
}
