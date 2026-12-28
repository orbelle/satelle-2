package engine

import (
	"cmp"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/internal/whole"
	"github.com/orbelle/satelle/v2/ledger"
)

type Shelf interface {
	Head() (sequence uint64, hash string)
	Rest() ([]byte, error)
	Rows() ([]ShelfRow, error)
	Row(id string) (data []byte, found bool, err error)
	Item(id string) ([]byte, error)
	Set(version string) ([]byte, error)
	Act(act string) (subject string, sequence uint64, found bool, err error)
}

type ShelfRow struct {
	ID    string
	Small bool
	Data  []byte
}

type Kept struct {
	Sequence uint64
	Hash     string
	Rest     []byte
	Items    []KeptItem
	Sets     map[string][]byte
	Acts     []KeptAct
}

type KeptAct struct {
	Act      string
	Subject  string
	Sequence uint64
}

type KeptItem struct {
	ID    string
	Place int
	Small bool
	Row   []byte
	Whole []byte
}

type Born struct {
	Raised  Raised
	Trial   string
	Stories []string
}

func (it *Item) born() Born {
	b := Born{Raised: it.Raised, Stories: it.Stories}
	if it.Trial != nil {
		b.Trial = it.Trial.Commit
	}
	return b
}

type rest struct {
	Applied Applied
	State   State
	At      time.Time
	Called  []string
	Placed  []string
}

type shade struct {
	Item   Item
	Source string
	Look   *Look
}

func Restore(store Store, shelf Shelf, host string, now func() time.Time) (*Book, error) {
	b := &Book{store: store, now: now, host: host, f: newFolder(), shelf: shelf}
	sequence, hash := shelf.Head()
	var err error
	if b.later, err = store.Read(sequence); err != nil {
		return nil, err
	}
	head := ledger.Event{Sequence: sequence, Hash: hash}
	for _, e := range b.later {
		if err := follows(head, e); err != nil {
			return nil, err
		}
		head = e
	}
	return b, nil
}

func (b *Book) Later() int { return len(b.later) }

func (b *Book) Anew() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.shelf == nil
}

func (b *Book) load() error {
	if b.shelf == nil || b.f.shelf != nil {
		return nil
	}
	f, err := unshelve(b.shelf)
	if err == nil {
		err = f.shelved()
	}
	for _, e := range b.later {
		if err == nil {
			err = f.follow(e)
		}
	}
	if err != nil {
		return b.anew()
	}
	b.f = f
	return nil
}

func (b *Book) anew() error {
	b.shelf, b.f = nil, newFolder()
	return b.sync()
}

func (b *Book) soundly(do func()) error {
	if err := b.sync(); err != nil {
		return err
	}
	do()
	if b.f.fault == nil {
		return nil
	}
	if err := b.anew(); err != nil {
		return err
	}
	do()
	return nil
}

func unshelve(shelf Shelf) (*folder, error) {
	data, err := shelf.Rest()
	if err != nil {
		return nil, err
	}
	var r rest
	if err := whole.Read(data, &r); err != nil {
		return nil, err
	}
	f := newFolder()
	r.State.Items, r.State.Ran, r.State.landings = f.state.Items, f.state.Ran, f.state.landings
	r.Applied.Sets = f.applied.Sets
	f.applied, f.state, f.at, f.shelf = r.Applied, r.State, r.At, shelf
	f.small, f.shades = map[string]bool{}, map[string]bool{}
	f.head.Sequence, f.head.Hash = shelf.Head()
	for _, id := range r.Called {
		f.called[id] = nil
	}
	for _, id := range r.Placed {
		f.placed[id] = nil
	}
	f.fetch(f.applied.Current)
	return f, f.fault
}

func (f *folder) shelved() error {
	rows, err := f.shelf.Rows()
	if err != nil {
		return err
	}
	for _, row := range rows {
		f.state.Order = append(f.state.Order, row.ID)
		if !row.Small {
			it := &Item{}
			if err := whole.Read(row.Data, it); err != nil {
				return err
			}
			f.state.Items[row.ID] = it
			f.needs(it)
			continue
		}
		var s shade
		if err := whole.Read(row.Data, &s); err != nil {
			return err
		}
		f.state.Items[row.ID], f.small[row.ID] = &s.Item, true
		if _, ok := f.applied.Sets[s.Item.Version]; !ok {
			f.applied.Sets[s.Item.Version], f.shades[s.Item.Version] = &Set{Source: s.Source, Workflows: map[string]Workflow{}}, true
		}
		if f.shades[s.Item.Version] {
			f.applied.Sets[s.Item.Version].Workflows[s.Item.Workflow] = Workflow{Look: s.Look}
		}
	}
	f.state.endsAgain()
	for _, of := range []map[string]*Item{f.called, f.placed} {
		for id := range of {
			of[id] = f.item(id)
		}
	}
	return f.fault
}

func (s *State) endsAgain() {
	for _, id := range s.Order {
		if it := s.Items[id]; it.Ended {
			s.Ends = append(s.Ends, it.end)
		}
	}
	slices.SortStableFunc(s.Ends, func(a, b End) int { return cmp.Compare(a.seq, b.seq) })
}

func (f *folder) fetch(version string) {
	if _, ok := f.applied.Sets[version]; version == "" || ok && !f.shades[version] {
		return
	}
	data, err := f.shelf.Set(version)
	var set *Set
	if err == nil {
		err = whole.Read(data, &set)
	}
	if err != nil {
		f.fault = err
		return
	}
	f.applied.Sets[version] = set
	delete(f.shades, version)
}

func (f *folder) needs(it *Item) {
	f.fetch(it.Version)
	for _, r := range it.Results {
		f.fetch(r.Version)
	}
	for _, yes := range it.Yes {
		f.fetch(yes.Version)
	}
}

func (f *folder) item(id string) *Item {
	it := f.state.Items[id]
	if !f.small[id] {
		return it
	}
	data, err := f.shelf.Item(id)
	var all Item
	if err == nil {
		err = whole.Read(data, &all)
	}
	if err != nil {
		f.fault = err
		return it
	}
	*it = all
	delete(f.small, id)
	f.needs(it)
	return it
}

func (b *Book) Item(id string) (it Item, found bool, err error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := b.load(); err != nil {
		return it, false, err
	}
	at, err := b.loaded(id)
	if at == nil || err != nil {
		return it, false, err
	}
	return *at, true, nil
}

func (b *Book) loaded(id string) (*Item, error) {
	it := b.f.item(id)
	if b.f.fault == nil {
		return it, nil
	}
	if err := b.anew(); err != nil {
		return nil, err
	}
	return b.f.item(id), nil
}

func (b *Book) brief() (*folder, error) {
	if b.shelf == nil || b.f.shelf != nil {
		return b.f, nil
	}
	if b.short != nil {
		return b.short, nil
	}
	f, err := unshelve(b.shelf)
	for _, e := range b.later {
		switch {
		case err != nil:
		case e.Operation == OpApplied:
			err = with(e, func(v appliedEvent) { f.applied.puts(v) })
		case strings.HasPrefix(e.Operation, "member."):
			err = f.member(e)
		}
	}
	if err != nil {
		err = b.anew()
		return b.f, err
	}
	b.short = f
	return f, nil
}

func (b *Book) Applied() (Applied, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	f, err := b.brief()
	a := Applied{Current: f.applied.Current, Sets: map[string]*Set{}, Members: f.applied.Members, Out: maps.Clone(f.applied.Out), Maker: f.applied.Maker}
	if set, ok := f.applied.Sets[a.Current]; ok {
		a.Sets[a.Current] = set
	}
	return a, err
}

func (b *Book) Born(id string) (born Born, found bool, err error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.shelf != nil && b.f.shelf == nil {
		if born, found, err = b.bornOf(id); err == nil {
			return born, found, nil
		}
		if err := b.anew(); err != nil {
			return Born{}, false, err
		}
	}
	it := b.f.state.Items[id]
	if it == nil {
		return Born{}, false, nil
	}
	return it.born(), true, nil
}

func (b *Book) bornOf(id string) (born Born, found bool, err error) {
	data, found, err := b.shelf.Row(id)
	if err == nil && found {
		var s shade
		err = whole.Read(data, &s)
		born = s.Item.born()
	}
	for _, e := range b.later {
		if err != nil {
			break
		}
		if e.Subject == id && (e.Operation == OpCreated || e.Operation == OpTried) {
			f := newFolder()
			err = f.fold(e)
			if it := f.state.Items[id]; it != nil {
				born, found = it.born(), true
			}
		}
		if takes := TakenBy(e); takes != nil && slices.Contains(takes.Requests, id) {
			born.Stories = include(slices.Clone(born.Stories), e.Subject)
		}
	}
	return born, found, err
}

func (it *Item) settled() bool { return it.Ended && len(it.Open) == 0 && it.Call == nil }

func (b *Book) Keep() (*Kept, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := b.load(); err != nil {
		return nil, err
	}
	f := b.f
	r := rest{Applied: Applied{Current: f.applied.Current, Brought: f.applied.Brought, Members: f.applied.Members, Out: f.applied.Out, Maker: f.applied.Maker, Running: f.applied.Running},
		State: f.state, At: f.at, Called: slices.Sorted(maps.Keys(f.called)), Placed: slices.Sorted(maps.Keys(f.placed))}
	r.State.Items, r.State.Order, r.State.Ends, r.State.Ran, r.State.landings = nil, nil, nil, nil, nil
	k := &Kept{Sequence: f.head.Sequence, Hash: f.head.Hash, Sets: map[string][]byte{}}
	var err error
	if k.Rest, err = whole.Write(r); err != nil {
		return nil, err
	}
	for i, id := range f.state.Order {
		if f.small[id] {
			continue
		}
		it := f.state.Items[id]
		set := f.applied.set(it.Version)
		_, called := f.called[id]
		_, placed := f.placed[id]
		kept := KeptItem{ID: id, Place: i, Small: it.settled() && !called && !placed}
		if kept.Row, err = whole.Write(shade{it.row(), set.Source, set.Workflows[it.Workflow].Look}); err != nil {
			return nil, err
		}
		if kept.Whole, err = whole.Write(*it); err != nil {
			return nil, err
		}
		k.Items = append(k.Items, kept)
	}
	for version, set := range f.applied.Sets {
		if f.shades[version] {
			continue
		}
		if k.Sets[version], err = whole.Write(set); err != nil {
			return nil, err
		}
	}
	for act, m := range f.acts {
		k.Acts = append(k.Acts, KeptAct{act, m.subject, m.sequence})
	}
	return k, nil
}

func (it *Item) row() Item {
	s := Item{ID: it.ID, Workflow: it.Workflow, Version: it.Version, Step: it.Step, Ended: it.Ended, Title: it.Title, Category: it.Category, Tags: it.Tags,
		Repository: it.Repository, Branch: it.Branch, Queue: it.Queue, Carries: it.Carries, Trial: it.Trial, Run: it.Run, Origin: it.Origin, Raised: it.Raised,
		From: it.From, Stories: it.Stories, Process: it.Process, Last: Action{Step: it.Last.Step, Cause: it.Last.Cause, Reason: it.Last.Reason},
		Entered: it.Entered, EnteredBy: it.EnteredBy, Fresh: Fresh{At: it.Fresh.At}, place: it.place, end: it.end,
		Tries: map[string]int{}, Results: map[string]Outcome{}, Failures: map[string]int{}, Open: map[string]Attempt{}}
	for _, m := range it.Messages {
		s.Messages = append(s.Messages, Message{ID: m.ID, Direction: m.Direction, From: m.From, Way: m.Way, At: m.At, State: m.State, Given: m.Given})
	}
	for _, w := range it.Wishes {
		if w.State != WishOpen {
			w = Wish{ID: w.ID, State: w.State}
		}
		s.Wishes = append(s.Wishes, w)
	}
	for _, g := range it.Given {
		s.Given = append(s.Given, GivenAnswer{Event: g.Event})
	}
	for _, q := range it.Closed {
		s.Closed = append(s.Closed, ClosedQuestion{ID: q.ID})
	}
	for _, w := range it.Entries {
		s.Entries = append(s.Entries, Written{ID: w.ID})
	}
	return s
}
