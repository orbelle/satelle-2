package store

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/ledger"
)

const (
	setsAtOnce = 64
	catchUp    = time.Second

	liveHead  = "SELECT sequence, hash, at, version, places, placed, worked, crowd, state, filled IS NOT NULL, coalesce(stopped, 0), coalesce(fault, ''), coalesce(program, '')"
	readsLive = liveHead + " FROM cloud.live WHERE factory = $1"
	asksLive  = liveHead + `, filled IS NOT NULL AND named IS NOT DISTINCT FROM sequence, coalesce((SELECT sequence FROM cloud.events WHERE factory = $1 ORDER BY sequence DESC LIMIT 1), 0) FROM cloud.live WHERE factory = $1`
	stuckLive = "SELECT count(*) OVER (), id, title, stopped, coalesce(fault, '') FROM cloud.live_items i WHERE factory = $1 AND stopped IS NOT NULL AND ($2::text[] IS NULL OR id = ANY($2)) AND %s ORDER BY stopped, place LIMIT 1"
	liveItem  = `SELECT i.id, i.place, i.open, i.asks, i.ended, coalesce(i.closed, 0), i.stands, i.flow, i.version, i.category, i.tags, i.title, i.repository, i.carrier, coalesce(i.revised, 0), i.worded,
		i.lands, i.homes, i.state, coalesce(i.stopped, 0), coalesce(i.fault, ''), coalesce(i.program, ''), coalesce(s.source, ''), s.looks->i.flow,
		(SELECT json_agg(json_build_object('Item', r.item, 'Event', r.event, 'ID', r.id, 'Base', r.base, 'Change', r.change, 'Paths', r.paths)) FROM cloud.live_revisions r WHERE r.factory = i.factory AND r.item = i.id)
		FROM cloud.live_items i LEFT JOIN cloud.live_sets s ON s.factory = i.factory AND s.version = i.version WHERE i.factory = $1 AND `
	liveNamed  = "i.id = ANY($2)"
	liveOpen   = "i.open"
	liveAsking = "i.asks"
	liveEnded  = "i.ended AND (i.entered >= $2 OR i.closed = (SELECT max(closed) FROM cloud.live_items WHERE factory = $1 AND ended))"

	putsLive = `INSERT INTO cloud.live AS l (factory, sequence, hash, at, version, places, placed, worked, crowd, state, written_by, stopped, fault, program, filled, named)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, CASE WHEN $15::boolean THEN clock_timestamp() END, $2)
		ON CONFLICT (factory) DO UPDATE SET (sequence, hash, at, version, places, placed, worked, crowd, written_by, stopped, fault, program, filled) =
		(excluded.sequence, excluded.hash, excluded.at, excluded.version, excluded.places, excluded.placed, excluded.worked, excluded.crowd, excluded.written_by, excluded.stopped, excluded.fault, excluded.program, coalesce(l.filled, excluded.filled)),
		named = CASE WHEN l.named = l.sequence THEN excluded.sequence ELSE l.named END,
		state = CASE WHEN excluded.state = '{}' THEN l.state ELSE l.state || excluded.state END`
	putsNames = "INSERT INTO cloud.live_events (factory, item, event) SELECT $1, * FROM unnest($2::text[], $3::bigint[]) ON CONFLICT DO NOTHING"
	namesPart = `INSERT INTO cloud.live_events (factory, item, event) SELECT e.factory, s.item, e.sequence FROM cloud.events e CROSS JOIN LATERAL (SELECT cloud.told(e.event)->>'Subject' AS item OFFSET 0) s
		WHERE e.factory = $1 AND e.sequence > $2 AND e.sequence <= $3 AND s.item <> '' AND octet_length(s.item) <= $4 ON CONFLICT DO NOTHING`
	mostName = 1000

	withoutText = `WITH lost AS MATERIALIZED (SELECT i.id, i.worded FROM cloud.live_items i CROSS JOIN LATERAL (SELECT event FROM cloud.events WHERE factory = $1 AND sequence = i.worded OFFSET 0) d
			WHERE i.factory = $1 AND i.worded > $2 AND i.worded <= $3 AND cloud.told(d.event)->>'Operation' = $4)
		SELECT e.event FROM lost CROSS JOIN LATERAL (SELECT event AS at FROM cloud.live_events WHERE factory = $1 AND item = lost.id AND event < lost.worded OFFSET 0) n
		CROSS JOIN LATERAL (SELECT event FROM cloud.events WHERE factory = $1 AND sequence = n.at OFFSET 0) e WHERE cloud.told(e.event)->>'Operation' = ANY($5) ORDER BY n.at`
	putsText = "UPDATE cloud.live_items i SET worded = t.event FROM unnest($2::text[], $3::bigint[]) t (item, event) WHERE i.factory = $1 AND i.id = t.item"

	putsItem = `INSERT INTO cloud.live_items AS i (factory, id, place, raised, open, asks, ended, finished, closed, stands, entered, flow, version, category, tags, title, repository, carrier, revision, revised, worded, first,
		work, task, schedule, alert, people, nothing, source, lands, homes, writers, state, event, written_by, stopped, fault, program, words)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18, $19, $20, $21, $22, $23, $24, $25, $26, $27, $28, $29, $30, $31, $32, $33, $34, $35, $36, $37, $38, coalesce($39::text, ''))
		ON CONFLICT (factory, id) DO UPDATE SET (raised, open, asks, ended, finished, closed, stands, entered, flow, version, category, tags, title, repository, carrier, revision, revised, worded, first,
		work, task, schedule, alert, people, nothing, source, lands, homes, writers, event, written_by, stopped, fault, program) =
		(excluded.raised, excluded.open, excluded.asks, excluded.ended, excluded.finished, excluded.closed, excluded.stands, excluded.entered, excluded.flow, excluded.version, excluded.category, excluded.tags, excluded.title, excluded.repository, excluded.carrier, excluded.revision, excluded.revised, excluded.worded, excluded.first,
		excluded.work, excluded.task, excluded.schedule, excluded.alert, excluded.people, excluded.nothing, excluded.source, excluded.lands, excluded.homes, excluded.writers, excluded.event, excluded.written_by, excluded.stopped, excluded.fault, excluded.program),
		words = coalesce($39::text, i.words), state = CASE WHEN excluded.state = '{}' THEN i.state ELSE i.state || excluded.state END`
	putsRevision = "INSERT INTO cloud.live_revisions (factory, item, event, id, base, change, paths) VALUES ($1, $2, $3, $4, $5, $6, $7) ON CONFLICT DO NOTHING"
	putsSchedule = "INSERT INTO cloud.live_schedules AS s (factory, name, state, event) VALUES ($1, $2, $3, $4) ON CONFLICT (factory, name) DO UPDATE SET (state, event) = (s.state || excluded.state, excluded.event)"
	putsSet      = "INSERT INTO cloud.live_sets (factory, version, event, source, looks) VALUES ($1, $2, $3, $4, $5) ON CONFLICT (factory, version) DO UPDATE SET (event, source, looks) = (excluded.event, excluded.source, excluded.looks)"
	marksLive    = "SAVEPOINT live"
	backToLive   = "ROLLBACK TO SAVEPOINT live"
)

type setAt struct {
	factory int64
	version string
	event   uint64
}

type liveSets struct {
	mu sync.Mutex
	of map[setAt]*engine.Set
}

func (s *liveSets) held(at setAt) *engine.Set {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.of[at]
}

func (s *liveSets) holds(at setAt, set *engine.Set) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.of == nil || len(s.of) >= setsAtOnce {
		s.of = map[setAt]*engine.Set{}
	}
	s.of[at] = set
}

type liveRows struct {
	ctx     context.Context
	tx      pgx.Tx
	factory int64
	sets    *liveSets
	read    map[string]bool
	ready   map[string]engine.LiveItem
	halter  string
	halters map[string]halt
	broke   error
}

type halt struct {
	event   uint64
	program string
}

func (r *liveRows) breaks(err error) error {
	r.broke = cmp.Or(r.broke, err)
	return err
}

func (r *liveRows) asks(b *pgx.Batch, which string, into *[]engine.LiveItem, args ...any) {
	args = append([]any{r.factory}, args...)
	if r.halters == nil {
		r.halters = map[string]halt{}
	}
	b.Queue(liveItem+which, args...).Query(func(rows pgx.Rows) (err error) {
		*into, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (engine.LiveItem, error) {
			it, program := engine.LiveItem{Item: &engine.Item{}}, ""
			err := row.Scan(&it.ID, &it.Place, &it.Open, &it.Asks, &it.Ended, &it.Closed, &it.Step, &it.Workflow, &it.Version, &it.Category, &it.Tags, &it.Title, &it.Repository, &it.Task, &it.Revised, &it.Text,
				&it.Lands, &it.Homes, (*[]byte)(&it.State), &it.Stopped, &it.Fault, &program, &it.Source, (*[]byte)(&it.Look), &it.Revisions)
			if len(it.Tags) == 0 {
				it.Tags = nil
			}
			r.halters[it.ID] = halt{it.Stopped, program}
			return it, err
		})
		return err
	})
}

func (r *liveRows) which(which string, args ...any) (all []engine.LiveItem, err error) {
	b := &pgx.Batch{}
	r.asks(b, which, &all, args...)
	return all, r.breaks(r.tx.SendBatch(r.ctx, b).Close())
}

func (r *liveRows) begins(ids []string, found *[]engine.LiveItem) (head engine.LiveHead, filled bool, err error) {
	r.halter = ""
	b := &pgx.Batch{}
	b.Queue(readsLive, r.factory).QueryRow(func(row pgx.Row) error {
		var state []byte
		err := row.Scan(&head.Sequence, &head.Hash, &head.At, &head.Version, &head.Places, &head.Placed, &head.Worked, &head.Crowd, &state, &filled, &head.Stopped, &head.Fault, &r.halter)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		head.State = state
		return err
	})
	if len(ids) != 0 {
		r.asks(b, liveNamed, found, ids)
	}
	b.Queue(marksLive)
	if err = r.breaks(r.tx.SendBatch(r.ctx, b).Close()); err != nil {
		return head, filled, err
	}
	r.read, r.ready = map[string]bool{}, map[string]engine.LiveItem{}
	for _, id := range ids {
		r.read[id] = true
	}
	for _, it := range *found {
		r.ready[it.ID] = it
	}
	return head, filled, nil
}

func (r *liveRows) Items(ids []string) (all []engine.LiveItem, err error) {
	var more []string
	for _, id := range ids {
		if it, there := r.ready[id]; there {
			all = append(all, it)
			delete(r.ready, id)
		} else if !r.read[id] {
			more = append(more, id)
		}
	}
	if len(more) == 0 {
		return all, nil
	}
	some, err := r.which(liveNamed, more)
	return append(all, some...), err
}

func (r *liveRows) Open() ([]engine.LiveItem, error) { return r.which(liveOpen) }

func (r *liveRows) Asking() ([]engine.LiveItem, error) { return r.which(liveAsking) }

func (r *liveRows) Ended(since time.Time) ([]engine.LiveItem, error) {
	return r.which(liveEnded, since)
}

func (r *liveRows) Sets(versions []string) (map[string]*engine.Set, error) {
	rows, err := r.tx.Query(r.ctx, "SELECT version, event FROM cloud.live_sets WHERE factory = $1 AND version = ANY($2)", r.factory, versions)
	if err != nil {
		return nil, r.breaks(err)
	}
	all, more := map[string]*engine.Set{}, []uint64(nil)
	at := setAt{factory: r.factory}
	if _, err := pgx.ForEachRow(rows, []any{&at.version, &at.event}, func() error {
		if set := r.sets.held(at); set != nil {
			all[at.version] = set
		} else {
			more = append(more, at.event)
		}
		return nil
	}); err != nil {
		return nil, r.breaks(err)
	}
	if len(more) == 0 {
		return all, nil
	}
	events, err := r.Events(more)
	for _, e := range events {
		set, version, err := engine.SetIn(e)
		if err != nil {
			return nil, err
		}
		all[version] = set
		r.sets.holds(setAt{r.factory, version, e.Sequence}, set)
	}
	return all, err
}

func (r *liveRows) Schedules(name string) (map[string]json.RawMessage, error) {
	rows, err := r.tx.Query(r.ctx, "SELECT name, state FROM cloud.live_schedules WHERE factory = $1 AND ($2 = '' OR name = $2)", r.factory, name)
	if err != nil {
		return nil, r.breaks(err)
	}
	all := map[string]json.RawMessage{}
	var state []byte
	_, err = pgx.ForEachRow(rows, []any{&name, &state}, func() error {
		all[name] = slices.Clone(state)
		return nil
	})
	return all, r.breaks(err)
}

func (r *liveRows) Events(sequences []uint64) ([]ledger.Event, error) {
	rows, err := r.tx.Query(r.ctx, "SELECT event FROM cloud.events WHERE factory = $1 AND sequence = ANY($2) ORDER BY sequence", r.factory, sequences)
	if err != nil {
		return nil, r.breaks(err)
	}
	all, err := pgx.CollectRows(rows, event)
	return all, r.breaks(err)
}

func number(n uint64) *int64 {
	if n == 0 {
		return nil
	}
	at := int64(n)
	return &at
}

func Source(it *engine.Item) string {
	of := it.Source(cloud.Means)
	return strings.Join(strings.Fields(of.Source+" "+of.Name+" "+of.Link), " ")
}

func AlertKey(service, mark string, notice bool) string {
	return fmt.Sprintf("%t %q %s", notice, mark, service)
}

func nameable(item string) bool { return item != "" && len(item) <= mostName }

func putsChange(factory int64, c engine.LiveChange, events []ledger.Event, halter string, halterOf func(engine.LiveItem) string, filled bool) *pgx.Batch {
	b := &pgx.Batch{}
	by := func(stopped uint64, fault, program string) (*int64, *string, *string) {
		if stopped == 0 {
			return nil, nil, nil
		}
		fault = text(fault)
		return number(stopped), &fault, &program
	}
	stopped, fault, stopper := by(c.Stopped, c.Fault, halter)
	b.Queue(putsLive, factory, int64(c.Sequence), c.Hash, c.At, text(c.Version), c.Places, c.Placed, int64(c.Worked), int64(c.Crowd), string(c.State), len(Schema), stopped, fault, stopper, filled)
	var names []string
	var numbers []int64
	for _, e := range events {
		if name := text(e.Subject); nameable(name) {
			names, numbers = append(names, name), append(numbers, int64(e.Sequence))
		}
	}
	if len(names) != 0 {
		b.Queue(putsNames, factory, names, numbers)
	}
	for _, set := range c.Sets {
		b.Queue(putsSet, factory, text(set.Version), int64(set.Event), text(set.Source), string(set.Looks))
	}
	for _, it := range c.Items {
		stopped, fault, stopper := by(it.Stopped, it.Fault, halterOf(it))
		schedule, alert, people := "", "", []string{}
		if it.Run != nil && !it.Run.Ended.IsZero() {
			schedule = it.Run.Schedule
		}
		if it.Alerts != nil && !it.Alerts.Question && it.Trial == nil {
			alert = AlertKey(it.Raised.By, it.Alerts.Mark, it.Alerts.Notice)
		}
		for _, name := range []string{it.Raised.By, it.Raised.For} {
			if it.RaisedBy(name) && !slices.Contains(people, name) {
				people = append(people, name)
			}
		}
		if it.Words != nil {
			words := text(*it.Words)
			it.Words = &words
		}
		b.Queue(putsItem, factory, it.ID, it.Place, it.Raised.At, it.Open, it.Asks, it.Ended, it.Finished(), number(it.Closed), text(it.Step), it.Entered, text(it.Workflow), text(it.Version), text(it.Category), texts(it.Tags), text(it.Title),
			text(it.Repository), text(it.Task), text(it.Revision.ID), number(it.Revised), int64(it.Text), instant(it.First), !it.IsTask() && it.Trial == nil, it.IsTask(), text(schedule), text(alert), texts(people), it.Run.Nothing(),
			text(strings.ToLower(Source(it.Item))), it.Lands, texts(it.Homes), texts(it.Contributors()), string(it.State), int64(c.Sequence), len(Schema), stopped, fault, stopper, it.Words)
	}
	for _, r := range c.Revisions {
		b.Queue(putsRevision, factory, r.Item, int64(r.Event), text(r.ID), text(r.Base), text(r.Change), texts(r.Paths))
	}
	for name, state := range c.Schedules {
		b.Queue(putsSchedule, factory, text(name), string(state), int64(c.Sequence))
	}
	return b
}

type refusal struct{ error }

func (r refusal) Unwrap() error { return r.error }

func refuses(err error) bool {
	var refused *pgconn.PgError
	return errors.As(err, &refused) && slices.Contains([]string{"22", "23", "54"}, refused.Code[:2])
}

type liveWriter struct {
	*liveRows
	program string
	filled  bool
}

func (w *liveWriter) works(head engine.LiveHead, again bool, events []ledger.Event, do func(l *engine.Live) error) (err error) {
	defer func() {
		if why := recover(); why != nil {
			err = refusal{fmt.Errorf("the rules broke off: %v", why)}
		}
	}()
	fails := func(err error) error {
		if w.broke != nil {
			return w.broke
		}
		return refusal{err}
	}
	l, err := engine.ResumeLive(head, w)
	if err != nil {
		return fails(err)
	}
	if again {
		l.Again()
	}
	if err := do(l); err != nil {
		return fails(err)
	}
	c, err := l.Changes()
	if err != nil {
		return fails(err)
	}
	halter := w.program
	if !again && c.Stopped == head.Stopped {
		halter = w.halter
	}
	if again {
		events = nil
	}
	b := putsChange(w.factory, c, events, halter, func(it engine.LiveItem) string {
		if was := w.halters[it.ID]; !again && was.event == it.Stopped {
			return was.program
		}
		return w.program
	}, w.filled)
	b.Queue(marksLive)
	if err := w.tx.SendBatch(w.ctx, b).Close(); refuses(err) {
		return refusal{err}
	} else if err != nil {
		return err
	}
	return nil
}

func (w *liveWriter) back() error {
	_, err := w.tx.Exec(w.ctx, backToLive)
	return err
}

func (w *liveWriter) next(again bool, e ledger.Event, do func(l *engine.Live) error) error {
	var found []engine.LiveItem
	head, _, err := w.begins([]string{e.Subject}, &found)
	if err != nil {
		return err
	}
	return w.works(head, again, []ledger.Event{e}, do)
}

func (w *liveWriter) one(again bool, e ledger.Event) (stopped bool, err error) {
	var why refusal
	err = w.next(again, e, func(l *engine.Live) error { return l.Follow(e) })
	if !errors.As(err, &why) {
		return false, err
	}
	if err := w.back(); err != nil {
		return true, err
	}
	return true, w.next(again, e, func(l *engine.Live) error { return l.Stops(e, why.Error()) })
}

func (w *liveWriter) follows(head engine.LiveHead, events []ledger.Event) error {
	var why refusal
	err := w.works(head, false, events, func(l *engine.Live) error {
		if err := l.Expects(events...); err != nil {
			return err
		}
		for _, e := range events {
			if err := l.Follow(e); err != nil {
				return err
			}
		}
		return nil
	})
	if !errors.As(err, &why) {
		return err
	}
	for _, e := range events {
		if err := w.back(); err != nil {
			return err
		}
		if _, err = w.one(false, e); errors.As(err, &why) {
			if err := w.back(); err != nil {
				return err
			}
			_, err := w.tx.Exec(w.ctx, "UPDATE cloud.live SET stopped = $2, fault = $3, program = $4 WHERE factory = $1", w.factory, int64(e.Sequence), text(why.Error()), w.program)
			return err
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func subjects(events []ledger.Event) (ids []string) {
	for _, e := range events {
		if e.Subject != "" && !slices.Contains(ids, e.Subject) {
			ids = append(ids, e.Subject)
		}
	}
	return ids
}

func halted(head engine.LiveHead, by, program string) bool {
	return head.Stopped == head.Sequence+1 && by == program
}

type liveBy struct {
	sets    liveSets
	program string
}

func (f *factory) live(ctx context.Context, fresh []ledger.Event) error {
	w := &liveWriter{liveRows: &liveRows{ctx: ctx, tx: f.tx, factory: f.id, sets: &f.by.sets}, program: f.by.program}
	_, err := w.takes(fresh, false)
	return err
}

func (w *liveWriter) takes(fresh []ledger.Event, filling bool) (more bool, err error) {
	var found []engine.LiveItem
	head, filled, err := w.begins(subjects(fresh), &found)
	if err != nil {
		return false, err
	}
	joins := head.Hash == "" && len(fresh) != 0 && fresh[0].Sequence == 1
	if !filled && !joins && !filling || halted(head, w.halter, w.program) {
		return false, nil
	}
	w.filled = joins
	if len(fresh) == 0 || fresh[0].Sequence > head.Sequence+1 {
		rows, err := w.tx.Query(w.ctx, "SELECT event FROM cloud.events WHERE factory = $1 AND sequence > $2 ORDER BY sequence LIMIT $3", w.factory, int64(head.Sequence), page+len(fresh))
		if err != nil {
			return false, err
		}
		if fresh, err = pgx.CollectRows(rows, event); err != nil {
			return false, err
		}
		if more = len(fresh) >= page; more {
			fresh = fresh[:page]
		}
	}
	if i := slices.IndexFunc(fresh, func(e ledger.Event) bool { return e.Sequence > head.Sequence }); i > 0 {
		fresh = fresh[i:]
	}
	if len(fresh) == 0 {
		return false, nil
	}
	return more, w.follows(head, fresh)
}

type Live struct {
	*liveRows
	engine.LiveHead
	Filled bool
	Last   uint64
	Broken []engine.LiveItem

	named bool
	stuck stuck
}

type stuck struct {
	Count int
	ID    string
	Title string
	Event uint64
	Fault string
}

func (l *Live) scan(row pgx.Row, more ...any) error {
	h := &l.LiveHead
	err := row.Scan(append([]any{&h.Sequence, &h.Hash, &h.At, &h.Version, &h.Places, &h.Placed, &h.Worked, &h.Crowd, (*[]byte)(&h.State), &l.Filled, &h.Stopped, &h.Fault, &l.halter}, more...)...)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	return err
}

func (l *Live) Behind() bool { return l.Sequence < l.Last }

func (l *Live) Ready() bool { return l.named }

func (l *Live) Lags() string {
	switch {
	case l.Behind() && l.Stopped == l.Sequence+1:
		return fmt.Sprintf("This list is behind: event %d cannot be worked in, and nothing after it is shown. %s", l.Stopped, l.Fault)
	case l.Behind():
		return fmt.Sprintf("This list is behind: the events from %d on are still being read.", l.Sequence+1)
	case l.stuck.Count != 0 || l.Stopped != 0:
		first, about, why := l.Stopped, "", l.Fault
		if l.stuck.Count != 0 && (first == 0 || l.stuck.Event < first) {
			first, about, why = l.stuck.Event, fmt.Sprintf(" %q is shown as it was before.", cmp.Or(l.stuck.Title, l.stuck.ID)), l.stuck.Fault
		}
		more := ""
		if l.stuck.Count > 1 {
			more = fmt.Sprintf(" %d stories are behind.", l.stuck.Count)
		}
		return fmt.Sprintf("This list is behind since event %d, which cannot be worked in.%s%s %s", first, about, more, why)
	}
	return ""
}

func (o *State) lives() *Live {
	return &Live{liveRows: &liveRows{ctx: o.ctx, tx: o.tx, factory: o.factory, sets: &o.server.by.sets}, Last: o.Head}
}

func (o *State) Live() (*Live, error) {
	l, b := o.lives(), &pgx.Batch{}
	b.Queue(readsLive, o.factory).QueryRow(func(row pgx.Row) error { return l.scan(row) })
	l.asks(b, "i.stopped IS NOT NULL", &l.Broken)
	err := o.tx.SendBatch(o.ctx, b).Close()
	for _, it := range l.Broken {
		if l.stuck.Count++; l.stuck.Event == 0 || it.Stopped < l.stuck.Event {
			l.stuck.ID, l.stuck.Title, l.stuck.Event, l.stuck.Fault = it.ID, it.Title, it.Stopped, it.Fault
		}
	}
	return l, err
}

func (s *Server) CatchUp(ctx context.Context, in Access) error {
	if in.id == 0 {
		return cloud.ErrNotFound
	}
	return s.CatchUpOf(ctx, in.id)
}

func (s *Server) CatchUpOf(ctx context.Context, factory int64) error {
	return s.by.catchesUpSoon(ctx, &s.turns, s.states, factory)
}

func (by *liveBy) catchesUpSoon(ctx context.Context, turns *turns, pool *pgxpool.Pool, factory int64) error {
	soon, cancel := context.WithTimeout(ctx, catchUp)
	defer cancel()
	err := by.underLock(soon, turns, pool, factory, func(w *liveWriter) error {
		_, err := w.takes(nil, false)
		return err
	})
	if soon.Err() != nil {
		return ctx.Err()
	}
	return err
}

func (s *Server) underLock(ctx context.Context, factory int64, do func(w *liveWriter) error) error {
	return s.by.underLock(ctx, &s.turns, s.states, factory, do)
}

func (by *liveBy) underLock(ctx context.Context, turns *turns, pool *pgxpool.Pool, factory int64, do func(w *liveWriter) error) error {
	at, err := turns.take(ctx, factory)
	if err != nil {
		return err
	}
	defer at.leave()
	return pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		if err := lock(ctx, tx, factory); err != nil {
			return err
		}
		return do(&liveWriter{liveRows: &liveRows{ctx: ctx, tx: tx, factory: factory, sets: &by.sets}, program: by.program})
	})
}

func (s *Server) catchesUp(ctx context.Context, factory int64) (more bool, err error) {
	err = s.underLock(ctx, factory, func(w *liveWriter) error {
		more, err = w.takes(nil, false)
		return err
	})
	return more, err
}

func (s *Server) names(ctx context.Context, factory int64) (more bool, err error) {
	err = s.underLock(ctx, factory, func(w *liveWriter) error {
		var named, last int64
		err := w.tx.QueryRow(ctx, "SELECT coalesce(named, 0), sequence FROM cloud.live WHERE factory = $1", factory).Scan(&named, &last)
		if err != nil || named == last {
			return err
		}
		to := min(named+page, last)
		more = to < last
		if _, err := w.tx.Exec(ctx, namesPart, factory, named, to, mostName); err != nil {
			return err
		}
		if err := w.findsTexts(named, to); err != nil {
			return err
		}
		_, err = w.tx.Exec(ctx, "UPDATE cloud.live SET named = $2 WHERE factory = $1", factory, to)
		return err
	})
	return more, err
}

func (w *liveWriter) findsTexts(from, to int64) error {
	rows, err := w.tx.Query(w.ctx, withoutText, w.factory, from, to, engine.OpDescribed, engine.WithText())
	if err != nil {
		return err
	}
	events, err := pgx.CollectRows(rows, event)
	if err != nil || len(events) == 0 {
		return err
	}
	var items []string
	var at []int64
	for item, sequence := range engine.TextsAt(events) {
		items, at = append(items, item), append(at, int64(sequence))
	}
	_, err = w.tx.Exec(w.ctx, putsText, w.factory, items, at)
	return err
}

type Unfilled struct {
	Factory int64
	Filled  bool
}

func (s *Server) Unfilled(ctx context.Context) ([]Unfilled, error) {
	rows, err := s.states.Query(ctx, `SELECT f.id, l.filled IS NOT NULL FROM cloud.factories f CROSS JOIN LATERAL (SELECT sequence FROM cloud.events WHERE factory = f.id ORDER BY sequence DESC LIMIT 1) e
		LEFT JOIN cloud.live l ON l.factory = f.id WHERE l.filled IS NULL OR l.named IS DISTINCT FROM l.sequence OR l.sequence < e.sequence AND NOT coalesce(l.stopped = l.sequence + 1 AND l.program = $1, false)
		OR l.stopped IS NOT NULL AND l.program <> $1 OR EXISTS (SELECT FROM cloud.live_items i WHERE i.factory = f.id AND i.stopped IS NOT NULL AND i.program <> $1) ORDER BY f.id`, s.by.program)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Unfilled])
}

func (s *Server) Mend(ctx context.Context, factory int64) (more bool, err error) {
	if more, err = s.catchesUp(ctx, factory); err != nil || more {
		return more, err
	}
	if more, err = s.names(ctx, factory); err != nil || more {
		return more, err
	}
	return false, s.underLock(ctx, factory, func(w *liveWriter) error { return w.again() })
}

func (w *liveWriter) again() error {
	var found []engine.LiveItem
	head, _, err := w.begins(nil, &found)
	if err != nil {
		return err
	}
	broken, err := w.which("i.stopped IS NOT NULL AND i.program <> $2", w.program)
	if err != nil {
		return err
	}
	from := map[string]uint64{}
	for _, it := range broken {
		from[it.ID] = it.Stopped
	}
	if head.Stopped != 0 && w.halter != w.program {
		l, err := engine.ResumeLive(head, w)
		if err != nil {
			return w.broke
		}
		for subject, stop := range l.Stopped() {
			from[subject] = stop.Event
		}
	}
	for subject, at := range from {
		if err := w.mends(subject, at, head.Sequence); err != nil {
			return err
		}
	}
	return nil
}

func (w *liveWriter) mends(subject string, from, to uint64) error {
	for at := from; at <= to; at += page {
		rows, err := w.tx.Query(w.ctx, "SELECT event FROM cloud.events WHERE factory = $1 AND sequence BETWEEN $2 AND $3 ORDER BY sequence", w.factory, int64(at), int64(min(to, at+page-1)))
		if err != nil {
			return err
		}
		events, err := pgx.CollectRows(rows, event)
		if err != nil {
			return err
		}
		for _, e := range events {
			if engine.SubjectOf(e) != subject {
				continue
			}
			if stopped, err := w.one(true, e); err != nil || stopped {
				return err
			}
		}
	}
	return w.next(true, ledger.Event{Subject: subject}, func(l *engine.Live) error {
		l.Mends(subject, 0, "")
		return nil
	})
}
