package store

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Owner struct {
	Namespace string
	Email     string
	Principal string
}

func (o Owner) claim(ctx context.Context, pool *pgxpool.Pool, until time.Time) error {
	if done, err := o.settled(ctx, pool); err != nil || done {
		return err
	}
	return pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		if err := turn(ctx, tx, claiming, until); err != nil {
			return err
		}
		if err := o.endOthers(ctx, tx, 0); err != nil {
			return err
		}
		_, err := o.account(ctx, tx, "")
		return err
	})
}

func (o Owner) settled(ctx context.Context, q querier) (done bool, err error) {
	var others []int64
	err = q.QueryRow(ctx, `WITH a AS (SELECT id, principal = $2 AS named, lower(btrim(email)) = lower(btrim($1)) AS owner FROM cloud.accounts)
		SELECT NOT EXISTS (SELECT FROM a WHERE named AND NOT owner) AND (NOT EXISTS (SELECT FROM a WHERE owner) OR EXISTS (SELECT FROM a WHERE owner AND named)),
			ARRAY(SELECT id FROM a WHERE NOT owner)`, o.Email, o.Principal).Scan(&done, &others)
	if err != nil || !done || len(others) == 0 {
		return done, err
	}
	err = q.QueryRow(ctx, `SELECT NOT EXISTS (SELECT FROM cloud.sessions WHERE account = ANY($1)) AND NOT EXISTS (SELECT FROM cloud.devices WHERE account = ANY($1))
		AND NOT EXISTS (SELECT FROM cloud.credentials WHERE account = ANY($1)) AND NOT EXISTS (SELECT FROM cloud.keys WHERE account = ANY($1) AND revoked IS NULL)
		AND NOT EXISTS (SELECT FROM cloud.clients WHERE account = ANY($1))`, others).Scan(&done)
	return done, err
}

func (o Owner) endOthers(ctx context.Context, tx pgx.Tx, only int64) error {
	rows, err := tx.Query(ctx, "SELECT id FROM cloud.accounts WHERE lower(btrim(email)) <> lower(btrim($1)) AND ($2 = 0 OR id = $2::bigint)", o.Email, only)
	if err != nil {
		return err
	}
	ended, err := pgx.CollectRows(rows, pgx.RowTo[int64])
	if err != nil || len(ended) == 0 {
		return err
	}
	for _, statement := range []string{
		"DELETE FROM cloud.sessions WHERE account = ANY($1)",
		"DELETE FROM cloud.devices WHERE account = ANY($1)",
		"DELETE FROM cloud.credentials WHERE account = ANY($1)",
		"DELETE FROM cloud.clients WHERE account = ANY($1)",
		"UPDATE cloud.keys SET revoked = now() WHERE account = ANY($1) AND revoked IS NULL",
	} {
		if _, err := tx.Exec(ctx, statement, ended); err != nil {
			return err
		}
	}
	return nil
}

func (o Owner) account(ctx context.Context, tx pgx.Tx, subject string) (id int64, err error) {
	err = tx.QueryRow(ctx, `SELECT id FROM cloud.accounts
		WHERE lower(btrim(email)) = lower(btrim($1)) OR principal = $2 OR namespace = $3 AND subject = $4
		ORDER BY lower(btrim(email)) = lower(btrim($1)) DESC, principal = $2 DESC, id LIMIT 1`, o.Email, o.Principal, o.Namespace, subject).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		if subject == "" {
			return 0, nil
		}
		err = tx.QueryRow(ctx, "INSERT INTO cloud.accounts (namespace, subject, email, principal) VALUES ($1, $2, $3, $4) RETURNING id",
			o.Namespace, subject, o.Email, o.Principal).Scan(&id)
		return id, err
	}
	if err != nil {
		return 0, err
	}
	if err := o.endOthers(ctx, tx, id); err != nil {
		return 0, err
	}
	if _, err := tx.Exec(ctx, "UPDATE cloud.accounts SET principal = gen_random_uuid()::text WHERE principal = $1 AND id <> $2", o.Principal, id); err != nil {
		return 0, err
	}
	if _, err := tx.Exec(ctx, `UPDATE cloud.accounts SET email = $1, principal = $2
		WHERE id = $3 AND (lower(btrim(email)) <> lower(btrim($1)) OR principal <> $2)`, o.Email, o.Principal, id); err != nil {
		return 0, err
	}
	if subject == "" {
		return id, nil
	}
	if _, err := tx.Exec(ctx, "UPDATE cloud.accounts SET subject = gen_random_uuid()::text WHERE namespace = $1 AND subject = $2 AND id <> $3", o.Namespace, subject, id); err != nil {
		return 0, err
	}
	_, err = tx.Exec(ctx, "UPDATE cloud.accounts SET namespace = $1, subject = $2 WHERE id = $3", o.Namespace, subject, id)
	return id, err
}
