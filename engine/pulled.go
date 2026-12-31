package engine

import (
	"errors"
	"time"

	"github.com/orbelle/satelle/v2/ledger"
)

var errPulled = errors.New("what was asked of the server is only read, and records nothing")

type Pulled struct {
	Head    ledger.Event
	Applied Applied
	Limits  []Limit
	Removed map[string]string
	Items   []Item
}

type pulled struct{}

func (pulled) Read(uint64) ([]ledger.Event, error) { return nil, nil }

func (pulled) Append([]ledger.Event) error { return errPulled }

func (p Pulled) Book(now func() time.Time) *Book {
	f := newFolder()
	f.head, f.applied, f.state.Removed = p.Head, p.Applied, p.Removed
	for _, l := range p.Limits {
		f.state.Limits[l.Account] = l
	}
	for _, it := range p.Items {
		f.places++
		it.place = f.places
		f.state.Items[it.ID], f.state.Order = &it, append(f.state.Order, it.ID)
	}
	return &Book{store: pulled{}, now: now, f: f}
}

func (it *Item) Refers() []string { return it.refers() }

func RunningOf(taken bool, values []RunningValue) Running {
	r := Running{Taken: taken, values: map[runningPlace]RunningValue{}}
	for _, v := range values {
		r.values[runningPlace{v.Key, v.Machine}] = v
	}
	return r
}
