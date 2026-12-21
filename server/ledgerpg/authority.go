package ledgerpg

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/jackc/pgx/v5"

	"github.com/orbelle/satelle/v2/kernel"
)

// Heads is the head sequence of every factory that is not archived, by
// factory: one small row each, never the state.
func (db *DB) Heads(ctx context.Context) (map[string]uint64, error) {
	rows, err := db.pool.Query(ctx, `SELECT h.factory, h.seq FROM hub_heads h JOIN hub_factories f USING (factory) WHERE NOT f.archived`)
	if err != nil {
		return nil, db.fail("list the heads", err)
	}
	defer rows.Close()
	out := map[string]uint64{}
	for rows.Next() {
		var id string
		var seq uint64
		if err := rows.Scan(&id, &seq); err != nil {
			return nil, db.fail("list the heads", err)
		}
		out[id] = seq
	}
	if err := rows.Err(); err != nil {
		return nil, db.fail("list the heads", err)
	}
	return out, nil
}

// Authority is the authority of factory id's sealed state at its head and
// that head's sequence. Postgres extracts it from the state, or from its
// header once the state is kept as a header and item rows, so the process
// reads the principals and their roles, never the items or the chain. It is
// the head row as stored, not verified against the chain: a hub decides
// access only from a factory it has loaded and verified.
func (db *DB) Authority(ctx context.Context, id string) (uint64, kernel.Authority, error) {
	var seq uint64
	var raw []byte
	err := db.pool.QueryRow(ctx, `SELECT seq, convert_from(CASE WHEN length(state) > 0 THEN state ELSE header END, 'UTF8')::jsonb -> 'Authority' FROM hub_heads WHERE factory = $1`, id).Scan(&seq, &raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, nil, ErrNoLedger
	}
	if err != nil {
		return 0, nil, db.fail("read the authority of "+id, err)
	}
	var a kernel.Authority
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &a); err != nil {
			return 0, nil, altered("the authority at head %d of %s: %v", seq, id, err)
		}
	}
	return seq, a, nil
}
