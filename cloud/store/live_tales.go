package store

import (
	"cmp"
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/internal/whole"
	"github.com/orbelle/satelle/v2/ledger"
)

const (
	talesAtOnce = 20
	talesFor    = 25 * time.Millisecond

	ofSubject = "e.factory = $1 AND left(" + liveSubject + ", 100) = left(%[1]s, 100) AND " + liveSubject + " = %[1]s"

	putsTrouble = "INSERT INTO cloud.live_troubles (factory, id, ended, state) VALUES ($1, $2, $3, $4) ON CONFLICT (factory, id) DO UPDATE SET (ended, state) = (excluded.ended, excluded.state)"
	putsStray   = "INSERT INTO cloud.live_strays (factory, event, reached, state) VALUES ($1, $2, $3, $4) ON CONFLICT (factory, event) DO UPDATE SET state = excluded.state"
	putsTale    = "UPDATE cloud.live_items SET (tale, visited, stood, checked, breached, talks, written_by) = ($3, $4, $5, $6, $7, $8, $9) WHERE factory = $1 AND id = $2"
	raising     = "SELECT cloud.raises($1, $2, $3)"
	itemSection = "item:"
)

var (
	taleSince = slices.IndexFunc(Schema, func(v Version) bool { return strings.Contains(v.Tables, "CREATE TABLE cloud.live_sections") }) + 1
	older     = fmt.Sprintf("i.written_by < %d", taleSince)
	lacksTale = "(i.tale IS NULL OR " + older + ")"

	toldOf = "SELECT e.event FROM unnest($2::text[]) s (id) CROSS JOIN LATERAL (SELECT e.sequence, e.event FROM cloud.events e WHERE " + fmt.Sprintf(ofSubject, "s.id") + " OFFSET 0) e ORDER BY e.sequence"

	historyOf = `WITH i AS MATERIALIZED (SELECT i.id, CASE WHEN NOT ` + lacksTale + ` THEN i.tale::text END AS tale, CASE jsonb_typeof(i.state->'Stories') WHEN 'array' THEN i.state->'Stories' ELSE '[]' END AS stories FROM cloud.live_items i WHERE factory = $1 AND id = ANY($2))
		SELECT i.id, 0::bigint, NULL::text, i.tale FROM i
		UNION ALL SELECT i.id, e.sequence, e.event, NULL FROM i CROSS JOIN LATERAL (SELECT e.sequence, e.event FROM cloud.events e WHERE ` + fmt.Sprintf(ofSubject, "i.id") + ` OFFSET 0) e
		UNION ALL SELECT i.id, e.sequence, e.event, NULL FROM i CROSS JOIN LATERAL jsonb_array_elements_text(i.stories) s (id) CROSS JOIN LATERAL (SELECT e.sequence, e.event FROM cloud.events e WHERE ` + fmt.Sprintf(ofSubject, "s.id") + ` AND strpos(e.event, '"Operation":"` + engine.OpCreated + `"') <> 0 OFFSET 0) e
		ORDER BY 2`

	crewsOf = "SELECT e.event FROM (SELECT '' AS id UNION SELECT version FROM cloud.live_sets WHERE factory = $1) s CROSS JOIN LATERAL (SELECT e.sequence, e.event FROM cloud.events e WHERE " + fmt.Sprintf(ofSubject, "s.id") +
		` AND (strpos(e.event, '"Operation":"` + engine.OpApplied + `"') <> 0 OR strpos(e.event, '"Operation":"member.') <> 0) OFFSET 0) e ORDER BY e.sequence`

	sections = []string{"active", "agents", "epics", "flows", "inbox", "load", "machines", "members", "menu", "needs", "performance", "settings", "status", "stories", "tasks", "values", "waits"}
)

func SectionOf(item string) string {
	if len(item) > mostName {
		item = hex.EncodeToString(hash(item))
	}
	return itemSection + item
}

func sectionsWith(items ...string) []string {
	all := slices.Clone(sections)
	for _, item := range items {
		if item != "" {
			all = append(all, SectionOf(item))
		}
	}
	return all
}

func OfItem(section string) bool {
	return strings.HasPrefix(section, itemSection) && len(section) <= mostName+len(itemSection)
}

func OfMachines(section string) bool { return slices.Contains(ofMachines, section) || OfItem(section) }

func raises(ctx context.Context, tx pgx.Tx, factory int64, event uint64, names ...string) error {
	if len(names) == 0 {
		return nil
	}
	_, err := tx.Exec(ctx, raising, factory, names, int64(event))
	return err
}

func raisedBy(c engine.LiveChange, events []ledger.Event) (names []string) {
	names = []string{"active", "performance", "status", "waits"}
	var state map[string]json.RawMessage
	json.Unmarshal(c.State, &state)
	delete(state, "At")
	delete(state, "Until")
	if len(state)+len(c.Sets)+len(c.Schedules) != 0 || c.Stopped != 0 {
		names = append(names, sections...)
	}
	for _, it := range c.Items {
		names = append(names, SectionOf(it.ID), "agents", "inbox", "machines", "needs", "stories")
		if it.Moves {
			names = append(names, "epics", "tasks", "flows")
		}
		if it.Values {
			names = append(names, "values")
		}
		if it.Moves || counts(it.State) {
			names = append(names, "menu")
		}
	}
	for _, e := range events {
		if e.Subject != "" && nameable(e.Subject) {
			names = append(names, SectionOf(e.Subject))
		}
		if ofItems, _, _ := strings.Cut(engine.OpCreated, "."); strings.HasPrefix(e.Operation, ofItems+".") || strings.HasPrefix(e.Operation, "message.") {
			continue
		}
		names = append(names, "agents", "machines", "members", "needs", "settings")
	}
	slices.Sort(names)
	return slices.Compact(names)
}

var uncounted = []string{"Attached", "Authors", "Entries", "Families", "Messages", "Sessions", "Talk", "Text", "Wishes"}

func counts(state string) bool {
	var changed map[string]json.RawMessage
	return json.Unmarshal([]byte(state), &changed) != nil || slices.ContainsFunc(slices.Collect(maps.Keys(changed)), func(name string) bool { return !slices.Contains(uncounted, name) })
}

func (r *liveRows) events(do string, args ...any) ([]ledger.Event, error) {
	rows, err := r.tx.Query(r.ctx, do, append([]any{r.factory}, args...)...)
	if err != nil {
		return nil, r.breaks(err)
	}
	all, err := pgx.CollectRows(rows, event)
	return all, r.breaks(err)
}

func (r *liveRows) Told(ids []string) ([]ledger.Event, error) { return r.events(toldOf, texts(ids)) }

func (r *liveRows) Carriers(ids []string, spans []engine.Span) ([]ledger.Event, error) {
	from, to := []int64{}, []int64{}
	for _, s := range spans {
		from, to = append(from, int64(s.From)), append(to, int64(s.To))
	}
	rows, err := r.tx.Query(r.ctx, "SELECT DISTINCT i.id FROM unnest($2::bigint[], $3::bigint[]) s (a, b) JOIN cloud.live_items i ON i.factory = $1 AND i.ended AND i.closed > s.a AND i.closed < s.b WHERE i.task", r.factory, from, to)
	if err != nil {
		return nil, r.breaks(err)
	}
	more, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, r.breaks(err)
	}
	more = append(more, ids...)
	if slices.Sort(more); len(more) == 0 {
		return nil, nil
	}
	return r.Told(slices.Compact(more))
}

func (r *liveRows) crews() ([]engine.Crew, error) {
	if r.crew == nil {
		events, err := r.events(crewsOf)
		if err != nil {
			return nil, err
		}
		crews, err := engine.Crews(events)
		if err != nil {
			return nil, err
		}
		r.crew = append([]engine.Crew{}, crews...)
	}
	return r.crew, nil
}

type History struct {
	Tale   *engine.Tale
	Events []ledger.Event
}

func (r *liveRows) histories(head engine.LiveHead, ids []string) (map[string]*History, error) {
	all := map[string]*History{}
	rows, err := r.tx.Query(r.ctx, historyOf, r.factory, texts(ids))
	if err != nil {
		return nil, r.breaks(err)
	}
	var id string
	var at int64
	var told, tale *string
	_, err = pgx.ForEachRow(rows, []any{&id, &at, &told, &tale}, func() (err error) {
		h := all[id]
		if h == nil {
			h = &History{}
			all[id] = h
		}
		switch {
		case told != nil:
			var e ledger.Event
			if err := json.Unmarshal([]byte(*told), &e); err != nil {
				return err
			}
			if takes := engine.TakenBy(e); e.Subject == id || takes != nil && slices.Contains(takes.Requests, id) {
				h.Events = append(h.Events, e)
			}
		case tale != nil:
			h.Tale, err = engine.ReadTale([]byte(*tale))
		}
		return err
	})
	if err != nil {
		return nil, r.breaks(err)
	}
	for id, h := range all {
		h.Events = slices.DeleteFunc(h.Events, func(e ledger.Event) bool { return e.Sequence > head.Sequence })
		if h.Tale == nil {
			h.Tale, _ = engine.TaleOf(head, r, id, h.Events, r.crews)
			if r.broke != nil {
				return nil, r.broke
			}
		}
	}
	return all, nil
}

func (l *Live) Log(id string, took []uint64) (log []uint64, err error) {
	if l.told.of(id) {
		return l.told.log, nil
	}
	err = l.tx.QueryRow(l.ctx, "SELECT ARRAY(SELECT e.sequence FROM cloud.events e WHERE e.sequence <= $3 AND "+fmt.Sprintf(ofSubject, "$2")+" UNION SELECT unnest($4::bigint[]) ORDER BY 1)", l.factory, id, int64(l.Sequence), took).Scan(&log)
	return log, err
}

func (l *Live) Histories(ids []string) (map[string]*History, error) {
	if len(ids) == 1 && l.told.of(ids[0]) && l.told.Whole {
		return map[string]*History{ids[0]: {l.told.tale, l.told.events}}, nil
	}
	return l.histories(l.LiveHead, ids)
}

func numbersOf(events []ledger.Event) (all []uint64) {
	for _, e := range events {
		if id, err := strconv.ParseUint(e.Subject, 10, 64); err == nil && strings.HasPrefix(e.Operation, "trouble.") && !slices.Contains(all, id) {
			all = append(all, id)
		}
	}
	return all
}

func (r *liveRows) ordeals(ids []uint64, last uint64) (all []*engine.Ordeal, err error) {
	if len(ids) == 0 {
		return nil, nil
	}
	names := make([]string, len(ids))
	for i, id := range ids {
		names[i] = strconv.FormatUint(id, 10)
	}
	events, err := r.Told(names)
	if err != nil {
		return nil, err
	}
	of := map[string][]ledger.Event{}
	for _, e := range events {
		if e.Sequence <= last && strings.HasPrefix(e.Operation, "trouble.") {
			of[e.Subject] = append(of[e.Subject], e)
		}
	}
	for _, name := range names {
		if o, err := engine.OrdealOf(of[name]); err == nil && o != nil {
			all = append(all, o)
		}
	}
	return all, nil
}

func strayIn(state string) (s engine.Stray, err error) {
	return s, whole.ReadText([]byte(state), &s, nil)
}

func (r *liveRows) straysOf(events []ledger.Event) (all []engine.Stray, err error) {
	var ruled []int64
	for _, e := range events {
		if at, rules := engine.Ruled(e); rules != nil {
			ruled = append(ruled, int64(at))
		}
	}
	if len(ruled) != 0 {
		rows, err := r.tx.Query(r.ctx, "SELECT state::text FROM cloud.live_strays WHERE factory = $1 AND event = ANY($2)", r.factory, ruled)
		if err != nil {
			return nil, err
		}
		states, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			return nil, err
		}
		for _, state := range states {
			s, err := strayIn(state)
			if err != nil {
				return nil, err
			}
			all = append(all, s)
		}
	}
	for _, e := range events {
		at, rules := engine.Ruled(e)
		if s, there := engine.StrayOf(e); there {
			all = append(slices.DeleteFunc(all, func(o engine.Stray) bool { return o.Event == s.Event }), s)
		} else if i := slices.IndexFunc(all, func(s engine.Stray) bool { return s.Event == at }); rules != nil && i >= 0 {
			rules(&all[i])
		}
	}
	return all, nil
}

var beside = []string{engine.OpPast, engine.OpPastSeen, engine.OpExplained, engine.OpTroubleRaised, engine.OpTroubleChanged, engine.OpTroubleEnded, engine.OpTroubleAsked, engine.OpTroubleAnswered, engine.OpTroubleResolved}

func (w *liveWriter) adds(events []ledger.Event, last uint64) error {
	events = slices.DeleteFunc(slices.Clone(events), func(e ledger.Event) bool { return !slices.Contains(beside, e.Operation) })
	if len(events) == 0 {
		return nil
	}
	b := &pgx.Batch{}
	troubles, err := w.ordeals(numbersOf(events), last)
	if err != nil {
		return err
	}
	for _, o := range troubles {
		state, err := whole.WriteText(o.Trouble, nil)
		if err != nil {
			return err
		}
		b.Queue(putsTrouble, w.factory, int64(o.ID), instant(o.Over), string(state))
	}
	strays, err := w.straysOf(events)
	if err != nil {
		return err
	}
	for _, s := range strays {
		state, err := whole.WriteText(s, nil)
		if err != nil {
			return err
		}
		b.Queue(putsStray, w.factory, int64(s.Event), s.Reached, string(state))
	}
	b.Queue(marksLive)
	return w.tx.SendBatch(w.ctx, b).Close()
}

func (s *Server) addsBeside(ctx context.Context, factory int64) (more bool, err error) {
	err = s.underLock(ctx, factory, func(w *liveWriter) error {
		var added, last int64
		err := w.tx.QueryRow(ctx, "SELECT coalesce(added, 0), sequence FROM cloud.live WHERE factory = $1", factory).Scan(&added, &last)
		if err != nil || added == last {
			return err
		}
		to := min(added+page, last)
		more = to < last
		events, err := between(ctx, w.tx, factory, uint64(added), uint64(to), beside)
		if err != nil {
			return err
		}
		if err := w.adds(events, uint64(last)); err != nil {
			return err
		}
		if !more {
			w.raised = append(w.raised, sections...)
		}
		_, err = w.tx.Exec(ctx, "UPDATE cloud.live SET added = $2 WHERE factory = $1", factory, to)
		return err
	})
	return more, err
}

func taleOf(it engine.LiveItem) *engine.Tale {
	if it.Tale == "" {
		return nil
	}
	t, err := engine.ReadTale([]byte(it.Tale))
	if err != nil {
		return nil
	}
	return t
}

func taleColumns(t *engine.Tale, it *engine.Item) []any {
	if t == nil {
		return []any{nil, nil, nil, nil, nil, nil}
	}
	written, _ := t.Text()
	return []any{string(written), texts(t.Visited()), instant(t.Stood()), instant(t.LastCheck()), len(t.Breaches) != 0, len(it.Messages)+len(it.Wishes) != 0}
}

func (s *Server) addsTales(ctx context.Context, factory int64) (more bool, err error) {
	err = s.underLock(ctx, factory, func(w *liveWriter) error {
		head, _, err := w.begins(nil, nil)
		if err != nil {
			return err
		}
		found, err := w.which(inWhole, lacksTale+fmt.Sprintf(" ORDER BY i.open DESC, i.place DESC LIMIT %d", talesAtOnce))
		if err != nil {
			return err
		}
		more = len(found) == talesAtOnce
		b, began, ids := &pgx.Batch{}, time.Now(), []string{}
		for _, it := range found {
			if b.Len() != 0 && time.Since(began) > talesFor {
				more = true
				break
			}
			all, err := w.histories(head, []string{it.ID})
			if err != nil {
				return err
			}
			var said struct{ Messages, Wishes []struct{} }
			json.Unmarshal([]byte(it.State), &said)
			it.Messages, it.Wishes = make([]engine.Message, len(said.Messages)), make([]engine.Wish, len(said.Wishes))
			b.Queue(putsTale, append(append([]any{factory, it.ID}, taleColumns(all[it.ID].Tale, it.Item)...), len(Schema))...)
			ids, w.raised = append(ids, it.ID), append(w.raised, SectionOf(it.ID))
		}
		if b.Len() == 0 {
			return nil
		}
		keepsValues(b, factory, ids)
		return w.tx.SendBatch(ctx, b).Close()
	})
	return more, err
}

func (l *Live) tales(ids []string) (map[string]*engine.Tale, error) {
	all := map[string]*engine.Tale{}
	for some := range slices.Chunk(ids, page) {
		found, err := l.Histories(some)
		if err != nil {
			return nil, err
		}
		for id, h := range found {
			all[id] = h.Tale
		}
	}
	return all, nil
}

func (l *Live) besides(gap *[]ledger.Event) error {
	if *gap != nil || l.Added >= l.Sequence {
		return nil
	}
	events, err := between(l.ctx, l.tx, l.factory, l.Added, l.Sequence, beside)
	*gap = append([]ledger.Event{}, events...)
	return err
}

type LiveTrouble struct {
	engine.Trouble
	Ended time.Time
}

func (l *Live) TroublesSince(at time.Time) ([]LiveTrouble, error) {
	if err := l.besides(&l.gap); err != nil {
		return nil, err
	}
	found := map[uint64]LiveTrouble{}
	rows, err := l.tx.Query(l.ctx, "SELECT state::text, coalesce(ended, '0001-01-01') FROM cloud.live_troubles WHERE factory = $1 AND (ended IS NULL OR ended > $2)", l.factory, at)
	if err != nil {
		return nil, err
	}
	var state string
	var ended time.Time
	if _, err := pgx.ForEachRow(rows, []any{&state, &ended}, func() error {
		t := LiveTrouble{Ended: ended.UTC()}
		err := whole.ReadText([]byte(state), &t.Trouble, nil)
		found[t.ID] = t
		return err
	}); err != nil {
		return nil, err
	}
	late, err := l.ordeals(numbersOf(l.gap), l.Sequence)
	for _, o := range late {
		if delete(found, o.ID); o.Over.IsZero() || o.Over.After(at) {
			found[o.ID] = LiveTrouble{o.Trouble, o.Over}
		}
	}
	return slices.SortedFunc(maps.Values(found), func(a, b LiveTrouble) int { return cmp.Compare(a.ID, b.ID) }), err
}

func (l *Live) TroubleEvents(id uint64) ([]ledger.Event, error) {
	events, err := l.Told([]string{strconv.FormatUint(id, 10)})
	return slices.DeleteFunc(events, func(e ledger.Event) bool {
		return e.Sequence > l.Sequence || !strings.HasPrefix(e.Operation, "trouble.")
	}), err
}

func (l *Live) strays(states []string, since time.Time) (all []engine.Stray, err error) {
	for _, state := range states {
		s, err := strayIn(state)
		if err != nil {
			return nil, err
		}
		all = append(all, s)
	}
	if err := l.besides(&l.gap); err != nil {
		return nil, err
	}
	late, err := l.straysOf(l.gap)
	for _, s := range late {
		i := slices.IndexFunc(all, func(o engine.Stray) bool { return o.Event == s.Event })
		switch {
		case i >= 0:
			all[i] = s
		case s.Reached.After(since):
			all = append(all, s)
		}
	}
	return all, err
}

func raisesAll(ctx context.Context, tx pgx.Tx, factory int64) error {
	rows, err := tx.Query(ctx, "SELECT subject FROM cloud.acts WHERE factory = $1 AND event IS NULL AND subject <> '' AND xmin::text = (txid_current() % 4294967296)::text", factory)
	if err != nil {
		return err
	}
	about, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return err
	}
	names := slices.Clone(sections)
	for _, item := range about {
		names = append(names, SectionOf(item))
	}
	return raises(ctx, tx, factory, 0, names...)
}

var ofMachines = []string{"active", "agents", "machines", "menu", "needs", "status", "waits"}

func raisedByAct(about string) []string {
	return []string{"active", "inbox", "menu", "needs", "stories", "waits", SectionOf(about)}
}

func raisesActs(ctx context.Context, tx pgx.Tx, factory int64, act string) error {
	rows, err := tx.Query(ctx, "SELECT subject FROM cloud.acts WHERE factory = $1 AND id = $2 UNION SELECT subject FROM cloud.proposals WHERE factory = $1 AND id = $2", factory, act)
	if err != nil {
		return err
	}
	about, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return err
	}
	var names []string
	for _, item := range about {
		names = append(names, raisedByAct(item)...)
	}
	return raises(ctx, tx, factory, 0, names...)
}
