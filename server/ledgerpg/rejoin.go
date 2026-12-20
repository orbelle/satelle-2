package ledgerpg

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/server/auth"
)

// headsMoveV4 is hub_heads_move as migration 1 made it, and every schema
// before item rows ran it: the head row only moves to a higher sequence.
const headsMoveV4 = `CREATE OR REPLACE FUNCTION hub_heads_move() RETURNS trigger LANGUAGE plpgsql AS $$
	BEGIN
		IF TG_OP = 'DELETE' THEN
			RAISE EXCEPTION 'hub_heads: the head of factory % is never deleted', OLD.factory;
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

// Rejoin takes the ledger database at connURL back to the schema before
// item rows (version 4), so that the build before them starts on it: a
// rollback of the hub is a command, not an outage. In one transaction,
// under the lock schema migrations take and each factory's commit lock, it
// joins every head's header and item rows into hub_heads.state, after
// verifying them against the head's seal, restores the version 4 trigger,
// drops hub_items, hub_heads.header and hub_changes and removes migration
// rows 5 and 6. A
// database already at version 4 is left as it is. Run it with no server
// on the database; the next start of a build with item rows moves the
// states into rows again. It returns the factories it joined.
func Rejoin(ctx context.Context, connURL string, logf func(format string, args ...any)) ([]string, error) {
	if logf == nil {
		logf = func(string, ...any) {}
	}
	db := &DB{url: connURL, logf: logf}
	cfg, err := pgxpool.ParseConfig(connURL)
	if err != nil {
		return nil, errors.New("not a valid Postgres connection URL")
	}
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, db.fail("cannot connect to Postgres", err)
	}
	defer pool.Close()
	joined, err := rejoin(ctx, pool)
	if err != nil {
		return nil, db.fail("cannot take the ledger back to schema version 4", err)
	}
	return joined, nil
}

func rejoin(ctx context.Context, pool *pgxpool.Pool) ([]string, error) {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1)`, auth.MigrationLock); err != nil {
		return nil, err
	}
	var have int
	if err := tx.QueryRow(ctx, `SELECT coalesce(max(version), 0) FROM ledger_migrations`).Scan(&have); err != nil {
		return nil, err
	}
	const rows = 5    // the migration that made item rows
	const changes = 6 // the record of the items each commit changed
	switch {
	case have == rows-1:
		return nil, nil
	case have != rows && have != changes:
		return nil, fmt.Errorf("the schema is at version %d; rejoin takes version %d or %d back to %d", have, rows, changes, rows-1)
	}
	if have == changes {
		for _, sql := range []string{`DROP TABLE hub_changes`, `DELETE FROM ledger_migrations WHERE version = 6`} {
			if _, err := tx.Exec(ctx, sql); err != nil {
				return nil, err
			}
		}
	}
	heads, err := tx.Query(ctx, `SELECT factory FROM hub_heads ORDER BY factory`)
	if err != nil {
		return nil, err
	}
	ids, err := pgx.CollectRows(heads, pgx.RowTo[string])
	if err != nil {
		return nil, err
	}
	if _, err := tx.Exec(ctx, `ALTER TABLE hub_heads DISABLE TRIGGER hub_heads_move`); err != nil {
		return nil, err
	}
	var joined []string
	for _, id := range ids {
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1, hashtext($2))`, lockFactory, id); err != nil {
			return nil, err
		}
		whole, err := joinHead(ctx, tx, id)
		if err != nil {
			return nil, fmt.Errorf("factory %s: %w", id, err)
		}
		if whole != nil {
			if _, err := tx.Exec(ctx, `UPDATE hub_heads SET state = $2 WHERE factory = $1`, id, whole); err != nil {
				return nil, err
			}
			joined = append(joined, id)
		}
	}
	for _, sql := range []string{
		`ALTER TABLE hub_heads ENABLE TRIGGER hub_heads_move`,
		headsMoveV4,
		`DROP TABLE hub_items`,
		`ALTER TABLE hub_heads DROP COLUMN header`,
		`DELETE FROM ledger_migrations WHERE version = 5`,
	} {
		if _, err := tx.Exec(ctx, sql); err != nil {
			return nil, err
		}
	}
	return joined, tx.Commit(ctx)
}

// joinHead is the whole state at id's head, joined from its header and item
// rows and verified against the head's seal; nil for a head row that still
// holds its whole state.
func joinHead(ctx context.Context, tx pgx.Tx, id string) ([]byte, error) {
	var head factory.Head
	var whole, header []byte
	if err := tx.QueryRow(ctx, `SELECT seq, hash, state, header FROM hub_heads WHERE factory = $1 FOR UPDATE`, id).Scan(&head.Seq, &head.Hash, &whole, &header); err != nil {
		return nil, err
	}
	if len(whole) > 0 {
		return nil, nil
	}
	rows, err := tx.Query(ctx, `SELECT item, body, digest, stub FROM hub_items WHERE factory = $1`, id)
	if err != nil {
		return nil, err
	}
	items, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (factory.ItemRow, error) {
		var it factory.ItemRow
		return it, r.Scan(&it.ID, &it.Body, &it.Item, &it.Stub)
	})
	if err != nil {
		return nil, err
	}
	st, err := factory.DecodeRows(header, items)
	if err != nil {
		return nil, altered("the state at head %d: %v", head.Seq, err)
	}
	if err := factory.CheckSealed(head, st); err != nil {
		return nil, altered("%v", err)
	}
	return json.Marshal(st)
}
