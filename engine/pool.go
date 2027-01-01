package engine

import (
	"maps"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/ledger"
)

const (
	OpPoolCalled   = "pool.called"
	OpPoolAnswered = "pool.answered"
	OpPoolJoined   = "pool.joined"
	OpPoolReplaced = "pool.replaced"

	PoolList    = "list"
	PoolStart   = "start"
	PoolStop    = "stop"
	PoolReplace = "replace"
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
	if c.takes() {
		return c.Machine
	}
	return c.Role
}

func (c PoolCall) takes() bool { return c.Act == PoolStop || c.Act == PoolReplace }

func (c PoolCall) undergoes() string {
	if c.Act == PoolReplace {
		return "replaced"
	}
	return "stopped"
}

type PoolAnswer struct {
	PoolCall
	Verdict  Verdict
	Answer   string
	Uncalled bool `json:",omitempty"`
}

type OpenPoolCall struct {
	PoolCall
	At time.Time
}

func (c *OpenPoolCall) Stops(worker string) bool {
	return c != nil && c.takes() && c.Worker != "" && c.Worker == worker
}

type PoolJoin struct {
	Machine string
	Worker  string
	Role    string
	Release string `json:",omitempty"`
}

type PoolReplacement struct {
	Machine string
	Worker  string
	Role    string
	Reason  string
	New     string
}

type JoinedPool struct {
	PoolJoin
	At time.Time
}

type Renewal struct {
	PoolCall
	At     time.Time
	New    string
	Failed bool
}

type Roll struct {
	Joined  map[string]JoinedPool
	Renewal *Renewal
}

func (b *Book) CallsPool(c PoolCall, by Actor) error {
	return b.record(by, "", func() (entry, error) {
		if open := b.f.state.Pool; open != nil {
			return entry{}, refuse("the pool is not asked to %s %s: it is still asked to %s %s", c.Act, c.Object(), open.Act, open.Object())
		}
		if c.takes() && c.Worker != "" {
			for _, id := range b.f.state.Live {
				for _, open := range b.f.state.Items[id].Open {
					if open.Works() && !open.Asked && open.Worker == c.Worker {
						return entry{}, refuse("%s is not %s: it works on %s", c.Machine, c.undergoes(), id)
					}
				}
			}
		}
		return entry{op: OpPoolCalled, payload: c}, nil
	})
}

func (b *Book) PoolAnswered(id string, verdict Verdict, answer string, by Actor) error {
	return b.poolAnswered(id, PoolAnswer{Verdict: verdict, Answer: answer}, by)
}

func (b *Book) PoolNotCalled(id, why string, by Actor) error {
	return b.poolAnswered(id, PoolAnswer{Verdict: Cannot, Answer: "not called: " + why, Uncalled: true}, by)
}

func (b *Book) poolAnswered(id string, a PoolAnswer, by Actor) error {
	return b.record(by, "", func() (entry, error) {
		open := b.f.state.Pool
		if open == nil || open.ID != id {
			return entry{}, refuse("the pool is not asked anything under %s", id)
		}
		a.PoolCall = open.PoolCall
		return entry{op: OpPoolAnswered, payload: a}, nil
	})
}

func (b *Book) PoolJoined(j PoolJoin, by Actor) error {
	return b.record(by, "", func() (entry, error) { return entry{op: OpPoolJoined, payload: j}, nil })
}

func (b *Book) PoolReplaced(id, name string, by Actor) error {
	return b.record(by, "", func() (entry, error) {
		r := b.f.state.Roll.Renewal
		if r == nil || r.ID != id {
			return entry{}, refuse("no machine is awaited under %s", id)
		}
		return entry{op: OpPoolReplaced, payload: PoolReplacement{r.Machine, r.Worker, r.Role, r.Reason, name}}, nil
	})
}

func (r *Roll) drops(gone func(JoinedPool) bool) {
	r.Joined = maps.Clone(r.Joined)
	maps.DeleteFunc(r.Joined, func(_ string, j JoinedPool) bool { return gone(j) })
}

func (r *Roll) answered(a PoolAnswer, at time.Time) {
	if !a.takes() || a.Uncalled {
		return
	}
	passed := a.Verdict == Passed
	if passed {
		r.drops(func(j JoinedPool) bool { return j.Worker == a.Worker })
	}
	if a.Act == PoolReplace {
		r.Renewal = &Renewal{PoolCall: a.PoolCall, At: at, Failed: !passed}
		if passed {
			text := strings.TrimSpace(a.Answer)
			r.Renewal.New = strings.TrimSpace(text[strings.LastIndex(text, "\n")+1:])
		}
	} else if passed && r.Renewal != nil && r.Renewal.Failed && r.Renewal.Machine == a.Machine {
		r.Renewal = nil
	}
}

func (f *folder) pools(e ledger.Event) error {
	at, err := time.Parse(time.RFC3339Nano, e.At)
	if err != nil {
		return err
	}
	roll := &f.state.Roll
	switch e.Operation {
	case OpPoolCalled:
		return with(e, func(c PoolCall) { f.state.Pool = &OpenPoolCall{c, at} })
	case OpPoolAnswered:
		f.state.Pool = nil
		return with(e, func(a PoolAnswer) { roll.answered(a, at) })
	case OpPoolJoined:
		return with(e, func(j PoolJoin) {
			roll.drops(func(o JoinedPool) bool { return o.Machine == j.Machine })
			if roll.Joined == nil {
				roll.Joined = map[string]JoinedPool{}
			}
			roll.Joined[j.Worker] = JoinedPool{j, at}
		})
	case OpPoolReplaced:
		roll.Renewal = nil
	}
	return nil
}
