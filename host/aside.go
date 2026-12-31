package host

import (
	"bytes"
	"cmp"
	"context"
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
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/ledger"
)

const (
	OpNotTaken = "host.not-taken"
	OpSeen     = "host.seen"
	offerSize  = 256 << 10
)

type outcome struct {
	Item   string
	Step   string
	Gate   string `json:",omitempty"`
	Event  string
	Act    string         `json:",omitempty"`
	Asks   bool           `json:",omitempty"`
	For    uint64         `json:",omitempty"`
	Start  *engine.Action `json:",omitempty"`
	Result *engine.Result `json:",omitempty"`
	Why    string         `json:",omitempty"`
	Left   bool           `json:",omitempty"`
}

func (o outcome) what() string {
	switch {
	case o.Act != "":
		return o.Act
	case o.Gate != "":
		return "the result of " + engine.WorkOf(o.Gate)
	}
	return "the result of the step"
}

type ofAside struct {
	File    string
	Results []outcome
}

func resultsOf(h cloud.Host, file string) []outcome {
	var o struct {
		Aside ofAside `json:"aside"`
	}
	if json.Unmarshal(h.Offer, &o) != nil || o.Aside.File != file {
		return nil
	}
	return o.Aside.Results
}

type aside struct {
	events  int
	last    cloud.Head
	results []outcome
	unsent  []engine.Carried
	since   time.Time
	ready   bool
}

type asides struct {
	mu sync.Mutex
	of map[string]*aside
}

func (a *asides) get(file string, read func(string) (*aside, error)) (*aside, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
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

func (a *asides) ready(file string) (aside, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if found := a.of[file]; found != nil && found.ready {
		return *found, true
	}
	return aside{}, false
}

func (f *Factory) asideFiles() ([]string, error) { return filepath.Glob(f.runtime(asideFile + "*")) }

func (f *Factory) offering(ctx context.Context) (named []cloud.Aside, offer json.RawMessage, err error) {
	files, err := f.asideFiles()
	if err != nil {
		return nil, nil, err
	}
	for _, file := range files {
		a, ready := f.asides.ready(file)
		if !ready {
			continue
		}
		known, err := f.recorded(file)
		if err != nil {
			return nil, nil, err
		}
		if known {
			continue
		}
		if _, err := f.store.after(a.last); err != nil {
			return []cloud.Aside{{File: file, Events: a.events}}, f.offerWith(ctx, &ofAside{file, a.results}), nil
		}
	}
	return nil, f.offer(ctx), nil
}

func (f *Factory) unrecorded() (list []*aside, err error) {
	files, err := f.asideFiles()
	if err != nil {
		return nil, err
	}
	for _, file := range files {
		if known, err := f.recorded(file); err != nil {
			return nil, err
		} else if known {
			continue
		}
		a, err := f.asides.get(file, f.readAside)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", file, err)
		}
		list = append(list, a)
	}
	return list, nil
}

func (f *Factory) offers() ([]*pended, error) {
	list, err := f.pended()
	if err != nil {
		return nil, err
	}
	files, err := f.unrecorded()
	for _, a := range files {
		for _, o := range a.results {
			list = append(list, &pended{outcome: o})
		}
	}
	return list, err
}

func (f *Factory) prepareAsides(ctx context.Context) error {
	list, err := f.unrecorded()
	if err != nil {
		return err
	}
	for _, a := range list {
		if a.ready {
			continue
		}
		for len(a.unsent) != 0 && f.shares(ctx, a.unsent[0]) == nil {
			a.unsent = a.unsent[1:]
		}
		if len(a.unsent) == 0 || time.Since(a.since) >= stubborn {
			f.asides.mu.Lock()
			a.ready = true
			f.asides.mu.Unlock()
		}
	}
	return nil
}

func (f *Factory) shares(ctx context.Context, c engine.Carried) error {
	if _, err := f.item(c.Item); err != nil {
		return nil
	}
	p, err := f.place(ctx, c.Item)
	if err != nil {
		return err
	}
	if !p.hasCommits() {
		return f.sendFiles(ctx, p, c.Revision.ID)
	}
	return p.publish(ctx, c.Revision.ID)
}

func (f *Factory) readAside(file string) (*aside, error) {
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
	common, err := f.store.Read(0)
	if err != nil {
		return nil, err
	}
	common = common[:min(len(common), int(events[0].Sequence)-1)]
	a := &aside{events: len(events), since: time.Now()}
	a.last.Sequence, a.last.Hash = ledger.Head(events)
	a.results, a.unsent, err = outcomes(common, events, f.me())
	return a, err
}

type under struct {
	start engine.Action
	asks  bool
	turn  uint64
}

func outcomes(common, lost []ledger.Event, me string) (found []outcome, unsent []engine.Carried, err error) {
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
		o := outcome{Item: e.Subject, Step: e.Station, Event: e.Hash, Act: fmt.Sprintf("what %s did (%s)", e.Actor, op)}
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
				if start.Worker == worker {
					start.Worker = me
				}
				o.Start, o.Result, o.For = &start, &r, of.turn
			}
			text, err := json.Marshal(o)
			if err != nil {
				return err
			}
			if size += len(text); size > offerSize || bytes.Contains(text, []byte(`\u0000`)) {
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

func marksLeft(found []outcome, e ledger.Event) error {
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

type pended struct {
	outcome
	host     string
	got      bool
	fetching bool
	since    time.Time
	next     time.Time
	fault    string
}

type notTaken struct {
	Item   string `json:",omitempty"`
	Step   string `json:",omitempty"`
	Gate   string `json:",omitempty"`
	Host   string
	Event  string
	Reason string
}

type sawIt struct{ Event uint64 }

type missed struct {
	notTaken
	at uint64
}

type pendings struct {
	mu     sync.Mutex
	read   bool
	last   uint64
	list   []*pended
	missed []missed
	gone   map[string]bool
	files  map[string]bool
}

func (p *pendings) forget() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.read, p.last, p.list, p.missed, p.gone, p.files = false, 0, nil, nil, nil, nil
}

func (p *pendings) leaves(event string) {
	p.gone[event] = true
	p.list = slices.DeleteFunc(p.list, func(o *pended) bool { return o.Event == event })
}

func (p *pendings) follow(events []ledger.Event) error {
	if p.gone == nil {
		p.gone, p.files = map[string]bool{}, map[string]bool{}
	}
	for _, e := range events {
		p.last = e.Sequence
		does := e.Operation
		if engine.EndsWork(e) {
			does = engine.OpFinished
		}
		switch does {
		case OpAside:
			var said setAside
			if err := json.Unmarshal([]byte(e.Evidence), &said); err != nil {
				return err
			}
			p.files[said.File] = true
			for _, o := range said.Results {
				if !p.gone[o.Event] && !slices.ContainsFunc(p.list, func(had *pended) bool { return had.Event == o.Event }) {
					p.list = append(p.list, &pended{outcome: o, host: said.Host})
				}
			}
		case engine.OpFinished:
			var r engine.Report
			if err := json.Unmarshal([]byte(e.Evidence), &r); err != nil {
				return err
			}
			if r.From != "" {
				p.leaves(r.From)
			}
		case OpNotTaken:
			var said notTaken
			if err := json.Unmarshal([]byte(e.Evidence), &said); err != nil {
				return err
			}
			p.leaves(said.Event)
			p.missed = append(p.missed, missed{said, e.Sequence})
		case OpSeen:
			var said sawIt
			if err := json.Unmarshal([]byte(e.Evidence), &said); err != nil {
				return err
			}
			p.missed = slices.DeleteFunc(p.missed, func(m missed) bool { return m.at == said.Event })
		}
	}
	return nil
}

func (f *Factory) pended() ([]*pended, error) {
	p := &f.pending
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.read {
		last, err := f.store.last()
		if err != nil {
			return nil, err
		}
		first, err := f.store.since(OpAside, OpNotTaken)
		if err != nil {
			return nil, err
		}
		if p.last = last; first != 0 {
			p.last = min(last, first-1)
		}
		p.read = true
	}
	events, err := f.store.Read(p.last)
	if err == nil {
		err = p.follow(events)
	}
	return slices.Clone(p.list), err
}

func (f *Factory) missed() ([]missed, error) {
	_, err := f.pended()
	f.pending.mu.Lock()
	defer f.pending.mu.Unlock()
	return slices.Clone(f.pending.missed), err
}

func (f *Factory) turn(a engine.Action) (turn uint64) {
	if a.Request != nil {
		return a.Request.Event()
	}
	f.Book.View(func(applied engine.Applied, state engine.State) {
		if it := state.Items[a.Item]; it != nil && (a.Gate == engine.ReviewGate || applied.LooksBy(it, a.Gate)) {
			turn = applied.Turn(it, a.Gate)
		}
	})
	return turn
}

func (p *pended) fits(a engine.Action, turn uint64) bool {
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

func (f *Factory) had(ctx context.Context, a engine.Action) (*engine.Report, engine.Action, bool) {
	if f.keepsFor(a) {
		return nil, engine.Action{}, true
	}
	list, err := f.pended()
	if err != nil {
		return nil, engine.Action{}, true
	}
	turn := f.turn(a)
	for _, p := range list {
		if !p.fits(a, turn) {
			continue
		}
		r, now := p.Result.Report, a.Revision
		if r.From = p.Event; a.Gate == "" && p.Result.After != nil {
			now = *p.Result.After
		}
		if now.ID != a.Revision.ID {
			got, waits := f.brought(ctx, p, now.ID)
			if waits {
				f.waits.Store(a.Item, obstacle{why: fmt.Sprintf("commit %.12s of %s is fetched", now.ID, cloud.Called(p.host, f.role.known()))})
				return nil, engine.Action{}, true
			}
			if !got {
				continue
			}
		}
		r.Now, r.Left = &now, p.Left
		f.waits.Store(a.Item, obstacle{})
		return &r, *p.Start, false
	}
	return nil, engine.Action{}, false
}

func (f *Factory) keepsFor(a engine.Action) bool {
	files, err := f.asideFiles()
	turn := f.turn(a)
	for _, file := range files {
		kept, unread := f.asides.get(file, f.readAside)
		if unread != nil || !slices.ContainsFunc(kept.results, func(o outcome) bool { return (&pended{outcome: o}).fits(a, turn) }) {
			continue
		}
		if known, unread := f.recorded(file); unread != nil || !known {
			f.waits.Store(a.Item, obstacle{why: "the result that was set aside here is not in the ledger yet"})
			return true
		}
	}
	return err != nil
}

func (f *Factory) brought(ctx context.Context, p *pended, commit string) (got, waits bool) {
	f.pending.mu.Lock()
	defer f.pending.mu.Unlock()
	if p.got || p.fault != "" {
		return p.got, false
	}
	if p.fetching || time.Now().Before(p.next) {
		return false, true
	}
	if p.since.IsZero() {
		p.since = time.Now()
	}
	p.fetching = true
	f.share.all.Go(func() {
		err := f.fetches(ctx, p.Item, commit)
		f.pending.mu.Lock()
		defer f.pending.mu.Unlock()
		p.fetching, p.got, p.next = false, err == nil, time.Now().Add(again)
		if err != nil && time.Since(p.since) >= stubborn {
			p.fault = veil(fmt.Sprintf("commit %.12s cannot be fetched: %v", commit, err))
		}
	})
	return false, true
}

func (f *Factory) fetches(ctx context.Context, id, commit string) error {
	ctx, cancel := context.WithTimeout(ctx, stubborn)
	defer cancel()
	p, err := f.place(ctx, id)
	if err != nil {
		return err
	}
	if p.hasCommits() {
		err = p.repository.fetch(ctx, id, commit)
	} else if remote, unknown := f.filesRemote(ctx); unknown != nil || remote == "" {
		err = cmp.Or(unknown, errors.New("the files of an item with no repository stay on their machine"))
	} else {
		err = f.syncFiles(ctx, p, commit)
	}
	if err != nil {
		return err
	}
	f.pushed.Store(id, commit)
	return nil
}

func (p *pended) left(it *engine.Item, turn uint64, looks bool, fault string, earlier bool) (why string) {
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

func (f *Factory) settleAsides() error {
	before, err := f.pended()
	if err != nil || len(before) == 0 {
		return err
	}
	faults := map[string]string{}
	f.pending.mu.Lock()
	for _, p := range before {
		faults[p.Event] = p.fault
	}
	f.pending.mu.Unlock()
	why, there := map[string]string{}, map[string]bool{}
	f.Book.View(func(applied engine.Applied, state engine.State) {
		earlier := map[string]bool{}
		for _, p := range before {
			it := state.Items[p.Item]
			there[p.Item] = it != nil
			turn, looks := uint64(0), false
			if it != nil {
				turn, looks = applied.Turn(it, p.Gate), applied.LooksBy(it, p.Gate)
			}
			why[p.Event] = p.left(it, turn, looks, faults[p.Event], earlier[p.Item])
			earlier[p.Item] = earlier[p.Item] || why[p.Event] == ""
		}
	})
	now, err := f.pended()
	if err != nil {
		return err
	}
	for _, p := range now {
		if why[p.Event] == "" {
			continue
		}
		about := p.Item
		if !there[about] {
			about = ""
		}
		reason := fmt.Sprintf("%s was set aside on %s and is not taken: %s", p.what(), cloud.Short(p.host, f.role.known()), why[p.Event])
		if err := f.Book.Note(OpNotTaken, about, notTaken{p.Item, p.Step, p.Gate, p.host, p.Event, reason}, satelle); err != nil {
			return err
		}
	}
	return nil
}

func (f *Factory) Saw(event uint64, by engine.Actor) error {
	list, err := f.missed()
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(list, func(m missed) bool { return m.at == event }) {
		return f.Book.SawPast(event, by)
	}
	return f.Book.Act(engine.RightChange, OpSeen, "", sawIt{event}, by)
}
