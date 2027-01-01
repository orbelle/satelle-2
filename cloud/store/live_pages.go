package store

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/ledger"
)

const ofLive = "factory = $1"

var digested = "(" + fmt.Sprintf(`SELECT md5(json_build_array(
	(SELECT sequence FROM cloud.described WHERE factory = f.id),
	(SELECT json_agg(json_build_array(h.host, c.machine, c.account, h.does, h.serves > clock_timestamp(), h.offer->>'short', h.offer->>'stops', h.offer->>'cannot',
			CASE WHEN h.seen < clock_timestamp() - interval '%[1]d seconds' THEN h.seen END, CASE WHEN p.until > clock_timestamp() THEN h.offer->'waits' END, p.until > clock_timestamp()) ORDER BY h.host)
		FROM cloud.hosts h JOIN cloud.credentials c ON c.id = h.host LEFT JOIN cloud.primes p ON p.factory = h.factory AND p.host = h.host
		WHERE h.factory = f.id AND h.removed IS NULL AND NOT (h.seen < clock_timestamp() - interval '%[2]d seconds' AND %[3]s)),
	(SELECT jsonb_array_length(h.agents) FROM cloud.hosts h JOIN cloud.credentials c ON c.id = h.host LEFT JOIN cloud.primes p ON p.factory = h.factory AND p.host = h.host AND p.until > clock_timestamp()
		WHERE h.factory = f.id AND h.removed IS NULL AND NOT (h.seen < clock_timestamp() - interval '%[2]d seconds' AND %[3]s) AND jsonb_typeof(h.agents) = 'array'
		ORDER BY p.host IS NULL, h.seen DESC, h.host LIMIT 1),
	(SELECT json_agg(json_build_array(a.id, a.handed, a.back) ORDER BY a.id) FROM cloud.acts a WHERE a.factory = f.id AND a.event IS NULL),
	(SELECT json_agg(json_build_array(a.id, a.back) ORDER BY a.id) FROM cloud.proposals a WHERE a.factory = f.id),
	(SELECT json_agg(json_build_array(m.account, m.name, m.role, m.service, m.ended) ORDER BY m.account) FROM cloud.members m WHERE m.factory = f.id))::text)`,
	int(Lease.Seconds()), int(forgotten.Seconds()), forWork) + ")"

func text(s string) string { return strings.ToValidUTF8(strings.ReplaceAll(s, "\x00", ""), "") }

func texts(all []string) []string {
	out := make([]string, len(all))
	for i, one := range all {
		out[i] = text(one)
	}
	return out
}

func instant(at time.Time) *time.Time {
	if at.IsZero() {
		return nil
	}
	return &at
}

type Stories struct {
	Mine       string
	Kind       string
	OfTask     string
	OfOther    string
	Words      string
	Stands     []string
	Categories []string
	Flows      []string
	Tags       []string
	Homes      []string
	Own        string
	Ours       []string
	Inbox      string
	Status     map[string]string
	Not        []string
	Named      string
	Only       bool
	Labels     StoryLabels
	Agents     []string
	Machines   []string
	Next       []string
	Nobody     bool
}

type StoryLabels struct{ Stands, Category, Flow, Repository, Tag string }

type asks struct {
	args []any
	from int
}

func (a *asks) arg(v any) string {
	a.args = append(a.args, v)
	return fmt.Sprintf("$%d", len(a.args)+a.from)
}

func (f Stories) ours() []string { return append([]string{"", f.Own}, f.Ours...) }

func (f Stories) ended(a *asks, of, words string) (covers, fits string) {
	covers = of + " AND ended AND NOT id = ANY(" + a.arg(append([]string{}, f.Not...)) + ")"
	named := "lower(id) = lower(" + a.arg(f.Named) + ")"
	covers += " AND (NOT nothing OR " + named + ")"
	if f.Only {
		covers += " AND " + named
	}
	covers += f.at(a, "homes")
	fits = f.fits(a)
	if f.Words != "" {
		var places, names []string
		for stands, name := range f.Status {
			places, names = append(places, stands), append(names, name)
		}
		kind := "CASE WHEN task THEN " + a.arg(f.OfTask) + "::text ELSE " + a.arg(f.OfOther) + "::text END"
		status := "CASE WHEN " + f.inbox(a) + " THEN ' status:' || lower(coalesce((SELECT n FROM unnest(" + a.arg(places) + "::text[], " + a.arg(names) + "::text[]) of (s, n) WHERE s = stands LIMIT 1), stands)) || ' ' ELSE ' ' END"
		left := "replace(replace(" + a.arg(f.Words) + "::text, " + kind + ", ' '), " + status + ", ' ')"
		fits += f.holds(a, "string_to_array(btrim("+left+"), ' ')", words)
	}
	return covers, fits
}

func (f Stories) at(a *asks, homes string) (covers string) {
	for _, home := range f.Homes {
		if home == f.Own {
			covers += " AND " + homes + " && " + a.arg(f.ours())
		} else {
			covers += " AND " + homes + " @> " + a.arg([]string{home})
		}
	}
	return covers
}

func (f Stories) fits(a *asks) string {
	fits := "true"
	for _, of := range []struct {
		column string
		values []string
	}{{"stands", f.Stands}, {"category", f.Categories}, {"flow", f.Flows}} {
		for _, value := range of.values {
			fits += " AND " + of.column + " = " + a.arg(value)
		}
	}
	if len(f.Tags) != 0 {
		fits += " AND tags @> " + a.arg(f.Tags)
	}
	if f.Mine != "" {
		fits += " AND writers @> " + a.arg([]string{f.Mine})
	}
	if f.Kind != "" {
		fits += " AND task = " + a.arg(f.Kind == "task")
	}
	return fits
}

func (f Stories) inbox(a *asks) string { return "(flow = " + a.arg(f.Inbox) + " AND NOT task)" }

func (f Stories) holds(a *asks, asked, words string) string {
	all := words + " || CASE WHEN repository = ANY(" + a.arg(f.ours()[1:]) + ") THEN E'\nrepository:' || lower(" + a.arg(f.Own) + "::text) ELSE '' END || CASE WHEN " + f.inbox(a) + " THEN E'\nsource:' || source ELSE '' END"
	return " AND NOT EXISTS (SELECT FROM unnest(" + asked + ") word WHERE word <> '' AND strpos(" + all + ", word) = 0)"
}

type StateStep struct {
	Stands string
	Ended  bool
	Count  int
	Last   int
}

func (l *Live) Standing(flow string) ([]StateStep, error) {
	rows, err := l.query("SELECT stands, ended, count(*), max(place) FROM cloud.live_items WHERE "+ofLive+" AND flow = $2 AND NOT task GROUP BY stands, ended", flow)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[StateStep])
}

const asked = " FROM cloud.live_items JOIN unnest($3::text[], $4::integer[]) AS of (at, rank) ON at = stands WHERE " + ofLive + " AND flow = $2 AND NOT task AND ($5 OR NOT ended)"

func (l *Live) Requests(flow string, places []string, ranks []int, ended bool, from, most int) ([]string, error) {
	return l.ids("SELECT id"+asked+" ORDER BY rank, place DESC LIMIT $6 OFFSET $7", flow, places, ranks, ended, most, from)
}

func (l *Live) RequestAt(flow string, places []string, ranks []int, ended bool, id string) (int, error) {
	return l.before("SELECT id, row_number() OVER (ORDER BY rank, place DESC) - 1 AS at"+asked, 6, []any{flow, places, ranks, ended, id})
}

const ran = "cloud.live_items WHERE " + ofLive + " AND schedule = $2 AND schedule <> ''"

func (l *Live) CountRuns(schedule string) (n int, err error) {
	err = l.tx.QueryRow(l.ctx, "SELECT count(*) FROM "+ran, l.factory, schedule).Scan(&n)
	return n, err
}

func (l *Live) Runs(schedule string, from, most int) ([]string, error) {
	return l.ids("SELECT id FROM "+ran+" ORDER BY place DESC LIMIT $3 OFFSET $4", schedule, most, from)
}

func (l *Live) RunAt(schedule, id string) (int, error) {
	return l.before("SELECT id, row_number() OVER (ORDER BY place DESC) - 1 AS at FROM "+ran, 3, []any{schedule, id})
}

func (l *Live) RaisedBy(name string) ([]string, error) {
	return l.ids("SELECT id FROM cloud.live_items WHERE "+ofLive+" AND people @> $2 ORDER BY place DESC", []string{text(name)})
}

func (l *Live) AlertOf(alert string) ([]string, error) {
	return l.ids("SELECT id FROM cloud.live_items WHERE "+ofLive+" AND alert = $2 AND ended ORDER BY place DESC LIMIT 1", text(alert))
}

func (l *Live) LeftStart(place, most int) (ids []string, last int, err error) {
	err = l.tx.QueryRow(l.ctx, "SELECT coalesce(array_agg(id ORDER BY place DESC), '{}'), coalesce(min(place), 0) FROM (SELECT id, place FROM cloud.live_items i WHERE "+ofLive+" AND place < $2 AND NOT task AND ("+lacksTale+" OR jsonb_path_exists(tale, '$.Start.Left[*] ? (@.Passed == true || @.All == true)')) ORDER BY place DESC LIMIT $3) newest",
		l.factory, place, most).Scan(&ids, &last)
	return ids, last, err
}

func offered() string {
	list := func(kind string) string {
		of := "kind = '" + kind + "' AND octet_length(value) <= $3"
		return "ARRAY(SELECT value FROM ((SELECT value, place, at FROM cloud.live_values WHERE " + ofLive + " AND " + of + " ORDER BY place DESC, at, value LIMIT $2) UNION ALL SELECT value, place, at FROM " +
			valuesOf + " AND " + older + " AND " + of + ") every GROUP BY value ORDER BY max(ARRAY[place, -at]) DESC, value LIMIT $2)"
	}
	return "json_build_object('Categories', " + list("category") + ", 'Repositories', " + list("repository") + ", 'Tags', " + list("tag") + ")"
}

type Offers struct{ Categories, Repositories, Tags []string }

func (l *Live) Values(most, longest int) (o Offers, err error) {
	if l.told != nil && l.told.offers != nil {
		return *l.told.offers, nil
	}
	err = l.tx.QueryRow(l.ctx, "SELECT "+offered(), l.factory, most, longest).Scan(&o)
	return o, err
}

type Told struct {
	ID     string
	Texts  []uint64
	Whole  bool
	Page   int
	Rows   int
	Open   uint64
	Offers int

	tale   *engine.Tale
	log    []uint64
	events []ledger.Event
	offers *Offers
}

func (t *Told) of(id string) bool { return t != nil && t.ID == id }

var refersTo = `'\\"(?:ID|Reply|For)\\":(\d{1,18})'`

var tells = `WITH i AS MATERIALIZED (SELECT CASE WHEN NOT ` + lacksTale + ` THEN i.tale END AS tale FROM cloud.live_items i WHERE ` + ofLive + ` AND id = $4),
	log AS MATERIALIZED (SELECT sequence, row_number() OVER (ORDER BY sequence DESC) - 1 AS n FROM (SELECT e.sequence FROM cloud.events e WHERE e.sequence <= $5 AND ` + fmt.Sprintf(ofSubject, "$4") + `
		UNION SELECT t::bigint FROM i CROSS JOIN LATERAL jsonb_array_elements_text(CASE jsonb_typeof(i.tale->'Took') WHEN 'array' THEN i.tale->'Took' ELSE '[]' END) t) every),
	shown AS MATERIALIZED (SELECT e.sequence, e.event FROM cloud.events e WHERE e.` + ofLive + ` AND e.sequence = ANY(ARRAY(SELECT unnest($6::bigint[])
		UNION SELECT sequence FROM log WHERE $7 OR n / $8 = coalesce((SELECT n / $8 FROM log WHERE sequence = $10), least($9, (SELECT max(n) / $8 FROM log)))))),
	named AS (SELECT DISTINCT m[1]::bigint AS sequence FROM shown CROSS JOIN LATERAL regexp_matches(event, ` + refersTo + `, 'g') m
		WHERE strpos(event, '"Operation":"` + engine.OpReplied + `"') <> 0 OR strpos(event, '"Operation":"` + engine.OpTakenBack + `"') <> 0 OR strpos(event, '"Operation":"` + cloud.OpTakenBack + `"') <> 0)
	SELECT 0::bigint, tale::text FROM i WHERE tale IS NOT NULL UNION ALL SELECT -1, json_agg(sequence ORDER BY sequence)::text FROM log
	UNION ALL SELECT -2, ` + offered() + `::text WHERE $2 > 0 UNION ALL SELECT sequence, event FROM shown
	UNION ALL SELECT e.sequence, e.event FROM cloud.events e WHERE e.` + ofLive + ` AND e.sequence = ANY(ARRAY(SELECT sequence FROM named EXCEPT SELECT sequence FROM shown))`

func (l *Live) Tells(t Told) error {
	rows, err := l.query(tells, t.Offers, t.Offers, text(t.ID), int64(l.Sequence), append([]uint64{}, t.Texts...), t.Whole, t.Rows, max(t.Page, 1)-1, int64(min(t.Open, math.MaxInt64)))
	if err != nil {
		return err
	}
	if l.said == nil {
		l.said = map[uint64]ledger.Event{}
	}
	var at int64
	var body string
	if _, err := pgx.ForEachRow(rows, []any{&at, &body}, func() (err error) {
		switch at {
		case 0:
			t.tale, err = engine.ReadTale([]byte(body))
		case -1:
			err = json.Unmarshal([]byte(body), &t.log)
		case -2:
			err = json.Unmarshal([]byte(body), &t.offers)
		default:
			var e ledger.Event
			err = json.Unmarshal([]byte(body), &e)
			l.said[e.Sequence] = e
		}
		return err
	}); err != nil {
		return err
	}
	if t.tale == nil {
		return nil
	}
	if t.Whole {
		for _, at := range t.log {
			t.events = append(t.events, l.said[at])
		}
	}
	l.told = &t
	return nil
}

type StateEpic struct {
	Tags  []string
	Count int
}

func (l *Live) Epics(tag string) ([]StateEpic, error) {
	rows, err := l.query("SELECT ARRAY(SELECT t FROM unnest(tags) t WHERE starts_with(t, $2) ORDER BY t) AS epics, count(*) FROM cloud.live_items WHERE "+ofLive+" AND finished GROUP BY epics", text(tag)+":")
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[StateEpic])
}

type StateFigure struct {
	ID         string
	Title      string
	Category   string
	Repository string
	Stands     string
	Ended      bool
	Entered    time.Time
	Raised     time.Time
	First      time.Time
	Breached   bool
	Visited    []string
	Lacks      bool
}

type StateLanding struct {
	Homes   []string
	Entered time.Time
}

type Figures struct {
	Since   time.Time
	Queued  []string
	Stories []StateFigure
	Landed  []StateLanding
	Checks  []ItemTale
	Strays  []engine.Stray
}

var figures = `SELECT coalesce((SELECT cloud.told(event)->>'At' FROM cloud.events WHERE ` + ofLive + ` AND sequence = 1), ''),
	ARRAY(SELECT home FROM (SELECT '' AS home UNION SELECT value FROM cloud.live_values WHERE ` + ofLive + ` AND kind = 'repository' UNION SELECT repository FROM cloud.live_items i WHERE ` + ofLive + ` AND ` + older + `) of
			WHERE EXISTS (SELECT FROM cloud.live_items WHERE ` + ofLive + ` AND repository = home AND work AND lands AND ended AND stands = ANY($3))
		UNION SELECT unnest(homes) FROM cloud.live_items WHERE ` + ofLive + ` AND task AND lands AND ended),
	(SELECT coalesce(json_agg(json_build_object('ID', id, 'Title', title, 'Category', category, 'Repository', repository, 'Stands', stands, 'Ended', ended, 'Entered', entered, 'Raised', raised, 'First', first,
		'Breached', breached, 'Visited', visited, 'Lacks', ` + lacksTale + `) ORDER BY place), '[]') FROM cloud.live_items i WHERE ` + ofLive + ` AND work AND (ended AND entered > $2 OR raised > $2 AND category = ANY($4))),
	(SELECT coalesce(json_agg(json_build_object('Homes', homes, 'Entered', entered)), '[]') FROM cloud.live_items WHERE ` + ofLive + ` AND task AND lands AND ended AND entered > $2 AND stands = ANY($3)),
	(SELECT coalesce(json_agg(json_build_array(id, CASE WHEN NOT ` + lacksTale + ` THEN tale::text END) ORDER BY place), '[]') FROM cloud.live_items i WHERE ` + ofLive + ` AND $5 AND (checked > $2 OR ` + lacksTale + ` AND (NOT ended OR entered > $2))),
	ARRAY(SELECT state::text FROM cloud.live_strays WHERE ` + ofLive + ` AND reached > $2 ORDER BY event)`

func (l *Live) Figures(since time.Time, metBy, faults []string, checks bool) (f Figures, err error) {
	var first string
	var proven [][2]*string
	var strays []string
	if err := l.tx.QueryRow(l.ctx, figures, l.factory, since, texts(metBy), texts(faults), checks).Scan(&first, &f.Queued, &f.Stories, &f.Landed, &proven, &strays); err != nil {
		return f, err
	}
	f.Since, _ = time.Parse(time.RFC3339Nano, first)
	var lacking []string
	for _, one := range f.Stories {
		if one.Lacks {
			lacking = append(lacking, one.ID)
		}
	}
	for _, one := range proven {
		if one[1] == nil {
			lacking = append(lacking, *one[0])
		}
	}
	slices.Sort(lacking)
	found, err := l.tales(slices.Compact(lacking))
	if err != nil {
		return f, err
	}
	for i, one := range f.Stories {
		if t := found[one.ID]; t != nil {
			f.Stories[i].Breached, f.Stories[i].Visited = len(t.Breaches) != 0, t.Visited()
		}
	}
	for _, one := range proven {
		t := found[*one[0]]
		if one[1] != nil {
			if t, err = engine.ReadTale([]byte(*one[1])); err != nil {
				return f, err
			}
		}
		if t != nil {
			f.Checks = append(f.Checks, ItemTale{*one[0], t})
		}
	}
	f.Strays, err = l.strays(strays, since)
	return f, err
}

type ItemTale struct {
	ID string
	*engine.Tale
}

func (l *Live) talesWhere(which string, args ...any) (all []ItemTale, err error) {
	rows, err := l.query("SELECT id, CASE WHEN NOT "+lacksTale+" THEN tale::text END FROM cloud.live_items i WHERE "+ofLive+" AND "+which+" ORDER BY place", args...)
	if err != nil {
		return nil, err
	}
	var lacking []string
	var id string
	var text *string
	if _, err := pgx.ForEachRow(rows, []any{&id, &text}, func() (err error) {
		one := ItemTale{ID: id}
		if text == nil {
			lacking = append(lacking, id)
		} else {
			one.Tale, err = engine.ReadTale([]byte(*text))
		}
		all = append(all, one)
		return err
	}); err != nil {
		return nil, err
	}
	found, err := l.tales(lacking)
	for i := range all {
		if all[i].Tale == nil {
			all[i].Tale = found[all[i].ID]
		}
		if all[i].Tale == nil {
			all[i].Tale = &engine.Tale{}
		}
	}
	return all, err
}

func (l *Live) Tales(ids []string) ([]ItemTale, error) {
	if len(ids) == 1 && l.told.of(ids[0]) {
		return []ItemTale{{ids[0], l.told.tale}}, nil
	}
	return l.talesWhere("id = ANY($2)", texts(ids))
}

func (l *Live) Stood(since time.Time) ([]ItemTale, error) {
	return l.talesWhere(`id = ANY(ARRAY(SELECT id FROM cloud.live_items WHERE `+ofLive+` AND open UNION ALL SELECT id FROM cloud.live_items WHERE `+ofLive+` AND stood > $2
		UNION ALL SELECT id FROM cloud.live_items i WHERE `+ofLive+` AND ended AND entered > $2 AND `+lacksTale+"))", since)
}

func (l *Live) Tagged(tags []string) ([]string, error) {
	return l.ids("SELECT id FROM cloud.live_items WHERE "+ofLive+" AND work AND tags && $2 ORDER BY place", texts(tags))
}

func (l *Live) Talking() ([]string, error) {
	return l.ids("SELECT id FROM cloud.live_items i WHERE " + ofLive + " AND ended AND (talks OR " + lacksTale + " AND (state ? 'Messages' OR state ? 'Wishes'))")
}

func (l *Live) query(text string, args ...any) (pgx.Rows, error) {
	return l.tx.Query(l.ctx, text, append([]any{l.factory}, args...)...)
}

func (l *Live) ids(text string, args ...any) ([]string, error) {
	rows, err := l.query(text, args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

func (l *Live) before(all string, arg int, args []any) (at int, err error) {
	err = l.tx.QueryRow(l.ctx, fmt.Sprintf("SELECT coalesce((SELECT at FROM (%s) every WHERE id = $%d), -1)", all, arg), append([]any{l.factory}, args...)...).Scan(&at)
	return at, err
}

type Reached struct {
	Sequence uint64
	Filled   bool
	Read     uint64
	Since    uint64
}

func (s *Server) Look(ctx context.Context, account int64, in Access, more ...string) (head uint64, r Reached, versions map[string]int64, found []cloud.Host, err error) {
	var all []reach
	err = s.pool.QueryRow(ctx, "SELECT "+reaching("$1", calledMaker)+`, coalesce((SELECT sequence FROM cloud.events WHERE factory = $2 ORDER BY sequence DESC LIMIT 1), 0), coalesce(l.sequence, 0), l.filled IS NOT NULL,
		coalesce((SELECT reached FROM cloud.replays WHERE factory = $2 AND l.filled IS NULL), 0),
		coalesce(least(l.stopped, (SELECT min(stopped) FROM cloud.live_items WHERE factory = $2 AND stopped IS NOT NULL)), 0), (SELECT json_object_agg(section, version) FROM cloud.live_sections WHERE factory = $2 AND section = ANY($3))
		FROM (SELECT) one LEFT JOIN cloud.live l ON l.factory = $2`, account, in.id, slices.Concat(sections, more)).Scan(&all, &head, &r.Sequence, &r.Filled, &r.Read, &r.Since, &versions)
	r.Filled = r.Filled || head == 0
	if err == nil && !slices.ContainsFunc(accesses(all, account), func(a Access) bool { return a.id == in.id }) {
		err = cloud.ErrNotFound
	}
	if err != nil {
		return head, r, nil, nil, err
	}
	found, err = hosts(ctx, s.pool, in.id, 0)
	return head, r, versions, found, err
}

const servingNow = "SELECT count(*) FROM cloud.hosts h WHERE h.factory = f.id AND h.removed IS NULL AND h.serves > clock_timestamp() AND h.seen >= clock_timestamp() - %s::interval"

type Stamp struct {
	Factory string
	Filled  bool
	Head    uint64
	Now     string
	Serving int
}

func (s *Server) Stamps(ctx context.Context, account int64) ([]Stamp, error) {
	ids, err := s.reaches(ctx, account)
	if err != nil {
		return nil, err
	}
	rows, err := s.pool.Query(ctx, "SELECT name, filled OR head = 0, head, now, serving FROM (SELECT f.id, f.name, l.filled IS NOT NULL AS filled, coalesce((SELECT sequence FROM cloud.events WHERE factory = f.id ORDER BY sequence DESC LIMIT 1), 0) AS head, "+digested+" AS now, ("+fmt.Sprintf(servingNow, "$2")+`) AS serving
		FROM cloud.factories f LEFT JOIN cloud.live l ON l.factory = f.id WHERE f.id = ANY($1)) every ORDER BY id`, ids, Lease)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Stamp])
}

func (s *Server) reaches(ctx context.Context, account int64) (ids []int64, err error) {
	var reached []reach
	err = s.pool.QueryRow(ctx, "SELECT "+reaching("$1", calledMaker), account).Scan(&reached)
	for _, a := range accesses(reached, account) {
		ids = append(ids, a.id)
	}
	return ids, err
}
