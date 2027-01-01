package store

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/query"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/ledger"
)

const (
	farBack = 5000

	never    = "'0001-01-01T00:00:00Z'::timestamptz"
	onlyWork = "i.factory = $1 AND "
	lookedAt = "FROM (%s) l"
	saidIn   = `FROM (%s) l CROSS JOIN LATERAL json_to_record(cloud.told(l.event)) AS x ("At" text, "Actor" text, "ActorKind" text, "Operation" text, "Subject" text, "Station" text, "Host" text, "Evidence" text)`
	wordsOf  = `SELECT e.event FROM cloud.live_events v CROSS JOIN LATERAL (SELECT event FROM cloud.events WHERE factory = v.factory AND sequence = v.event OFFSET 0) e
		WHERE v.factory = $1 AND v.item = $2 AND (v.event = ANY($3) OR cloud.told(e.event)->>'Operation' = ANY($4)) ORDER BY v.event`
)

var errNotReady = cloud.Refuse(http.StatusConflict, "the rows of this factory are still being filled, and its questions are not answered from them yet: ask again in a while, or ask satelle query without --server")

type asker struct {
	asks
	own map[string]func(a *asker) query.Column
	of  map[string]query.Column
}

func (a *asker) field(name string) query.Column {
	if made := a.own[name]; made != nil {
		return made(a)
	}
	return a.of[name]
}

func stamp(at time.Time) string { return strings.TrimSuffix(at.UTC().Format(time.RFC3339Nano), "Z") }

func (a *asker) moment(f query.Column, at time.Time) string {
	if f.Kind == query.OfAt {
		return a.arg(stamp(at)) + `::text COLLATE "C"`
	}
	return a.arg(at) + "::timestamptz"
}

func ofType[T any](all []any) []T {
	one := []T{}
	for _, v := range all {
		one = append(one, v.(T))
	}
	return one
}

func (a *asker) named(f query.Column, one []any) string {
	switch f.Kind {
	case query.OfTruth:
		return f.Expr + " = ANY(" + a.arg(ofType[bool](one)) + "::boolean[])"
	case query.OfNumber:
		return f.Expr + " = ANY(" + a.arg(ofType[int64](one)) + "::bigint[])"
	case query.OfMoment:
		return f.Expr + " = ANY(" + a.arg(ofType[time.Time](one)) + "::timestamptz[])"
	case query.OfAt:
		all := []string{}
		for _, at := range ofType[time.Time](one) {
			all = append(all, stamp(at))
		}
		return f.Expr + " = ANY(" + a.arg(all) + "::text[])"
	}
	words := slices.DeleteFunc(ofType[string](one), func(v string) bool { return text(v) != v })
	if f.Kind == query.OfList {
		return f.Expr + " && " + a.arg(words) + "::text[]"
	}
	return f.Expr + " = ANY(" + a.arg(words) + "::text[])"
}

func (a *asker) keeps(c query.Condition) string {
	f := a.field(c.Field)
	if c.One != nil {
		return a.named(f, c.One)
	}
	var all []string
	expr := f.Expr
	if f.Kind == query.OfAt {
		expr += ` COLLATE "C"`
		all = append(all, f.Expr+" <> ''")
	} else if f.Kind == query.OfMoment {
		all = append(all, expr+" <> "+never)
	}
	for _, end := range []struct {
		is string
		at any
	}{{" >= ", c.Min}, {" <= ", c.Max}} {
		switch at := end.at.(type) {
		case time.Time:
			all = append(all, expr+end.is+a.moment(f, at))
		case int64:
			all = append(all, expr+end.is+a.arg(at)+"::bigint")
		}
	}
	return "(" + strings.Join(append(all, "true"), " AND ") + ")"
}

func (a *asker) moves(c query.Condition, at time.Time) string {
	f, all := a.field(c.Field), []string{"true"}
	expr := f.Expr
	if f.Kind == query.OfAt {
		expr += ` COLLATE "C"`
	}
	if c.Older != nil {
		all = append(all, expr+" <= "+a.moment(f, at.Add(-*c.Older)))
	}
	if c.Newer != nil {
		all = append(all, expr+" > "+a.moment(f, at.Add(-*c.Newer)))
	}
	return strings.Join(all, " AND ")
}

func (a *asker) order(by []query.Sorting, last string) string {
	var all []string
	for _, s := range by {
		f := a.field(s.Field)
		one := f.Expr
		if f.Kind == query.OfWords || f.Kind == query.OfAt {
			one = "(" + one + `) COLLATE "C"`
		}
		if s.Down {
			one += " DESC"
		}
		all = append(all, one)
	}
	return " ORDER BY " + strings.Join(append(all, last), ", ")
}

func names(q query.Asked, field string) bool {
	return slices.Contains(q.Give, field) || slices.ContainsFunc(q.Where, func(c query.Condition) bool { return c.Field == field }) || slices.ContainsFunc(q.Order, func(s query.Sorting) bool { return s.Field == field })
}

func (l *Live) rowsOf(a *asker, statement string) (pgx.Rows, error) {
	return l.tx.Query(l.ctx, statement, append([]any{l.factory}, a.args...)...)
}

type parkedAt struct {
	versions, flows, stands []string
	sets                    map[string]*engine.Set
}

func (l *Live) parked(q query.Asked, own *string) (at parkedAt, err error) {
	a := &asker{asks: asks{from: 1}, of: query.ItemColumns}
	q.Where = slices.DeleteFunc(slices.Clone(q.Where), func(c query.Condition) bool { return c.Field == "parked" })
	still, moves := a.items(q, own)
	rows, err := l.rowsOf(a, "SELECT DISTINCT i.version, i.flow FROM cloud.live_items i WHERE "+still+" AND "+moves+" AND NOT i.ended")
	if err != nil {
		return at, err
	}
	found, err := pgx.CollectRows(rows, pgx.RowToStructByPos[struct{ Version, Flow string }])
	if err != nil || len(found) == 0 {
		return at, err
	}
	var versions []string
	for _, one := range found {
		if !slices.Contains(versions, one.Version) {
			versions = append(versions, one.Version)
		}
	}
	if at.sets, err = l.Sets(versions); err != nil {
		return at, err
	}
	for _, one := range found {
		if set := at.sets[one.Version]; set != nil {
			for name, there := range set.Workflows[one.Flow].Steps {
				if there.Park {
					at.versions, at.flows, at.stands = append(at.versions, one.Version), append(at.flows, one.Flow), append(at.stands, name)
				}
			}
		}
	}
	return at, nil
}

func (a *asks) raisedBy(person string) string {
	name, by := a.arg(text(person)), func(field string) string { return query.Key("Raised", field) }
	return name + "::text <> '' AND i.work AND (" + by("For") + " = " + name + " OR " + by("For") + " = '' AND (" + by("SignedIn") + " = " + name + " OR " + by("SignedIn") + " = '' AND " + by("Kind") + " = '" + ledger.KindPerson + "' AND " + by("By") + " = " + name + "))"
}

func (a *asker) items(q query.Asked, own *string) (still, moves string) {
	kept := []string{onlyWork + query.RowsOf[q.Part]}
	if own != nil {
		kept = append(kept, a.raisedBy(*own))
	}
	moving := []string{"true"}
	for _, c := range q.Where {
		if c.Older == nil && c.Newer == nil {
			kept = append(kept, a.keeps(c))
			continue
		}
		moving = append(moving, a.moves(c, q.At))
		c.Older, c.Newer = nil, nil
		kept = append(kept, a.keeps(c))
	}
	return strings.Join(kept, " AND "), strings.Join(moving, " AND ")
}

func (l *Live) finds(q query.Asked, own *string) (found query.Found, err error) {
	var at parkedAt
	if names(q, "parked") {
		if at, err = l.parked(q, own); err != nil {
			return found, err
		}
	}
	of, listed := query.ItemColumns, q.Part == "items"
	if listed {
		of = query.ListColumns
	}
	found.Sets = at.sets
	begins := func() *asker {
		return &asker{asks: asks{from: 1}, of: of, own: map[string]func(*asker) query.Column{"parked": func(a *asker) query.Column {
			return query.Column{Expr: "(NOT i.ended AND (i.version, i.flow, i.stands) IN (SELECT * FROM unnest(" + a.arg(append([]string{}, at.versions...)) + "::text[], " + a.arg(append([]string{}, at.flows...)) + "::text[], " + a.arg(append([]string{}, at.stands...)) + "::text[])))", Kind: query.OfTruth}
		}}}
	}
	b, a := &pgx.Batch{}, begins()
	still, moves := a.items(q, own)
	var given, turns, least []string
	for _, name := range q.Give {
		f := a.field(name)
		if f.Kind == query.OfMoment {
			f.Expr = "extract(epoch FROM " + f.Expr + ")"
		}
		given = append(given, f.Expr)
	}
	var lengths []time.Duration
	for _, c := range q.Where {
		for _, length := range []*time.Duration{c.Older, c.Newer} {
			if length != nil {
				f, n := a.field(c.Field), len(lengths)
				turns = append(turns, fmt.Sprintf(", %s AS t%d", f.Expr, n))
				least = append(least, fmt.Sprintf(", min(t%d) FILTER (WHERE t%d > %s)", n, n, a.moment(f, q.At.Add(-*length))))
				lengths = append(lengths, *length)
			}
		}
	}
	b.Queue("SELECT count(*) FILTER (WHERE m), left(md5(coalesce(string_agg(d, '' ORDER BY d COLLATE \"C\") FILTER (WHERE m), '')), 12)"+strings.Join(least, "")+
		" FROM (SELECT "+moves+" AS m, md5(jsonb_build_array("+strings.Join(given, ", ")+")::text) AS d"+strings.Join(turns, "")+" FROM cloud.live_items i WHERE "+still+") every", append([]any{l.factory}, a.args...)...).QueryRow(func(row pgx.Row) error {
		since := make([]*time.Time, len(lengths))
		into := []any{&found.Total, &found.Digest}
		for i := range since {
			into = append(into, &since[i])
		}
		if err := row.Scan(into...); err != nil {
			return err
		}
		for i, at := range since {
			if at == nil {
				continue
			}
			if turn := at.Add(lengths[i]); found.Turn.IsZero() || turn.Before(found.Turn) {
				found.Turn = turn
			}
		}
		return nil
	})
	a = begins()
	still, moves = a.items(q, own)
	what, reads := wholeRow, rowItem
	if listed {
		what, reads = a.values(q.Give)
	}
	text := "SELECT " + what + " FROM cloud.live_items i WHERE " + still + " AND " + moves + a.order(q.Order, "i.place")
	text += fmt.Sprintf(" LIMIT %d OFFSET %d", q.Most, q.Skip)
	b.Queue(text, append([]any{l.factory}, a.args...)...).Query(func(rows pgx.Rows) error {
		found.Rows, err = pgx.CollectRows(rows, reads)
		return err
	})
	err = l.tx.SendBatch(l.ctx, b).Close()
	return found, err
}

var wholeRow = "i.id, i.title, i.flow, i.stands, i.version, i.category, i.tags, i.repository, i.ended, i.carrier, " + query.ItemState

func rowItem(row pgx.CollectableRow) (any, error) {
	var of engine.Item
	var state []byte
	if err := row.Scan(&of.ID, &of.Title, &of.Workflow, &of.Step, &of.Version, &of.Category, &of.Tags, &of.Repository, &of.Ended, &of.Task, &state); err != nil {
		return nil, err
	}
	it, err := engine.ReadItem(state)
	it.ID, it.Title, it.Workflow, it.Step, it.Version, it.Category, it.Tags, it.Repository, it.Ended, it.Task = of.ID, of.Title, of.Workflow, of.Step, of.Version, of.Category, of.Tags, of.Repository, of.Ended, of.Task
	return &it, err
}

func (a *asker) values(give []string) (what string, reads func(row pgx.CollectableRow) (any, error)) {
	var given []string
	fields := make([]query.Column, len(give))
	for i, name := range give {
		fields[i] = a.field(name)
		given = append(given, fields[i].Expr)
	}
	return strings.Join(given, ", "), func(row pgx.CollectableRow) (any, error) {
		into := make([]any, len(fields))
		for i, f := range fields {
			switch f.Kind {
			case query.OfTruth:
				into[i] = new(bool)
			case query.OfList:
				into[i] = new([]string)
			case query.OfNumber:
				into[i] = new(int64)
			case query.OfNested:
				into[i] = new([]byte)
			default:
				into[i] = new(string)
			}
		}
		if err := row.Scan(into...); err != nil {
			return nil, err
		}
		values := query.Values{}
		for i, name := range give {
			switch v := into[i].(type) {
			case *bool:
				values[name] = *v
			case *[]string:
				values[name] = *v
			case *int64:
				values[name] = *v
			case *[]byte:
				read, err := fields[i].Read(*v)
				if err != nil {
					return nil, err
				}
				values[name] = read
			case *string:
				values[name] = *v
			}
		}
		return values, nil
	}
}

func (l *Live) events(q query.Asked, state engine.State, hosts []cloud.Host) (found query.Found, err error) {
	way, end := "", "max"
	if q.Span.Newest {
		way, end = " DESC", "min"
	}
	from, to := int64(min(q.Span.From, 1<<62)), int64(min(q.Span.To, l.Sequence))
	var items []string
	for _, c := range q.Where {
		if c.Field == "item" && len(c.One) != 0 && len(items) == 0 {
			if items = ofType[string](c.One); slices.ContainsFunc(items, func(id string) bool { return !nameable(id) || text(id) != id }) {
				items = nil
			}
		}
	}
	looks := func(a *asker, of string) string {
		between := " BETWEEN " + a.arg(from) + "::bigint AND " + a.arg(to) + "::bigint"
		if len(items) == 0 {
			return fmt.Sprintf("SELECT sequence%s FROM cloud.events WHERE factory = $1 AND sequence%s ORDER BY sequence%s LIMIT %d", of, between, way, farBack)
		}
		return "SELECT e.sequence" + strings.ReplaceAll(of, "event", "e.event") + " FROM cloud.live_events v JOIN cloud.events e ON e.factory = v.factory AND e.sequence = v.event WHERE v.factory = $1 AND v.item = ANY(" + a.arg(items) + "::text[]) AND v.event" + between + " ORDER BY e.sequence" + way
	}
	var hosted, called []string
	if chosen := (query.Asked{Where: q.Where, Order: q.Order}); names(chosen, "machine") {
		a := &asker{asks: asks{from: 1}}
		rows, err := l.rowsOf(a, "SELECT DISTINCT coalesce(cloud.told(l.event)->>'Host', '') FROM ("+looks(a, ", event")+") l")
		if err != nil {
			return found, err
		}
		if hosted, err = pgx.CollectRows(rows, pgx.RowTo[string]); err != nil {
			return found, err
		}
		for _, host := range hosted {
			called = append(called, cloud.Called(state.Named(host), hosts))
		}
	}
	a := &asker{asks: asks{from: 1}, of: query.EventColumns, own: map[string]func(*asker) query.Column{"machine": func(a *asker) query.Column {
		of := fmt.Sprintf(`SELECT c FROM unnest(%s::text[], %s::text[]) n (h, c) WHERE h = coalesce(x."Host", '')`, a.arg(append([]string{}, hosted...)), a.arg(append([]string{}, called...)))
		return query.Column{Expr: "coalesce((" + of + "), '')", Kind: query.OfWords}
	}}}
	in, rows := lookedAt, looks(a, ", event")
	kept := []string{"true"}
	for _, c := range q.Where {
		kept = append(kept, a.keeps(c))
		if c.Newer != nil {
			kept = append(kept, a.moves(c, q.At))
		}
	}
	text := strings.Join(kept, " AND ") + a.order(q.Order, "l.sequence"+way)
	if strings.Contains(text, `x."`) {
		in = saidIn
	}
	b := &pgx.Batch{}
	b.Queue(fmt.Sprintf("SELECT l.event "+in+" WHERE %s LIMIT %d OFFSET %d", rows, text, q.Most+1, q.Skip), append([]any{l.factory}, a.args...)...).Query(func(rows pgx.Rows) error {
		found.Rows, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (any, error) { return event(row) })
		return err
	})
	var looked int
	var last uint64
	if len(items) == 0 {
		far := &asker{asks: asks{from: 1}}
		b.Queue("SELECT count(*), coalesce("+end+"(sequence), 0) FROM ("+looks(far, "")+") l", append([]any{l.factory}, far.args...)...).QueryRow(func(row pgx.Row) error { return row.Scan(&looked, &last) })
	}
	if err := l.tx.SendBatch(l.ctx, b).Close(); err != nil {
		return found, err
	}
	if sorted := len(q.Order) != 0 && q.Order[0].Field != "id"; looked == farBack && (sorted || len(found.Rows) <= q.Most) {
		found.Stopped = last
	}
	return found, nil
}

func (l *Live) Facts(q *query.Question, hosts []cloud.Host, own *string, at time.Time) (*query.Facts, error) {
	told, _ := q.Items("work", "messages")
	whole, _ := q.Items("item")
	runs, all := q.Items("runs")
	if all {
		rows, err := l.tx.Query(l.ctx, "SELECT id FROM cloud.live_items i WHERE factory = $1 AND open AND jsonb_typeof(state->'Open') = 'object' AND state->'Open' <> '{}'", l.factory)
		if err != nil {
			return nil, err
		}
		if runs, err = pgx.CollectRows(rows, pgx.RowTo[string]); err != nil {
			return nil, err
		}
	}
	clean := func(ids []string) []string {
		return slices.DeleteFunc(ids, func(id string) bool { return text(id) != id })
	}
	told, runs = clean(told), clean(runs)
	book, err := engine.OpenStories(l.LiveHead, l, slices.Concat(told, clean(whole), runs))
	if err != nil {
		return nil, err
	}
	if untold := book.Untold(told); len(untold) != 0 {
		events, err := l.Events(untold)
		if err != nil {
			return nil, err
		}
		book.Tells(told, events)
	}
	if slices.Contains(q.Asks(), "applied") {
		if err := book.Needs(l.Version); err != nil {
			return nil, err
		}
	}
	f := &query.Facts{Event: l.Sequence, Hash: l.Hash, At: at, Hosts: hosts, Reads: func(string) error { return nil }}
	book.View(func(applied engine.Applied, state engine.State) { f.Applied, f.State = applied, state })
	f.Item = func(id string) (it engine.Item, found bool, err error) {
		if at := f.State.Items[id]; at != nil {
			it, found = *at, true
		}
		return it, found, nil
	}
	f.Worker = func(name string) string { return cloud.Called(f.State.Named(name), hosts) }
	f.Find = func(asked query.Asked) (query.Found, error) {
		if asked.Part == "events" {
			return l.events(asked, f.State, hosts)
		}
		return l.finds(asked, own)
	}
	f.Of = func(part string, named []any) ([]query.Values, error) {
		switch part {
		case "item":
			return l.whole(book, ofType[string](named))
		case "applied":
			return []query.Values{query.InForce(f.Applied, f.State)}, nil
		case query.Versions:
			return l.versions(ofType[string](named))
		case "status":
			return l.status(hosts, at)
		}
		return l.records(ofType[int64](named))
	}
	return f, nil
}

func (l *Live) whole(book *engine.Book, ids []string) (all []query.Values, err error) {
	for _, id := range ids {
		if text(id) != id {
			continue
		}
		var numbers []int64
		for _, at := range book.TextsOf(id) {
			numbers = append(numbers, int64(at))
		}
		events, err := l.eventsOf(wordsOf, l.factory, id, numbers, engine.WithWords())
		if err != nil {
			return nil, err
		}
		it, found, err := book.WholeItem(id, events)
		if err != nil {
			return nil, err
		}
		if !found {
			continue
		}
		state, err := engine.WriteItem(it)
		if err != nil {
			return nil, err
		}
		all = append(all, query.Values{"id": id, "state": json.RawMessage(state)})
	}
	return all, nil
}

func (l *Live) versions(named []string) (all []query.Values, err error) {
	named = slices.DeleteFunc(named, func(version string) bool { return text(version) != version })
	sets, err := l.Sets(named)
	if err != nil {
		return nil, err
	}
	rows, err := l.tx.Query(l.ctx, "SELECT version, event FROM cloud.live_sets WHERE factory = $1 AND version = ANY($2) ORDER BY event", l.factory, named)
	if err != nil {
		return nil, err
	}
	var version string
	var at int64
	_, err = pgx.ForEachRow(rows, []any{&version, &at}, func() error {
		if set := sets[version]; set != nil {
			all = append(all, query.Values{"id": version, "event": at, "commit": query.CommitOf(set), "set": set})
		}
		return nil
	})
	return all, err
}

type unmoved struct{}

func (unmoved) Read(uint64) ([]ledger.Event, error) { return nil, nil }

func (unmoved) Append([]ledger.Event) error { return errors.New("a question writes nothing") }

func (l *Live) status(hosts []cloud.Host, at time.Time) ([]query.Values, error) {
	book, err := engine.OpenLive(unmoved{}, l.LiveHead, &liveRows{ctx: l.ctx, tx: l.tx, factory: l.factory, sets: l.sets}, func() time.Time { return at }, func(engine.Applied, engine.State) []uint64 { return nil })
	if err != nil {
		return nil, err
	}
	o := query.StatusOf{At: at, Crew: query.Crew{Hosts: hosts}}
	if o.Due, err = book.Due(); err != nil {
		return nil, err
	}
	book.View(func(applied engine.Applied, state engine.State) { o.Applied, o.State = applied, state })
	if o.Applied.Sets[o.Applied.Current] == nil {
		return nil, nil
	}
	if o.State.Items, err = l.worded(book, o.State); err != nil {
		return nil, err
	}
	asides, err := l.asides()
	if err != nil {
		return nil, err
	}
	return []query.Values{o.Says(asides, book.Left)}, nil
}

func (l *Live) worded(book *engine.Book, state engine.State) (map[string]*engine.Item, error) {
	var ids, ended []string
	var numbers []uint64
	for _, id := range state.Order {
		if it := state.Items[id]; it.Ended && slices.ContainsFunc(it.Wishes, func(w engine.Wish) bool { return w.State == engine.WishOpen }) {
			ended = append(ended, id)
		}
	}
	if err := book.Meets(true, ended...); err != nil {
		return nil, err
	}
	for _, id := range state.Order {
		it, from := state.Items[id], len(numbers)
		for _, w := range it.Wishes {
			if w.State == engine.WishOpen {
				numbers = append(numbers, w.ID)
			}
		}
		for _, a := range it.Attached {
			numbers = append(numbers, a.Event)
		}
		if len(numbers) != from {
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 {
		return state.Items, nil
	}
	events, err := l.Events(numbers)
	if err != nil {
		return nil, err
	}
	items := maps.Clone(state.Items)
	for _, id := range ids {
		it, _, err := book.WholeItem(id, events)
		if err != nil {
			return nil, err
		}
		items[id] = &it
	}
	return items, nil
}

func (l *Live) asides() (asides query.Asides, err error) {
	notes, err := l.eventsOf("SELECT event FROM cloud.events WHERE factory = $1 AND "+asideNote+" AND sequence <= $2 ORDER BY sequence", l.factory, int64(l.Sequence))
	if err != nil {
		return asides, err
	}
	for _, e := range notes {
		if err := asides.Follow(e); err != nil {
			return asides, err
		}
	}
	if len(asides.List) == 0 {
		return asides, nil
	}
	var items []string
	for _, p := range asides.List {
		items = append(items, p.Item)
	}
	since, err := l.eventsOf("SELECT e.event FROM (SELECT DISTINCT event FROM cloud.live_events WHERE factory = $1 AND item = ANY($2) AND event > $3 AND event <= $4) v JOIN cloud.events e ON e.factory = $1 AND e.sequence = v.event WHERE NOT "+strings.ReplaceAll(asideNote, "event,", "e.event,"),
		l.factory, items, int64(notes[0].Sequence), int64(l.Sequence))
	if err != nil {
		return asides, err
	}
	all := append(notes, since...)
	slices.SortFunc(all, func(a, b ledger.Event) int { return cmp.Compare(a.Sequence, b.Sequence) })
	asides = query.Asides{}
	for _, e := range all {
		if err := asides.Follow(e); err != nil {
			return asides, err
		}
	}
	return asides, nil
}

func (l *Live) eventsOf(statement string, args ...any) ([]ledger.Event, error) {
	rows, err := l.tx.Query(l.ctx, statement, args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, event)
}

func (l *Live) records(numbers []int64) ([]query.Values, error) {
	rows, err := l.tx.Query(l.ctx, "SELECT hash, event FROM cloud.events WHERE factory = $1 AND sequence = ANY($2) AND sequence <= $3 ORDER BY sequence", l.factory, numbers, int64(l.Sequence))
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (query.Values, error) {
		var hash, text string
		var e ledger.Event
		if err := row.Scan(&hash, &text); err != nil {
			return nil, err
		}
		err := json.Unmarshal([]byte(text), &e)
		return query.Values{"id": int64(e.Sequence), "hash": hash, "prev": e.Prev, "event": json.RawMessage(text)}, err
	})
}

func (l *Live) HashOf(at uint64) (hash string, err error) {
	err = l.tx.QueryRow(l.ctx, "SELECT hash FROM cloud.events WHERE factory = $1 AND sequence = $2", l.factory, int64(min(at, 1<<62))).Scan(&hash)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	return hash, err
}

func (l *Live) asked(q *query.Question, own *string) error {
	head := &pgx.Batch{}
	l.heads(head, headAsked, &l.LiveHead, &l.Filled, []any{&l.Named, &l.Last})
	if err := l.sends(head); err != nil {
		return err
	}
	if err := l.unborn(); err != nil {
		return err
	}
	l.Named = l.Named || l.Last == 0 && l.Filled
	if !l.Named {
		return nil
	}
	ids, all := q.Items()
	if ids = slices.DeleteFunc(ids, func(id string) bool { return text(id) != id }); all {
		ids = nil
	} else if ids == nil {
		ids = []string{}
	}
	a, whose := &asks{args: []any{l.factory, ids}}, "true"
	if own != nil {
		whose = a.raisedBy(*own)
	}
	rows, err := l.tx.Query(l.ctx, fmt.Sprintf(stuckLive, whose), a.args...)
	if err != nil {
		return err
	}
	of, err := pgx.CollectRows(rows, pgx.RowToStructByPos[stuck])
	if len(of) != 0 {
		l.stuck = of[0]
	}
	return err
}

func (s *Server) Asked(ctx context.Context, in Access, q *query.Question, own *string) (*Live, error) {
	if in.id == 0 {
		return nil, cloud.ErrNotFound
	}
	for caught := false; ; caught = true {
		tx, err := s.lives.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
		if err != nil {
			return nil, err
		}
		l := &Live{liveRows: &liveRows{ctx: ctx, tx: tx, factory: in.id, sets: &s.by.sets}}
		err = l.asked(q, own)
		late := err == nil && !caught && l.Filled && l.Behind() && !halted(l.LiveHead, l.halter, s.by.program)
		if err == nil && !late && l.Named {
			return l, nil
		}
		l.Close()
		switch {
		case err != nil:
			return nil, err
		case !l.Filled:
			return nil, s.unread(ctx, in.id)
		case !late:
			return nil, errNotReady
		}
		if err := s.CatchUpOf(ctx, in.id); err != nil {
			return nil, err
		}
	}
}

func (h *Hub) Ask(ctx context.Context, who Machine, name string, q *query.Question) (said query.Said, err error) {
	in, err := machineIn(ctx, h.pool, who.Account, name)
	if err != nil {
		return said, err
	}
	if err := joinedStill(ctx, h.pool, in.id, who.Host); err != nil {
		return said, err
	}
	for caught := false; ; caught = true {
		late := false
		err := pgx.BeginTxFunc(ctx, h.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
			l := &Live{liveRows: &liveRows{ctx: ctx, tx: tx, factory: in.id, sets: &h.by.sets}}
			if err := l.asked(q, nil); err != nil {
				return err
			}
			if late = l.Filled && l.Behind() && !caught && !halted(l.LiveHead, l.halter, h.by.program); late {
				return nil
			}
			if !l.Named {
				return errNotReady
			}
			said, err = l.says(q, name, who.Host)
			return err
		})
		if err != nil || !late {
			return said, err
		}
		if err := h.by.catchesUpSoon(ctx, &h.turns, h.pool, in.id); err != nil {
			return said, err
		}
	}
}

func (l *Live) says(q *query.Question, name string, this int64) (said query.Said, err error) {
	r, err := query.Begin(name, q.After, l.Sequence, l.Hash, l.HashOf)
	if err != nil {
		return said, err
	}
	found, err := hosts(l.ctx, l.tx, l.factory, this)
	if err != nil {
		return said, err
	}
	f, err := l.Facts(q, found, nil, time.Now())
	if err != nil {
		return said, err
	}
	if _, err := r.Answers(q, f, q.Room()); err != nil {
		return said, err
	}
	return r.Says(l.Lags("This list")), nil
}
