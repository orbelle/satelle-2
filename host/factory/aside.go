package factory

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/offers"
	"github.com/orbelle/satelle/v2/cloud/query"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/ledger"
)

const (
	OpNotTaken = query.OpNotTaken
	OfferSize  = 256 << 10
)

type Outcome = query.Outcome

type OfAside = offers.Aside

type aside struct {
	Events  int
	Last    cloud.Head
	Results []Outcome
	Unsent  []engine.Carried
	Since   time.Time
	Ready   bool
}

type asides struct {
	Mu sync.Mutex
	of map[string]*aside
}

func (a *asides) Get(file string, read func(string) (*aside, error)) (*aside, error) {
	a.Mu.Lock()
	defer a.Mu.Unlock()
	if found := a.of[file]; found != nil {
		return found, nil
	}
	found, err := read(file)
	if err != nil {
		return nil, err
	}
	if a.of == nil {
		a.of = map[string]*aside{}
	}
	a.of[file] = found
	return found, nil
}

func (a *asides) Ready(file string) (aside, bool) {
	a.Mu.Lock()
	defer a.Mu.Unlock()
	if found := a.of[file]; found != nil && found.Ready {
		return *found, true
	}
	return aside{}, false
}

func (f *Factory) AsideFiles() ([]string, error) { return filepath.Glob(f.Runtime(AsideFile + "*")) }

func (f *Factory) Unrecorded() (list []*aside, err error) {
	files, err := f.AsideFiles()
	if err != nil {
		return nil, err
	}
	for _, file := range files {
		if known, err := f.Recorded(file); err != nil {
			return nil, err
		} else if known {
			continue
		}
		a, err := f.Asides.Get(file, f.ReadAside)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", file, err)
		}
		list = append(list, a)
	}
	return list, nil
}

func (f *Factory) ReadAside(file string) (*aside, error) {
	data, err := os.ReadFile(file)
	if err != nil {
		return nil, err
	}
	var events []ledger.Event
	for lines := json.NewDecoder(bytes.NewReader(data)); lines.More(); {
		var e ledger.Event
		if err := lines.Decode(&e); err != nil {
			return nil, err
		}
		events = append(events, e)
	}
	if len(events) == 0 {
		return nil, errors.New("it holds no event")
	}
	common, err := f.Store.Read(0)
	if err != nil {
		return nil, err
	}
	common = common[:min(len(common), int(events[0].Sequence)-1)]
	a := &aside{Events: len(events), Since: time.Now()}
	a.Last.Sequence, a.Last.Hash = ledger.Head(events)
	a.Results, a.Unsent, err = Outcomes(common, events, f.Me())
	return a, err
}

type under struct {
	start engine.Action
	asks  bool
	turn  uint64
}

func Outcomes(common, lost []ledger.Event, me string) (found []Outcome, unsent []engine.Carried, err error) {
	open := map[string]*under{}
	size := 0
	_, _, err = engine.Replay(slices.Concat(common, lost), func(e ledger.Event, state engine.State) error {
		if e.Operation == engine.OpLeft && e.Sequence >= lost[0].Sequence {
			return marksLeft(found, e)
		}
		op, ours := strings.CutPrefix(e.Operation, "engine.")
		if !ours || e.Operation == engine.OpApplied && e.Sequence < lost[0].Sequence {
			return nil
		}
		aside := e.Sequence >= lost[0].Sequence
		o := Outcome{Item: e.Subject, Step: e.Station, Event: e.Hash, Act: fmt.Sprintf("what %s did (%s)", e.Actor, op)}
		acts := e.ActorKind != ledger.KindSatelle
		does := e.Operation
		if engine.EndsWork(e) {
			does = engine.OpFinished
		}
		switch does {
		case engine.OpApplied:
			o.Item = ""
		case engine.OpCreated:
			var c engine.Created
			if err := json.Unmarshal([]byte(e.Evidence), &c); err != nil {
				return err
			}
			acts = acts || c.Queue == "" && c.Schedule == "" && c.From == ""
		case engine.OpStarted:
			var a engine.Action
			if err := json.Unmarshal([]byte(e.Evidence), &a); err != nil {
				return err
			}
			turn := uint64(0)
			switch it := state.Items[e.Subject]; {
			case a.Gate == engine.ReviewGate && it.Call != nil:
				turn = it.Call.ID
			case it.Request != nil:
				turn = it.Request.Event()
			case a.Look != nil:
				turn = it.Fresh.Seq
			}
			open[placeOf(e.Subject, a.Gate, a.Part)] = &under{a, a.Kind == engine.KindAsk, turn}
		case engine.OpFinished:
			var r engine.Result
			if err := json.Unmarshal([]byte(e.Evidence), &r); err != nil {
				return err
			}
			o.Gate = r.Gate
			of := open[placeOf(e.Subject, r.Gate, r.Part)]
			asks := of != nil && of.asks
			if asks {
				of.asks = false
			}
			if !aside || acts || of != nil && of.start.Kind == engine.KindPerson {
				break
			}
			o.Act, o.Event, o.Asks = "", cmp.Or(r.From, e.Hash), asks
			switch {
			case of == nil || of.start.Attempt != r.Attempt || of.start.Visit != r.Visit:
				o.Why = "how it was begun is not known"
			case of.turn >= lost[0].Sequence:
				o.Why = "it was judged for a move, a look or an action that was set aside too"
			default:
				start := of.start.Brief()
				if start.Worker == Worker {
					start.Worker = me
				}
				o.Start, o.Result, o.For = &start, &r, of.turn
			}
			text, err := json.Marshal(o)
			if err != nil {
				return err
			}
			if size += len(text); size > OfferSize || bytes.Contains(text, []byte(`\u0000`)) {
				o.Start, o.Result, o.Why = nil, nil, "it is too long to be sent, or holds what cannot be"
			}
			if o.Result != nil && r.After != nil && r.After.ID != o.Start.Revision.ID {
				unsent = append(unsent, engine.Carried{Item: e.Subject, Revision: *r.After})
			}
			found = append(found, o)
			return nil
		}
		if aside && acts && e.Host != cloud.Web {
			found = append(found, o)
		}
		return nil
	})
	return found, unsent, err
}

func marksLeft(found []Outcome, e ledger.Event) error {
	var a engine.Action
	if err := json.Unmarshal([]byte(e.Evidence), &a); err != nil {
		return err
	}
	for i, o := range slices.Backward(found) {
		if o.Item == e.Subject {
			found[i].Left = a.Cause == engine.CauseTurn && o.Result != nil
			break
		}
	}
	return nil
}

func placeOf(item, gate string, part int) string { return fmt.Sprintf("%s %s %d", item, gate, part) }

type Pended struct {
	Outcome
	Host     string
	Got      bool
	Fetching bool
	Since    time.Time
	Next     time.Time
	Fault    string
}

type pendings struct {
	Mu    sync.Mutex
	read  bool
	last  uint64
	list  []*Pended
	Sides query.Asides
}

func (p *pendings) Forget() {
	p.Mu.Lock()
	defer p.Mu.Unlock()
	p.read, p.last, p.list, p.Sides = false, 0, nil, query.Asides{}
}

func (p *pendings) follow(events []ledger.Event) error {
	for _, e := range events {
		p.last = e.Sequence
		if err := p.Sides.Follow(e); err != nil {
			return err
		}
	}
	was := p.list
	p.list = nil
	for _, o := range p.Sides.List {
		if i := slices.IndexFunc(was, func(had *Pended) bool { return had.Event == o.Event }); i >= 0 {
			p.list = append(p.list, was[i])
		} else {
			p.list = append(p.list, &Pended{Outcome: o.Outcome, Host: o.Host})
		}
	}
	return nil
}

func (f *Factory) Pended() ([]*Pended, error) {
	p := &f.Pending
	p.Mu.Lock()
	defer p.Mu.Unlock()
	if !p.read {
		last, err := f.Store.Last()
		if err != nil {
			return nil, err
		}
		first, err := f.Store.since(OpAside, OpNotTaken)
		if err != nil {
			return nil, err
		}
		if p.last = last; first != 0 {
			p.last = min(last, first-1)
		}
		p.read = true
	}
	events, err := f.Store.Read(p.last)
	if err == nil {
		err = p.follow(events)
	}
	return slices.Clone(p.list), err
}

func (p *Pended) Fits(a engine.Action, turn uint64) bool {
	s := p.Start
	if a.Item != p.Item || p.Result == nil || s == nil {
		return false
	}
	kind := s.Kind
	if kind == engine.KindAsk && !p.Asks {
		kind = engine.KindCheck
	}
	return a.Kind == kind && a.Step == s.Step && a.Visit == s.Visit && a.Version == s.Version && a.Gate == s.Gate && a.Part == s.Part &&
		a.Revision.ID == s.Revision.ID && turn == p.For && reflect.DeepEqual(a.Backlog, s.Backlog) && (kind == engine.KindCheck || slices.EqualFunc(a.Carries, s.Carries, func(a, b engine.Carried) bool { return a.Item == b.Item && a.Revision.ID == b.Revision.ID }))
}

func (p *Pended) WhyLeft(it *engine.Item, turn uint64, looks bool, fault string, earlier bool) (why string) {
	switch {
	case p.Act != "":
		return "it is not repeated in the name of who did it"
	case it == nil:
		return "the ledger does not hold " + p.Item
	case it.Ended:
		return p.Item + " has ended at " + it.Step
	case p.Result == nil:
		return cmp.Or(p.Why, "it was not sent")
	case fault != "":
		return fault
	case it.Visit > p.Start.Visit || it.Visit == p.Start.Visit && it.Step != p.Start.Step:
		return p.Item + " has moved on to " + it.Step
	case looks && turn != p.For:
		return p.Item + " was looked at again before it could be taken"
	case p.Gate == engine.ReviewGate && turn != p.For:
		return "the action that it judged is not open any more"
	case !looks && p.For != 0 && turn != p.For:
		return "the move that it was judged for is not asked any more"
	case it.Visit < p.Start.Visit || earlier || it.Revision.ID == "":
		return ""
	case it.Has(*p.Start, p.For, p.Asks):
		return "it was finished there before it could be taken"
	case it.Revision.ID != p.Start.Revision.ID:
		return fmt.Sprintf("it is for revision %.12s, and %s is at %.12s", p.Start.Revision.ID, p.Item, it.Revision.ID)
	}
	return ""
}
