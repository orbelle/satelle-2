package factory

import (
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/orbelle/satelle/v2/cloud/query"
	"github.com/orbelle/satelle/v2/engine"
)

type Pool struct {
	Command string
	Secret  string
	Idle    engine.Duration
	Time    *engine.Duration

	FollowPrime *bool `toml:"follow_prime"`
}

func (p Pool) Follows() bool { return p.FollowPrime == nil || *p.FollowPrime }

func (p Pool) Limit() time.Duration {
	if p.Time == nil {
		return Trying
	}
	return time.Duration(*p.Time)
}

type PoolList struct {
	Roles    map[string]Span
	Machines []PoolMachine
	Used     *string
}

type PoolMachine struct{ Name, Role, Replace string }

func (l PoolList) Names(machine string) bool {
	return slices.ContainsFunc(l.Machines, func(m PoolMachine) bool { return m.Name == machine })
}

type Span struct{ Fewest, Most *int }

func (l PoolList) Has(role string) bool { _, there := l.Roles[role]; return there }

type (
	PoolFailure = query.PoolFailure
	PoolDue     = query.PoolDue
	PoolTurn    = query.PoolTurn
	PoolStatus  = query.PoolStatus
)

type PoolAsk struct {
	ID     string `json:"id"`
	Act    string `json:"act"`
	Object string `json:"object,omitempty"`
	Host   int64  `json:"host"`
}

func (a PoolAsk) String() string { return strings.TrimSpace(a.Act + " " + a.Object) }

type PoolSaid struct {
	ID      string         `json:"id"`
	Verdict engine.Verdict `json:"verdict"`
	Text    string         `json:"text"`
}

type PoolOffer struct {
	Led   string      `json:"led,omitempty"`
	Asks  *PoolAsk    `json:"asks,omitempty"`
	Runs  string      `json:"runs,omitempty"`
	Said  *PoolSaid   `json:"said,omitempty"`
	Shows *PoolStatus `json:"shows,omitempty"`
}

type Machineless struct {
	Visit int
	Waits bool
	Roles []string
	May   map[string]Refusing
}

type Stopped struct {
	Until time.Time
	Left  bool
}

type hiring struct {
	Mu      sync.Mutex
	Waits   map[Piece]Machineless
	Idle    map[string]time.Time
	Seen    map[string]time.Time
	Unready map[string]time.Time
	Stopped map[string]Stopped
	Turn    string
	Sure    bool
	Late    *engine.Trouble
	Offers  *PoolOffer
	Runs    string
	Said    *PoolSaid

	Leads   bool
	Term    uint64
	Led     string
	Began   time.Time
	Coming  map[string]time.Time
	List    *PoolList
	Listed  time.Time
	Stale   bool
	Lists   *PoolAsk
	Asked   time.Time
	Handed  string
	Pause   map[string]time.Duration
	Next    time.Time
	Failure *PoolFailure
	Turned  time.Time
	Again   time.Time
	Refused *PoolFailure
	Read    bool
}

func (h *hiring) Begins(leads bool, term uint64) {
	h.Mu.Lock()
	defer h.Mu.Unlock()
	h.Waits, h.Idle, h.Seen, h.Unready, h.Stopped = map[Piece]Machineless{}, map[string]time.Time{}, map[string]time.Time{}, map[string]time.Time{}, map[string]Stopped{}
	h.Turn, h.Sure, h.Late, h.Again, h.Refused = "", false, nil, time.Time{}, nil
	h.Leads, h.Term, h.Led, h.Began, h.Coming, h.Pause = leads, term, NewUUID(), time.Now(), map[string]time.Time{}, map[string]time.Duration{}
	h.List, h.Lists, h.Stale, h.Handed, h.Next, h.Failure = nil, nil, false, "", time.Time{}, nil
}

func (h *hiring) Trouble() (late *engine.Trouble, sure bool) {
	h.Mu.Lock()
	defer h.Mu.Unlock()
	return h.Late, h.Sure
}

func (h *hiring) stops() (workers []string, turn string) {
	h.Mu.Lock()
	defer h.Mu.Unlock()
	for worker, s := range h.Stopped {
		if !s.Left {
			workers = append(workers, worker)
		}
	}
	return workers, h.Turn
}

func (h *hiring) offer() *PoolOffer {
	h.Mu.Lock()
	defer h.Mu.Unlock()
	return h.Offers
}

func (h *hiring) Gives(worker string) {
	h.Mu.Lock()
	defer h.Mu.Unlock()
	delete(h.Idle, worker)
}

func (h *hiring) Notes(p Piece, w Machineless) {
	h.Mu.Lock()
	defer h.Mu.Unlock()
	if h.Leads {
		h.Waits[p] = w
	}
}

func (h *hiring) Fails(a PoolAsk, why string, now time.Time) {
	kind := a.Act
	if kind == engine.PoolStop {
		kind = engine.PoolStart
	}
	h.Pause[kind] = Longer(h.Pause[kind])
	if kind == engine.PoolReplace {
		h.Again = now.Add(h.Pause[kind])
		h.Refused = &PoolFailure{Call: a.String(), Why: why, Next: h.Again}
		return
	}
	h.Next = now.Add(h.Pause[kind])
	h.Failure = &PoolFailure{Call: a.String(), Why: why, Next: h.Next}
}
