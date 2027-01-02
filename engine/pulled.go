package engine

import (
	"encoding/json"
	"errors"
	"time"

	"github.com/orbelle/satelle/v2/ledger"
)

var errPulled = errors.New("what was asked of the server is only read, and records nothing")

type Probed struct {
	Account
	Probe
}

type Pulled struct {
	Head    ledger.Event
	Applied Applied
	Limits  []Limit
	Probes  []Probed
	Removed map[string]string
	Items   []Item
}

type pulled struct{}

func (pulled) Read(uint64) ([]ledger.Event, error) { return nil, nil }

func (pulled) Append([]ledger.Event) error { return errPulled }

func (p Pulled) Book(now func() time.Time) *Book { return p.Over(pulled{}, "", now) }

func (p Pulled) Over(store Store, host string, now func() time.Time) *Book {
	return &Book{store: store, now: now, host: host, f: p.folder(), given: true}
}

func (p Pulled) folder() *folder {
	f := newFolder()
	f.head, f.applied, f.state.Removed = p.Head, p.Applied, p.Removed
	for _, l := range p.Limits {
		f.state.Limits[l.Account] = l
	}
	for _, o := range p.Probes {
		f.state.Probes[o.Account] = o.Probe
	}
	for _, it := range p.Items {
		f.places++
		it.place = f.places
		f.state.Items[it.ID], f.state.Order = &it, append(f.state.Order, it.ID)
		if !it.Ended {
			f.state.Live = append(f.state.Live, it.ID)
		}
	}
	return f
}

func (b *Book) Takes(p Pulled) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.given {
		b.f = p.folder()
	}
}

func (it *Item) Refers() []string { return it.refers() }

func AnswerTo(e ledger.Event) (asked uint64) {
	var v reply
	if e.Operation != OpReplied || json.Unmarshal([]byte(e.Evidence), &v) != nil {
		return 0
	}
	return v.ID
}

func RunningOf(taken bool, values []RunningValue) Running {
	r := Running{Taken: taken, values: map[runningPlace]RunningValue{}}
	for _, v := range values {
		r.values[runningPlace{v.Key, v.Machine}] = v
	}
	return r
}
