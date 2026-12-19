package ledgerpg

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/orbelle/satelle/v2/factory"
)

const lockObservations int32 = 0x5a7e11e2

const observationsMigration = `CREATE TABLE hub_observations (
		factory   text NOT NULL REFERENCES hub_factories (factory),
		line      bigint NOT NULL CHECK (line > 0),
		id        text NOT NULL,
		hash      text NOT NULL,
		prev      text NOT NULL,
		at        text NOT NULL,
		actor     text NOT NULL,
		host      text NOT NULL,
		session   text NOT NULL,
		operation text NOT NULL,
		subject   text NOT NULL,
		epoch     bigint NOT NULL,
		evidence  text NOT NULL,
		PRIMARY KEY (factory, line),
		UNIQUE (factory, id),
		UNIQUE (factory, hash),
		UNIQUE (factory, prev)
	);
	CREATE INDEX hub_observations_operation ON hub_observations (factory, operation, line);
	CREATE FUNCTION hub_observations_append_only() RETURNS trigger LANGUAGE plpgsql AS $$
	BEGIN
		RAISE EXCEPTION 'hub_observations is append-only: % refused', TG_OP;
	END $$;
	CREATE TRIGGER hub_observations_append_only BEFORE UPDATE OR DELETE ON hub_observations
		FOR EACH ROW EXECUTE FUNCTION hub_observations_append_only();
	CREATE TRIGGER hub_observations_no_truncate BEFORE TRUNCATE ON hub_observations
		FOR EACH STATEMENT EXECUTE FUNCTION hub_observations_append_only();
	CREATE FUNCTION hub_observations_chain() RETURNS trigger LANGUAGE plpgsql AS $$
	BEGIN
		IF NEW.line = 1 THEN
			IF NEW.prev <> '' THEN
				RAISE EXCEPTION 'hub_observations: line 1 of factory % names a line before it', NEW.factory;
			END IF;
		ELSIF NOT EXISTS (SELECT 1 FROM hub_observations
				WHERE factory = NEW.factory AND line = NEW.line - 1 AND hash = NEW.prev) THEN
			RAISE EXCEPTION 'hub_observations: line % of factory % does not continue its log', NEW.line, NEW.factory;
		END IF;
		RETURN NEW;
	END $$;
	CREATE TRIGGER hub_observations_chain BEFORE INSERT ON hub_observations
		FOR EACH ROW EXECUTE FUNCTION hub_observations_chain();`

const observationColumns = "line, id, hash, prev, at, actor, host, session, operation, subject, epoch, evidence"

type rowQuerier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

func (s *Store) ObservationTail() (uint64, string, error) {
	id, err := s.ready()
	if err != nil {
		return 0, "", err
	}
	c, cancel := ctx()
	defer cancel()
	return s.tail(c, s.db.pool, id)
}

func (s *Store) tail(c context.Context, q rowQuerier, id string) (uint64, string, error) {
	var n uint64
	var hash string
	err := q.QueryRow(c, `SELECT line, hash FROM hub_observations WHERE factory = $1 ORDER BY line DESC LIMIT 1`, id).Scan(&n, &hash)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, "", nil
	}
	if err != nil {
		return 0, "", s.db.fail("read the observation log of "+id, err)
	}
	return n, hash, nil
}

func (s *Store) ScanObservations(m factory.ObsMatch, fn func(factory.ObsLine) bool) error {
	id, err := s.ready()
	if err != nil {
		return err
	}
	c, cancel := ctx()
	defer cancel()
	lines, err := s.observations(c, s.db.pool, id, m)
	if err != nil {
		return err
	}
	for _, o := range lines {
		if !fn(o) {
			return nil
		}
	}
	return nil
}

func (s *Store) observations(c context.Context, q rowQuerier, id string, m factory.ObsMatch) ([]factory.ObsLine, error) {
	where := []string{"factory = $1", "line > $2"}
	args := []any{id, m.After}
	if m.ID != "" {
		args = append(args, m.ID)
		where = append(where, "id = $3")
	}
	if len(m.Ops) != 0 {
		args = append(args, m.Ops)
		where = append(where, "operation = ANY($"+strconv.Itoa(len(args))+")")
	}
	rows, err := q.Query(c, "SELECT "+observationColumns+" FROM hub_observations WHERE "+strings.Join(where, " AND ")+" ORDER BY line", args...)
	if err != nil {
		return nil, s.db.fail("read the observation log of "+id, err)
	}
	defer rows.Close()
	var out []factory.ObsLine
	for rows.Next() {
		var o factory.ObsLine
		var stored, evidence string
		if err := rows.Scan(&o.N, &o.ID, &stored, &o.Prev, &o.At, &o.Actor, &o.Host, &o.Session, &o.Op, &o.Subject, &o.Epoch, &evidence); err != nil {
			return nil, s.db.fail("read the observation log of "+id, err)
		}
		o.Evidence = json.RawMessage(evidence)
		b, err := o.Canonical()
		if err != nil {
			return nil, altered("observation line %d: %v", o.N, err)
		}
		o.Hash = factory.ObsLineHash(b)
		out = append(out, o)
	}
	if err := rows.Err(); err != nil {
		return nil, s.db.fail("read the observation log of "+id, err)
	}
	return out, nil
}

func (s *Store) AppendObservation(line factory.ObsLine, m factory.ObsMatch, dup func(factory.ObsLine) bool) (bool, error) {
	id, err := s.ready()
	if err != nil {
		return false, err
	}
	c, cancel := ctx()
	defer cancel()
	tx, err := s.db.pool.Begin(c)
	if err != nil {
		return false, s.db.fail("append to the observation log of "+id, err)
	}
	defer tx.Rollback(c)
	if _, err := tx.Exec(c, `SELECT pg_advisory_xact_lock($1, hashtext($2))`, lockObservations, id); err != nil {
		return false, s.db.fail("append to the observation log of "+id, err)
	}
	if dup != nil {
		lines, err := s.observations(c, tx, id, m)
		if err != nil {
			return false, err
		}
		for _, o := range lines {
			if m.Matches(o) && dup(o) {
				return false, nil
			}
		}
	}
	n, hash, err := s.tail(c, tx, id)
	if err != nil {
		return false, err
	}
	next, _, err := factory.NextObsLine(line, n, hash)
	if err != nil {
		return false, err
	}
	if _, err := tx.Exec(c, "INSERT INTO hub_observations (factory, "+observationColumns+") VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13)",
		id, next.N, next.ID, next.Hash, next.Prev, next.At, next.Actor, next.Host, next.Session, next.Op, next.Subject, next.Epoch, string(next.Evidence)); err != nil {
		return false, s.db.fail("append to the observation log of "+id, err)
	}
	if err := tx.Commit(c); err != nil {
		return false, s.db.fail("append to the observation log of "+id, err)
	}
	return true, nil
}

func (s *Store) AppendObservationsOnce(lines []factory.ObsLine) (int, error) {
	id, err := s.ready()
	if err != nil {
		return 0, err
	}
	if len(lines) == 0 {
		return 0, nil
	}
	c, cancel := ctx()
	defer cancel()
	tx, err := s.db.pool.Begin(c)
	if err != nil {
		return 0, s.db.fail("append to the observation log of "+id, err)
	}
	defer tx.Rollback(c)
	if _, err := tx.Exec(c, `SELECT pg_advisory_xact_lock($1, hashtext($2))`, lockObservations, id); err != nil {
		return 0, s.db.fail("append to the observation log of "+id, err)
	}
	ids := make([]string, len(lines))
	for i, line := range lines {
		ids[i] = line.ID
	}
	rows, err := tx.Query(c, `SELECT id FROM hub_observations WHERE factory = $1 AND id = ANY($2)`, id, ids)
	if err != nil {
		return 0, s.db.fail("append to the observation log of "+id, err)
	}
	recorded, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return 0, s.db.fail("append to the observation log of "+id, err)
	}
	seen := make(map[string]bool, len(lines))
	for _, r := range recorded {
		seen[r] = true
	}
	n, hash, err := s.tail(c, tx, id)
	if err != nil {
		return 0, err
	}
	var batch pgx.Batch
	for _, line := range lines {
		if seen[line.ID] {
			continue
		}
		seen[line.ID] = true
		next, _, err := factory.NextObsLine(line, n, hash)
		if err != nil {
			return 0, err
		}
		batch.Queue("INSERT INTO hub_observations (factory, "+observationColumns+") VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13)",
			id, next.N, next.ID, next.Hash, next.Prev, next.At, next.Actor, next.Host, next.Session, next.Op, next.Subject, next.Epoch, string(next.Evidence))
		n, hash = next.N, next.Hash
	}
	written := batch.Len()
	if written == 0 {
		return 0, nil
	}
	if err := tx.SendBatch(c, &batch).Close(); err != nil {
		return 0, s.db.fail("append to the observation log of "+id, err)
	}
	if err := tx.Commit(c); err != nil {
		return 0, s.db.fail("append to the observation log of "+id, err)
	}
	return written, nil
}
