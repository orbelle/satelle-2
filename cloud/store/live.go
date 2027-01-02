package store

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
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

	readsLive = `SELECT sequence, hash, at, version, places, placed, worked, crowd, state, filled IS NOT NULL, coalesce(stopped, 0), coalesce(fault, ''), coalesce(program, ''), turned, turned_to%s FROM cloud.live WHERE factory = $1`
	stuckLive = "SELECT count(*) OVER (), id, title, stopped, coalesce(fault, '') FROM cloud.live_items i WHERE factory = $1 AND stopped IS NOT NULL AND ($2::text[] IS NULL OR id = ANY($2)) AND %s ORDER BY stopped, place LIMIT 1"
	liveItem  = `SELECT i.id, i.place, i.open, i.asks, i.ended, coalesce(i.closed, 0), i.stands, i.flow, i.version, i.category, i.tags, i.title, i.repository, i.carrier, coalesce(i.revised, 0), i.worded,
		i.lands, i.homes, n.narrow, CASE WHEN n.narrow THEN %s ELSE i.state END, coalesce(i.stopped, 0), coalesce(i.fault, ''), coalesce(i.program, ''), coalesce(s.source, ''), s.looks->i.flow,
		CASE WHEN NOT n.narrow THEN (SELECT json_agg(json_build_object('Item', r.item, 'Event', r.event, 'ID', r.id, 'Base', r.base, 'Change', r.change, 'Paths', CASE WHEN n.bare THEN ARRAY[''] ELSE r.paths END)) FROM cloud.live_revisions r WHERE r.factory = i.factory AND r.item = i.id) END, NULL::text, %s, %s
		FROM cloud.live_items i LEFT JOIN cloud.live_sets s ON s.factory = i.factory AND s.version = i.version CROSS JOIN LATERAL (SELECT %s AS narrow, %s AS bare) n WHERE i.factory = $1 AND `
	liveSmall  = "i.ended AND NOT i.open AND NOT i.asks"
	liveNamed  = "i.id = ANY($2)"
	liveOpen   = "i.open"
	liveAsking = "i.asks"
	liveBegun  = "i.id = ANY(ARRAY(SELECT id FROM cloud.live_items WHERE factory = $1 AND open UNION ALL SELECT id FROM cloud.live_items WHERE factory = $1 AND stopped IS NOT NULL AND NOT open))"
	liveShut   = "i.id = $2 AND i.ended AND NOT i.open AND i.stopped IS NULL"
	liveWithin = "i.ended AND (i.entered >= $2 OR i.closed = (SELECT max(closed) FROM cloud.live_items WHERE factory = $1 AND ended))"
	liveSaid   = " UNION ALL SELECT '', 0, false, false, false, 0, '', '', '', '', NULL, '', '', '', 0, 0, false, NULL, false, NULL, 0, '', '', '', NULL, NULL, e.event, '', NULL FROM cloud.events e WHERE e.factory = $1 AND e.sequence "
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

	pathsOf = "SELECT item, event, id, paths FROM cloud.live_revisions WHERE factory = $1 AND item = ANY($2)"

	putsLive = `INSERT INTO cloud.live AS l (factory, sequence, hash, at, version, places, placed, worked, crowd, state, written_by, stopped, fault, program, filled, turned, turned_to, named, added)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, CASE WHEN $15::boolean THEN clock_timestamp() END, $16, $17, $2, $2)
		ON CONFLICT (factory) DO UPDATE SET (sequence, hash, at, version, places, placed, worked, crowd, written_by, stopped, fault, program, filled, turned, turned_to) =
		(excluded.sequence, excluded.hash, excluded.at, excluded.version, excluded.places, excluded.placed, excluded.worked, excluded.crowd, excluded.written_by, excluded.stopped, excluded.fault, excluded.program, coalesce(l.filled, excluded.filled), coalesce(excluded.turned, l.turned), coalesce(excluded.turned_to, l.turned_to)),
		named = CASE WHEN l.named = l.sequence THEN excluded.sequence ELSE l.named END, added = CASE WHEN l.added = l.sequence THEN excluded.sequence ELSE l.added END,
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
		work, task, schedule, alert, people, nothing, source, lands, homes, writers, state, event, written_by, stopped, fault, program, tale, visited, stood, checked, breached, talks, words)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18, $19, $20, $21, $22, $23, $24, $25, $26, $27, $28, $29, $30, $31, $32, $33, $34, $35, $36, $37, $38, $40, $41, $42, $43, $44, $45, coalesce($39::text, ''))
		ON CONFLICT (factory, id) DO UPDATE SET (raised, open, asks, ended, finished, closed, stands, entered, flow, version, category, tags, title, repository, carrier, revision, revised, worded, first,
		work, task, schedule, alert, people, nothing, source, lands, homes, writers, event, written_by, stopped, fault, program, tale, visited, stood, checked, breached, talks) =
		(excluded.raised, excluded.open, excluded.asks, excluded.ended, excluded.finished, excluded.closed, excluded.stands, excluded.entered, excluded.flow, excluded.version, excluded.category, excluded.tags, excluded.title, excluded.repository, excluded.carrier, excluded.revision, excluded.revised, excluded.worded, excluded.first,
		excluded.work, excluded.task, excluded.schedule, excluded.alert, excluded.people, excluded.nothing, excluded.source, excluded.lands, excluded.homes, excluded.writers, excluded.event, excluded.written_by, excluded.stopped, excluded.fault, excluded.program, excluded.tale, excluded.visited, excluded.stood, excluded.checked, excluded.breached, excluded.talks),
		words = coalesce($39::text, i.words), state = CASE WHEN excluded.state = '{}' THEN i.state ELSE i.state || excluded.state END`
	valuesOf = `cloud.live_items i CROSS JOIN LATERAL (SELECT kind, value, min(at) AS at FROM (SELECT 'category', i.category, 0::bigint UNION ALL SELECT 'repository', i.repository, 0
		UNION ALL SELECT 'tag', * FROM unnest(i.tags) WITH ORDINALITY) every (kind, value, at) WHERE octet_length(value) BETWEEN 1 AND 1000 GROUP BY kind, value) o WHERE i.factory = $1`
	putsValues = `WITH gone AS MATERIALIZED (SELECT v.kind, v.value FROM cloud.live_items i JOIN cloud.live_values v ON v.factory = $1 AND v.kind IN ('category', 'repository', 'tag') AND v.place = i.place
			WHERE i.factory = $1 AND i.id = ANY($2) AND NOT CASE v.kind WHEN 'category' THEN v.value = i.category WHEN 'repository' THEN v.value = i.repository ELSE v.value = ANY(i.tags) END),
		next AS MATERIALIZED (SELECT g.kind, g.value, n.place, n.at FROM gone g CROSS JOIN LATERAL (
			(SELECT place, 0::bigint AS at FROM cloud.live_items WHERE g.kind = 'category' AND factory = $1 AND category = g.value ORDER BY place DESC LIMIT 1) UNION ALL
			(SELECT place, 0 FROM cloud.live_items WHERE g.kind = 'repository' AND factory = $1 AND repository = g.value ORDER BY place DESC LIMIT 1) UNION ALL
			(SELECT place, array_position(tags, g.value) FROM cloud.live_items WHERE g.kind = 'tag' AND factory = $1 AND tags @> ARRAY[g.value] ORDER BY place DESC LIMIT 1)) n),
		lost AS (DELETE FROM cloud.live_values v USING gone g WHERE v.factory = $1 AND v.kind = g.kind AND v.value = g.value AND NOT EXISTS (SELECT FROM next n WHERE n.kind = g.kind AND n.value = g.value))
		INSERT INTO cloud.live_values AS v (factory, kind, value, place, at) SELECT DISTINCT ON (kind, value) $1, * FROM (SELECT * FROM next UNION ALL SELECT o.kind, o.value, i.place, o.at FROM ` + valuesOf + ` AND i.id = ANY($2)
			AND NOT EXISTS (SELECT FROM cloud.live_values h WHERE h.factory = $1 AND h.kind = o.kind AND h.value = o.value AND (h.place > i.place OR h.place = i.place AND h.at = o.at))) every
		ORDER BY kind, value, place DESC ON CONFLICT (factory, kind, value) DO UPDATE SET (place, at) = (excluded.place, excluded.at)`
	putsRevision = "INSERT INTO cloud.live_revisions (factory, item, event, id, base, change, paths) VALUES ($1, $2, $3, $4, $5, $6, $7) ON CONFLICT DO NOTHING"
	withNames    = "i.factory = r.factory AND i.id = r.item AND i.repository = '' AND r.base = '' AND r.change = '' AND cardinality(r.paths) <> 0"
	namedFlows   = "SELECT DISTINCT i.factory, i.version, i.flow, l.version FROM cloud.live_revisions r JOIN cloud.live_items i ON " + withNames + " JOIN cloud.live l ON l.factory = i.factory WHERE l.filled IS NOT NULL"
	unnamesFlow  = "UPDATE cloud.live_revisions r SET paths = '{}' FROM cloud.live_items i, cloud.live l WHERE " + withNames + " AND l.factory = i.factory AND i.factory = $1 AND i.version = $2 AND i.flow = $3 AND l.version = $4"
	putsSchedule = "INSERT INTO cloud.live_schedules AS s (factory, name, state, event) VALUES ($1, $2, $3, $4) ON CONFLICT (factory, name) DO UPDATE SET (state, event) = (s.state || excluded.state, excluded.event)"
	putsSet      = "INSERT INTO cloud.live_sets (factory, version, event, source, looks) VALUES ($1, $2, $3, $4, $5) ON CONFLICT (factory, version) DO UPDATE SET (event, source, looks) = (excluded.event, excluded.source, excluded.looks)"
	eventsNamed  = "SELECT event FROM cloud.events WHERE factory = $1 AND sequence = ANY($2) ORDER BY sequence"
	marksLive    = "SAVEPOINT live"
	backToLive   = "ROLLBACK TO SAVEPOINT live"
)

var (
	liveAhead = `, coalesce(added, 0), (SELECT json_build_object('Sequence', sequence, 'At', coalesce(cloud.told(event)->>'At', '')) FROM cloud.events WHERE factory = $1 ORDER BY sequence DESC LIMIT 1),
		(SELECT json_object_agg(name, state) FROM cloud.live_schedules WHERE factory = $1), (SELECT json_agg(json_build_object('Version', version, 'Event', event, 'Said', said)) FROM (` + liveSet + setsAhead + `) a (version, event, said)),
		(SELECT json_object_agg(section, version) FROM cloud.live_sections WHERE factory = $1 AND section = ANY($4)),
		(SELECT json_agg(json_build_object('Act', act, 'N', n, 'By', principal, 'At', at, 'Gone', gone IS NOT NULL) ORDER BY act, n) FROM cloud.detached WHERE factory = $1),
		` + hostsAtOnce

	headWhole = fmt.Sprintf(readsLive, "")
	headAhead = fmt.Sprintf(readsLive, liveAhead)
	headAsked = fmt.Sprintf(readsLive, ", filled IS NOT NULL AND named IS NOT DISTINCT FROM sequence, coalesce((SELECT sequence FROM cloud.events WHERE factory = $1 ORDER BY sequence DESC LIMIT 1), 0)")

	inWhole  = fmt.Sprintf(liveItem, "i.state", "''", "CASE WHEN NOT "+lacksTale+" THEN i.tale::text END", "false", "false")
	inBare   = fmt.Sprintf(liveItem, "i.state", "''", "NULL", "false", "true")
	inDated  = fmt.Sprintf(liveItem, "i.state", lastFor("i.id"), "NULL", "false", "true")
	inNarrow = fmt.Sprintf(liveItem, narrowState, "''", "NULL", liveSmall, "false")
	inAhead  = fmt.Sprintf(liveItem, "CASE WHEN i.id = ANY($4) AND i.stands = ANY($6) AND ("+liveWithin+") IS NOT TRUE THEN '{}' ELSE "+narrowState+" END", "''", "NULL", liveSmall, "false")

	narrowState = `(SELECT jsonb_strip_nulls(to_jsonb(r)) || jsonb_strip_nulls(jsonb_build_object('Given', (SELECT jsonb_agg(jsonb_build_object('Event', g->'Event')) FROM jsonb_array_elements(nullif(r."Given", 'null')) g))) FROM jsonb_to_record(i.state) AS r("` + strings.Join(engine.LiveNarrow, `" jsonb, "`) + `" jsonb))`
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

func (s *liveSets) known(factory int64) (versions []string, events []uint64, sets map[uint64]*engine.Set) {
	s.mu.Lock()
	defer s.mu.Unlock()
	versions, events, sets = []string{}, []uint64{}, map[uint64]*engine.Set{}
	for at, set := range s.of {
		if at.factory == factory {
			versions, events, sets[at.event] = append(versions, at.version), append(events, at.event), set
		}
	}
	return versions, events, sets
}

func (s *liveSets) all() (factories []int64, events []uint64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	factories, events = []int64{}, []uint64{}
	for at := range s.of {
		factories, events = append(factories, at.factory), append(events, at.event)
	}
	return factories, events
}

func (s *liveSets) in(at setAt, said *string) (*engine.Set, error) {
	if said == nil {
		s.mu.Lock()
		defer s.mu.Unlock()
		return s.of[at], nil
	}
	var e ledger.Event
	if err := json.Unmarshal([]byte(*said), &e); err != nil {
		return nil, err
	}
	set, _, err := engine.SetIn(e)
	if err == nil {
		s.holds(at, set)
	}
	return set, err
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
	crew    []engine.Crew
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
	valued  map[string]string
	broke   error
}

func valuesIn(it engine.LiveItem) string {
	return fmt.Sprintf("%q", append([]string{text(it.Category), text(it.Repository)}, texts(it.Tags)...))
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
		r.halters, r.valued = map[string]halt{}, map[string]string{}
	}
	b.Queue(do, args...).Query(func(rows pgx.Rows) error {
		for rows.Next() {
			it, program, last := engine.LiveItem{Item: &engine.Item{}}, "", ""
			var state, text, tale *string
			if err := rows.Scan(&it.ID, &it.Place, &it.Open, &it.Asks, &it.Ended, &it.Closed, &it.Step, &it.Workflow, &it.Version, &it.Category, &it.Tags, &it.Title, &it.Repository, &it.Task, &it.Revised, &it.Text,
				&it.Lands, &it.Homes, &it.Narrow, &state, &it.Stopped, &it.Fault, &program, &it.Source, (*[]byte)(&it.Look), &it.Revisions, &text, &last, &tale); err != nil {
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
			if state != nil {
				it.State = *state
			}
			if delete(r.valued, it.ID); tale != nil {
				it.Tale, r.valued[it.ID] = *tale, valuesIn(it)
			}
			if len(it.Tags) == 0 {
				it.Tags = nil
			}
			it.Last, _ = time.Parse(time.RFC3339Nano, last)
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
	_, events, sets := r.sets.known(r.factory)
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
		var err error
		if set, err = r.sets.in(setAt{r.factory, version, at}, text); err != nil {
			return err
		}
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

func nameable(item string) bool { return item != "" && len(item) <= mostName }

func turnsOf(t *engine.Turns) (of, to any) {
	if t == nil {
		return nil, nil
	}
	turned := map[uint64]uint64{}
	maps.Copy(turned, t.Of)
	written, _ := json.Marshal(turned)
	return string(written), int64(t.To)
}

func putsChange(factory int64, c engine.LiveChange, events []ledger.Event, halter string, halterOf func(engine.LiveItem) string, valued map[string]string, filled bool) *pgx.Batch {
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
	var ids []string
	for _, it := range c.Items {
		if was, there := valued[it.ID]; !there || was != valuesIn(it) {
			ids = append(ids, it.ID)
		}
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
		tale, by := taleOf(it), len(Schema)
		if tale == nil {
			by = taleSince - 1
		}
		if it.Words != nil {
			words := text(*it.Words)
			it.Words = &words
		}
		b.Queue(putsItem, append([]any{factory, it.ID, it.Place, it.Raised.At, it.Open, it.Asks, it.Ended, it.Finished(), number(it.Closed), text(it.Step), it.Entered, text(it.Workflow), text(it.Version), text(it.Category), texts(it.Tags), text(it.Title),
			text(it.Repository), text(it.Task), text(it.Revision.ID), number(it.Revised), int64(it.Text), instant(it.First), !it.IsTask() && it.Trial == nil, it.IsTask(), text(schedule), text(alert), texts(people), it.Run.Nothing(),
			text(strings.ToLower(Source(it.Item))), it.Lands, texts(it.Homes), texts(it.Contributors()), it.State, int64(c.Sequence), by, stopped, fault, stopper, it.Words}, taleColumns(tale, it.Item)...)...)
	}
	keepsValues(b, factory, ids)
	for _, r := range c.Revisions {
		b.Queue(putsRevision, factory, r.Item, int64(r.Event), text(r.ID), text(r.Base), text(r.Change), texts(r.Paths))
	}
	for name, state := range c.Schedules {
		b.Queue(putsSchedule, factory, text(name), string(state), int64(c.Sequence))
	}
	return b
}

func keepsValues(b *pgx.Batch, factory int64, items []string) {
	if len(items) != 0 {
		b.Queue(putsValues, factory, items)
	}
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
	raised  []string
	event   uint64
}

func (w *liveWriter) Small(ids []string) ([]engine.LiveItem, error) { return w.Items(ids) }

func (w *liveWriter) Ended(since time.Time) ([]engine.LiveItem, error) {
	return w.which(inWhole, liveEnded, since)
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
	}, w.valued, w.filled)
	b.Queue(marksLive)
	if err := w.tx.SendBatch(w.ctx, b).Close(); refuses(err) {
		return refusal{err}
	} else if err != nil {
		return err
	}
	w.raised, w.event = append(w.raised, raisedBy(c, events)...), c.Sequence
	if err := w.adds(events, c.Sequence); refuses(err) {
		return w.back()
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
	f.raised, f.event = append(f.raised, w.raised...), max(f.event, w.event)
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
	if err := w.follows(head, fresh); err != nil || !more || filling {
		return more, err
	}
	_, err = w.tx.Exec(w.ctx, "UPDATE cloud.live SET filling = clock_timestamp() WHERE factory = $1", w.factory)
	return more, err
}

type Live struct {
	*liveRows
	engine.LiveHead
	Filled bool
	Last   uint64
	Added  uint64
	Heard  time.Time
	Broken []engine.LiveItem
	Named  bool
	Partly bool
	Lasts  map[string]time.Time

	open      []engine.LiveItem
	schedules map[string]json.RawMessage
	settled   map[string]ledger.Event
	heard     map[string]bool
	stuck     stuck
	raisings  map[string]int64
	detached  []cloud.Detached
	living    living
	gap       []ledger.Event
	told      *Told
	made      map[string]*engine.Tale
	spent     time.Duration
}

type stuck struct {
	Count int
	ID    string
	Title string
	Event uint64
	Fault string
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

func (l *Live) Hosts() ([]cloud.Host, error) { return l.living.hosts() }

func (l *Live) Versions() map[string]int64 { return l.raisings }

func (l *Live) Detached() []cloud.Detached { return l.detached }

func (l *Live) Since() uint64 {
	if l.stuck.Count != 0 && (l.Stopped == 0 || l.stuck.Event < l.Stopped) {
		return l.stuck.Event
	}
	return l.Stopped
}

func (l *Live) Behind() bool { return l.Sequence < l.Last }

func (l *Live) Lags(what string) string {
	switch {
	case l.Behind() && l.Stopped == l.Sequence+1:
		return fmt.Sprintf("%s is behind: event %d cannot be worked in, and nothing after it is shown. %s", what, l.Stopped, l.Fault)
	case l.Behind():
		return fmt.Sprintf("%s is behind: the events from %d on are still being read.", what, l.Sequence+1)
	case l.stuck.Count != 0 || l.Stopped != 0:
		first, about, why := l.Stopped, "", l.Fault
		if l.stuck.Count != 0 && (first == 0 || l.stuck.Event < first) {
			first, about, why = l.stuck.Event, fmt.Sprintf(" %q is shown as it was before.", cmp.Or(l.stuck.Title, l.stuck.ID)), l.stuck.Fault
		}
		more := ""
		if l.stuck.Count > 1 {
			more = fmt.Sprintf(" %d stories are behind.", l.stuck.Count)
		}
		return fmt.Sprintf("%s is behind since event %d, which cannot be worked in.%s%s %s", what, first, about, more, why)
	}
	return ""
}

func (l *Live) Close() { l.tx.Rollback(context.WithoutCancel(l.ctx)) }

func (l *Live) Open() ([]engine.LiveItem, error) { return l.open, nil }

func (l *Live) Schedules(string) (map[string]json.RawMessage, error) { return l.schedules, nil }

func (s *Server) opensLive(ctx context.Context, tx pgx.Tx, factory int64, dated bool, shown string) (*Live, error) {
	l := &Live{Lasts: map[string]time.Time{}, liveRows: &liveRows{ctx: ctx, tx: tx, factory: factory, sets: &s.by.sets}, schedules: map[string]json.RawMessage{}, settled: map[string]ledger.Event{}, heard: map[string]bool{}}
	all, held, sets := l.sets.known(factory)
	var last lastEvent
	var applied []appliedSet
	b := &pgx.Batch{}
	l.heads(b, headAhead, &l.LiveHead, &l.Filled, []any{&l.Added, &last, &l.schedules, &applied, &l.raisings, &l.detached, &l.living}, all, held, sectionsWith(shown), forgotten, Lease)
	var found []engine.LiveItem
	items := inBare
	if dated {
		items = inDated
	}
	if shown == "" {
		l.asks(b, items+liveBegun, &found, nil)
	} else {
		l.asks(b, items+liveBegun+" UNION ALL "+inWhole+liveShut, &found, nil, text(shown))
	}
	if err := l.sends(b); err != nil {
		return l, err
	}
	l.Last = last.Sequence
	if err := l.unborn(); err != nil {
		return l, err
	}
	l.Heard, _ = time.Parse(time.RFC3339Nano, last.At)
	for _, s := range applied {
		if err := l.applies(s.Version, s.Event, s.Said, sets); err != nil {
			return l, l.breaks(err)
		}
	}
	if err := l.paths(found); err != nil {
		return l, err
	}
	for _, it := range found {
		if it.Open {
			l.open, l.Lasts[it.ID] = append(l.open, it), it.Last
		} else if it.ID == shown {
			l.open = append(l.open, it)
		}
		if it.Stopped != 0 {
			l.Broken = append(l.Broken, it)
			if l.stuck.Count++; l.stuck.Event == 0 || it.Stopped < l.stuck.Event {
				l.stuck.ID, l.stuck.Title, l.stuck.Event, l.stuck.Fault = it.ID, it.Title, it.Stopped, it.Fault
			}
		}
	}
	if l.Filled {
		err := l.turning(&l.LiveHead)
		return l, err
	}
	return l, nil
}

func (l *Live) paths(found []engine.LiveItem) error {
	versions := []string{l.Version}
	for _, it := range found {
		versions = append(versions, it.Version)
	}
	slices.Sort(versions)
	sets, err := l.Sets(slices.DeleteFunc(slices.Compact(versions), func(version string) bool { return version == "" }))
	if err != nil {
		return err
	}
	reads := func(version, flow string) bool { return sets[version] == nil || sets[version].ReadsPaths(flow) }
	at, ids := map[string][]engine.LiveRevision{}, []string{}
	for _, it := range found {
		if len(it.Revisions) != 0 && (reads(it.Version, it.Workflow) || reads(l.Version, it.Workflow)) {
			at[it.ID], ids = it.Revisions, append(ids, it.ID)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	rows, err := l.query(pathsOf, ids)
	if err != nil {
		return l.breaks(err)
	}
	var item, id string
	var event uint64
	var paths []string
	_, err = pgx.ForEachRow(rows, []any{&item, &event, &id, &paths}, func() error {
		for i, r := range at[item] {
			if r.Event == event && r.ID == id {
				at[item][i].Paths = slices.Clone(paths)
			}
		}
		return nil
	})
	return l.breaks(err)
}

func (r *liveRows) turning(head *engine.LiveHead) error {
	if head.Turns == nil {
		head.Turns = &engine.Turns{}
	}
	if head.Turns.To == head.Sequence {
		return nil
	}
	var of struct{ Troubles []struct{ ID uint64 } }
	if len(head.State) != 0 {
		if err := json.Unmarshal(head.State, &of); err != nil {
			return err
		}
	}
	var changed []ledger.Event
	if len(of.Troubles) != 0 {
		names := []string{}
		for _, t := range of.Troubles {
			names = append(names, strconv.FormatUint(t.ID, 10))
		}
		all, err := r.Told(names)
		if err != nil {
			return err
		}
		changed = slices.DeleteFunc(all, func(e ledger.Event) bool {
			return e.Operation != engine.OpTroubleChanged || e.Sequence <= head.Turns.To || e.Sequence > head.Sequence
		})
	}
	turns, err := head.Turned(changed, head.Sequence)
	head.Turns = turns
	return err
}

func (s *Server) Live(ctx context.Context, in Access, dated bool, shown string) (*Live, error) {
	if in.id == 0 {
		return nil, cloud.ErrNotFound
	}
	return s.LiveOf(ctx, in.id, dated, shown)
}

func (s *Server) LiveOf(ctx context.Context, factory int64, dated bool, shown string) (*Live, error) {
	for caught := false; ; caught = true {
		tx, err := s.lives.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
		if err != nil {
			return nil, err
		}
		l, err := s.opensLive(ctx, tx, factory, dated, shown)
		late := err == nil && !caught && l.Filled && l.Behind() && !halted(l.LiveHead, l.halter, s.by.program)
		if err == nil && !late && l.Filled {
			return l, nil
		}
		if l.Close(); err != nil {
			return nil, err
		}
		if !late {
			return nil, s.unread(ctx, factory)
		}
		if err := s.CatchUpOf(ctx, factory); err != nil {
			return nil, err
		}
	}
}

func (l *Live) unborn() error {
	if l.Filled || l.Last != 0 {
		return nil
	}
	return l.tx.QueryRow(l.ctx, "SELECT NOT EXISTS (SELECT FROM cloud.events WHERE factory = $1)", l.factory).Scan(&l.Filled)
}

func (s *Server) CatchUpOf(ctx context.Context, factory int64) error {
	return s.by.catchesUpSoon(ctx, &s.turns, s.lives, factory)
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
	return s.by.underLock(ctx, &s.turns, s.lives, factory, do)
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
		w := &liveWriter{liveRows: &liveRows{ctx: ctx, tx: tx, factory: factory, sets: &by.sets}, program: by.program}
		if err := do(w); err != nil {
			return err
		}
		return raises(ctx, tx, factory, w.event, w.raised...)
	})
}

func (s *Server) catchesUp(ctx context.Context, factory int64) (more bool, err error) {
	err = s.underLock(ctx, factory, func(w *liveWriter) error {
		if more, err = w.takes(nil, false); err != nil || more {
			return err
		}
		_, err = w.tx.Exec(ctx, "UPDATE cloud.live SET filling = NULL WHERE factory = $1 AND filling IS NOT NULL", factory)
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

func (s *Server) Unname(ctx context.Context) error {
	rows, err := s.lives.Query(ctx, namedFlows)
	if err != nil {
		return err
	}
	all, err := pgx.CollectRows(rows, pgx.RowToStructByPos[namedFlow])
	if err != nil {
		return err
	}
	for _, of := range all {
		if err := s.underLock(ctx, of.Factory, func(w *liveWriter) error { return w.unnames(of) }); err != nil {
			return err
		}
	}
	return nil
}

type namedFlow struct {
	Factory                int64
	Version, Flow, Current string
}

func (w *liveWriter) unnames(of namedFlow) error {
	sets, err := w.Sets([]string{of.Version, of.Current})
	if err != nil {
		return err
	}
	for _, version := range []string{of.Version, of.Current} {
		if set := sets[version]; set == nil || set.ReadsPaths(of.Flow) {
			return nil
		}
	}
	_, err = w.tx.Exec(w.ctx, unnamesFlow, of.Factory, of.Version, of.Flow, of.Current)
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
