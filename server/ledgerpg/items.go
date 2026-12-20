package ledgerpg

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"

	"github.com/jackc/pgx/v5"

	"github.com/orbelle/satelle/v2/factory"
)

// itemsMigration keeps the sealed state at a factory's head as rows, so that
// a commit writes what it changed and not the whole state: hub_heads.header
// is the state without its items and its manifest, and hub_items holds each
// item's stored JSON with its manifest entry (the item and stub digests).
// hub_heads.state is the whole state only for a head an earlier layout
// wrote, empty once that state moved into rows. The head row still moves
// only to a higher sequence, except once at the same head, when its whole
// state moves into the header and hub_items.
const itemsMigration = `CREATE TABLE hub_items (
		factory text NOT NULL REFERENCES hub_factories (factory),
		item    text NOT NULL,
		body    bytea NOT NULL,
		digest  text NOT NULL,
		stub    text NOT NULL,
		PRIMARY KEY (factory, item)
	);
	ALTER TABLE hub_heads ADD COLUMN header bytea;
	CREATE OR REPLACE FUNCTION hub_heads_move() RETURNS trigger LANGUAGE plpgsql AS $$
	BEGIN
		IF TG_OP = 'DELETE' THEN
			RAISE EXCEPTION 'hub_heads: the head of factory % is never deleted', OLD.factory;
		END IF;
		IF TG_OP = 'UPDATE' AND NEW.factory = OLD.factory AND NEW.seq = OLD.seq AND NEW.hash = OLD.hash
				AND length(OLD.state) > 0 AND length(NEW.state) = 0 AND NEW.header IS NOT NULL THEN
			RETURN NEW;
		END IF;
		IF TG_OP = 'UPDATE' AND (NEW.factory <> OLD.factory OR NEW.seq <= OLD.seq) THEN
			RAISE EXCEPTION 'hub_heads: the head of factory % only moves to a higher sequence', OLD.factory;
		END IF;
		IF NOT EXISTS (SELECT 1 FROM hub_events
				WHERE factory = NEW.factory AND seq = NEW.seq AND hash = NEW.hash) THEN
			RAISE EXCEPTION 'hub_heads: head % of factory % is not an event of its chain', NEW.seq, NEW.factory;
		END IF;
		RETURN NEW;
	END $$;`

// splitHeads moves every head row that still holds its whole state into
// the header and hub_items, each factory in its own transaction under its
// commit lock: the first start of a build with item rows.
func (db *DB) splitHeads(ctx context.Context) error {
	c, cancel := context.WithTimeout(ctx, opTimeout)
	defer cancel()
	rows, err := db.pool.Query(c, `SELECT factory FROM hub_heads WHERE length(state) > 0 ORDER BY factory`)
	if err != nil {
		return err
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return err
	}
	for _, id := range ids {
		// Each factory has its own time: one slow move does not stop the
		// others, or the server's start, within one operation's timeout.
		n, err := func() (int, error) {
			c, cancel := context.WithTimeout(ctx, opTimeout)
			defer cancel()
			tx, err := db.pool.Begin(c)
			if err != nil {
				return 0, err
			}
			defer tx.Rollback(c)
			if _, err := tx.Exec(c, `SELECT pg_advisory_xact_lock($1, hashtext($2))`, lockFactory, id); err != nil {
				return 0, err
			}
			n, err := splitHead(c, tx, id)
			if err != nil {
				return 0, err
			}
			return n, tx.Commit(c)
		}()
		switch {
		case errors.Is(err, errUnreadable):
			db.logf("ledger in Postgres: factory %s: its head row's state does not decode, so it stays whole: %v", id, err)
		case err != nil:
			return fmt.Errorf("factory %s: %w", id, err)
		case n >= 0:
			db.logf("ledger in Postgres: factory %s: the state at its head moved into item rows (%d items)", id, n)
		}
	}
	return nil
}

var errUnreadable = errors.New("the whole state does not decode")

// splitHead moves the whole state in id's head row, if it holds one, into
// the header and hub_items, as stored (it verifies nothing: a state altered
// before the move fails verification after it). It returns the number of
// items moved, or -1 for a head already in rows.
func splitHead(c context.Context, tx pgx.Tx, id string) (int, error) {
	var whole []byte
	if err := tx.QueryRow(c, `SELECT state FROM hub_heads WHERE factory = $1 FOR UPDATE`, id).Scan(&whole); err != nil {
		return 0, err
	}
	if len(whole) == 0 {
		return -1, nil
	}
	st, err := decodeWhole(whole)
	if err != nil {
		return 0, fmt.Errorf("%w: %v", errUnreadable, err)
	}
	rows, err := factory.SplitState(st)
	if err != nil {
		return 0, fmt.Errorf("%w: %v", errUnreadable, err)
	}
	batch := &pgx.Batch{}
	queueItems(batch, id, rows)
	batch.Queue(`UPDATE hub_heads SET state = ''::bytea, header = $2 WHERE factory = $1`, id, rows.Header)
	if err := tx.SendBatch(c, batch).Close(); err != nil {
		return 0, err
	}
	return len(rows.Items), nil
}

// decodeWhole decodes a whole state as the head row of an earlier layout
// holds it, strictly, as that layout's load did.
func decodeWhole(whole []byte) (*factory.State, error) {
	dec := json.NewDecoder(bytes.NewReader(whole))
	dec.DisallowUnknownFields()
	var st factory.State
	if err := dec.Decode(&st); err != nil {
		return nil, err
	}
	return &st, nil
}

// queueItems queues the writes of rows' items: every item of the state
// replacing the factory's rows (rows.All), or the items a commit changed
// and removed. An item whose digests are unchanged is not rewritten.
func queueItems(batch *pgx.Batch, id string, rows *factory.Rows) int {
	var ids, digests, stubs, gone []string
	var bodies [][]byte
	for _, r := range rows.Items {
		if r.Body == nil {
			gone = append(gone, r.ID)
			continue
		}
		ids, bodies, digests, stubs = append(ids, r.ID), append(bodies, r.Body), append(digests, r.Item), append(stubs, r.Stub)
	}
	n := 0
	switch {
	case rows.All:
		if ids == nil {
			ids = []string{} // not NULL, which would keep every row
		}
		batch.Queue(`DELETE FROM hub_items WHERE factory = $1 AND NOT (item = ANY($2::text[]))`, id, ids)
		n++
	case len(gone) > 0:
		batch.Queue(`DELETE FROM hub_items WHERE factory = $1 AND item = ANY($2::text[])`, id, gone)
		n++
	}
	if len(ids) > 0 {
		batch.Queue(`INSERT INTO hub_items (factory, item, body, digest, stub)
			SELECT $1, r.item, r.body, r.digest, r.stub FROM unnest($2::text[], $3::bytea[], $4::text[], $5::text[]) AS r (item, body, digest, stub)
			ON CONFLICT (factory, item) DO UPDATE SET body = EXCLUDED.body, digest = EXCLUDED.digest, stub = EXCLUDED.stub
			WHERE hub_items.digest <> EXCLUDED.digest OR hub_items.stub <> EXCLUDED.stub OR hub_items.body <> EXCLUDED.body`,
			id, ids, bodies, digests, stubs)
		n++
	}
	return n
}

// loadRows reads the state at id's head: its header and every item row, or
// the whole state a head row of an earlier layout holds, read in one
// snapshot.
func (s *Store) loadRows(c context.Context, id string) (factory.Head, *factory.State, error) {
	tx, err := s.db.pool.BeginTx(c, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return factory.Head{}, nil, s.db.fail("load the head of "+id, err)
	}
	defer tx.Rollback(c)
	var head factory.Head
	var whole, header []byte
	err = tx.QueryRow(c, `SELECT seq, hash, state, header FROM hub_heads WHERE factory = $1`, id).Scan(&head.Seq, &head.Hash, &whole, &header)
	if errors.Is(err, pgx.ErrNoRows) {
		return factory.Head{}, nil, ErrNoLedger
	}
	if err != nil {
		return factory.Head{}, nil, s.db.fail("load the head of "+id, err)
	}
	if len(whole) > 0 {
		st, err := decodeWhole(whole)
		if err != nil {
			return factory.Head{}, nil, altered("the state at head %d: %v", head.Seq, err)
		}
		s.stateBytes.Store(s.sizes.reset(len(whole), nil))
		return head, st, nil
	}
	rows, err := tx.Query(c, `SELECT item, body, digest, stub FROM hub_items WHERE factory = $1`, id)
	if err != nil {
		return factory.Head{}, nil, s.db.fail("load the items of "+id, err)
	}
	var items []factory.ItemRow
	for rows.Next() {
		var r factory.ItemRow
		if err := rows.Scan(&r.ID, &r.Body, &r.Item, &r.Stub); err != nil {
			rows.Close()
			return factory.Head{}, nil, s.db.fail("load the items of "+id, err)
		}
		items = append(items, r)
	}
	if err := rows.Err(); err != nil {
		return factory.Head{}, nil, s.db.fail("load the items of "+id, err)
	}
	st, err := factory.DecodeRows(header, items)
	if err != nil {
		return factory.Head{}, nil, altered("the state at head %d: %v", head.Seq, err)
	}
	s.stateBytes.Store(s.sizes.reset(len(header), items))
	return head, st, nil
}

// LoadItemRows reads, in one snapshot, the head, its header and the rows of
// the items named (factory.ItemRowReader): a held state drops a
// transaction's changes by reading these again, not every item. A head
// still kept whole is refused, so the caller loads it whole.
func (s *Store) LoadItemRows(ids []string) (factory.Head, []byte, []factory.ItemRow, error) {
	id, err := s.ready()
	if err != nil {
		return factory.Head{}, nil, nil, err
	}
	c, cancel := ctx()
	defer cancel()
	tx, err := s.db.pool.BeginTx(c, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return factory.Head{}, nil, nil, s.db.fail("load the head of "+id, err)
	}
	defer tx.Rollback(c)
	var head factory.Head
	var whole, header []byte
	err = tx.QueryRow(c, `SELECT seq, hash, state, header FROM hub_heads WHERE factory = $1`, id).Scan(&head.Seq, &head.Hash, &whole, &header)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return factory.Head{}, nil, nil, ErrNoLedger
	case err != nil:
		return factory.Head{}, nil, nil, s.db.fail("load the head of "+id, err)
	case len(whole) > 0 || len(header) == 0:
		return factory.Head{}, nil, nil, errors.New("the head is kept whole, not in item rows")
	}
	var items []factory.ItemRow
	if len(ids) > 0 {
		rows, err := tx.Query(c, `SELECT item, body, digest, stub FROM hub_items WHERE factory = $1 AND item = ANY($2)`, id, ids)
		if err != nil {
			return factory.Head{}, nil, nil, s.db.fail("load the items of "+id, err)
		}
		for rows.Next() {
			var r factory.ItemRow
			if err := rows.Scan(&r.ID, &r.Body, &r.Item, &r.Stub); err != nil {
				rows.Close()
				return factory.Head{}, nil, nil, s.db.fail("load the items of "+id, err)
			}
			items = append(items, r)
		}
		if err := rows.Err(); err != nil {
			return factory.Head{}, nil, nil, s.db.fail("load the items of "+id, err)
		}
	}
	return head, header, items, nil
}

// stateSizes tracks the bytes of the state at the head as this process last
// read or wrote it: the header and each item's body (the state-bytes
// metric), without reading the rows again.
type stateSizes struct {
	mu     sync.Mutex
	header int
	items  map[string]int
	total  int
}

// reset is the sizes of a state read whole: its header (or whole state) and
// every item row; it returns the total.
func (z *stateSizes) reset(header int, rows []factory.ItemRow) int64 {
	z.mu.Lock()
	defer z.mu.Unlock()
	z.header, z.items, z.total = header, make(map[string]int, len(rows)), header
	for _, r := range rows {
		z.items[r.ID] = len(r.Body)
		z.total += len(r.Body)
	}
	return int64(z.total)
}

// apply is the sizes after a commit of rows; it returns the total.
func (z *stateSizes) apply(rows *factory.Rows) int64 {
	if rows.All {
		return z.reset(len(rows.Header), rows.Items)
	}
	z.mu.Lock()
	defer z.mu.Unlock()
	if z.items == nil {
		z.items = map[string]int{}
	}
	z.total += len(rows.Header) - z.header
	z.header = len(rows.Header)
	for _, r := range rows.Items {
		z.total -= z.items[r.ID]
		if r.Body == nil {
			delete(z.items, r.ID)
			continue
		}
		z.items[r.ID] = len(r.Body)
		z.total += len(r.Body)
	}
	return int64(z.total)
}
