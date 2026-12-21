package replicadb

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/ledger"
	_ "modernc.org/sqlite"
)

const File = "replica.db"

const layout = 1

const tables = `
CREATE TABLE IF NOT EXISTS meta (
	id        INTEGER PRIMARY KEY CHECK (id = 1),
	hub       TEXT    NOT NULL,
	url       TEXT    NOT NULL,
	principal TEXT    NOT NULL,
	schema    INTEGER NOT NULL,
	protocol  INTEGER NOT NULL,
	checked   INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS head (
	id       INTEGER PRIMARY KEY CHECK (id = 1),
	seq      INTEGER NOT NULL,
	hash     TEXT    NOT NULL,
	header   BLOB    NOT NULL,
	manifest BLOB    NOT NULL,
	pinned   BLOB    NOT NULL,
	seal     TEXT    NOT NULL
);
CREATE TABLE IF NOT EXISTS chain (
	seq   INTEGER PRIMARY KEY,
	hash  TEXT    NOT NULL,
	op    TEXT    NOT NULL,
	item  TEXT    NOT NULL,
	actor TEXT    NOT NULL,
	at    TEXT    NOT NULL
);
CREATE INDEX IF NOT EXISTS chain_item ON chain (item);
CREATE TABLE IF NOT EXISTS events (
	seq       INTEGER PRIMARY KEY,
	hash      TEXT    NOT NULL,
	canonical BLOB    NOT NULL
);
CREATE TABLE IF NOT EXISTS items (
	id       TEXT    PRIMARY KEY,
	digest   TEXT    NOT NULL,
	kind     TEXT    NOT NULL,
	station  TEXT    NOT NULL,
	title    TEXT    NOT NULL,
	finished TEXT    NOT NULL,
	fields   BLOB
);
CREATE TRIGGER IF NOT EXISTS chain_append BEFORE INSERT ON chain
WHEN NEW.seq != (SELECT COALESCE(MAX(seq), 0) FROM chain) + 1
BEGIN SELECT RAISE(ABORT, 'replica: an index row must follow the last one'); END;
CREATE TRIGGER IF NOT EXISTS chain_no_update BEFORE UPDATE ON chain
BEGIN SELECT RAISE(ABORT, 'replica: the chain index is append-only; a row is never changed'); END;
CREATE TRIGGER IF NOT EXISTS chain_no_delete BEFORE DELETE ON chain
BEGIN SELECT RAISE(ABORT, 'replica: the chain index is append-only; a row is never deleted'); END;
CREATE TRIGGER IF NOT EXISTS meta_fixed BEFORE UPDATE ON meta
WHEN NEW.id != OLD.id OR NEW.hub != OLD.hub
BEGIN SELECT RAISE(ABORT, 'replica: the hub ID is fixed'); END;
`

type Meta struct {
	Hub, URL, Principal string
	Protocol            int
	Checked             time.Time
}

type Head struct {
	Seq  uint64
	Hash string
}

type DB struct {
	sql     *sql.DB
	Path    string
	Written int64
	Step    func(name string) error
}

var ErrMoved = errors.New("replica.db: the head moved since the replica was read")

func Open(path string) (*DB, error) {
	if _, err := os.Stat(path); err != nil {
		return nil, fmt.Errorf("replica.db: %w", err)
	}
	return open(path)
}

func open(path string) (*DB, error) {
	db, err := sql.Open("sqlite", factory.SQLiteDSN(path, false))
	if err != nil {
		return nil, err
	}
	return &DB{sql: db, Path: path}, nil
}

func (d *DB) Close() error { return d.sql.Close() }

func Create(path string, m Meta, s *factory.State) (int64, error) {
	if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		return 0, fmt.Errorf("replica.db: %s already exists", path)
	}
	db, err := sql.Open("sqlite", factory.SQLiteDSN(path, false)+"&_pragma=auto_vacuum(1)")
	if err != nil {
		return 0, err
	}
	d := &DB{sql: db, Path: path}
	defer d.Close()
	err = d.write(func(c *sql.Conn) error {
		if _, err := c.ExecContext(context.Background(), tables); err != nil {
			return fmt.Errorf("replica.db: %w", err)
		}
		if _, err := c.ExecContext(context.Background(), fmt.Sprintf("PRAGMA user_version = %d", layout)); err != nil {
			return fmt.Errorf("replica.db: %w", err)
		}
		return d.publish(c, Head{}, m, s)
	})
	return d.Written, err
}

func (d *DB) Publish(base Head, m Meta, s *factory.State) error {
	return d.write(func(c *sql.Conn) error {
		if err := checkLayout(c); err != nil {
			return err
		}
		return d.publish(c, base, m, s)
	})
}

func (d *DB) Touch(m Meta) error {
	return d.write(func(c *sql.Conn) error {
		res, err := c.ExecContext(context.Background(), "UPDATE meta SET url = ?, principal = ?, protocol = ?, checked = ? WHERE id = 1 AND hub = ?",
			m.URL, m.Principal, m.Protocol, m.Checked.UnixMilli(), m.Hub)
		if err != nil {
			return fmt.Errorf("replica.db: %w", err)
		}
		if n, err := res.RowsAffected(); err != nil || n != 1 {
			return errors.Join(err, errors.New("replica.db: no meta row for this hub"))
		}
		return nil
	})
}

func (d *DB) write(fn func(*sql.Conn) error) (err error) {
	ctx := context.Background()
	c, err := d.sql.Conn(ctx)
	if err != nil {
		return err
	}
	defer c.Close()
	if _, err := c.ExecContext(ctx, "BEGIN IMMEDIATE"); err != nil {
		return fmt.Errorf("replica.db: %w", err)
	}
	defer func() {
		if err != nil {
			_, _ = c.ExecContext(ctx, "ROLLBACK")
		}
	}()
	if err := fn(c); err != nil {
		return err
	}
	if _, err := c.ExecContext(ctx, "COMMIT"); err != nil {
		return fmt.Errorf("replica.db: %w", err)
	}
	return nil
}

func (d *DB) step(name string) error {
	if d.Step == nil {
		return nil
	}
	return d.Step(name)
}

type querier interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

func checkLayout(q querier) error {
	var n int
	if err := q.QueryRowContext(context.Background(), "PRAGMA user_version").Scan(&n); err != nil {
		return fmt.Errorf("replica.db: %w", err)
	}
	switch {
	case n > layout:
		return &factory.NewerLedgerError{Err: fmt.Errorf("replica.db: table layout %d, this satelle knows %d; update satelle", n, layout)}
	case n != layout:
		return fmt.Errorf("replica.db: table layout %d is not a replica", n)
	}
	return nil
}

func headOf(q querier) (Head, bool, error) {
	var h Head
	err := q.QueryRowContext(context.Background(), "SELECT seq, hash FROM head WHERE id = 1").Scan(&h.Seq, &h.Hash)
	if errors.Is(err, sql.ErrNoRows) {
		return Head{}, false, nil
	}
	if err != nil {
		return Head{}, false, fmt.Errorf("replica.db: %w", err)
	}
	return h, true, nil
}

func (d *DB) publish(c *sql.Conn, base Head, m Meta, s *factory.State) error {
	ctx := context.Background()
	at, held, err := headOf(c)
	if err != nil {
		return err
	}
	if at != base || held != (base.Seq > 0) {
		return ErrMoved
	}
	seq, hash := s.Head()
	if seq < base.Seq || s.Sequence != seq || s.HubID != m.Hub || !factory.SealHasManifest(s.Seal) {
		return fmt.Errorf("replica.db: a state at %d under seal %d of hub %s cannot follow head %d", seq, s.Seal, s.HubID, base.Seq)
	}
	if base.Seq > 0 {
		if row, ok := s.IndexAt(base.Seq); !ok || row.Hash != base.Hash {
			return ErrMoved
		}
	}
	for _, r := range s.IndexSince(base.Seq) {
		if _, err := c.ExecContext(ctx, "INSERT INTO chain (seq, hash, op, item, actor, at) VALUES (?, ?, ?, ?, ?, ?)",
			r.Sequence, r.Hash, r.Operation, r.Item, r.Actor, r.At); err != nil {
			return fmt.Errorf("replica.db: index row %d: %w", r.Sequence, err)
		}
		d.Written += int64(8 + len(r.Hash) + len(r.Operation) + len(r.Item) + len(r.Actor) + len(r.At))
	}
	if err := d.step("index"); err != nil {
		return err
	}
	if err := d.bodies(c, s); err != nil {
		return err
	}
	if err := d.step("bodies"); err != nil {
		return err
	}
	if err := d.items(c, s); err != nil {
		return err
	}
	if err := d.step("items"); err != nil {
		return err
	}
	if err := d.head(c, Head{seq, hash}, m, s); err != nil {
		return err
	}
	return d.step("head")
}

func (d *DB) bodies(c *sql.Conn, s *factory.State) error {
	ctx := context.Background()
	keep := map[uint64]factory.Event{}
	for _, e := range s.HeldEvents() {
		keep[e.Sequence] = e
	}
	held, err := sequences(c, "SELECT seq FROM events")
	if err != nil {
		return err
	}
	for _, seq := range held {
		if _, ok := keep[seq]; ok {
			delete(keep, seq)
			continue
		}
		if _, err := c.ExecContext(ctx, "DELETE FROM events WHERE seq = ?", seq); err != nil {
			return fmt.Errorf("replica.db: %w", err)
		}
	}
	for _, seq := range slices.Sorted(func(yield func(uint64) bool) {
		for seq := range keep {
			if !yield(seq) {
				return
			}
		}
	}) {
		e := keep[seq]
		canonical := e.Canonical()
		if _, err := c.ExecContext(ctx, "INSERT INTO events (seq, hash, canonical) VALUES (?, ?, ?)", e.Sequence, e.Hash, canonical); err != nil {
			return fmt.Errorf("replica.db: event %d: %w", e.Sequence, err)
		}
		d.Written += int64(8 + len(e.Hash) + len(canonical))
	}
	return nil
}

func sequences(q querier, query string) ([]uint64, error) {
	rows, err := q.QueryContext(context.Background(), query)
	if err != nil {
		return nil, fmt.Errorf("replica.db: %w", err)
	}
	defer rows.Close()
	var out []uint64
	for rows.Next() {
		var seq uint64
		if err := rows.Scan(&seq); err != nil {
			return nil, fmt.Errorf("replica.db: %w", err)
		}
		out = append(out, seq)
	}
	return out, rows.Err()
}

type itemRow struct {
	digest string
	full   bool
}

func (d *DB) items(c *sql.Conn, s *factory.State) error {
	ctx := context.Background()
	rows, err := c.QueryContext(ctx, "SELECT id, digest, fields IS NOT NULL FROM items")
	if err != nil {
		return fmt.Errorf("replica.db: %w", err)
	}
	was := map[string]itemRow{}
	for rows.Next() {
		var id string
		var r itemRow
		if err := rows.Scan(&id, &r.digest, &r.full); err != nil {
			rows.Close()
			return fmt.Errorf("replica.db: %w", err)
		}
		was[id] = r
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return fmt.Errorf("replica.db: %w", err)
	}
	items, stubs := s.HeldItems()
	put := func(st factory.Stub, digest string, fields []byte) error {
		if _, err := c.ExecContext(ctx, `INSERT INTO items (id, digest, kind, station, title, finished, fields) VALUES (?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT (id) DO UPDATE SET digest = excluded.digest, kind = excluded.kind, station = excluded.station,
			title = excluded.title, finished = excluded.finished, fields = excluded.fields`,
			st.ID, digest, st.Kind, st.Station, st.Title, st.Finished, fields); err != nil {
			return fmt.Errorf("replica.db: item %s: %w", st.ID, err)
		}
		d.Written += int64(len(st.ID) + len(digest) + len(st.Kind) + len(st.Station) + len(st.Title) + len(st.Finished) + len(fields))
		return nil
	}
	for _, id := range slices.Sorted(func(yield func(string) bool) {
		for id := range items {
			if !yield(id) {
				return
			}
		}
	}) {
		it := items[id]
		digest := s.Manifest[id].Item
		if r, ok := was[id]; ok && r.full && r.digest == digest {
			continue
		}
		fields, err := json.Marshal(it)
		if err != nil {
			return err
		}
		if err := put(factory.StubOf(it), digest, fields); err != nil {
			return err
		}
	}
	for _, st := range stubs {
		digest := s.Manifest[st.ID].Item
		if r, ok := was[st.ID]; ok && !r.full && r.digest == digest {
			continue
		}
		if err := put(st, digest, nil); err != nil {
			return err
		}
	}
	return nil
}

func (d *DB) head(c *sql.Conn, h Head, m Meta, s *factory.State) error {
	ctx := context.Background()
	header := *s
	header.Items, header.Events, header.Manifest, header.Integrity = nil, nil, nil, ""
	hb, err := json.Marshal(&header)
	if err != nil {
		return err
	}
	mb, err := json.Marshal(s.Manifest)
	if err != nil {
		return err
	}
	pinned := s.PinnedSequences()
	if pinned == nil {
		pinned = []uint64{}
	}
	pb, err := json.Marshal(pinned)
	if err != nil {
		return err
	}
	if _, err := c.ExecContext(ctx, `INSERT INTO head (id, seq, hash, header, manifest, pinned, seal) VALUES (1, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (id) DO UPDATE SET seq = excluded.seq, hash = excluded.hash, header = excluded.header,
		manifest = excluded.manifest, pinned = excluded.pinned, seal = excluded.seal`,
		h.Seq, h.Hash, hb, mb, pb, s.Integrity); err != nil {
		return fmt.Errorf("replica.db: head: %w", err)
	}
	if _, err := c.ExecContext(ctx, `INSERT INTO meta (id, hub, url, principal, schema, protocol, checked) VALUES (1, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (id) DO UPDATE SET url = excluded.url, principal = excluded.principal, schema = excluded.schema,
		protocol = excluded.protocol, checked = excluded.checked`,
		m.Hub, m.URL, m.Principal, s.Schema, m.Protocol, m.Checked.UnixMilli()); err != nil {
		return fmt.Errorf("replica.db: meta: %w", err)
	}
	d.Written += int64(8 + len(h.Hash) + len(hb) + len(mb) + len(pb) + len(s.Integrity) + len(m.Hub) + len(m.URL) + len(m.Principal) + 24)
	return nil
}

func (d *DB) read(fn func(*sql.Tx) error) error {
	tx, err := d.sql.BeginTx(context.Background(), nil)
	if err != nil {
		return fmt.Errorf("replica.db: %w", err)
	}
	defer tx.Rollback()
	return fn(tx)
}

func metaOf(q querier) (Meta, error) {
	var m Meta
	var checked int64
	err := q.QueryRowContext(context.Background(), "SELECT hub, url, principal, protocol, checked FROM meta WHERE id = 1").
		Scan(&m.Hub, &m.URL, &m.Principal, &m.Protocol, &checked)
	if err != nil {
		return Meta{}, fmt.Errorf("replica.db: meta: %w", err)
	}
	m.Checked = time.UnixMilli(checked)
	return m, nil
}

func (d *DB) Position() (m Meta, h Head, err error) {
	err = d.read(func(tx *sql.Tx) error {
		if err := checkLayout(tx); err != nil {
			return err
		}
		if m, err = metaOf(tx); err != nil {
			return err
		}
		var ok bool
		h, ok, err = headOf(tx)
		if err == nil && !ok {
			err = errors.New("replica.db: no head")
		}
		return err
	})
	return
}

func (d *DB) Load() (m Meta, s *factory.State, err error) {
	err = d.read(func(tx *sql.Tx) error {
		m, s, err = load(tx)
		return err
	})
	return
}

func load(tx *sql.Tx) (Meta, *factory.State, error) {
	ctx := context.Background()
	if err := checkLayout(tx); err != nil {
		return Meta{}, nil, err
	}
	m, err := metaOf(tx)
	if err != nil {
		return Meta{}, nil, err
	}
	var h Head
	var hb, mb, pb []byte
	var seal string
	if err := tx.QueryRowContext(ctx, "SELECT seq, hash, header, manifest, pinned, seal FROM head WHERE id = 1").
		Scan(&h.Seq, &h.Hash, &hb, &mb, &pb, &seal); err != nil {
		return Meta{}, nil, fmt.Errorf("replica.db: head: %w", err)
	}
	var last Head
	var rows uint64
	if err := tx.QueryRowContext(ctx, "SELECT seq, hash, (SELECT COUNT(*) FROM chain) FROM chain ORDER BY seq DESC LIMIT 1").
		Scan(&last.Seq, &last.Hash, &rows); err != nil {
		return Meta{}, nil, fmt.Errorf("replica.db: chain index: %w", err)
	}
	if last != h || rows != h.Seq {
		return Meta{}, nil, fmt.Errorf("replica.db: the chain index ends at %d %s with %d rows, the head is %d %s", last.Seq, last.Hash, rows, h.Seq, h.Hash)
	}
	var header factory.State
	if err := json.Unmarshal(hb, &header); err != nil {
		return Meta{}, nil, fmt.Errorf("replica.db: header: %w", err)
	}
	if err := json.Unmarshal(mb, &header.Manifest); err != nil {
		return Meta{}, nil, fmt.Errorf("replica.db: manifest: %w", err)
	}
	header.Integrity, header.Items, header.Events = seal, map[string]*factory.Item{}, nil
	if header.HubID != m.Hub {
		return Meta{}, nil, fmt.Errorf("replica.db: the header names hub %s, meta %s", header.HubID, m.Hub)
	}
	if err := factory.VerifyPartial(factory.Head{Seq: h.Seq, Hash: h.Hash}, &header, nil); err != nil {
		return Meta{}, nil, fmt.Errorf("replica.db: %w", err)
	}
	stubs, err := loadItems(tx, &header)
	if err != nil {
		return Meta{}, nil, err
	}
	index, err := loadIndex(tx, h.Seq)
	if err != nil {
		return Meta{}, nil, err
	}
	bodies, err := loadBodies(tx, index)
	if err != nil {
		return Meta{}, nil, err
	}
	var pinned []uint64
	if err := json.Unmarshal(pb, &pinned); err != nil {
		return Meta{}, nil, fmt.Errorf("replica.db: pinned: %w", err)
	}
	return m, factory.Held(&header, stubs, index, bodies, pinned), nil
}

func loadItems(tx *sql.Tx, header *factory.State) ([]factory.Stub, error) {
	rows, err := tx.QueryContext(context.Background(), "SELECT id, digest, kind, station, title, finished, fields FROM items ORDER BY id")
	if err != nil {
		return nil, fmt.Errorf("replica.db: items: %w", err)
	}
	defer rows.Close()
	var stubs []factory.Stub
	n := 0
	for rows.Next() {
		var st factory.Stub
		var digest string
		var fields []byte
		if err := rows.Scan(&st.ID, &digest, &st.Kind, &st.Station, &st.Title, &st.Finished, &fields); err != nil {
			return nil, fmt.Errorf("replica.db: items: %w", err)
		}
		n++
		entry, ok := header.Manifest[st.ID]
		if !ok || entry.Item != digest {
			return nil, fmt.Errorf("replica.db: item %s does not match its manifest digest", st.ID)
		}
		if fields == nil {
			if err := header.Manifest.CheckStub(st); err != nil {
				return nil, fmt.Errorf("replica.db: %w", err)
			}
			stubs = append(stubs, st)
			continue
		}
		var it factory.Item
		if err := json.Unmarshal(fields, &it); err != nil {
			return nil, fmt.Errorf("replica.db: item %s: %w", st.ID, err)
		}
		if it.ID != st.ID || factory.StubOf(&it) != st {
			return nil, fmt.Errorf("replica.db: item %s is not stored under its stub", st.ID)
		}
		if err := header.Manifest.CheckItem(&it); err != nil {
			return nil, fmt.Errorf("replica.db: %w", err)
		}
		header.Items[st.ID] = &it
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("replica.db: items: %w", err)
	}
	if n != len(header.Manifest) {
		return nil, fmt.Errorf("replica.db: %d items held for a manifest of %d", n, len(header.Manifest))
	}
	return stubs, nil
}

func loadIndex(tx *sql.Tx, head uint64) ([]factory.IndexRow, error) {
	rows, err := tx.QueryContext(context.Background(), "SELECT seq, hash, op, item, actor, at FROM chain ORDER BY seq")
	if err != nil {
		return nil, fmt.Errorf("replica.db: chain index: %w", err)
	}
	defer rows.Close()
	out := make([]factory.IndexRow, 0, head)
	for rows.Next() {
		var r factory.IndexRow
		if err := rows.Scan(&r.Sequence, &r.Hash, &r.Operation, &r.Item, &r.Actor, &r.At); err != nil {
			return nil, fmt.Errorf("replica.db: chain index: %w", err)
		}
		if r.Sequence != uint64(len(out))+1 {
			return nil, fmt.Errorf("replica.db: the chain index skips to %d after %d", r.Sequence, len(out))
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func loadBodies(tx *sql.Tx, index []factory.IndexRow) ([]factory.Event, error) {
	rows, err := tx.QueryContext(context.Background(), "SELECT seq, hash, canonical FROM events ORDER BY seq")
	if err != nil {
		return nil, fmt.Errorf("replica.db: events: %w", err)
	}
	defer rows.Close()
	var out []factory.Event
	for rows.Next() {
		var seq uint64
		var hash string
		var canonical []byte
		if err := rows.Scan(&seq, &hash, &canonical); err != nil {
			return nil, fmt.Errorf("replica.db: events: %w", err)
		}
		e, err := decodeEvent(seq, hash, canonical)
		if err != nil {
			return nil, err
		}
		if seq == 0 || seq > uint64(len(index)) || index[seq-1].Hash != hash || index[seq-1].Item != e.Subject || index[seq-1].Operation != e.Operation {
			return nil, fmt.Errorf("replica.db: event %d is not its index row", seq)
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

func decodeEvent(seq uint64, hash string, canonical []byte) (factory.Event, error) {
	var env ledger.Envelope
	if err := json.Unmarshal(canonical, &env); err != nil {
		return factory.Event{}, fmt.Errorf("replica.db: event %d: %w", seq, err)
	}
	if env.Seq != seq {
		return factory.Event{}, fmt.Errorf("replica.db: event %d holds sequence %d", seq, env.Seq)
	}
	return env.Event(hash), nil
}

type Report struct {
	Head               Head
	Size               int64
	Held, Stubs, Index int
	Bodies             int
	Pinned             int
	FirstBad           uint64
	Problem            string
}

func (d *DB) Check() (rep Report, err error) {
	err = d.read(func(tx *sql.Tx) error {
		_, s, err := load(tx)
		if err != nil {
			return err
		}
		rep.Head.Seq, rep.Head.Hash = s.Head()
		items, stubs := s.HeldItems()
		rep.Held, rep.Stubs, rep.Index = len(items), len(stubs), int(rep.Head.Seq)
		rep.Pinned = len(s.PinnedSequences())
		for _, e := range s.HeldEvents() {
			rep.Bodies++
			row, _ := s.IndexAt(e.Sequence)
			prev := ""
			if e.Sequence > 1 {
				before, _ := s.IndexAt(e.Sequence - 1)
				prev = before.Hash
			}
			if ledger.HashOf(e) != row.Hash || e.Prev != prev {
				if rep.FirstBad == 0 {
					rep.FirstBad = e.Sequence
					rep.Problem = fmt.Sprintf("event %d does not hash to its index row", e.Sequence)
				}
			}
		}
		var pages, size int64
		if err := tx.QueryRowContext(context.Background(), "PRAGMA page_count").Scan(&pages); err != nil {
			return err
		}
		if err := tx.QueryRowContext(context.Background(), "PRAGMA page_size").Scan(&size); err != nil {
			return err
		}
		rep.Size = pages * size
		return nil
	})
	return
}
