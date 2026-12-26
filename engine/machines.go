package engine

import (
	"cmp"
	"maps"
	"time"

	"github.com/orbelle/satelle/v2/ledger"
)

const OpRemoved = "host.removed"

type Removal struct {
	Worker string
	Host   string
	At     time.Time
}

func (f *folder) removed(e ledger.Event) error {
	return with(e, func(v Removal) {
		all := maps.Clone(f.state.Removed)
		if all == nil {
			all = map[string]string{}
		}
		all[v.Worker] = v.Host
		f.state.Removed = all
	})
}

func (s State) Named(worker string) string { return cmp.Or(s.Removed[worker], worker) }
