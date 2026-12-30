package engine

import (
	"time"

	"github.com/orbelle/satelle/v2/ledger"
)

const (
	OpPoolCalled   = "pool.called"
	OpPoolAnswered = "pool.answered"

	PoolList  = "list"
	PoolStart = "start"
	PoolStop  = "stop"
)

type PoolCall struct {
	ID      string
	Act     string
	Role    string `json:",omitempty"`
	Machine string `json:",omitempty"`
	Worker  string `json:",omitempty"`
	Host    string `json:",omitempty"`
	Reason  string `json:",omitempty"`
}

func (c PoolCall) Object() string {
	if c.Act == PoolStop {
		return c.Machine
	}
	return c.Role
}

type PoolAnswer struct {
	PoolCall
	Verdict Verdict
	Answer  string
}

type OpenPoolCall struct {
	PoolCall
	At time.Time
}

func (c *OpenPoolCall) Stops(worker string) bool {
	return c != nil && c.Act == PoolStop && c.Worker != "" && c.Worker == worker
}

func (b *Book) CallsPool(c PoolCall, by Actor) error {
	return b.record(by, "", func() (entry, error) {
		if open := b.f.state.Pool; open != nil {
			return entry{}, refuse("the pool is not asked to %s %s: it is still asked to %s %s", c.Act, c.Object(), open.Act, open.Object())
		}
		if c.Act == PoolStop && c.Worker != "" {
			for _, id := range b.f.state.Live {
				for _, open := range b.f.state.Items[id].Open {
					if open.Works() && !open.Asked && open.Worker == c.Worker {
						return entry{}, refuse("%s is not stopped: it works on %s", c.Machine, id)
					}
				}
			}
		}
		return entry{op: OpPoolCalled, payload: c}, nil
	})
}

func (b *Book) PoolAnswered(id string, verdict Verdict, answer string, by Actor) error {
	return b.record(by, "", func() (entry, error) {
		open := b.f.state.Pool
		if open == nil || open.ID != id {
			return entry{}, refuse("the pool is not asked anything under %s", id)
		}
		return entry{op: OpPoolAnswered, payload: PoolAnswer{open.PoolCall, verdict, answer}}, nil
	})
}

func (f *folder) pools(e ledger.Event) error {
	switch e.Operation {
	case OpPoolCalled:
		at, err := time.Parse(time.RFC3339Nano, e.At)
		if err != nil {
			return err
		}
		return with(e, func(c PoolCall) { f.state.Pool = &OpenPoolCall{c, at} })
	case OpPoolAnswered:
		f.state.Pool = nil
	}
	return nil
}
