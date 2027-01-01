package store

import (
	"encoding/json"
	"fmt"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/ledger"
)

type LiveEntry struct {
	View     int      `json:"v"`
	At       int      `json:"n"`
	Key      string   `json:"key"`
	ID       string   `json:"id"`
	Homes    []string `json:"homes"`
	Agents   []string `json:"agents"`
	Machines []string `json:"machines"`
	Next     string   `json:"next"`
	Words    string   `json:"words"`
	Asked    []string `json:"asked"`
}

type LiveCount struct{ View, Covers, Fits int }

type LiveHit struct {
	View, At int
	ID       string
	Last     time.Time
}

const (
	liveEntries = "jsonb_to_recordset($2::jsonb) AS g (v integer, n integer, key text, item text, homes text[], agents text[], machines text[], next text, words text, asked text[])"
	liveShown   = "cloud.live_items i"
	liveOver    = "i.factory = $1 AND $2::jsonb IS NOT NULL"
	endedOnes   = `coalesce((SELECT places FROM cloud.live WHERE factory = $1), 0) - (SELECT count(*) FROM cloud.live_items WHERE factory = $1 AND open AND NOT ended)
		- (SELECT count(*) FROM cloud.live_items WHERE factory = $1 AND nothing AND ended) - (SELECT count(*) FROM cloud.live_items WHERE factory = $1 AND id = ANY(%s) AND ended AND NOT nothing)`
	liveSubject = `split_part(split_part(e.event, '"Subject":"', 2), '"', 1)`
)

func lastFor(item string) string {
	return `coalesce((SELECT split_part(split_part(e.event, '"At":"', 2), '"', 1) FROM cloud.events e WHERE e.factory = $1 AND left(` + liveSubject + `, 100) = left(` + item + `, 100) AND ` + liveSubject + ` = ` + item + ` ORDER BY e.sequence DESC LIMIT 1), '')`
}

func (n StoryLabels) in(a *asks) string {
	label := func(name, column string) string {
		return "CASE WHEN " + column + " = '' THEN '' ELSE E'\n' || " + a.arg(name) + "::text || ':' || lower(" + column + ") END"
	}
	return label(n.Stands, "stands") + " || " + label(n.Category, "category") + " || " + label(n.Flow, "flow") + " || " + label(n.Repository, "repository") +
		" || coalesce((SELECT string_agg(E'\n' || CASE WHEN strpos(t, ':') > 1 THEN '' ELSE " + a.arg(n.Tag) + "::text || ':' END || lower(t), '') FROM unnest(tags) t WHERE t <> ''), '')"
}

func entered(open []LiveEntry) (string, error) {
	type given struct {
		LiveEntry
		ID string `json:"item"`
	}
	all := make([]given, len(open))
	for i, e := range open {
		e.Words, e.Asked = text(e.Words), texts(e.Asked)
		all[i] = given{e, e.ID}
	}
	data, err := json.Marshal(all)
	return string(data), err
}

func (f Stories) open(a *asks) string {
	covers := "true" + f.at(a, "coalesce(g.homes, '{}')")
	fits := f.fits(a)
	for _, of := range []struct {
		column string
		values []string
	}{{"g.agents", f.Agents}, {"g.machines", f.Machines}} {
		if len(of.values) != 0 {
			fits += " AND " + of.column + " @> " + a.arg(of.values)
		}
	}
	for _, next := range f.Next {
		fits += " AND g.next = " + a.arg(next)
	}
	if f.Words != "" {
		words := "coalesce(i.words || " + f.Labels.in(a) + ", '') || g.words"
		fits += f.holds(a, "g.asked", words)
	}
	if f.Nobody {
		fits = "false"
	}
	return "SELECT g.v, g.n, g.key, g.item, " + covers + " AS covers, " + covers + " AND coalesce(" + fits + ", false) AS fits FROM " + liveEntries + " LEFT JOIN cloud.live_items i ON i.factory = $1 AND i.id = g.item"
}

func (f Stories) liveEnded(a *asks) (covers, fits string) {
	words := "words"
	if f.Words != "" {
		words += " || " + f.Labels.in(a)
	}
	return f.ended(a, liveOver, words)
}

func (f Stories) whole() bool {
	return !f.Only && !f.Releases && f.Words == "" && f.Mine == "" && f.Kind == "" && len(f.Homes)+len(f.Stands)+len(f.Categories)+len(f.Flows)+len(f.Tags) == 0
}

func (l *Live) Settled(acts []string) (map[string]ledger.Event, error) {
	return l.settled, l.Hears(acts, nil)
}

func (l *Live) Hears(acts, about []string) error {
	acts = slices.DeleteFunc(acts, func(id string) bool { return l.heard[id] })
	if len(acts)+len(about) == 0 {
		return nil
	}
	b, found, said := &pgx.Batch{}, []engine.LiveItem{}, []ledger.Event{}
	l.asks(b, inWhole+liveNamed+saidByActs, &found, &said, texts(about), texts(acts))
	err := l.sends(b)
	for _, e := range said {
		l.settled[e.Session] = e
	}
	for _, id := range acts {
		l.heard[id] = true
	}
	l.holds(about, found)
	return err
}

func (l *Live) Sent(about ...string) ([]cloud.Act, error) {
	return actsIn(l.ctx, l.tx, "SELECT $1::bigint AS id WHERE $2 = ''", " OR "+actOpen, l.factory, "", about)
}

type LiveEnd struct {
	Stands  string
	Entered time.Time
}

func (l *Live) Ends(since time.Time) ([]LiveEnd, error) {
	rows, err := l.tx.Query(l.ctx, "SELECT stands, entered FROM cloud.live_items WHERE factory = $1 AND ended AND entered > $2 AND work", l.factory, since)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[LiveEnd])
}

func (l *Live) Counts(f Stories, open []LiveEntry, ended ...Stories) (map[int]LiveCount, []LiveCount, error) {
	given, err := entered(open)
	if err != nil {
		return nil, nil, err
	}
	a := &asks{from: 2}
	do := "SELECT v, count(*) FILTER (WHERE covers), count(*) FILTER (WHERE fits) FROM (" + f.open(a) + ") every GROUP BY v"
	for i, of := range ended {
		if of.whole() {
			do += fmt.Sprintf(" UNION ALL SELECT %d, n, n FROM (SELECT "+endedOnes+" AS n) whole", -1-i, a.arg(append([]string{}, of.Not...)))
			continue
		}
		covers, fits := of.liveEnded(a)
		do += fmt.Sprintf(" UNION ALL SELECT %d, count(*), count(*) FILTER (WHERE %s) FROM %s WHERE %s", -1-i, fits, liveShown, covers)
	}
	rows, err := l.tx.Query(l.ctx, do, append([]any{l.factory, given}, a.args...)...)
	if err != nil {
		return nil, nil, err
	}
	all, past := map[int]LiveCount{}, make([]LiveCount, len(ended))
	var c LiveCount
	_, err = pgx.ForEachRow(rows, []any{&c.View, &c.Covers, &c.Fits}, func() error {
		if c.View < 0 {
			past[-1-c.View] = c
		} else {
			all[c.View] = c
		}
		return nil
	})
	return all, past, err
}

func (l *Live) StoryAt(f Stories, id string) (at int, err error) {
	a := &asks{from: 2}
	covers, fits := f.liveEnded(a)
	err = l.tx.QueryRow(l.ctx, "SELECT coalesce((SELECT at FROM (SELECT id, row_number() OVER (ORDER BY place DESC) - 1 AS at FROM "+liveShown+" WHERE "+covers+" AND "+fits+") every WHERE id = "+a.arg(id)+"), -1)",
		append([]any{l.factory, "[]"}, a.args...)...).Scan(&at)
	return at, err
}

func (l *Live) EntryAt(f Stories, open []LiveEntry, views []int, key string) (at int, err error) {
	given, err := entered(open)
	if err != nil {
		return 0, err
	}
	a := &asks{from: 2}
	err = l.tx.QueryRow(l.ctx, "SELECT coalesce((SELECT min(at) FROM (SELECT key, row_number() OVER (ORDER BY v, n) - 1 AS at FROM ("+f.open(a)+") one WHERE fits AND v = ANY("+a.arg(views)+")) every WHERE key = "+a.arg(key)+"), -1)",
		append([]any{l.factory, given}, a.args...)...).Scan(&at)
	return at, err
}

func (l *Live) Page(f, over Stories, open []LiveEntry, views []int, ended bool, from, most int) ([]LiveHit, error) {
	given, err := entered(open)
	if err != nil {
		return nil, err
	}
	a := &asks{from: 2}
	all := "SELECT v, n, key AS id, 0::bigint AS place, item FROM (" + f.open(a) + ") one WHERE fits AND v = ANY(" + a.arg(views) + ")"
	if ended {
		covers, fits := over.liveEnded(a)
		all += fmt.Sprintf(" UNION ALL (SELECT -1, 0, id, place, id FROM "+liveShown+" WHERE %s AND %s ORDER BY place DESC LIMIT %d)", covers, fits, from+most)
	}
	rows, err := l.tx.Query(l.ctx, fmt.Sprintf("SELECT v, n, id, "+lastFor("item")+" FROM (SELECT * FROM (%s) every ORDER BY v < 0, v, n, place DESC LIMIT %d OFFSET %d) page ORDER BY v < 0, v, n, place DESC", all, most, from), append([]any{l.factory, given}, a.args...)...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (h LiveHit, err error) {
		at := ""
		err = row.Scan(&h.View, &h.At, &h.ID, &at)
		h.Last, _ = time.Parse(time.RFC3339Nano, at)
		return h, err
	})
}
