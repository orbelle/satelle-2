package store

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/ledger"
)

const (
	setsAtOnce = 64
	catchUp    = time.Second

	readsLive = `SELECT sequence, hash, at, version, places, placed, worked, crowd, state, filled IS NOT NULL, coalesce(stopped, 0), coalesce(fault, ''), coalesce(program, ''), turned, turned_to%s FROM cloud.live WHERE factory = $1`
	liveItem  = `SELECT i.id, i.place, i.open, i.asks, i.ended, coalesce(i.closed, 0), i.stands, i.flow, i.version, i.category, i.tags, i.title, i.repository, i.carrier, coalesce(i.revised, 0), i.worded,
		i.lands, i.homes, n.narrow, CASE WHEN n.narrow THEN %s ELSE i.state END, coalesce(i.stopped, 0), coalesce(i.fault, ''), coalesce(i.program, ''), coalesce(s.source, ''), s.looks->i.flow,
		CASE WHEN NOT n.narrow THEN (SELECT json_agg(json_build_object('Item', r.item, 'Event', r.event, 'ID', r.id, 'Base', r.base, 'Change', r.change, 'Paths', CASE WHEN n.bare THEN ARRAY[''] ELSE r.paths END)) FROM cloud.live_revisions r WHERE r.factory = i.factory AND r.item = i.id) END, NULL::text
		FROM cloud.live_items i LEFT JOIN cloud.live_sets s ON s.factory = i.factory AND s.version = i.version CROSS JOIN LATERAL (SELECT %s AS narrow, %s AS bare) n WHERE i.factory = $1 AND `
	liveSmall  = "i.ended AND NOT i.open AND NOT i.asks"
	liveNamed  = "i.id = ANY($2)"
	liveOpen   = "i.open"
	liveAsking = "i.asks"
	liveBegun  = "i.id = ANY(ARRAY(SELECT id FROM cloud.live_items WHERE factory = $1 AND open UNION ALL SELECT id FROM cloud.live_items WHERE factory = $1 AND stopped IS NOT NULL AND NOT open))"
	liveWithin = "i.ended AND (i.entered >= $2 OR i.closed = (SELECT max(closed) FROM cloud.live_items WHERE factory = $1 AND ended))"
	liveSaid   = " UNION ALL SELECT '', 0, false, false, false, 0, '', '', '', '', NULL, '', '', '', 0, 0, false, NULL, false, NULL, 0, '', '', '', NULL, NULL, e.event FROM cloud.events e WHERE e.factory = $1 AND e.sequence "
	saidNamed  = liveSaid + "= ANY($5)"
	saidByActs = liveSaid + "IN (SELECT event FROM cloud.acts WHERE factory = $1 AND id = ANY($3))"
	liveEnds   = `SELECT id FROM cloud.live_items WHERE factory = $1 AND ended AND entered >= $2
		UNION ALL (SELECT id FROM cloud.live_items WHERE factory = $1 AND ended AND closed IS NOT NULL ORDER BY closed DESC LIMIT 1)`
	liveEnded  = "i.id = ANY(ARRAY(" + liveEnds + "))"
	liveBeside = "i.id = ANY(ARRAY(" + liveEnds + ") || $3::text[] || $4::text[])"

	liveSet = `SELECT s.version, s.event, CASE WHEN NOT s.event = ANY($3) THEN (SELECT e.event FROM cloud.events e WHERE e.factory = s.factory AND e.sequence = s.event) END
		FROM cloud.live_sets s WHERE s.factory = $1 AND `
	setsNamed = "s.version = ANY($2)"
	setsAhead = `(s.version = ANY($2) OR cardinality($2) = 0 AND s.version IN (SELECT version FROM cloud.live WHERE factory = $1
		UNION ALL SELECT version FROM cloud.live_items WHERE factory = $1 AND open
		UNION ALL SELECT jsonb_path_query(state, '$.*.**{0 to 1}.Version') #>> '{}' FROM (SELECT jsonb_build_array(state->'Results', state->'Yes') AS state FROM cloud.live_items WHERE factory = $1 AND open) open))`

	liveAhead = `, (SELECT json_build_object('Sequence', sequence, 'At', coalesce(event::json->>'At', '')) FROM cloud.events WHERE factory = $1 ORDER BY sequence DESC LIMIT 1),
		(SELECT json_object_agg(name, state) FROM cloud.live_schedules WHERE factory = $1), (SELECT json_agg(json_build_object('Version', version, 'Event', event, 'Said', said)) FROM (` + liveSet + setsAhead + `) a (version, event, said))`

	readyLive = "coalesce(l.filled IS NOT NULL AND l.sequence - l.turned_to <= 500, false)"

	putsLive = `INSERT INTO cloud.live AS l (factory, sequence, hash, at, version, places, placed, worked, crowd, state, written_by, stopped, fault, program, filled, turned, turned_to)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, CASE WHEN $15::boolean THEN clock_timestamp() END, $16, $17)
		ON CONFLICT (factory) DO UPDATE SET (sequence, hash, at, version, places, placed, worked, crowd, written_by, stopped, fault, program, filled, turned, turned_to) =
		(excluded.sequence, excluded.hash, excluded.at, excluded.version, excluded.places, excluded.placed, excluded.worked, excluded.crowd, excluded.written_by, excluded.stopped, excluded.fault, excluded.program, coalesce(l.filled, excluded.filled), coalesce(excluded.turned, l.turned), coalesce(excluded.turned_to, l.turned_to)),
		state = CASE WHEN excluded.state = '{}' THEN l.state ELSE l.state || excluded.state END`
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
	eventsNamed  = "SELECT event FROM cloud.events WHERE factory = $1 AND sequence = ANY($2) ORDER BY sequence"
	marksLive    = "SAVEPOINT live"
	backToLive   = "ROLLBACK TO SAVEPOINT live"
)

var (
	headWhole = fmt.Sprintf(readsLive, "")
	headAhead = fmt.Sprintf(readsLive, liveAhead)

	inWhole  = fmt.Sprintf(liveItem, "i.state", "false", "false")
	inBare   = fmt.Sprintf(liveItem, "i.state", "false", "i.version || ' ' || i.flow = ANY($2) AND (SELECT version FROM cloud.live WHERE factory = $1) || ' ' || i.flow = ANY($2)")
	inNarrow = fmt.Sprintf(liveItem, narrowState, liveSmall, "false")
	inAhead  = fmt.Sprintf(liveItem, "CASE WHEN i.id = ANY($4) AND i.stands = ANY($6) AND ("+liveWithin+") IS NOT TRUE THEN '{}' ELSE "+narrowState+" END", liveSmall, "false")

	narrowState = `(SELECT jsonb_strip_nulls(to_jsonb(r)) || jsonb_strip_nulls(jsonb_build_object('Given', (SELECT jsonb_agg(jsonb_build_object('Event', g->'Event')) FROM jsonb_array_elements(nullif(r."Given", 'null')) g))) FROM jsonb_to_record(i.state) AS r("` + strings.Join(engine.LiveNarrow, `" jsonb, "`) + `" jsonb))`
)

type setAt struct {
	factory int64
	version string
	event   uint64
}

type readSet struct {
	*engine.Set
	pathless []string
}

type liveSets struct {
	mu sync.Mutex
	of map[setAt]readSet
}

func (s *liveSets) known(factory int64) (versions []string, events []uint64, sets map[uint64]*engine.Set, pathless []string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	versions, events, sets, pathless = []string{}, []uint64{}, map[uint64]*engine.Set{}, []string{}
	for at, set := range s.of {
		if at.factory == factory {
			versions, events, sets[at.event] = append(versions, at.version), append(events, at.event), set.Set
			pathless = append(pathless, set.pathless...)
		}
	}
	return versions, events, sets, pathless
}

func (s *liveSets) holds(at setAt, set *engine.Set) {
	of := readSet{Set: set}
	for name := range set.Workflows {
		if !set.ReadsPaths(name) {
			of.pathless = append(of.pathless, at.version+" "+name)
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.of == nil || len(s.of) >= setsAtOnce {
		s.of = map[setAt]readSet{}
	}
	s.of[at] = of
}

type liveRows struct {
	ctx     context.Context
	tx      pgx.Tx
	factory int64
	sets    *liveSets
	read    map[string]bool
	ready   map[string]engine.LiveItem
	small   map[string]engine.LiveItem
	sought  map[string]bool
	ended   []engine.LiveItem
	since   time.Time
	said    map[uint64]ledger.Event
	applied map[string]*engine.Set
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

func (r *liveRows) asks(b *pgx.Batch, do string, into *[]engine.LiveItem, said *[]ledger.Event, args ...any) {
	args = append([]any{r.factory}, args...)
	if r.halters == nil {
		r.halters = map[string]halt{}
	}
	b.Queue(do, args...).Query(func(rows pgx.Rows) error {
		for rows.Next() {
			it, program, text := engine.LiveItem{Item: &engine.Item{}}, "", (*string)(nil)
			if err := rows.Scan(&it.ID, &it.Place, &it.Open, &it.Asks, &it.Ended, &it.Closed, &it.Step, &it.Workflow, &it.Version, &it.Category, &it.Tags, &it.Title, &it.Repository, &it.Task, &it.Revised, &it.Text,
				&it.Lands, &it.Homes, &it.Narrow, (*[]byte)(&it.State), &it.Stopped, &it.Fault, &program, &it.Source, (*[]byte)(&it.Look), &it.Revisions, &text); err != nil {
				return err
			}
			if text != nil {
				var e ledger.Event
				if err := json.Unmarshal([]byte(*text), &e); err != nil {
					return err
				}
				*said = append(*said, e)
				continue
			}
			if len(it.Tags) == 0 {
				it.Tags = nil
			}
			r.halters[it.ID] = halt{it.Stopped, program}
			*into = append(*into, it)
		}
		return rows.Err()
	})
}

func (r *liveRows) sends(b *pgx.Batch) error { return r.breaks(r.tx.SendBatch(r.ctx, b).Close()) }

func (r *liveRows) which(item, which string, args ...any) (all []engine.LiveItem, err error) {
	b := &pgx.Batch{}
	r.asks(b, item+which, &all, nil, args...)
	return all, r.sends(b)
}

func (r *liveRows) heads(b *pgx.Batch, do string, head *engine.LiveHead, filled *bool, more []any, args ...any) {
	b.Queue(do, append([]any{r.factory}, args...)...).QueryRow(func(row pgx.Row) error {
		var turned map[uint64]uint64
		var to *int64
		err := row.Scan(append([]any{&head.Sequence, &head.Hash, &head.At, &head.Version, &head.Places, &head.Placed, &head.Worked, &head.Crowd, (*[]byte)(&head.State), filled, &head.Stopped, &head.Fault, &r.halter, &turned, &to}, more...)...)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if to != nil {
			head.Turns = &engine.Turns{Of: turned, To: uint64(*to)}
		}
		return err
	})
}

func (r *liveRows) begins(ids []string, found *[]engine.LiveItem) (head engine.LiveHead, filled bool, err error) {
	r.halter, r.applied = "", nil
	b := &pgx.Batch{}
	r.heads(b, headWhole, &head, &filled, nil)
	if len(ids) != 0 {
		r.asks(b, inWhole+liveNamed, found, nil, ids)
	}
	b.Queue(marksLive)
	if err = r.sends(b); err != nil {
		return head, filled, err
	}
	r.read, r.ready = nil, nil
	if found != nil {
		r.holds(ids, *found)
	}
	return head, filled, nil
}

func (r *liveRows) holds(ids []string, found []engine.LiveItem) {
	if r.ready == nil {
		r.read, r.ready = map[string]bool{}, map[string]engine.LiveItem{}
	}
	for _, id := range ids {
		r.read[id] = true
	}
	for _, it := range found {
		r.ready[it.ID] = it
	}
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
	some, err := r.which(inWhole, liveNamed, more)
	return append(all, some...), err
}

func (r *liveRows) Small(ids []string) (all []engine.LiveItem, err error) {
	var more []string
	for _, id := range ids {
		if it, there := r.small[id]; there {
			all = append(all, it)
		} else if !r.sought[id] {
			more = append(more, id)
		}
	}
	if len(more) == 0 {
		return all, nil
	}
	some, err := r.which(inNarrow, liveNamed, more)
	return append(all, some...), err
}

func (r *liveRows) Open() ([]engine.LiveItem, error) { return r.which(inWhole, liveOpen) }

func (r *liveRows) Asking() ([]engine.LiveItem, error) { return r.which(inWhole, liveAsking) }

func (r *liveRows) Ended(since time.Time) ([]engine.LiveItem, error) {
	if !since.IsZero() && since.Equal(r.since) {
		return r.ended, nil
	}
	return r.which(inNarrow, liveEnded, since)
}

func (r *liveRows) Ahead(ask engine.LiveAhead) error {
	b, found, said := &pgx.Batch{}, []engine.LiveItem{}, []ledger.Event{}
	r.asks(b, inAhead+liveBeside+saidNamed, &found, &said, ask.Ended, texts(ask.Small), texts(ask.Named), append([]uint64{}, ask.Events...), texts(ask.Met))
	err := r.sends(b)
	r.since, r.small, r.sought, r.said = ask.Ended, map[string]engine.LiveItem{}, map[string]bool{}, map[uint64]ledger.Event{}
	for _, id := range slices.Concat(ask.Small, ask.Named) {
		r.sought[id] = true
	}
	for _, it := range found {
		if r.small[it.ID] = it; !r.sought[it.ID] {
			r.ended = append(r.ended, it)
		}
	}
	for _, e := range said {
		r.said[e.Sequence] = e
	}
	return err
}

func (r *liveRows) asksSets(b *pgx.Batch, versions []string) {
	_, events, sets, _ := r.sets.known(r.factory)
	b.Queue(liveSet+setsNamed, r.factory, versions, events).Query(func(rows pgx.Rows) error {
		var version string
		var at uint64
		var text *string
		_, err := pgx.ForEachRow(rows, []any{&version, &at, &text}, func() error { return r.applies(version, at, text, sets) })
		return err
	})
}

func (r *liveRows) applies(version string, at uint64, text *string, sets map[uint64]*engine.Set) error {
	set := sets[at]
	if text != nil {
		var e ledger.Event
		err := json.Unmarshal([]byte(*text), &e)
		if err == nil {
			set, _, err = engine.SetIn(e)
		}
		if err != nil {
			return err
		}
		r.sets.holds(setAt{r.factory, version, at}, set)
	}
	if r.applied == nil {
		r.applied = map[string]*engine.Set{}
	}
	r.applied[version] = set
	return nil
}

func (r *liveRows) Sets(versions []string) (map[string]*engine.Set, error) {
	all, missing := map[string]*engine.Set{}, func(version string) bool { return r.applied[version] == nil }
	if more := slices.DeleteFunc(slices.Clone(versions), func(version string) bool { return !missing(version) }); len(more) != 0 {
		b := &pgx.Batch{}
		r.asksSets(b, more)
		if err := r.sends(b); err != nil {
			return nil, err
		}
	}
	for _, version := range versions {
		if !missing(version) {
			all[version] = r.applied[version]
		}
	}
	return all, nil
}

func (r *liveRows) Schedules(name string) (map[string]json.RawMessage, error) {
	b, all := &pgx.Batch{}, map[string]json.RawMessage{}
	b.Queue("SELECT name, state FROM cloud.live_schedules WHERE factory = $1 AND ($2 = '' OR name = $2)", r.factory, name).Query(func(rows pgx.Rows) error {
		var state []byte
		_, err := pgx.ForEachRow(rows, []any{&name, &state}, func() error {
			all[name] = slices.Clone(state)
			return nil
		})
		return err
	})
	return all, r.sends(b)
}

func (r *liveRows) Events(sequences []uint64) (all []ledger.Event, err error) {
	var more []uint64
	for _, at := range sequences {
		if e, there := r.said[at]; there {
			all = append(all, e)
		} else {
			more = append(more, at)
		}
	}
	if len(more) == 0 {
		return all, nil
	}
	rows, err := r.tx.Query(r.ctx, eventsNamed, r.factory, more)
	if err != nil {
		return nil, r.breaks(err)
	}
	some, err := pgx.CollectRows(rows, event)
	return append(all, some...), r.breaks(err)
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

func turnsOf(t *engine.Turns) (of, to any) {
	if t == nil {
		return nil, nil
	}
	turned := map[uint64]uint64{}
	maps.Copy(turned, t.Of)
	written, _ := json.Marshal(turned)
	return string(written), int64(t.To)
}

func putsChange(factory int64, c engine.LiveChange, halter string, halterOf func(engine.LiveItem) string, filled bool) *pgx.Batch {
	b := &pgx.Batch{}
	by := func(stopped uint64, fault, program string) (*int64, *string, *string) {
		if stopped == 0 {
			return nil, nil, nil
		}
		fault = text(fault)
		return number(stopped), &fault, &program
	}
	stopped, fault, stopper := by(c.Stopped, c.Fault, halter)
	turned, to := turnsOf(c.Turns)
	b.Queue(putsLive, factory, int64(c.Sequence), c.Hash, c.At, text(c.Version), c.Places, c.Placed, int64(c.Worked), int64(c.Crowd), string(c.State), len(Schema), stopped, fault, stopper, filled, turned, to)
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

func (w *liveWriter) Small(ids []string) ([]engine.LiveItem, error) { return w.Items(ids) }

func (w *liveWriter) Ended(since time.Time) ([]engine.LiveItem, error) {
	return w.which(inWhole, liveEnded, since)
}

func (w *liveWriter) works(head engine.LiveHead, again bool, do func(l *engine.Live) error) (err error) {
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
	b := putsChange(w.factory, c, halter, func(it engine.LiveItem) string {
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
	return w.works(head, again, do)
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
	err := w.works(head, false, func(l *engine.Live) error {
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
	if w.filled = joins; head.Hash == "" {
		head.Turns = &engine.Turns{}
	}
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
	Ready  bool
	Last   uint64
	Heard  time.Time
	Broken []engine.LiveItem

	open      []engine.LiveItem
	schedules map[string]json.RawMessage
	settled   map[string]ledger.Event
	heard     map[string]bool
}

type lastEvent struct {
	Sequence uint64
	At       string
}

type appliedSet struct {
	Version string
	Event   uint64
	Said    *string
}

func (l *Live) Hosts() ([]cloud.Host, error) { return hosts(l.ctx, l.tx, l.factory, 0) }

func (l *Live) Behind() bool { return l.Sequence < l.Last }

func (l *Live) Close() { l.tx.Rollback(context.WithoutCancel(l.ctx)) }

func (l *Live) Open() ([]engine.LiveItem, error) { return l.open, nil }

func (l *Live) Schedules(string) (map[string]json.RawMessage, error) { return l.schedules, nil }

func (s *Server) opensLive(ctx context.Context, tx pgx.Tx, factory int64) (*Live, error) {
	l := &Live{liveRows: &liveRows{ctx: ctx, tx: tx, factory: factory, sets: &s.by.sets}, schedules: map[string]json.RawMessage{}, settled: map[string]ledger.Event{}, heard: map[string]bool{}}
	all, held, sets, pathless := l.sets.known(factory)
	var last lastEvent
	var applied []appliedSet
	b := &pgx.Batch{}
	l.heads(b, headAhead, &l.LiveHead, &l.Filled, []any{&last, &l.schedules, &applied}, all, held)
	var found []engine.LiveItem
	l.asks(b, inBare+liveBegun, &found, nil, pathless)
	if err := l.sends(b); err != nil {
		return l, err
	}
	l.Last = last.Sequence
	l.Heard, _ = time.Parse(time.RFC3339Nano, last.At)
	for _, s := range applied {
		if err := l.applies(s.Version, s.Event, s.Said, sets); err != nil {
			return l, l.breaks(err)
		}
	}
	for _, it := range found {
		if it.Open {
			l.open = append(l.open, it)
		}
		if it.Stopped != 0 {
			l.Broken = append(l.Broken, it)
		}
	}
	l.Ready = l.Filled && l.Turns != nil && l.Turns.To+page >= l.Sequence
	if !l.Ready || l.Turns.To == l.Sequence {
		return l, nil
	}
	turned, err := between(ctx, tx, factory, l.Turns.To, l.Sequence, []string{engine.OpTroubleChanged})
	if err == nil {
		l.Turns, err = l.Turned(turned, l.Sequence)
	}
	return l, err
}

func (o *State) Live() (*Live, error) { return o.server.opensLive(o.ctx, o.tx, o.factory) }

func (s *Server) Live(ctx context.Context, in Access) (*Live, error) {
	if in.id == 0 {
		return nil, cloud.ErrNotFound
	}
	return s.LiveOf(ctx, in.id)
}

func (s *Server) LiveOf(ctx context.Context, factory int64) (*Live, error) {
	for caught := false; ; caught = true {
		tx, err := s.states.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
		if err != nil {
			return nil, err
		}
		l, err := s.opensLive(ctx, tx, factory)
		late := err == nil && !caught && l.Filled && l.Turns != nil && l.Behind() && !halted(l.LiveHead, l.halter, s.by.program)
		if err == nil && !late && l.Ready {
			return l, nil
		}
		if l.Close(); !late {
			return nil, err
		}
		if err := s.CatchUpOf(ctx, factory); err != nil {
			return nil, err
		}
	}
}

func (s *Server) CatchUp(ctx context.Context, in Access) error {
	if in.id == 0 {
		return cloud.ErrNotFound
	}
	return s.CatchUpOf(ctx, in.id)
}

func (s *Server) CatchUpOf(ctx context.Context, factory int64) error {
	soon, cancel := context.WithTimeout(ctx, catchUp)
	defer cancel()
	_, err := s.catchesUp(soon, factory)
	if soon.Err() != nil {
		return ctx.Err()
	}
	return err
}

func (s *Server) underLock(ctx context.Context, factory int64, do func(w *liveWriter) error) error {
	at, err := s.turns.take(ctx, factory)
	if err != nil {
		return err
	}
	defer at.leave()
	return pgx.BeginFunc(ctx, s.states, func(tx pgx.Tx) error {
		if err := lock(ctx, tx, factory); err != nil {
			return err
		}
		return do(&liveWriter{liveRows: &liveRows{ctx: ctx, tx: tx, factory: factory, sets: &s.by.sets}, program: s.by.program})
	})
}

func (s *Server) catchesUp(ctx context.Context, factory int64) (more bool, err error) {
	err = s.underLock(ctx, factory, func(w *liveWriter) error {
		more, err = w.takes(nil, false)
		return err
	})
	return more, err
}

type Unfilled struct {
	Factory int64
	Filled  bool
	Turned  bool
}

func (s *Server) Unfilled(ctx context.Context) ([]Unfilled, error) {
	rows, err := s.states.Query(ctx, `SELECT f.id, l.filled IS NOT NULL, l.turned_to IS NOT NULL FROM cloud.factories f CROSS JOIN LATERAL (SELECT sequence FROM cloud.events WHERE factory = f.id ORDER BY sequence DESC LIMIT 1) e
		LEFT JOIN cloud.live l ON l.factory = f.id WHERE l.filled IS NULL OR l.turned_to IS NULL OR l.turned_to < l.sequence OR l.sequence < e.sequence AND NOT coalesce(l.stopped = l.sequence + 1 AND l.program = $1, false)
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
	err = s.underLock(ctx, factory, func(w *liveWriter) error {
		if err := w.again(); err != nil {
			return err
		}
		more, err = w.turns()
		return err
	})
	return more, err
}

func (w *liveWriter) turns() (more bool, err error) {
	head, _, err := w.begins(nil, nil)
	if err != nil || head.Turns == nil || head.Turns.To >= head.Sequence {
		return false, err
	}
	to := min(head.Sequence, head.Turns.To+page)
	turned, err := between(w.ctx, w.tx, w.factory, head.Turns.To, to, []string{engine.OpTroubleChanged})
	if err != nil {
		return false, err
	}
	now, err := head.Turned(turned, to)
	if err != nil {
		return false, err
	}
	of, at := turnsOf(now)
	_, err = w.tx.Exec(w.ctx, "UPDATE cloud.live SET turned = $2, turned_to = $3 WHERE factory = $1", w.factory, of, at)
	return to < head.Sequence, err
}

func (s *Server) Turn(ctx context.Context, factory int64, turns *engine.Turns) error {
	of, to := turnsOf(turns)
	_, err := s.states.Exec(ctx, "UPDATE cloud.live SET turned = $2, turned_to = $3 WHERE factory = $1 AND filled IS NOT NULL AND turned_to IS NULL AND sequence >= $3", factory, of, to)
	return err
}

func (w *liveWriter) again() error {
	var found []engine.LiveItem
	head, _, err := w.begins(nil, &found)
	if err != nil {
		return err
	}
	broken, err := w.which(inWhole, "i.stopped IS NOT NULL AND i.program <> $2", w.program)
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
