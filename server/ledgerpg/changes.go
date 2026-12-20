package ledgerpg

import (
	"errors"
	"slices"

	"github.com/jackc/pgx/v5"

	"github.com/orbelle/satelle/v2/factory"
)

// changesMigration records, with each commit, the items it wrote or removed
// (sto_c1a132a7): one small row per commit, its last sequence, the head it
// committed on, and the item IDs (NULL where they are not known: a row
// moved by other means, which makes a machine behind load whole). A machine whose cached state is behind the head, because
// another machine committed, reads the rows after its head and the item
// rows they name, not the whole state (Store.LoadChanges). Rows older than
// changesKept commits are pruned: a machine further behind loads whole.
const changesMigration = `CREATE TABLE hub_changes (
		factory text NOT NULL REFERENCES hub_factories (factory),
		seq     bigint NOT NULL,
		prev    bigint NOT NULL,
		items   text[],
		PRIMARY KEY (factory, seq)
	);`

// changesKept is how many commits of hub_changes a factory keeps; every
// changesPrune commits the older rows are deleted in the commit's
// transaction.
const (
	changesKept  = 10000
	changesPrune = 1000
)

// queueRows queues the writes of a commit's item rows (queueItems) and its
// hub_changes row, and every changesPrune commits the pruning of rows older
// than changesKept. A commit of only the items it changed records their
// IDs. A commit of every item (rows.All: its header changed, or a genesis)
// rewrites only the rows that differ and removes the rest in one statement
// that records the IDs of exactly those, so a machine behind still reads
// only what changed.
func queueRows(batch *pgx.Batch, id string, expected factory.Head, last uint64, rows *factory.Rows) int {
	n := 1
	if rows.All {
		ids, bodies, digests, stubs := []string{}, [][]byte{}, []string{}, []string{}
		for _, r := range rows.Items {
			if r.Body != nil {
				ids, bodies, digests, stubs = append(ids, r.ID), append(bodies, r.Body), append(digests, r.Item), append(stubs, r.Stub)
			}
		}
		batch.Queue(`WITH gone AS (
				DELETE FROM hub_items WHERE factory = $1 AND NOT (item = ANY($2::text[])) RETURNING item
			), put AS (
				INSERT INTO hub_items (factory, item, body, digest, stub)
				SELECT $1, r.item, r.body, r.digest, r.stub FROM unnest($2::text[], $3::bytea[], $4::text[], $5::text[]) AS r (item, body, digest, stub)
				ON CONFLICT (factory, item) DO UPDATE SET body = EXCLUDED.body, digest = EXCLUDED.digest, stub = EXCLUDED.stub
				WHERE hub_items.digest <> EXCLUDED.digest OR hub_items.stub <> EXCLUDED.stub OR hub_items.body <> EXCLUDED.body
				RETURNING item
			)
			INSERT INTO hub_changes (factory, seq, prev, items)
			SELECT $1, $6, $7, ARRAY(SELECT item FROM gone UNION ALL SELECT item FROM put)`,
			id, ids, bodies, digests, stubs, last, expected.Seq)
	} else {
		n = queueItems(batch, id, rows) + 1
		items := make([]string, len(rows.Items))
		for i, r := range rows.Items {
			items[i] = r.ID
		}
		batch.Queue(`INSERT INTO hub_changes (factory, seq, prev, items) VALUES ($1, $2, $3, $4)`, id, last, expected.Seq, items)
	}
	if last/changesPrune == expected.Seq/changesPrune || last <= changesKept {
		return n
	}
	batch.Queue(`DELETE FROM hub_changes WHERE factory = $1 AND seq <= $2`, id, last-changesKept)
	return n + 1
}

// LoadChanges reads, in one snapshot, the head, its header, the IDs of the
// items the commits after after wrote or removed, and the rows of those
// still held (factory.ChangeReader). It returns factory.ErrNoChanges when
// the record after after is not whole: pruned, a commit that replaced every
// row, a head kept whole, or a head not after after.
func (s *Store) LoadChanges(after factory.Head) (factory.Head, []byte, []string, []factory.ItemRow, error) {
	id, err := s.ready()
	if err != nil {
		return factory.Head{}, nil, nil, nil, err
	}
	c, cancel := ctx()
	defer cancel()
	tx, err := s.db.pool.BeginTx(c, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return factory.Head{}, nil, nil, nil, s.db.fail("load the changes of "+id, err)
	}
	defer tx.Rollback(c)
	var head factory.Head
	var whole, header []byte
	err = tx.QueryRow(c, `SELECT seq, hash, state, header FROM hub_heads WHERE factory = $1`, id).Scan(&head.Seq, &head.Hash, &whole, &header)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return factory.Head{}, nil, nil, nil, ErrNoLedger
	case err != nil:
		return factory.Head{}, nil, nil, nil, s.db.fail("load the changes of "+id, err)
	case len(whole) > 0 || len(header) == 0 || head.Seq <= after.Seq:
		return factory.Head{}, nil, nil, nil, factory.ErrNoChanges
	}
	rows, err := tx.Query(c, `SELECT seq, prev, items IS NULL, coalesce(items, '{}') FROM hub_changes WHERE factory = $1 AND seq > $2 AND seq <= $3 ORDER BY seq`, id, after.Seq, head.Seq)
	if err != nil {
		return factory.Head{}, nil, nil, nil, s.db.fail("load the changes of "+id, err)
	}
	at := after.Seq
	var touched []string
	gap := false
	for rows.Next() {
		var seq, prev uint64
		var all bool
		var items []string
		if err := rows.Scan(&seq, &prev, &all, &items); err != nil {
			rows.Close()
			return factory.Head{}, nil, nil, nil, s.db.fail("load the changes of "+id, err)
		}
		if prev != at || all {
			gap = true
		}
		at = seq
		touched = append(touched, items...)
	}
	if err := rows.Err(); err != nil {
		return factory.Head{}, nil, nil, nil, s.db.fail("load the changes of "+id, err)
	}
	if gap || at != head.Seq {
		return factory.Head{}, nil, nil, nil, factory.ErrNoChanges
	}
	slices.Sort(touched)
	touched = slices.Compact(touched)
	var items []factory.ItemRow
	if len(touched) > 0 {
		rows, err := tx.Query(c, `SELECT item, body, digest, stub FROM hub_items WHERE factory = $1 AND item = ANY($2)`, id, touched)
		if err != nil {
			return factory.Head{}, nil, nil, nil, s.db.fail("load the items of "+id, err)
		}
		for rows.Next() {
			var r factory.ItemRow
			if err := rows.Scan(&r.ID, &r.Body, &r.Item, &r.Stub); err != nil {
				rows.Close()
				return factory.Head{}, nil, nil, nil, s.db.fail("load the items of "+id, err)
			}
			items = append(items, r)
		}
		if err := rows.Err(); err != nil {
			return factory.Head{}, nil, nil, nil, s.db.fail("load the items of "+id, err)
		}
	}
	return head, header, touched, items, nil
}
