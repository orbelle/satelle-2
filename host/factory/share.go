package factory

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/query"
	"github.com/orbelle/satelle/v2/engine"
)

const (
	Attempted = iota
	Checked
)

const (
	lively   = 30 * time.Second
	Stubborn = 2 * time.Minute
	Silence  = 20 * time.Second
)

type Unheard = query.Unheard

const Nobody = query.Nobody

type Refusing int

type Parcel struct {
	Report engine.Report
	Barred bool             `json:",omitempty"`
	Now    *engine.Revision `json:",omitempty"`
	Lost   string           `json:",omitempty"`
	Unfit  bool             `json:",omitempty"`
	Left   bool             `json:",omitempty"`
	Ended  bool             `json:"-"`
}

func Lost(format string, args ...any) Parcel { return Parcel{Lost: Veil(fmt.Sprintf(format, args...))} }

type Errand struct {
	Lease  cloud.Lease
	Answer chan Parcel
}

type Task struct {
	Lease  cloud.Lease
	Cancel context.CancelFunc
	Result string
	Kept   bool
}

type Share struct {
	Mu       sync.Mutex
	Errands  []*Errand
	Leases   []cloud.Lease
	Ends     []int64
	Tasks    map[int64]*Task
	Hands    []*Hand
	running  []*engine.Action
	Expected []cloud.Lease
	Lent     Loans
	Handed   bool
	All      sync.WaitGroup
	lively   time.Time
	Hurry    atomic.Bool
	unheard  []Unheard

	unbrought map[uint64]Unbrought
}

func same(a, b cloud.Lease) bool { return a.Event == b.Event && a.Turn == b.Turn }

func (s *Share) Busy() bool {
	s.Mu.Lock()
	defer s.Mu.Unlock()
	if len(s.Errands)+len(s.Tasks) != 0 {
		s.lively = time.Now()
	}
	return time.Since(s.lively) < lively
}

func (s *Share) Holds() bool {
	s.Mu.Lock()
	defer s.Mu.Unlock()
	for _, t := range s.Tasks {
		if !t.Kept {
			return true
		}
	}
	return false
}

func (s *Share) Carries(event uint64) bool {
	s.Mu.Lock()
	defer s.Mu.Unlock()
	for _, t := range s.Tasks {
		if t.Lease.Event == event && t.Lease.Turn == Attempted {
			return true
		}
	}
	return false
}

func (s *Share) Beat(b *cloud.Beat) {
	s.Mu.Lock()
	defer s.Mu.Unlock()
	for id, t := range s.Tasks {
		b.Holds = append(b.Holds, cloud.Lease{ID: id, Result: t.Result})
	}
	if b.Term == 0 {
		return
	}
	for _, e := range s.Errands {
		b.Gives = append(b.Gives, e.Lease)
	}
	b.Ends = slices.Clone(s.Ends)
}

func (s *Share) Told(b cloud.Beat, leases, comes []cloud.Lease, who func(int64) string, barred func(cloud.Lease) string) {
	s.Mu.Lock()
	defer s.Mu.Unlock()
	if s.Handed {
		return
	}
	s.Leases = leases
	s.Ends = slices.DeleteFunc(s.Ends, func(id int64) bool { return slices.Contains(b.Ends, id) })
	s.Errands = slices.DeleteFunc(s.Errands, func(e *Errand) bool {
		i := slices.IndexFunc(leases, func(l cloud.Lease) bool { return same(l, e.Lease) })
		if why := barred(e.Lease); why != "" {
			if i >= 0 {
				s.Ends = append(s.Ends, leases[i].ID)
			}
			e.Answer <- Lost("%s", why)
			return true
		}
		if i < 0 {
			if slices.ContainsFunc(b.Gives, func(l cloud.Lease) bool { return same(l, e.Lease) }) {
				e.Answer <- Lost("%s is no longer a machine of this factory", who(e.Lease.Host))
				return true
			}
			return false
		}
		l := leases[i]
		var p Parcel
		switch {
		case l.Result != "":
			if err := json.Unmarshal([]byte(l.Result), &p); err != nil {
				p = Lost("the result of %s cannot be read", who(l.Host))
			}
		case l.Milliseconds <= 0 && slices.ContainsFunc(comes, func(c cloud.Lease) bool { return same(c, l) }):
			return false
		case l.Milliseconds <= 0:
			p = Lost("the lease of %s ended without a result", who(l.Host))
			p.Ended = true
		default:
			return false
		}
		if l.Turn == Checked {
			s.Ends = append(s.Ends, l.ID)
		}
		e.Answer <- p
		return true
	})
	for _, l := range leases {
		if l.Turn == Checked && !slices.Contains(s.Ends, l.ID) && !slices.ContainsFunc(s.Errands, func(e *Errand) bool { return same(l, e.Lease) }) &&
			!slices.ContainsFunc(s.Expected, func(e cloud.Lease) bool { return same(l, e) }) {
			s.Ends = append(s.Ends, l.ID)
		}
	}
}

func (s *Share) Keeps(all []Unheard) {
	s.Mu.Lock()
	defer s.Mu.Unlock()
	s.unheard = all
}

func (s *Share) kept() []Unheard {
	s.Mu.Lock()
	defer s.Mu.Unlock()
	return s.unheard
}

func (s *Share) takenOver() (items []string) {
	s.Mu.Lock()
	defer s.Mu.Unlock()
	for _, h := range s.Hands {
		if h.Taken && h.Lease.ID == 0 && h.Action.Works() {
			items = append(items, h.Action.Item)
		}
	}
	return items
}

func (s *Share) Await(ctx context.Context, l cloud.Lease) Parcel {
	e := &Errand{l, make(chan Parcel, 1)}
	s.Mu.Lock()
	s.Errands = append(s.Errands, e)
	s.Expected = slices.DeleteFunc(s.Expected, func(o cloud.Lease) bool { return same(o, l) })
	s.Mu.Unlock()
	s.Hurry.Store(true)
	select {
	case p := <-e.Answer:
		return p
	case <-ctx.Done():
		s.Mu.Lock()
		defer s.Mu.Unlock()
		s.Errands = slices.DeleteFunc(s.Errands, func(o *Errand) bool { return o == e })
		return Lost("it is no longer waited for")
	}
}

func (s *Share) Stop() {
	s.Mu.Lock()
	for id, t := range s.Tasks {
		if t.Cancel(); t.Result == "" {
			delete(s.Tasks, id)
		}
	}
	s.Mu.Unlock()
	s.All.Wait()
}

func CarriedBy(a engine.Action, l cloud.Lease) bool {
	return a.Event() == l.Event && (a.Kind == engine.KindCheck) == (l.Turn == Checked)
}

func (p Parcel) Reported() engine.Report {
	r := p.Report
	r.Barred = p.Barred
	return r
}

func Wait(ctx context.Context, d time.Duration) {
	select {
	case <-ctx.Done():
	case <-time.After(d):
	}
}

func (f *Factory) Me() string {
	if id := f.Role.This(); id != 0 {
		return cloud.Host{ID: id}.Worker()
	}
	return Worker
}

func (f *Factory) Away(who string) (id int64, away bool) {
	if who == Worker || who == f.Me() {
		return 0, false
	}
	h, away := cloud.Recorded(who)
	if !away || h.ID == f.Role.This() {
		return 0, false
	}
	return h.ID, true
}

type Offer struct {
	Items  int               `json:"items"`
	Cannot string            `json:"cannot,omitempty"`
	Full   string            `json:"full,omitempty"`
	Room   *cloud.Room       `json:"room,omitempty"`
	Ends   bool              `json:"ends,omitempty"`
	Has    []string          `json:"has,omitempty"`
	Lacks  map[string]string `json:"lacks,omitempty"`
	Waits  map[string]string `json:"waits,omitempty"`
	Load   *cloud.Load       `json:"load,omitempty"`

	Places   []string            `json:"places,omitempty"`
	PlacesAt map[string][]string `json:"places_at,omitzero"`

	Drains  []string `json:"drains,omitempty"`
	Nowhere []string `json:"nowhere,omitempty"`

	Stops bool      `json:"stops,omitempty"`
	Kept  []Unheard `json:"kept,omitempty"`

	Unbrought []Unbrought `json:"unbrought,omitempty"`

	Unsent string `json:"unsent,omitempty"`

	Runs   *cloud.Program `json:"runs,omitempty"`
	Making bool           `json:"making,omitempty"`
	Turn   *cloud.Turn    `json:"turn,omitempty"`

	Aside   *OfAside     `json:"aside,omitempty"`
	Cut     []Cut        `json:"cut,omitempty"`
	Refused []RefusedAct `json:"refused,omitempty"`
	Notes   []GivenNote  `json:"notes,omitempty"`

	Exceptions []KeptException `json:"exceptions,omitempty"`

	Short string `json:"short,omitempty"`
	Type  string `json:"type,omitempty"`

	Tags []string `json:"tags,omitempty"`

	CanRun []string `json:"can_run,omitempty"`

	MaxStories int `json:"max_stories,omitempty"`

	Heavy []string          `json:"heavy,omitempty"`
	Turns map[string]string `json:"turns,omitempty"`

	Missing []string `json:"missing,omitempty"`
	Files   []string `json:"files,omitempty"`

	Does []Doing `json:"does,omitempty"`

	Scripts []ScriptAt `json:"scripts,omitempty"`

	Session *time.Time `json:"session,omitempty"`

	Check *cloud.Check `json:"check,omitempty"`
	Asks  []Ask        `json:"asks,omitempty"`

	Heard  []Lately `json:"heard,omitempty"`
	Absent []string `json:"absent,omitempty"`

	Pool *PoolOffer `json:"pool,omitempty"`

	Still *StillSaid `json:"still,omitempty"`

	Others *Besides `json:"others,omitempty"`
}

type Obstacle struct {
	Why   string
	Full  bool
	At    []string
	Since time.Time
}

func Offered(h cloud.Host) (o Offer, ok bool) {
	err := json.Unmarshal(h.Offer, &o)
	return o, err == nil && o.Items != 0
}

type Piece struct {
	Item, Gate string
	Part       int
}

type PieceNow struct {
	Visit, Attempt int
	Kind           engine.Kind
	Revision       string
}

type Tried struct {
	Of      PieceNow
	Nowhere bool
	Why     string
	Missing []string
	Turn    string
}

func (s *Share) Heavy() (gates []string) {
	s.Mu.Lock()
	defer s.Mu.Unlock()
	for _, h := range s.Hands {
		if h.Action.Heavy {
			gates = append(gates, query.GateAt(h.Action))
		}
	}
	return gates
}

func (f *Factory) turnsOffered() map[string]string {
	turns := map[string]string{}
	f.Tried.Range(func(of, t any) bool {
		if p := of.(Piece); t.(Tried).Turn != "" {
			turns[query.GateAt(engine.Action{Item: p.Item, Gate: p.Gate})] = Veil(t.(Tried).Turn)
		}
		return true
	})
	return turns
}

func (f *Factory) tagsOn(r engine.Running, h cloud.Host) []string {
	return r.Tags(f.MachineOf(h), f.SaidBy(h).tags)
}

func RepositoryParts(repository string) []string {
	if repository == "" {
		return nil
	}
	return []string{RemoteOf(repository), RepositoryOf(repository)}
}
