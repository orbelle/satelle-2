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

type WholeShelf interface {
	Shelf
	Sets() (map[string][]byte, error)
	Acts() ([]KeptAct, error)
	Past() ([]byte, error)
}

type Stock interface {
	Shelf
	Small(ids []string) ([]ShelfRow, error)
	Ended(since time.Time) ([]ShelfRow, error)
}

type Laid interface {
	Put(id string, whole []byte) error
	Item(id string) ([]byte, error)
}

func Shelved() []any { return []any{rest{}, bygone{}, shade{}, Item{}, (*Set)(nil)} }

type ShelfRow struct {
	ID    string
	Small bool
	Data  []byte
	Live  *LiveItem
}

type Kept struct {
	Sequence uint64
	Hash     string
	Rest     []byte
	Past     []byte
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
	Held  bool
	End   uint64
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
	Places  int
}

type bygone struct {
	Ran      map[uint64][]Working
	Landings map[string]*landings
}

type shade struct {
	Item   Item
	Source string
	Look   *Look
}

type Unfit struct{ Why error }

func (u Unfit) Error() string { return u.Why.Error() }

func (f *folder) unfit(err error) error {
	if err == nil || f.fault != nil {
		return f.fault
	}
	return Unfit{err}
}

func Restore(store Store, shelf WholeShelf, after int, host string, now func() time.Time) (*Book, error) {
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
	if len(b.later) >= after {
		b.past = shelf.Past
	}
	return b, nil
}

func Reopen(store Store, shelf WholeShelf, host string, now func() time.Time) (*Book, error) {
	f, err := unshelve(shelf)
	if err != nil {
		return nil, err
	}
	if err := f.takesAll(shelf); err != nil {
		return nil, err
	}
	f.shelf, f.small, f.shades = nil, nil, nil
	if err := Each(store, f.head.Sequence, f.follow); err != nil {
		return nil, err
	}
	return &Book{store: store, now: now, host: host, f: f}, nil
}

func (f *folder) takesAll(shelf WholeShelf) error {
	sets, err := shelf.Sets()
	if err != nil {
		return err
	}
	for version, data := range sets {
		var set *Set
		if err := whole.Read(data, &set); err != nil {
			return err
		}
		f.applied.Sets[version] = set
	}
	acts, err := shelf.Acts()
	if err != nil {
		return err
	}
	for _, a := range acts {
		f.acts[a.Act] = made{a.Subject, a.Sequence}
	}
	if err := f.recalls(shelf.Past); err != nil {
		return err
	}
	return f.shelved()
}

func (f *folder) recalls(past func() ([]byte, error)) error {
	data, err := past()
	if err != nil {
		return err
	}
	var b bygone
	if err := whole.Read(data, &b); err != nil {
		return err
	}
	f.state.Ran, f.state.landings = b.Ran, b.Landings
	return nil
}

func (b *Book) Loses(tell func(why error) (done func(), err error)) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.lost = tell
}

func (b *Book) LaysAside(aside Laid, most int) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.aside, b.most = aside, most
}

func (b *Book) fromStart() *folder {
	f := newFolder()
	f.small, f.aside, f.most = map[string]bool{}, b.aside, b.most
	return f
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
	if err == nil && b.past != nil {
		err = f.recalls(b.past)
	}
	for _, e := range b.later {
		if err == nil {
			err = f.unfit(f.follow(e))
		}
	}
	if err != nil {
		return b.anew(err)
	}
	b.f = f
	return nil
}

func (b *Book) anew(why error) error {
	if b.shelf != nil && why != nil && b.lost != nil {
		done, err := b.lost(why)
		if err != nil {
			return err
		}
		defer done()
	}
	if b.shelf == nil && why != nil {
		b.aside = nil
	}
	b.shelf, b.f = nil, b.fromStart()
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
	if err := b.anew(b.f.fault); err != nil {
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
	f.applied, f.state, f.at, f.places, f.shelf = r.Applied, r.State, r.At, r.Places, shelf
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
	if err == nil {
		err = f.puts(rows)
	}
	if err != nil {
		return err
	}
	f.state.endsAgain()
	for _, of := range []map[string]*Item{f.called, f.placed} {
		for id := range of {
			of[id] = f.item(id)
		}
	}
	return f.fault
}

func (f *folder) beside() error {
	if err := f.recent(); err != nil {
		return err
	}
	needs, names := f.near()
	f.meets(append(needs, names...)...)
	return nil
}

func (f *folder) near() (needs, names []string) {
	needs = slices.Clone(f.state.Line)
	for _, t := range f.state.Troubles {
		needs = append(needs, t.Stories()...)
	}
	for _, t := range f.state.Schedules {
		for _, runs := range t.Runs {
			if runs.Last != nil {
				needs = append(needs, runs.Last.Item)
			}
		}
	}
	for id, it := range f.state.Items {
		if !f.small[id] {
			needs, names = append(needs, it.needs()...), append(names, it.names()...)
		}
	}
	return needs, names
}

func (f *folder) puts(rows []ShelfRow) error {
	if f.live != nil {
		return f.livens(rows)
	}
	for _, row := range rows {
		if f.state.Items[row.ID] != nil {
			continue
		}
		it, stub := &Item{}, shade{}
		if row.Small {
			if err := whole.Read(row.Data, &stub); err != nil {
				return err
			}
			it, f.small[row.ID] = &stub.Item, true
		} else if err := whole.Read(row.Data, it); err != nil {
			return err
		}
		f.state.Items[row.ID] = it
		f.state.Order = append(f.state.Order, row.ID)
		if !row.Small {
			f.needs(it)
			continue
		}
		if _, ok := f.applied.Sets[it.Version]; !ok {
			f.applied.Sets[it.Version], f.shades[it.Version] = &Set{Source: stub.Source, Workflows: map[string]Workflow{}}, true
		}
		if f.shades[it.Version] {
			f.applied.Sets[it.Version].Workflows[it.Workflow] = Workflow{Look: stub.Look}
		}
	}
	return nil
}

func (f *folder) since() time.Time {
	set, back := f.applied.set(f.applied.Current), Duration(0)
	if w := set.Waiting; w != nil {
		back = w.Window
	}
	for _, g := range set.Gates {
		back = max(back, g.Room)
	}
	return f.at.Add(-time.Duration(back))
}

func (f *folder) recent() error {
	rows, err := f.stock.Ended(f.since())
	if err != nil {
		return err
	}
	return f.puts(rows)
}

func (f *folder) meets(ids ...string) {
	if f.stock == nil {
		return
	}
	var ask []string
	for _, id := range ids {
		if id != "" && f.state.Items[id] == nil && !f.absent[id] {
			f.absent[id] = true
			ask = append(ask, id)
		}
	}
	if len(ask) == 0 {
		return
	}
	rows, err := f.stock.Small(ask)
	if err == nil {
		err = f.puts(rows)
	}
	if err != nil {
		f.fault = err
	}
}

func (it *Item) refers() []string { return append(it.needs(), it.names()...) }

func (it *Item) names() []string {
	all := slices.Clone(it.Stories)
	for _, tag := range it.Tags {
		if _, id, ok := strings.Cut(tag, ":"); ok {
			all = append(all, id)
		}
	}
	return all
}

func (it *Item) needs() []string {
	all := append([]string{it.Task, it.Raised.Item}, it.From...)
	for _, c := range it.Carries {
		all = append(all, c.Item)
	}
	if it.Paused != nil {
		all = append(all, it.Paused.After)
	}
	if it.Trial != nil {
		all = append(all, it.Trial.Story)
	}
	if it.Draft != nil {
		all = append(all, it.Draft.Request)
	}
	return all
}

func (b *Book) Meets(whole bool, ids ...string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if whole && b.f.live != nil {
		b.f.wholes(ids...)
	}
	b.f.meets(ids...)
	for _, id := range ids {
		if whole {
			b.f.item(id)
		}
	}
	return b.f.fault
}

func (b *Book) MeetsAll(rows []ShelfRow) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	return cmp.Or(b.f.puts(rows), b.f.fault)
}

func (b *Book) Needs(versions ...string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, version := range versions {
		b.f.fetch(version)
	}
	return b.f.fault
}

func (b *Book) Refers(ids ...string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	var all []string
	for _, id := range ids {
		if it := b.f.state.Items[id]; it != nil {
			all = append(all, it.refers()...)
		}
	}
	b.f.meets(all...)
	return b.f.fault
}

func (s *State) endsAgain() {
	for _, id := range s.Order {
		if it := s.Items[id]; it.Ended && it.end.ID != "" {
			s.Ends = append(s.Ends, it.end)
		}
	}
	slices.SortStableFunc(s.Ends, func(a, b End) int { return cmp.Compare(a.seq, b.seq) })
}

func (f *folder) fetch(version string) {
	if _, ok := f.applied.Sets[version]; version == "" || f.shelf == nil || ok && !f.shades[version] {
		return
	}
	if f.live != nil {
		f.fetches(version)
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
	if f.live != nil {
		f.wholes(id)
	}
	f.meets(id)
	it := f.state.Items[id]
	if it != nil && f.live != nil {
		f.touches(it)
		return it
	}
	if !f.small[id] {
		return it
	}
	var from interface{ Item(string) ([]byte, error) } = f.aside
	if f.shelf != nil {
		from = f.shelf
	}
	data, err := from.Item(id)
	var all Item
	if err == nil {
		err = whole.Read(data, &all)
	}
	if err != nil {
		f.fault = err
		return it
	}
	*it = all
	f.weight += len(data)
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
	if b.f.fault == nil || b.f.stock != nil {
		return it, b.f.fault
	}
	if err := b.anew(b.f.fault); err != nil {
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
		if err == nil {
			err = f.unfit(f.ruled(e))
		}
	}
	if err != nil {
		err = b.anew(err)
		return b.f, err
	}
	b.short = f
	return f, nil
}

func (f *folder) ruled(e ledger.Event) error {
	switch {
	case e.Operation == OpApplied:
		return with(e, func(v appliedEvent) { f.applied.puts(v) })
	case strings.HasPrefix(e.Operation, "member."):
		return f.member(e)
	case e.Operation == OpRunningTaken || e.Operation == OpRunningSet:
		return f.running(e)
	}
	return nil
}

func AppliedBy(events ...ledger.Event) (Applied, error) {
	f := newFolder()
	for _, e := range events {
		if err := f.ruled(e); err != nil {
			return Applied{}, err
		}
	}
	return f.applied, nil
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
		if err := b.anew(err); err != nil {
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
			err = f.unfit(f.fold(e))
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

func unsaid(s State) []Stray {
	return slices.DeleteFunc(s.Strays(), func(s Stray) bool { return s.Said })
}

func (it *Item) settled() bool { return it.Ended && len(it.Open) == 0 && it.Call == nil }

func (it *Item) unheard() bool { return it.Talk.Open != 0 || it.Code != nil && !it.Code.Read }

func (it *Item) stillOpen() bool {
	return !it.settled() || it.New() != 0 || it.unheard() || slices.ContainsFunc(it.Wishes, func(w Wish) bool { return w.State == WishOpen }) ||
		slices.ContainsFunc(it.Messages, func(m Message) bool { return m.State == MessageWaits })
}

func (b *Book) Keep() (*Kept, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := b.load(); err != nil {
		return nil, err
	}
	f := b.f
	r := rest{Applied: Applied{Current: f.applied.Current, Brought: f.applied.Brought, Members: f.applied.Members, Out: f.applied.Out, Maker: f.applied.Maker, Running: f.applied.Running},
		State: f.state, At: f.at, Called: slices.Sorted(maps.Keys(f.called)), Placed: slices.Sorted(maps.Keys(f.placed)), Places: f.places}
	r.State.Items, r.State.Order, r.State.Ends, r.State.Ran, r.State.landings = nil, nil, nil, nil, nil
	k := &Kept{Sequence: f.head.Sequence, Hash: f.head.Hash, Sets: map[string][]byte{}}
	var err error
	if k.Rest, err = whole.Write(r); err != nil {
		return nil, err
	}
	if k.Past, err = whole.Write(bygone{f.state.Ran, f.state.landings}); err != nil {
		return nil, err
	}
	for _, id := range f.state.Order {
		if f.small[id] {
			continue
		}
		it := f.state.Items[id]
		data, err := whole.Write(*it)
		if err != nil {
			return nil, err
		}
		kept, err := f.kept(it, data)
		if err != nil {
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

func (f *folder) kept(it *Item, data []byte) (k KeptItem, err error) {
	set := f.applied.set(it.Version)
	k = KeptItem{ID: it.ID, Place: it.place, Small: f.unneeded(it), End: it.end.seq, Whole: data}
	k.Held = !k.Small || it.stillOpen()
	k.Row, err = whole.Write(shade{it.row(), set.Source, set.Workflows[it.Workflow].Look})
	return k, err
}

func (f *folder) unneeded(it *Item) bool {
	_, called := f.called[it.ID]
	_, placed := f.placed[it.ID]
	return it.settled() && !called && !placed
}

func (f *folder) lightens() {
	if f.aside == nil || f.most == 0 || f.weight < f.most {
		return
	}
	f.weight = 0
	for _, id := range f.state.Order {
		it := f.state.Items[id]
		if f.small[id] || !f.unneeded(it) {
			continue
		}
		data, err := whole.Write(*it)
		if err == nil {
			err = f.aside.Put(id, data)
		}
		if err != nil {
			f.most = 0
			return
		}
		*it, f.small[id] = it.row(), true
	}
}

func (b *Book) EachAside(see func(KeptItem) error) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	f := b.f
	if f.aside == nil {
		return nil
	}
	for _, id := range f.state.Order {
		if !f.small[id] {
			continue
		}
		data, err := f.aside.Item(id)
		if err != nil {
			return err
		}
		var it Item
		if err := whole.Read(data, &it); err != nil {
			return err
		}
		k, err := f.kept(&it, data)
		if err != nil {
			return err
		}
		if err := see(k); err != nil {
			return err
		}
	}
	return nil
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
