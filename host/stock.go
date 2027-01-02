package host

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/client"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/ledger"
)

const (
	stockFile = "stock.json"
	aTime     = 50
)

var ofExceptions = []string{engine.OpExceptionBegun, engine.OpExceptionRan, engine.OpExceptionEnded, OpNotTaken}

type pulledFor struct {
	Item   string
	Items  []string `json:",omitempty"`
	Events []uint64 `json:",omitempty"`
}

type stocked struct {
	Server string
	Name   string
	First  ledger.Event
	Head   cloud.Head
	Rule   fields                     `json:",omitempty"`
	Sets   map[string]fields          `json:",omitempty"`
	Items  map[string]json.RawMessage `json:",omitempty"`
	At     map[string]uint64          `json:",omitempty"`
	Read   map[string]uint64          `json:",omitempty"`
	For    map[uint64]pulledFor       `json:",omitempty"`
	Events []ledger.Event             `json:",omitempty"`
}

type stock struct {
	file string
	log  *Store
	line sync.Mutex

	mu    sync.Mutex
	kept  stocked
	book  engine.Pulled
	items map[string]engine.Item
	hub   uint64
	fresh uint64
	asked time.Time
	old   atomic.Bool
}

func readStock(path string) (kept stocked, err error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return kept, nil
	}
	if err == nil {
		err = json.Unmarshal(data, &kept)
	}
	return kept, err
}

func (f *Factory) stockOf(j *joined) (*stock, error) {
	st := &stock{file: f.runtime(stockFile), items: map[string]engine.Item{}}
	kept, err := readStock(st.file)
	if err == nil && kept.Server == j.Server && kept.Name == j.Name {
		err = st.holds(kept)
	}
	if err != nil || st.kept.Name == "" {
		st.kept, st.items, st.book = stocked{Server: j.Server, Name: j.Name}, map[string]engine.Item{}, engine.Pulled{}
	}
	for _, of := range []*map[string]uint64{&st.kept.At, &st.kept.Read} {
		if *of == nil {
			*of = map[string]uint64{}
		}
	}
	if st.book.Applied.Sets == nil {
		st.book.Applied.Sets = map[string]*engine.Set{}
	}
	if st.kept.Sets == nil {
		st.kept.Sets = map[string]fields{}
	}
	if st.kept.Items == nil {
		st.kept.Items = map[string]json.RawMessage{}
	}
	if st.kept.For == nil {
		st.kept.For = map[uint64]pulledFor{}
	}
	if st.log, err = pulledStore(); err != nil {
		return nil, err
	}
	if _, err = st.log.db.Exec("DROP TRIGGER events_kept"); err == nil {
		err = st.log.puts(st.kept.Events)
	}
	if err != nil {
		st.log.Close()
		return nil, err
	}
	st.kept.Events = nil
	return st, nil
}

func (st *stock) holds(kept stocked) error {
	p := newPull(context.Background(), client.SignIn{}, kept.Name)
	if kept.Rule != nil {
		if err := p.rules(kept.Rule); err != nil {
			return err
		}
		for _, row := range kept.Sets {
			if err := p.takesSet(row); err != nil {
				return err
			}
		}
	}
	for id, text := range kept.Items {
		it, err := engine.ReadItem(text)
		if err != nil {
			return err
		}
		st.items[id] = it
	}
	st.kept, st.book = kept, p.book
	return nil
}

func (st *stock) pulled() engine.Pulled {
	p := st.book
	p.Head = ledger.Event{Sequence: st.kept.Head.Sequence, Hash: st.kept.Head.Hash}
	p.Applied.Sets = maps.Clone(p.Applied.Sets)
	p.Items = slices.SortedFunc(maps.Values(st.items), func(a, b engine.Item) int {
		return cmp.Or(a.Raised.At.Compare(b.Raised.At), cmp.Compare(a.ID, b.ID))
	})
	return p
}

func (st *stock) writes() error {
	kept := st.kept
	var err error
	if kept.Events, err = st.log.Read(0); err != nil {
		return err
	}
	data, err := json.Marshal(kept)
	if err != nil {
		return err
	}
	return replaceFile(st.file, string(data))
}

func (st *stock) pull(ctx context.Context, s client.SignIn) *pull {
	p := newPull(ctx, s, st.kept.Name)
	st.mu.Lock()
	defer st.mu.Unlock()
	p.book.Applied.Sets, p.sets = maps.Clone(st.book.Applied.Sets), maps.Clone(st.kept.Sets)
	return p
}

func (st *stock) ready(event uint64) bool {
	st.mu.Lock()
	defer st.mu.Unlock()
	_, is := st.kept.For[event]
	return is
}

func (st *stock) reaches(event uint64) bool {
	st.mu.Lock()
	defer st.mu.Unlock()
	return event <= st.hub
}

func (f *Factory) log() *Store {
	if st := f.stock.Load(); st != nil {
		return st.log
	}
	return f.store
}

func (f *Factory) knows(head cloud.Head) bool {
	if st := f.stock.Load(); st != nil {
		st.mu.Lock()
		defer st.mu.Unlock()
		return head.Sequence != 0 && head.Sequence <= st.kept.Head.Sequence
	}
	return f.store.holds(head.Sequence, head.Hash)
}

func (f *Factory) opensStock(host string) error {
	j, err := f.joined()
	if err != nil {
		return err
	}
	if j == nil {
		j = &joined{}
	}
	st, err := f.stockOf(j)
	if err != nil {
		return err
	}
	f.logs = append(f.logs, st.log)
	f.stock.Store(st)
	f.Book = st.pulled().Over(f.store, host, time.Now)
	return nil
}

func ruled(root string) (*Factory, engine.Applied, error) {
	f, _, applied, err := withoutState(root)
	if !errors.As(err, new(NotWhole)) {
		return f, applied, err
	}
	f = newFactory(root)
	j, unread := f.joined()
	if j == nil || unread != nil {
		return nil, applied, cmp.Or(unread, err)
	}
	st, unread := f.stockOf(j)
	if unread != nil {
		return nil, applied, unread
	}
	f, err = f.opened(st.log, func(f *Factory, host string) error {
		if st.book.Applied.Current == "" {
			return err
		}
		f.stock.Store(st)
		f.Book = st.pulled().Over(f.store, host, time.Now)
		return nil
	})
	return f, st.book.Applied, err
}

func (st *stock) exceptions(p *pull) ([]ledger.Event, error) {
	st.mu.Lock()
	from := st.kept.Read[exceptionsFolder]
	st.mu.Unlock()
	return p.eventsOf("the exceptions of "+p.name, askedFor{Where: did(ofExceptions...)}, ledger.Span{From: from + 1, To: math.MaxInt64})
}

func (f *Factory) hearsExceptions(ctx context.Context) error {
	st := f.stock.Load()
	if st == nil {
		return nil
	}
	s, err := client.SignedIn(st.kept.Server)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, answering)
	defer cancel()
	p := st.pull(ctx, s)
	if err := p.applied(); err != nil {
		return err
	}
	events, err := st.exceptions(p)
	if err != nil {
		return err
	}
	return st.log.puts(events)
}

func (f *Factory) suppliesStock(ctx context.Context) error {
	st := f.stock.Load()
	if st.book.Applied.Current != "" {
		return nil
	}
	j, err := f.joined()
	if j == nil || err != nil {
		return err
	}
	s, err := client.SignedIn(j.Server)
	if err != nil {
		return err
	}
	p := st.pull(ctx, s)
	err = p.applied()
	if lacksQuestions(ctx, s, j.Name, err) {
		return f.readsWhole(ctx, s, j)
	}
	if err != nil {
		return err
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	return errors.Join(st.takes(p, got{}), f.gives(st))
}

type got struct {
	items  []engine.Item
	events []ledger.Event
	read   map[string]uint64
	lease  uint64
	what   pulledFor
}

func (st *stock) takes(p *pull, g got) error {
	if p.head >= st.kept.Head.Sequence {
		if p.rule != nil {
			sets := st.book.Applied.Sets
			st.book, st.kept.Rule = p.book, p.rule
			maps.Copy(st.book.Applied.Sets, sets)
		}
		st.kept.Head = cloud.Head{Sequence: p.head, Hash: p.hash}
	}
	maps.Copy(st.book.Applied.Sets, p.book.Applied.Sets)
	maps.Copy(st.kept.Sets, p.sets)
	for _, it := range g.items {
		if p.head < st.kept.At[it.ID] {
			continue
		}
		text, err := engine.WriteItem(it)
		if err != nil {
			return err
		}
		st.items[it.ID], st.kept.Items[it.ID], st.kept.At[it.ID] = it, text, p.head
	}
	if err := st.log.puts(g.events); err != nil {
		return err
	}
	for id, to := range g.read {
		st.kept.Read[id] = max(st.kept.Read[id], to)
	}
	if g.lease != 0 {
		st.kept.For[g.lease] = g.what
	}
	return nil
}

func (f *Factory) gives(st *stock) error {
	if f.stock.Load() != st {
		return nil
	}
	f.Book.Takes(st.pulled())
	return st.writes()
}

func (st *stock) newEvents(p *pull, id string) ([]ledger.Event, error) {
	st.mu.Lock()
	from := st.kept.Read[id]
	st.mu.Unlock()
	if from >= p.head {
		return nil, nil
	}
	return p.eventsOf("the events of "+id, askedFor{Where: map[string]any{"item": id}}, ledger.Span{From: from + 1, To: math.MaxInt64})
}

func namedBy(it engine.Item, events []ledger.Event) (ids []string) {
	add := func(all ...string) {
		for _, id := range all {
			if anID.MatchString(id) && id != it.ID && !slices.Contains(ids, id) {
				ids = append(ids, id)
			}
		}
	}
	add(it.Refers()...)
	for _, e := range events {
		if e.Subject != it.ID || e.Operation != engine.OpCreated && e.Operation != engine.OpTried {
			continue
		}
		var c engine.Created
		if json.Unmarshal([]byte(e.Evidence), &c) == nil {
			for _, carried := range c.Carries {
				add(carried.Item)
			}
		}
	}
	return ids
}

func (f *Factory) forLease(ctx context.Context, st *stock, s client.SignIn, l cloud.Lease) error {
	st.line.Lock()
	defer st.line.Unlock()
	p := st.pull(ctx, s)
	started, err := p.records([]uint64{l.Event})
	if err != nil {
		return err
	}
	id := started[0].Subject
	g := got{lease: l.Event, what: pulledFor{Item: id}, read: map[string]uint64{}}
	if err := p.applied(); err != nil {
		return err
	}
	if g.items, err = p.items([]string{id}, true); err != nil {
		return err
	}
	it := g.items[0]
	if g.events, err = st.newEvents(p, id); err != nil {
		return err
	}
	g.read[id] = p.head
	old, err := st.log.about(id)
	if err != nil {
		return err
	}
	ids := namedBy(it, slices.Concat(old, g.events))
	versions := []string{it.Version}
	p.book.Items = g.items
	for _, a := range p.book.Book(time.Now).Begun(func(a engine.Action) bool { return carriedBy(a, l) }) {
		versions = append(versions, a.Version)
		if err := p.getsSets(versions); err != nil {
			return err
		}
		if b := a.Backlog; b != nil {
			for _, some := range [][]string{b.Ready, b.Dependent, b.OnHold, b.Stopped, b.Finished} {
				ids = append(ids, some...)
			}
		}
		if a.Request != nil {
			for _, word := range words.FindAllString(a.Request.Reason, -1) {
				if anID.MatchString(word) {
					ids = append(ids, word)
				}
			}
		}
		if a.Gate == engine.ReviewGate {
			dealt, err := p.dealt(p.book.Applied.Sets[a.Version].Actions.Dealt)
			if err != nil {
				return err
			}
			g.aside(dealt)
		}
	}
	if err := p.getsSets(versions); err != nil {
		return err
	}
	slices.Sort(ids)
	ids = slices.DeleteFunc(slices.Compact(ids), func(other string) bool { return other == id })
	others, err := p.items(ids, false)
	if err != nil {
		return err
	}
	for _, a := range p.book.Book(time.Now).Begun(func(a engine.Action) bool { return carriedBy(a, l) && a.Request != nil }) {
		carriers, err := p.carriers(words.FindAllString(a.Request.Reason, -1), slices.Concat(g.items, others))
		if err != nil {
			return err
		}
		g.aside(carriers)
	}
	g.items, g.what.Items = append(g.items, others...), ids
	st.mu.Lock()
	defer st.mu.Unlock()
	if err := st.takes(p, g); err != nil {
		return err
	}
	return f.gives(st)
}

func (g *got) aside(events []ledger.Event) {
	g.events = append(g.events, events...)
	for _, e := range events {
		g.what.Events = append(g.what.Events, e.Sequence)
	}
}

func did(operations ...string) map[string]any {
	var names []string
	for _, o := range operations {
		names = append(names, strings.TrimPrefix(o, "engine."))
	}
	return map[string]any{"did": names}
}

func (p *pull) dealt(n int) (events []ledger.Event, err error) {
	what := "the last answered actions of " + p.name
	w := askedFor{Where: did(engine.OpReplied, engine.OpTakenBack, engine.OpMoved, engine.OpRequested, engine.OpDeclined, engine.OpReworded)}
	for to := p.head; to != 0 && n != 0; {
		notes, err := p.notes(what, w, ledger.Span{To: to, Newest: true}, max(n, aTime))
		if err != nil || len(notes) == 0 {
			return events, err
		}
		var numbers []uint64
		for _, note := range slices.Backward(notes) {
			numbers = append(numbers, note.ID)
		}
		some, err := p.records(numbers)
		if err != nil {
			return nil, err
		}
		var asked []uint64
		for _, e := range some {
			if id := engine.AnswerTo(e); id != 0 {
				asked = append(asked, id)
			}
		}
		slices.Sort(asked)
		asks, err := p.records(slices.Compact(asked))
		if err != nil {
			return nil, err
		}
		events = slices.Concat(asks, some, events)
		slices.SortStableFunc(events, func(a, b ledger.Event) int { return cmp.Compare(a.Sequence, b.Sequence) })
		given, err := engine.Dealt(events, n)
		if err != nil || len(given) == n {
			return events, err
		}
		to = numbers[0] - 1
	}
	return events, nil
}

func (p *pull) carriers(named []string, items []engine.Item) (events []ledger.Event, err error) {
	tells := did(engine.OpCreated, engine.OpFinished)
	read := func(tasks []string) error {
		if len(tasks) == 0 {
			return nil
		}
		tells["item"] = tasks
		some, err := p.eventsOf("which tasks carried what the reason names", askedFor{Where: tells}, ledger.Span{To: math.MaxInt64})
		events = append(events, some...)
		return err
	}
	var tasks []string
	open := map[string]time.Time{}
	for _, it := range items {
		switch {
		case !slices.Contains(named, it.ID):
		case it.Task != "":
			tasks = append(tasks, it.Task)
		default:
			open[it.ID] = it.Raised.At
		}
	}
	slices.Sort(tasks)
	if err := read(slices.Compact(tasks)); err != nil || len(open) == 0 {
		return events, err
	}
	mayCarry := func(since time.Time) bool {
		for _, at := range open {
			if !since.Before(at.Truncate(time.Second)) {
				return true
			}
		}
		return false
	}
	what := "the tasks of " + p.name
	for skip := 0; ; {
		page, err := p.page(what, "releases", askedFor{Order: []string{"-since"}, Give: []string{"id", "since"}, Skip: skip, Most: aTime})
		if err != nil {
			return nil, err
		}
		var some []string
		var last time.Time
		for _, row := range page.Rows {
			var r struct {
				ID    string
				Since time.Time
			}
			if err := json.Unmarshal(row, &r); err != nil {
				return nil, p.lost(what, err)
			}
			last = r.Since
			if mayCarry(r.Since) && !slices.Contains(tasks, r.ID) {
				some = append(some, r.ID)
			}
		}
		if err := read(some); err != nil {
			return nil, err
		}
		for id := range open {
			for _, e := range events {
				carries, err := carriedIn(e)
				if err != nil {
					return nil, p.lost(what, err)
				}
				if at, err := time.Parse(time.RFC3339Nano, e.At); err == nil && at.After(open[id]) && slices.Contains(carries, id) {
					open[id] = at
				}
			}
		}
		if skip = page.Next; skip == 0 || !mayCarry(last) {
			return events, nil
		}
	}
}

func (f *Factory) refreshes(ctx context.Context, st *stock, s client.SignIn, head cloud.Head, leases []uint64) error {
	if !st.line.TryLock() {
		return nil
	}
	defer st.line.Unlock()
	st.mu.Lock()
	st.hub = head.Sequence
	due := head.Sequence != st.fresh && time.Since(st.asked) >= f.stale
	if due {
		st.asked = time.Now()
	}
	st.mu.Unlock()
	if !due {
		return nil
	}
	var roots, leased []string
	st.mu.Lock()
	for event, l := range st.kept.For {
		if slices.Contains(leases, event) {
			leased = append(leased, l.Item)
		}
	}
	st.mu.Unlock()
	found, _ := os.ReadDir(f.runtime("work"))
	for _, dir := range found {
		if anID.MatchString(dir.Name()) {
			roots = append(roots, dir.Name())
		}
	}
	slices.Sort(leased)
	leased = slices.Compact(leased)
	roots = append(roots, leased...)
	slices.Sort(roots)
	roots = slices.Compact(roots)
	p := st.pull(ctx, s)
	err := p.applied()
	g := got{read: map[string]uint64{}}
	if err == nil {
		g.items, err = p.items(roots, false)
	}
	kept, unread := f.keptExceptions()
	err = errors.Join(err, unread)
	if err == nil && len(kept) != 0 {
		g.events, err = st.exceptions(p)
		g.read[exceptionsFolder] = p.head
	}
	var more []string
	for _, it := range g.items {
		if err == nil && slices.Contains(leased, it.ID) {
			var some []ledger.Event
			some, err = st.newEvents(p, it.ID)
			g.events, g.read[it.ID] = append(g.events, some...), p.head
		}
		if err == nil {
			err = p.getsSets([]string{it.Version})
		}
		var old []ledger.Event
		if err == nil {
			old, err = st.log.about(it.ID)
		}
		for _, id := range namedBy(it, old) {
			if !slices.Contains(roots, id) && !slices.Contains(more, id) {
				more = append(more, id)
			}
		}
	}
	if err == nil {
		var others []engine.Item
		others, err = p.items(more, false)
		g.items = append(g.items, others...)
	}
	if err != nil {
		return err
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	if err := st.takes(p, g); err != nil {
		return err
	}
	st.fresh = p.head
	if len(kept) == 0 {
		delete(st.kept.Read, exceptionsFolder)
	}
	return errors.Join(st.drops(append(roots, more...), leases), f.gives(st))
}

func (st *stock) drops(keep []string, leases []uint64) error {
	var events []uint64
	sets := map[string]bool{st.book.Applied.Current: true}
	for event, l := range st.kept.For {
		if !slices.Contains(leases, event) {
			delete(st.kept.For, event)
			continue
		}
		keep, events = append(append(keep, l.Item), l.Items...), append(events, l.Events...)
	}
	if _, asked := st.kept.Read[exceptionsFolder]; asked {
		for _, operation := range ofExceptions {
			of, err := st.log.did(operation, 0)
			if err != nil {
				return err
			}
			for _, e := range of {
				events = append(events, e.Sequence)
			}
		}
	}
	for id := range st.items {
		if !slices.Contains(keep, id) {
			delete(st.items, id)
			delete(st.kept.Items, id)
			delete(st.kept.At, id)
			delete(st.kept.Read, id)
			continue
		}
		sets[st.items[id].Version] = true
	}
	for version := range st.kept.Sets {
		if !sets[version] {
			delete(st.kept.Sets, version)
			delete(st.book.Applied.Sets, version)
		}
	}
	kept, err := json.Marshal(slices.Collect(maps.Keys(st.kept.Read)))
	if err != nil {
		return err
	}
	aside, err := json.Marshal(append(events, 0))
	if err != nil {
		return err
	}
	if _, err := st.log.db.Exec("DELETE FROM events WHERE json_extract(event, '$.Subject') NOT IN (SELECT value FROM json_each(?)) AND sequence NOT IN (SELECT value FROM json_each(?))", string(kept), string(aside)); err != nil {
		return fmt.Errorf("what is not needed any more stays in %s: %w", st.file, err)
	}
	return nil
}
