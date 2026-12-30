package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/internal/whole"
	"github.com/orbelle/satelle/v2/ledger"
)

const (
	ofState      = "factory = $1 AND form = $2"
	statesAtOnce = 6
)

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

type State struct {
	StateHead
	Head    uint64
	Name    string
	Now     string
	Counted uint64
	Digest  string
	Until   time.Time
	Changed time.Time
	Menu    []byte
	Layout  *whole.Layout
	Filled  bool
	Late    bool
	Ready   bool

	ctx     context.Context
	server  *Server
	tx      pgx.Tx
	factory int64
	form    string
}

type StateHead struct {
	Sequence uint64
	Hash     string
	Made     bool
	Remake   bool
	Aside    []byte
	Stopped  uint64
	Fault    string
	Program  string
}

type StateRow struct {
	ID    string
	Small bool
	Data  []byte
	Side  []byte
}

type StateItem struct {
	ID          string
	Place       int
	Held, Small bool
	Brief, Body []byte
	Side, Stays []byte

	Ended                          bool
	Seq                            uint64
	Entered, Raised, First, Stood  time.Time
	Checked                        time.Time
	Work, Task, Nothing, Finished  bool
	Lands, Breached, Talks         bool
	Title, Stands, Flow            string
	Category, Repository, Schedule string
	Alert, Source, Words           string
	Homes, Tags, People            []string
	Writers, Visited               []string
}

type StateTrouble struct {
	ID    uint64
	Ended time.Time
	Body  []byte
}

type StateStray struct {
	Event   uint64
	Reached time.Time
	Body    []byte
}

type StateChange struct {
	StateHead
	Rest     []byte
	Items    []StateItem
	Sets     map[string][]byte
	Acts     map[string][]byte
	Troubles []StateTrouble
	Strays   []StateStray
}

func (o *State) stated() error {
	h := &o.StateHead
	return o.tx.QueryRow(o.ctx, `SELECT coalesce(s.sequence, 0), coalesce(s.hash, ''), coalesce(s.made, false), coalesce(s.remake, false), s.aside, coalesce(s.stopped, 0), coalesce(s.fault, ''), coalesce(s.program, ''), coalesce(s.changed, 'epoch'),
		coalesce((SELECT sequence FROM cloud.events e WHERE e.factory = $1 ORDER BY sequence DESC LIMIT 1), 0), f.name, `+digested+`, coalesce(s.counted, 0), coalesce(s.digest, ''), coalesce(s.until, 'epoch'), s.menu, l.filled IS NOT NULL,
		coalesce(l.filled IS NOT NULL AND NOT coalesce(l.stopped = l.sequence + 1 AND l.program = $3, false) AND l.sequence < (SELECT sequence FROM cloud.events e WHERE e.factory = $1 ORDER BY sequence DESC LIMIT 1), false), `+readyLive+`
		FROM cloud.factories f LEFT JOIN cloud.states s ON s.factory = f.id AND s.form = $2 LEFT JOIN cloud.live l ON l.factory = f.id WHERE f.id = $1`, o.factory, o.form, o.server.by.program).Scan(&h.Sequence, &h.Hash, &h.Made, &h.Remake, &h.Aside, &h.Stopped, &h.Fault, &h.Program, &o.Changed, &o.Head,
		&o.Name, &o.Now, &o.Counted, &o.Digest, &o.Until, &o.Menu, &o.Filled, &o.Late, &o.Ready)
}

func (s *Server) State(ctx context.Context, in Access, form string) (*State, error) {
	if in.id == 0 {
		return nil, cloud.ErrNotFound
	}
	return s.StateOf(ctx, in.id, form)
}

func (s *Server) StateOf(ctx context.Context, factory int64, form string) (*State, error) {
	tx, err := s.states.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return nil, err
	}
	o := &State{ctx: ctx, server: s, tx: tx, factory: factory, form: form}
	if err := o.stated(); err != nil {
		o.Close()
		return nil, err
	}
	return o, nil
}

const (
	shown  = "s.made AND NOT s.remake"
	former = "SELECT s.form FROM cloud.states s JOIN cloud.forms USING (form) WHERE s.factory = %s AND s.form <> %s AND " + shown + "%s ORDER BY s.sequence DESC, s.changed DESC LIMIT 1"
)

func (o *State) Former() (*State, error) {
	was := &State{ctx: o.ctx, server: o.server, tx: o.tx, factory: o.factory}
	err := o.tx.QueryRow(o.ctx, fmt.Sprintf(former, "$1", "$2", ""), o.factory, o.form).Scan(&was.form)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if was.Layout, err = o.server.layout(o.ctx, o.tx, was.form); err != nil {
		return nil, err
	}
	return was, was.stated()
}

func (s *Server) layout(ctx context.Context, q querier, form string) (*whole.Layout, error) {
	if known, there := s.layouts.Load(form); there {
		return known.(*whole.Layout), nil
	}
	var text string
	if err := q.QueryRow(ctx, "SELECT layout FROM cloud.forms WHERE form = $1", form).Scan(&text); err != nil {
		return nil, err
	}
	l := &whole.Layout{}
	if err := json.Unmarshal([]byte(text), l); err != nil {
		return nil, err
	}
	known, _ := s.layouts.LoadOrStore(form, l)
	return known.(*whole.Layout), nil
}

func (s *Server) KeepForm(ctx context.Context, form string, layout *whole.Layout) error {
	text, err := json.Marshal(layout)
	if err != nil {
		return err
	}
	_, err = s.states.Exec(ctx, "INSERT INTO cloud.forms (form, layout) VALUES ($1, $2) ON CONFLICT DO NOTHING", form, string(text))
	return err
}

func (o *State) Close() { o.tx.Rollback(context.WithoutCancel(o.ctx)) }

func (o *State) Forward(wait time.Duration, do func(*State) error) (turn bool, err error) {
	err = pgx.BeginFunc(o.ctx, o.server.states, func(tx pgx.Tx) error {
		const key = "hashtextextended('state ' || $1, $2)"
		if wait <= 0 {
			err := tx.QueryRow(o.ctx, "SELECT pg_try_advisory_xact_lock("+key+")", o.form, o.factory).Scan(&turn)
			if err != nil || !turn {
				return err
			}
		} else {
			if _, err := tx.Exec(o.ctx, "SELECT set_config('lock_timeout', $1, true)", fmt.Sprint(max(1, wait.Milliseconds()))); err != nil {
				return err
			}
			if _, err := tx.Exec(o.ctx, "SELECT pg_advisory_xact_lock("+key+")", o.form, o.factory); err != nil {
				return err
			}
			turn = true
		}
		now := &State{ctx: o.ctx, server: o.server, tx: tx, factory: o.factory, form: o.form}
		if err := now.stated(); err != nil {
			return err
		}
		if now.Remake {
			if _, err := tx.Exec(o.ctx, "DELETE FROM cloud.states WHERE "+ofState, o.factory, o.form); err != nil {
				return err
			}
			now.StateHead, now.Counted, now.Digest, now.Menu = StateHead{}, 0, "", nil
		}
		return do(now)
	})
	if !turn && busy(err) {
		return false, nil
	}
	return turn, err
}

func (o *State) MakeAgain() error {
	_, err := o.server.states.Exec(o.ctx, "UPDATE cloud.states SET remake = true, made = false WHERE "+ofState+" AND changed = $3", o.factory, o.form, o.Changed)
	return err
}

func (o *State) query(text string, args ...any) (pgx.Rows, error) {
	return o.tx.Query(o.ctx, text, append([]any{o.factory, o.form}, args...)...)
}

func (o *State) one(text string, args ...any) (data []byte, found bool, err error) {
	err = o.tx.QueryRow(o.ctx, text, append([]any{o.factory, o.form}, args...)...).Scan(&data)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, false, nil
	}
	return data, err == nil, err
}

func (o *State) Rest() ([]byte, error) {
	data, _, err := o.one("SELECT rest FROM cloud.states WHERE " + ofState)
	return data, err
}

func (o *State) Events(most int) ([]ledger.Event, error) {
	rows, err := o.tx.Query(o.ctx, "SELECT event FROM cloud.events WHERE factory = $1 AND sequence > $2 ORDER BY sequence LIMIT $3", o.factory, int64(o.Sequence), most)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, event)
}

func (o *State) Picked(sequences []uint64) ([]ledger.Event, error) {
	rows, err := o.tx.Query(o.ctx, "SELECT event FROM cloud.events WHERE factory = $1 AND sequence = ANY($2) ORDER BY sequence", o.factory, sequences)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, event)
}

type StateVersion struct{ ID, Version string }

func (o *State) Versions() ([]StateVersion, error) {
	rows, err := o.query("SELECT i.id, " + rowVersion + " FROM cloud.state_items i WHERE " + ofState + " ORDER BY held DESC, place DESC")
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[StateVersion])
}

func stateRow(row pgx.CollectableRow) (r StateRow, err error) {
	err = row.Scan(&r.ID, &r.Small, &r.Data, &r.Side)
	return r, err
}

const (
	rowVersion = "concat_ws(' ', extract(epoch FROM pg_postmaster_start_time()), i.xmin, i.ctid)"
	heldOnes   = `SELECT i.id, v.version, k.version IS NOT NULL, CASE WHEN k.version IS NULL THEN i.body END, CASE WHEN k.version IS NULL THEN i.side END
	FROM cloud.state_items i CROSS JOIN LATERAL (SELECT ` + rowVersion + ` AS version) v
	LEFT JOIN unnest($3::text[]) k (version) ON k.version = v.version WHERE ` + ofState + " AND held"
)

func (o *State) Held() ([]StateRow, error) {
	of := heldKey{o.factory, o.form}
	last, now := o.server.held.last(of), map[string]StateRow{}
	rows, err := o.query(heldOnes, slices.AppendSeq([]string{}, maps.Keys(last)))
	if err != nil {
		return nil, err
	}
	all, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (r StateRow, err error) {
		var version string
		var known bool
		if err := row.Scan(&r.ID, &version, &known, &r.Data, &r.Side); err != nil {
			return r, err
		}
		if known {
			r = last[version]
		}
		now[version] = r
		return r, nil
	})
	if err != nil {
		return nil, err
	}
	o.server.held.keep(of, now, o.Layout == nil && o.Made && !o.Remake)
	return all, nil
}

func (o *State) Small(ids []string) ([]StateRow, error) {
	rows, err := o.query("SELECT id, true, brief, NULL::bytea FROM cloud.state_items WHERE "+ofState+" AND id = ANY($3)", ids)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, stateRow)
}

func (o *State) Whole(ids []string) ([]StateRow, error) {
	rows, err := o.query("SELECT id, false, body, side FROM cloud.state_items WHERE "+ofState+" AND id = ANY($3)", ids)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, stateRow)
}

func (o *State) Ended(since time.Time) ([]StateRow, error) {
	rows, err := o.query(`SELECT id, true, brief, NULL::bytea FROM cloud.state_items WHERE `+ofState+` AND ended AND NOT held
		AND (entered >= $3 OR seq = (SELECT max(seq) FROM cloud.state_items WHERE `+ofState+` AND ended))`, since)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, stateRow)
}

func (o *State) Set(version string) ([]byte, error) {
	data, found, err := o.one("SELECT body FROM cloud.state_sets WHERE "+ofState+" AND version = $3", version)
	if err == nil && !found {
		err = cloud.ErrNotFound
	}
	return data, err
}

type Bytes struct {
	ID   string
	Body []byte
}

func pair(row pgx.CollectableRow) (b Bytes, err error) {
	err = row.Scan(&b.ID, &b.Body)
	return b, err
}

func (o *State) Acts(ids []string) ([]Bytes, error) {
	rows, err := o.query("SELECT id, body FROM cloud.state_acts WHERE "+ofState+" AND id = ANY($3)", ids)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pair)
}

func (o *State) bodies(text string, args ...any) ([][]byte, error) {
	rows, err := o.query(text, args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[[]byte])
}

func (o *State) Troubles(ids []uint64) ([][]byte, error) {
	return o.bodies("SELECT body FROM cloud.state_troubles WHERE "+ofState+" AND id = ANY($3)", ids)
}

func (o *State) TroublesSince(at time.Time) ([][]byte, error) {
	return o.bodies("SELECT body FROM cloud.state_troubles WHERE "+ofState+" AND (ended IS NULL OR ended > $3) ORDER BY id", at)
}

func (o *State) Strays(since time.Time) ([][]byte, error) {
	return o.bodies("SELECT body FROM cloud.state_strays WHERE "+ofState+" AND reached > $3 ORDER BY event", since)
}

func (o *State) StraysAt(events []uint64) ([][]byte, error) {
	return o.bodies("SELECT body FROM cloud.state_strays WHERE "+ofState+" AND event = ANY($3)", events)
}

const itemColumns = `place, held, small, brief, body, side, stays, ended, seq, entered, raised, first, stood, checked,
	work, task, nothing, finished, lands, breached, talks, title, stands, flow, category, repository, schedule, alert, source, words, homes, tags, people, writers, visited`

var inItems = `INSERT INTO cloud.state_items AS i (factory, form, id, ` + itemColumns + `)
	VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18, $19, $20, $21, $22, $23, $24, $25, $26, $27, $28, $29, $30, $31, $32, $33, $34, $35, $36, $37, $38)
	ON CONFLICT (factory, form, id) DO UPDATE SET (` + itemColumns + `) = (` + itemsOf("excluded") + `)
	WHERE (` + itemsOf("i") + `) IS DISTINCT FROM (` + itemsOf("excluded") + `)`

func itemsOf(row string) string {
	return row + "." + strings.Join(strings.Fields(itemColumns), " "+row+".")
}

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

func (o *State) Write(c StateChange) error {
	b := &pgx.Batch{}
	put := func(text string, args ...any) { b.Queue(text, append([]any{o.factory, o.form}, args...)...) }
	put(`INSERT INTO cloud.states (factory, form, sequence, hash, made, rest, aside, stopped, fault, program) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
		ON CONFLICT (factory, form) DO UPDATE SET (sequence, hash, made, rest, aside, stopped, fault, program, changed) =
		(excluded.sequence, excluded.hash, excluded.made, coalesce(excluded.rest, states.rest), excluded.aside, excluded.stopped, excluded.fault, excluded.program, clock_timestamp())`,
		int64(c.Sequence), c.Hash, c.Made, c.Rest, c.Aside, int64(c.Stopped), text(c.Fault), text(c.Program))
	for _, it := range c.Items {
		put(inItems, it.ID, it.Place, it.Held, it.Small, it.Brief, it.Body, it.Side, it.Stays, it.Ended, int64(it.Seq), it.Entered, it.Raised, it.First, it.Stood, instant(it.Checked),
			it.Work, it.Task, it.Nothing, it.Finished, it.Lands, it.Breached, it.Talks, text(it.Title), text(it.Stands), text(it.Flow), text(it.Category), text(it.Repository), text(it.Schedule), text(it.Alert), text(it.Source), text(it.Words),
			texts(it.Homes), texts(it.Tags), texts(it.People), texts(it.Writers), texts(it.Visited))
	}
	for version, body := range c.Sets {
		put("INSERT INTO cloud.state_sets VALUES ($1, $2, $3, $4) ON CONFLICT (factory, form, version) DO UPDATE SET body = excluded.body", version, body)
	}
	for id, body := range c.Acts {
		put("INSERT INTO cloud.state_acts VALUES ($1, $2, $3, $4) ON CONFLICT (factory, form, id) DO UPDATE SET body = excluded.body", text(id), body)
	}
	for _, t := range c.Troubles {
		put("INSERT INTO cloud.state_troubles VALUES ($1, $2, $3, $4, $5) ON CONFLICT (factory, form, id) DO UPDATE SET (ended, body) = (excluded.ended, excluded.body)", int64(t.ID), instant(t.Ended), t.Body)
	}
	for _, s := range c.Strays {
		put("INSERT INTO cloud.state_strays VALUES ($1, $2, $3, $4, $5) ON CONFLICT (factory, form, event) DO UPDATE SET body = excluded.body", int64(s.Event), s.Reached, s.Body)
	}
	return o.tx.SendBatch(o.ctx, b).Close()
}

type ShownRow struct {
	List  string
	At    int
	Key   string
	Body  []byte
	Title string
}

type ShownLine struct {
	Act, About string
	Open       bool
	Body       []byte
}

type Shown struct {
	Menu, Numbers []byte
	Digest        string
	Until         time.Time
	Rows          map[string][]ShownRow
	Lines         []ShownLine
}

func (o *State) Show(s Shown) error {
	var lists, keys, sized []string
	var at, sizes []int
	var bodies [][]byte
	for list, rows := range s.Rows {
		sized, sizes = append(sized, list), append(sizes, len(rows))
		for i, r := range rows {
			lists, at, keys, bodies = append(lists, list), append(at, i), append(keys, text(r.Key)), append(bodies, r.Body)
		}
	}
	b := &pgx.Batch{}
	b.Queue("UPDATE cloud.states SET (menu, numbers, counted, digest, until, worked) = ($3, $4, sequence, $5, $6, clock_timestamp()) WHERE "+ofState, o.factory, o.form, s.Menu, s.Numbers, s.Digest, s.Until)
	b.Queue(`DELETE FROM cloud.state_rows r WHERE `+ofState+` AND NOT EXISTS (SELECT FROM unnest($3::text[], $4::bigint[]) n (list, size) WHERE n.list = r.list AND r.at < n.size)`, o.factory, o.form, sized, sizes)
	b.Queue(`INSERT INTO cloud.state_rows AS r SELECT $1, $2, n.* FROM unnest($3::text[], $4::bigint[], $5::text[], $6::bytea[]) n
		ON CONFLICT (factory, form, list, at) DO UPDATE SET (key, body) = (excluded.key, excluded.body) WHERE (r.key, r.body) IS DISTINCT FROM (excluded.key, excluded.body)`, o.factory, o.form, lists, at, keys, bodies)
	if len(s.Lines) != 0 {
		var acts, about []string
		var open []bool
		var lines [][]byte
		for _, l := range s.Lines {
			acts, about, open, lines = append(acts, l.Act), append(about, text(l.About)), append(open, l.Open), append(lines, l.Body)
		}
		b.Queue(`INSERT INTO cloud.state_lines SELECT $1, $2, n.* FROM unnest($3::text[], $4::text[], $5::boolean[], $6::bytea[]) n
			ON CONFLICT (factory, form, act) DO UPDATE SET (open, body) = (excluded.open, excluded.body)`, o.factory, o.form, acts, about, open, lines)
	}
	return o.tx.SendBatch(o.ctx, b).Close()
}

func (o *State) Rows(lists []string, at []int, acts []string) (found []ShownRow, err error) {
	rows, err := o.query(`SELECT r.list, r.at, r.key, r.body, '' FROM unnest($3::text[], $4::bigint[]) n (list, at) JOIN cloud.state_rows r ON r.factory = $1 AND r.form = $2 AND r.list = n.list AND r.at = n.at
		UNION ALL SELECT '', 0, l.act, l.body, coalesce(i.title, '') FROM cloud.state_lines l LEFT JOIN cloud.state_items i ON i.factory = l.factory AND i.form = l.form AND i.id = l.about
			WHERE l.factory = $1 AND l.form = $2 AND l.act = ANY($5)
		UNION ALL SELECT '', 0, n.id, NULL, '' FROM unnest($5::text[]) n (id) WHERE NOT EXISTS (SELECT FROM cloud.state_lines l WHERE l.factory = $1 AND l.form = $2 AND l.act = n.id)
			AND (EXISTS (SELECT FROM cloud.acts a WHERE a.factory = $1 AND a.id = n.id AND a.`+unasked+`) OR EXISTS (SELECT FROM cloud.proposals p WHERE p.factory = $1 AND p.id = n.id AND `+notTaken+`))`, lists, at, acts)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[ShownRow])
}

func (o *State) RowsOf(key string) ([]ShownRow, error) {
	rows, err := o.query("SELECT list, at, key, body, '' FROM cloud.state_rows WHERE "+ofState+" AND key = $3", text(key))
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[ShownRow])
}

func (o *State) OpenLines() ([]string, error) {
	return o.ids("SELECT act FROM cloud.state_lines WHERE "+ofState+` AND open
		UNION SELECT l.act FROM cloud.acts b JOIN cloud.state_lines l ON l.factory = b.factory AND l.form = $2 AND l.act = b.act->>'to'
			WHERE b.factory = $1 AND (b.event IS NULL OR b.event > $3) AND b.act->>'what' = '`+cloud.ActTakeBack+"'", int64(o.Counted))
}

func (o *State) Called() (id, name string) { return o.Name, o.Name }

func (o *State) Stamp() string { return o.Now }

func (o *State) Hosts() ([]cloud.Host, error) { return hosts(o.ctx, o.tx, o.factory, 0) }

func (o *State) Crew() (a Access, err error) {
	var of reach
	if err := o.tx.QueryRow(o.ctx, "SELECT "+reachOf(calledMaker)+" FROM cloud.factories f LEFT JOIN cloud.described d ON d.factory = f.id WHERE f.id = $1", o.factory).Scan(&of); err != nil {
		return a, err
	}
	a, _ = of.access(of.Account)
	return a, nil
}

func (o *State) Sent(about ...string) ([]cloud.Act, error) {
	return actsIn(o.ctx, o.tx, "SELECT $1::bigint AS id WHERE $2 = ''", " OR "+actOpen, o.factory, "", about)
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

func (f Stories) where(args *[]any) (covers, fits string) {
	a := &asks{args: *args, from: 2}
	covers, fits = f.ended(a, ofState, "words")
	*args = a.args
	return covers, fits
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

func (o *State) CountStories(f Stories) (all, fits int, err error) {
	var args []any
	covers, fit := f.where(&args)
	err = o.tx.QueryRow(o.ctx, "SELECT count(*), count(*) FILTER (WHERE "+fit+") FROM cloud.state_items WHERE "+covers, append([]any{o.factory, o.form}, args...)...).Scan(&all, &fits)
	return all, fits, err
}

func (o *State) ids(text string, args ...any) ([]string, error) {
	rows, err := o.query(text, args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

func (o *State) Stories(f Stories, from, most int) ([]string, error) {
	var args []any
	covers, fits := f.where(&args)
	return o.ids(fmt.Sprintf("SELECT id FROM cloud.state_items WHERE %s AND %s ORDER BY place DESC LIMIT %d OFFSET %d", covers, fits, most, from), args...)
}

func (o *State) StoryAt(f Stories, id string) (int, error) {
	var args []any
	covers, fits := f.where(&args)
	args = append(args, id)
	return o.before(fmt.Sprintf("SELECT id, row_number() OVER (ORDER BY place DESC) - 1 AS at FROM cloud.state_items WHERE %s AND %s", covers, fits), len(args)+2, args)
}

func (o *State) before(all string, arg int, args []any) (at int, err error) {
	err = o.tx.QueryRow(o.ctx, fmt.Sprintf("SELECT coalesce((SELECT at FROM (%s) every WHERE id = $%d), -1)", all, arg), append([]any{o.factory, o.form}, args...)...).Scan(&at)
	return at, err
}

type StateStep struct {
	Stands string
	Ended  bool
	Count  int
	Last   int
}

func (o *State) Standing(flow string) ([]StateStep, error) {
	rows, err := o.query("SELECT stands, ended, count(*), max(place) FROM cloud.state_items WHERE "+ofState+" AND flow = $3 AND NOT task GROUP BY stands, ended", flow)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[StateStep])
}

const asked = " FROM cloud.state_items JOIN unnest($4::text[], $5::integer[]) AS of (at, rank) ON at = stands WHERE " + ofState + " AND flow = $3 AND NOT task AND ($6 OR NOT ended)"

func (o *State) Requests(flow string, places []string, ranks []int, ended bool, from, most int) ([]string, error) {
	return o.ids("SELECT id"+asked+" ORDER BY rank, place DESC LIMIT $7 OFFSET $8", flow, places, ranks, ended, most, from)
}

func (o *State) RequestAt(flow string, places []string, ranks []int, ended bool, id string) (int, error) {
	return o.before("SELECT id, row_number() OVER (ORDER BY rank, place DESC) - 1 AS at"+asked, 7, []any{flow, places, ranks, ended, id})
}

const ran = "cloud.state_items WHERE " + ofState + " AND schedule = $3 AND schedule <> ''"

func (o *State) CountRuns(schedule string) (n int, err error) {
	err = o.tx.QueryRow(o.ctx, "SELECT count(*) FROM "+ran, o.factory, o.form, schedule).Scan(&n)
	return n, err
}

func (o *State) Runs(schedule string, from, most int) ([]string, error) {
	return o.ids("SELECT id FROM "+ran+" ORDER BY place DESC LIMIT $4 OFFSET $5", schedule, most, from)
}

func (o *State) RunAt(schedule, id string) (int, error) {
	return o.before("SELECT id, row_number() OVER (ORDER BY place DESC) - 1 AS at FROM "+ran, 4, []any{schedule, id})
}

func (o *State) RaisedBy(name string) ([]string, error) {
	return o.ids("SELECT id FROM cloud.state_items WHERE "+ofState+" AND people @> $3 ORDER BY place DESC", []string{text(name)})
}

func (o *State) AlertOf(alert string) ([]string, error) {
	return o.ids("SELECT id FROM cloud.state_items WHERE "+ofState+" AND alert = $3 AND ended ORDER BY place DESC LIMIT 1", text(alert))
}

func (o *State) Before(place, most int) (ids []string, last int, err error) {
	err = o.tx.QueryRow(o.ctx, "SELECT coalesce(array_agg(id ORDER BY place DESC), '{}'), coalesce(min(place), 0) FROM (SELECT id, place FROM cloud.state_items WHERE "+ofState+" AND place < $3 AND NOT task ORDER BY place DESC LIMIT $4) newest",
		o.factory, o.form, place, most).Scan(&ids, &last)
	return ids, last, err
}

func (o *State) Values(most, longest int) (categories, repositories, tags []string, err error) {
	const last = "SELECT value, max(place) AS place, min(at) AS at FROM (SELECT %s FROM %s WHERE " + ofState + ") every WHERE octet_length(value) BETWEEN 1 AND $4 GROUP BY value ORDER BY max(ARRAY[place, -at]) DESC, value LIMIT $3"
	list := func(what, from string) string {
		return "ARRAY(SELECT value FROM (" + fmt.Sprintf(last, what, from) + ") newest)"
	}
	err = o.tx.QueryRow(o.ctx, "SELECT "+list("category AS value, place, 0::bigint AS at", "cloud.state_items")+", "+list("repository AS value, place, 0::bigint AS at", "cloud.state_items")+", "+
		list("value, place, at", "cloud.state_items, unnest(tags) WITH ORDINALITY of (value, at)"), o.factory, o.form, most, longest).Scan(&categories, &repositories, &tags)
	return categories, repositories, tags, err
}

type StateEpic struct {
	Tags  []string
	Count int
}

func (o *State) Epics(tag string) ([]StateEpic, error) {
	rows, err := o.query("SELECT ARRAY(SELECT t FROM unnest(tags) t WHERE starts_with(t, $3) ORDER BY t) AS epics, count(*) FROM cloud.state_items WHERE "+ofState+" AND finished GROUP BY epics", text(tag)+":")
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
}

func (o *State) Figures(since time.Time, faults []string) ([]StateFigure, error) {
	rows, err := o.query(`SELECT id, title, category, repository, stands, ended, entered, raised, first, breached, visited FROM cloud.state_items
		WHERE `+ofState+` AND work AND (ended AND entered > $3 OR raised > $3 AND category = ANY($4)) ORDER BY place`, since, texts(faults))
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[StateFigure])
}

func (o *State) Queued(metBy []string) ([]string, error) {
	return o.ids(`SELECT DISTINCT home FROM (SELECT repository AS home FROM cloud.state_items WHERE `+ofState+` AND work AND lands AND ended AND stands = ANY($3)
		UNION ALL SELECT unnest(homes) FROM cloud.state_items WHERE `+ofState+` AND task AND lands AND ended) every`, texts(metBy))
}

type StateLanding struct {
	Homes   []string
	Entered time.Time
}

func (o *State) Landed(since time.Time, metBy []string) ([]StateLanding, error) {
	rows, err := o.query("SELECT homes, entered FROM cloud.state_items WHERE "+ofState+" AND task AND lands AND ended AND entered > $3 AND stands = ANY($4)", since, texts(metBy))
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[StateLanding])
}

func (o *State) Checked(since time.Time) ([]StateRow, error) {
	rows, err := o.query("SELECT id, true, NULL::bytea, side FROM cloud.state_items WHERE "+ofState+" AND checked > $3 ORDER BY place", since)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, stateRow)
}

func (o *State) Tagged(tags []string) ([]string, error) {
	return o.ids("SELECT id FROM cloud.state_items WHERE "+ofState+" AND work AND tags && $3 ORDER BY place", texts(tags))
}

type StateStay struct {
	Stays   []byte
	Work    bool
	Ended   bool
	Stands  string
	Entered time.Time
}

func (o *State) Stood(since time.Time) ([]StateStay, error) {
	rows, err := o.query("SELECT stays, work, ended, stands, entered FROM cloud.state_items WHERE "+ofState+" AND NOT held AND stood > $3 ORDER BY place", since)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[StateStay])
}

func (o *State) Talking() ([]string, error) {
	return o.ids("SELECT id FROM cloud.state_items WHERE " + ofState + " AND talks AND ended")
}

func (o *State) Every() ([]StateRow, error) {
	rows, err := o.query("SELECT id, true, brief, NULL::bytea FROM cloud.state_items WHERE " + ofState)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, stateRow)
}

type Reached struct {
	Sequence uint64
	Form     string
	Made     bool
	Stopped  uint64
	Filled   bool
	Since    uint64
}

func (s *Server) Look(ctx context.Context, account int64, in Access, form string) (head uint64, r Reached, found []cloud.Host, err error) {
	var all []reach
	err = s.pool.QueryRow(ctx, "SELECT "+reaching("$1", calledMaker)+`, coalesce((SELECT sequence FROM cloud.events WHERE factory = $2 ORDER BY sequence DESC LIMIT 1), 0), coalesce(was.sequence, own.sequence, 0), coalesce(was.form, own.form, ''), coalesce(own.made AND NOT own.remake, false), coalesce(own.stopped, 0), l.filled IS NOT NULL,
		coalesce(least(l.stopped, (SELECT min(stopped) FROM cloud.live_items WHERE factory = $2 AND stopped IS NOT NULL)), 0)
		FROM (SELECT) one LEFT JOIN cloud.states own ON own.factory = $2 AND own.form = $3 LEFT JOIN cloud.live l ON l.factory = $2
		LEFT JOIN cloud.states was ON was.factory = $2 AND (own.made AND NOT own.remake) IS NOT TRUE AND was.form = (`+fmt.Sprintf(former, "$2", "$3", "")+")", account, in.id, form).Scan(&all, &head, &r.Sequence, &r.Form, &r.Made, &r.Stopped, &r.Filled, &r.Since)
	if err == nil && !slices.ContainsFunc(accesses(all, account), func(a Access) bool { return a.id == in.id }) {
		err = cloud.ErrNotFound
	}
	if err != nil {
		return head, r, nil, err
	}
	found, err = hosts(ctx, s.pool, in.id, 0)
	return head, r, found, err
}

type Behind struct {
	Factory  int64
	Name     string
	Sequence uint64
	Head     uint64
	Made     bool
	Counted  bool
	Digest   string
	Until    time.Time
	Now      string
	Ready    bool
}

func (s *Server) Behind(ctx context.Context, form, program string, factories ...int64) ([]Behind, error) {
	rows, err := s.states.Query(ctx, `SELECT f.id, f.name, CASE WHEN s.remake THEN 0 WHEN s.stopped = s.sequence + 1 AND s.program = $2 THEN e.sequence ELSE coalesce(s.sequence, 0) END, e.sequence, coalesce(s.made AND NOT s.remake, false),
			coalesce(s.counted = s.sequence, false), coalesce(s.digest, ''), coalesce(s.until, 'epoch'), `+digested+`, `+readyLive+`
		FROM cloud.factories f CROSS JOIN LATERAL (SELECT sequence FROM cloud.events WHERE factory = f.id ORDER BY sequence DESC LIMIT 1) e
		LEFT JOIN cloud.states s ON s.factory = f.id AND s.form = $1 LEFT JOIN cloud.live l ON l.factory = f.id
		WHERE cardinality($3::bigint[]) = 0 OR f.id = ANY($3) ORDER BY f.id`, form, program, append([]int64{}, factories...))
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Behind])
}

func (s *Server) DropStates(ctx context.Context, form string, old time.Duration) error {
	_, err := s.states.Exec(ctx, `DELETE FROM cloud.states o USING cloud.states s, cloud.forms f
		WHERE o.form <> $1 AND o.changed < clock_timestamp() - $2::interval AND s.factory = o.factory AND s.form = $1 AND `+shown+` AND (s.numbers IS NOT NULL OR (SELECT `+readyLive+` FROM cloud.live l WHERE l.factory = s.factory))
		AND f.form = $1 AND f.since < clock_timestamp() - $2::interval`, form, old)
	return err
}

type Numbers struct {
	Factory  string
	Made     bool
	Sequence uint64
	Numbers  []byte
	Serving  int
	Form     string
	Counted  uint64
	Head     uint64
	Layout   *whole.Layout `db:"-"`
}

func (s *Server) reaches(ctx context.Context, account int64) (ids []int64, err error) {
	var reached []reach
	err = s.pool.QueryRow(ctx, "SELECT "+reaching("$1", calledMaker), account).Scan(&reached)
	for _, a := range accesses(reached, account) {
		ids = append(ids, a.id)
	}
	return ids, err
}

const servingNow = "SELECT count(*) FROM cloud.hosts h WHERE h.factory = f.id AND h.removed IS NULL AND h.serves > clock_timestamp() AND h.seen >= clock_timestamp() - %s::interval"

type Stamp struct {
	Factory string
	Ready   bool
	Head    uint64
	Now     string
	Serving int
}

func (s *Server) Stamps(ctx context.Context, account int64) ([]Stamp, error) {
	ids, err := s.reaches(ctx, account)
	if err != nil {
		return nil, err
	}
	rows, err := s.pool.Query(ctx, "SELECT f.name, "+readyLive+", coalesce((SELECT sequence FROM cloud.events WHERE factory = f.id ORDER BY sequence DESC LIMIT 1), 0), "+digested+", ("+fmt.Sprintf(servingNow, "$2")+`)
		FROM cloud.factories f LEFT JOIN cloud.live l ON l.factory = f.id WHERE f.id = ANY($1) ORDER BY f.id`, ids, Lease)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Stamp])
}

func (s *Server) Numbers(ctx context.Context, account int64, form string) ([]Numbers, error) {
	ids, err := s.reaches(ctx, account)
	if err != nil {
		return nil, err
	}
	rows, err := s.pool.Query(ctx, `SELECT f.name, s.made AND NOT s.remake, s.sequence, s.numbers,
		(`+fmt.Sprintf(servingNow, "$3")+`),
		s.form, s.counted, CASE WHEN s.form = $2 THEN 0 ELSE (SELECT sequence FROM cloud.events WHERE factory = f.id ORDER BY sequence DESC LIMIT 1) END
		FROM cloud.factories f LEFT JOIN cloud.states own ON own.factory = f.id AND own.form = $2
		JOIN cloud.states s ON s.factory = f.id AND s.form = CASE WHEN own.made AND NOT own.remake AND own.numbers IS NOT NULL THEN $2
			ELSE coalesce((`+fmt.Sprintf(former, "f.id", "$2", " AND s.numbers IS NOT NULL")+`), $2) END
		WHERE f.id = ANY($1)`, ids, form, Lease)
	if err != nil {
		return nil, err
	}
	all, err := pgx.CollectRows(rows, pgx.RowToStructByPos[Numbers])
	for i := range all {
		if all[i].Form != form && err == nil {
			all[i].Layout, err = s.layout(ctx, s.pool, all[i].Form)
		}
	}
	return all, err
}
