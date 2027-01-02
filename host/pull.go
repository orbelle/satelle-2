package host

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/cloud/client"
	"github.com/orbelle/satelle/v2/cloud/query"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/ledger"
	"github.com/orbelle/satelle/v2/staff"
)

type NotWhole struct{ What, Factory string }

func (n NotWhole) Error() string {
	return fmt.Sprintf("%s needs the whole ledger of the factory %s, which this machine does not hold, and nothing was changed: satelle join --as lead fetches it", cmp.Or(n.What, "this"), n.Factory)
}

func (f *Factory) lacksLedger() error {
	j, err := f.joined()
	if j == nil || err != nil {
		return err
	}
	return NotWhole{Factory: j.Name}
}

func (f *Factory) lacksPart() error {
	whole, err := f.store.whole()
	if whole || err != nil {
		return err
	}
	last, err := f.store.last()
	err = cmp.Or(err, f.lacksLedger())
	if err == nil && last != 0 {
		err = NotWhole{Factory: filepath.Base(f.Root)}
	}
	return err
}

func onlyWhole(read func(f *Factory, host string) error) func(f *Factory, host string) error {
	return func(f *Factory, host string) error {
		if err := f.lacksPart(); err != nil {
			return err
		}
		return read(f, host)
	}
}

type pull struct {
	asker
	book engine.Pulled
	rule fields
	sets map[string]fields
}

func newPull(ctx context.Context, s client.SignIn, name string) *pull {
	return &pull{asker: asker{ctx: ctx, s: s, name: name}, sets: map[string]fields{}}
}

var anID = regexp.MustCompile(`^[a-z]{3}_[0-9a-zA-Z]+$`)

func pulledStore() (*Store, error) {
	db, err := sql.Open("sqlite", "")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(schema); err != nil {
		db.Close()
		return nil, err
	}
	return &Store{db: db}, nil
}

func (s *Store) puts(events []ledger.Event) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, e := range events {
		text, err := json.Marshal(e)
		if err == nil {
			_, err = tx.Exec("INSERT OR IGNORE INTO events (sequence, event) VALUES (?, ?)", int64(e.Sequence), string(text))
		}
		if err != nil {
			return err
		}
	}
	return tx.Commit()
}

func Pull(ctx context.Context, root string, words []string) (*Factory, error) {
	f := newFactory(root)
	j, err := f.joined()
	if err != nil {
		return nil, err
	}
	if j == nil {
		return nil, errNotJoined
	}
	s, err := client.SignedIn(j.Server)
	if err != nil {
		return nil, err
	}
	store, err := pulledStore()
	if err != nil {
		return nil, err
	}
	f.pull = newPull(ctx, s, j.Name)
	return f.opened(store, func(f *Factory, _ string) error {
		if err := f.pull.applied(); err != nil {
			return err
		}
		_, item, _, err := f.inside()
		if err != nil {
			return untold(err)
		}
		ids := []string{item}
		for _, word := range words {
			if !slices.Contains(ids, word) && anID.MatchString(word) {
				ids = append(ids, word)
			}
		}
		if item == "" {
			ids = ids[1:]
		}
		return f.pullItems(ids, false)
	})
}

func (f *Factory) Whole(what string) error {
	if f.pull == nil {
		return nil
	}
	return NotWhole{what, f.pull.name}
}

func (p *pull) applied() error {
	what := "what is applied in " + p.name
	rows, err := p.rows(what, "applied", askedFor{})
	if err == nil && len(rows) != 1 {
		err = p.lost(what, errors.New("the answer says nothing of it"))
	}
	if err == nil {
		err = p.whole(what, "applied", rows)
	}
	if err == nil {
		err = p.rules(rows[0])
	}
	if err != nil && !errors.Is(err, errNothingApplied) {
		err = p.lost(what, err)
	}
	if err != nil {
		return err
	}
	return p.getsSets([]string{p.book.Applied.Current})
}

func (p *pull) rules(row fields) error {
	var version, maker string
	var brought engine.Brought
	var running struct {
		Taken  bool
		Values []engine.RunningValue
	}
	var members []staff.Member
	var out map[string]bool
	p.book.Limits, p.book.Probes = nil, nil
	for name, into := range map[string]any{"version": &version, "maker": &maker, "brought": &brought, "running": &running, "members": &members, "out": &out, "limits": &p.book.Limits, "probes": &p.book.Probes} {
		if given := row[name]; given != nil {
			if err := json.Unmarshal(given, into); err != nil {
				return err
			}
		}
	}
	if version == "" {
		return errNothingApplied
	}
	if out == nil {
		out = map[string]bool{}
	}
	sets := p.book.Applied.Sets
	if sets == nil {
		sets = map[string]*engine.Set{}
	}
	p.book.Applied = engine.Applied{Current: version, Sets: sets, Brought: map[string]engine.Brought{version: brought}, Members: members, Out: out, Maker: maker, Running: engine.RunningOf(running.Taken, running.Values)}
	p.book.Removed, p.rule = map[string]string{}, row
	return nil
}

func (p *pull) takesSet(row fields) error {
	var id string
	var set engine.Set
	if err := errors.Join(json.Unmarshal(row["id"], &id), json.Unmarshal(row["set"], &set), json.Unmarshal(row["commit"], &set.Commit)); err != nil {
		return err
	}
	p.book.Applied.Sets[id], p.sets[id] = &set, row
	return nil
}

func (p *pull) getsSets(versions []string) error {
	var ask []string
	for _, version := range versions {
		if p.book.Applied.Sets[version] == nil && !slices.Contains(ask, version) {
			ask = append(ask, version)
		}
	}
	if len(ask) == 0 {
		return nil
	}
	what := "the workflows " + strings.Join(ask, ", ")
	rows, err := p.each(what, query.Versions, ask)
	if err != nil {
		return err
	}
	for _, row := range rows {
		if err := p.takesSet(row); err != nil {
			return p.lost(what, err)
		}
	}
	for _, version := range ask {
		if p.book.Applied.Sets[version] == nil {
			return p.lost(what, errors.New("the answer lacks "+version))
		}
	}
	return nil
}

func (f *Factory) pullItems(ids []string, named bool) error {
	p := f.pull
	items, err := p.items(ids, named)
	if err != nil {
		return err
	}
	var versions, more []string
	for _, it := range items {
		versions = append(versions, it.Version)
	}
	if err := p.getsSets(versions); err != nil {
		return err
	}
	for _, it := range items {
		for _, id := range it.Stories {
			if !slices.Contains(ids, id) && !slices.Contains(more, id) {
				more = append(more, id)
			}
		}
	}
	linked, err := p.items(more, true)
	if err != nil {
		return err
	}
	p.book.Items = append(items, linked...)
	f.rebuilds()
	return nil
}

func (f *Factory) rebuilds() {
	f.pull.book.Head.Sequence, f.pull.book.Head.Hash = f.pull.head, f.pull.hash
	f.Book = f.pull.book.Book(time.Now)
}

func storiesSaid(ids []string) string {
	if len(ids) == 1 {
		return "the story " + ids[0]
	}
	return "the stories " + strings.Join(ids, ", ")
}

func (p *pull) items(ids []string, named bool) (items []engine.Item, err error) {
	for some := range slices.Chunk(ids, atOnce) {
		rows, err := p.each(storiesSaid(some), "item", some)
		if err != nil {
			return nil, err
		}
		var found []string
		for _, row := range rows {
			it, err := engine.ReadItem(row["state"])
			if err != nil {
				return nil, p.lost(storiesSaid(some), err)
			}
			items, found = append(items, it), append(found, it.ID)
		}
		if lacks := slices.DeleteFunc(slices.Clone(some), func(id string) bool { return slices.Contains(found, id) }); named && len(lacks) != 0 {
			return nil, p.lost(storiesSaid(lacks), errors.New("the answer lacks it"))
		}
	}
	return items, nil
}

func (p *pull) eventsOf(what string, w askedFor, span ledger.Span) ([]ledger.Event, error) {
	notes, err := p.notes(what, w, span, 0)
	if err != nil {
		return nil, err
	}
	var numbers []uint64
	for _, n := range notes {
		numbers = append(numbers, n.ID)
	}
	return p.records(numbers)
}

func (f *Factory) pullEvents(what string, w askedFor, span ledger.Span) error {
	events, err := f.pull.eventsOf(what, w, span)
	if err != nil {
		return err
	}
	return f.store.puts(events)
}

func (f *Factory) pullRecords(numbers []uint64) error {
	events, err := f.pull.records(numbers)
	if err != nil {
		return err
	}
	return f.store.puts(events)
}

func (f *Factory) pullLedger() error {
	last, err := f.store.last()
	if err != nil {
		return err
	}
	for hash := ""; last < f.pull.head; {
		var numbers []uint64
		for n := last + 1; n <= min(last+atOnce, f.pull.head); n++ {
			numbers = append(numbers, n)
		}
		events, err := f.pull.records(numbers)
		if err == nil {
			err = ledger.Continue(last, hash, events)
		}
		if err == nil {
			err = f.store.puts(events)
		}
		if err != nil {
			return err
		}
		last, hash = ledger.Head(events)
	}
	return nil
}

func (f *Factory) pullLog(ids ...string) error {
	for _, id := range ids {
		what := "the events of " + id
		of := askedFor{Where: map[string]any{"item": id}}
		if err := f.pullEvents(what, of, ledger.Span{To: math.MaxInt64}); err != nil {
			return err
		}
		born, _, err := f.Book.Born(id)
		if err != nil {
			return err
		}
		for _, story := range born.Stories {
			first, err := f.pull.notes("the first event of "+story, askedFor{Where: map[string]any{"item": story}}, ledger.Span{To: math.MaxInt64}, 1)
			if err == nil && len(first) != 0 {
				err = f.pullRecords([]uint64{first[0].ID})
			}
			if err != nil {
				return err
			}
		}
	}
	return nil
}

type Listed struct {
	ID          string
	Title       string
	Workflow    string
	Step        string
	Ended       bool
	Category    string
	Tags        []string
	Repository  string
	Branch      *engine.Chosen
	Queue       string
	Carries     []string
	Commit      string
	Trial       *engine.Trial
	Source      string
	SourceName  string `json:"source_name"`
	SourceLink  string `json:"source_link"`
	From        []string
	Stories     []engine.Linked
	NewMessages int `json:"new_messages"`
	Process     bool
	Became      string
}

func (f *Factory) Listed() (list []Listed, pulled bool, err error) {
	p := f.pull
	if p == nil {
		return nil, false, nil
	}
	what := "the stories of " + p.name
	rows, err := p.rows(what, "items", askedFor{})
	if err == nil {
		err = p.whole(what, "items", rows)
	}
	if err != nil {
		return nil, true, err
	}
	var ids []string
	for _, row := range rows {
		var l Listed
		data, err := json.Marshal(row)
		if err == nil {
			err = json.Unmarshal(data, &l)
		}
		if err != nil {
			return nil, true, p.lost(what, err)
		}
		list, ids = append(list, l), append(ids, l.ID)
	}
	all, err := (&rights{f: f}).all(p.book.Applied)
	if err == nil && !all {
		err = f.pullItems(ids, true)
	}
	return list, true, err
}

type servedStatus struct {
	query.Status
	Exceptions []engine.Exception
}

func (f *Factory) servedStatus() (s servedStatus, err error) {
	p, what := f.pull, "the status of "+f.pull.name
	rows, err := p.rows(what, "status", askedFor{})
	if err == nil && len(rows) != 1 {
		err = p.lost(what, errors.New("the answer says nothing of it"))
	}
	if err == nil {
		err = p.whole(what, "status", rows)
	}
	if err != nil {
		return s, err
	}
	named := fields{}
	for name, value := range rows[0] {
		named[strings.ReplaceAll(name, "_", "")] = value
	}
	data, err := json.Marshal(named)
	if err == nil {
		err = json.Unmarshal(data, &s)
	}
	if err != nil {
		return s, p.lost(what, err)
	}
	s.Titles = map[string]string{}
	for _, lines := range []*[]Line{&s.Runs, &s.Places, &s.Waits, &s.Person, &s.Orchestrator, &s.OnHold, &s.Queues} {
		if *lines == nil {
			*lines = []Line{}
		}
	}
	if s.Load == nil {
		s.Load = []Load{}
	}
	s.calls()
	return s, nil
}

func (f *Factory) Next(it engine.Item) (next *engine.Still, err error) {
	if f.pull == nil {
		f.Book.View(func(applied engine.Applied, state engine.State) {
			next = engine.ProgressOf(applied, state, time.Now()).Of(it.ID)
		})
		return next, nil
	}
	if it.Ended {
		return nil, nil
	}
	s, err := f.servedStatus()
	return s.Progress.Of(it.ID), err
}

func (f *Factory) pullStatus() (servedStatus, error) {
	s, err := f.servedStatus()
	if err != nil {
		return s, err
	}
	var judged []string
	for _, l := range s.Person {
		if l.Item != "" && l.Gate != "" && !slices.Contains(judged, l.Item) {
			judged = append(judged, l.Item)
		}
	}
	if err := f.pullItems(judged, true); err != nil {
		return s, err
	}
	return s, f.pullLog(judged...)
}

func (s *servedStatus) calls() {
	of := map[string]engine.Call{}
	for _, l := range slices.Concat(s.Person, s.Orchestrator) {
		if l.Question != nil {
			of[l.Item] = *l.Question
		} else if l.Action != nil {
			of[l.Item] = l.Action.Call
		}
	}
	for _, a := range s.Actions {
		of[a.Item] = a.Call
	}
	for _, v := range s.Views {
		for i, e := range v.Entries {
			if call, asks := of[e.ID]; asks && e.ID != "" {
				v.Entries[i].Call = &engine.OpenCall{Call: call}
			}
		}
	}
}

func (f *Factory) pullExceptions() error {
	kept, err := f.keptExceptions()
	if err != nil || len(kept) == 0 {
		return err
	}
	did := askedFor{Where: map[string]any{"did": []string{engine.OpExceptionBegun, engine.OpExceptionRan, engine.OpExceptionEnded}}}
	return f.pullEvents("the exceptions of "+f.pull.name, did, ledger.Span{To: math.MaxInt64})
}
