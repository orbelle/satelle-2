package engine

import (
	"cmp"
	"maps"
	"time"

	"github.com/orbelle/satelle/v2/ledger"
)

const (
	OpRemoved = "host.removed"
	OpLed     = "host.led"
)

type Removal struct {
	Worker string
	Host   string
	At     time.Time
}

type Led struct {
	From, To string
	Reason   string `json:",omitempty"`
}

func (b *Book) Led(v Led, by Actor) error {
	return b.judged(by, func() (string, error) { return b.f.applied.orOrchestrator(by, RightManage) }, one(func() (entry, error) {
		return entry{op: OpLed, payload: v}, nil
	}))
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
