package store

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/orbelle/satelle/v2/cloud"
)

type Owner struct {
	Namespace string
	Email     string
	Principal string
	bare      bool
}

func (o Owner) member() string {
	if o.bare {
		return "false"
	}
	return isMember
}

func (o Owner) claim(ctx context.Context, pool *pgxpool.Pool, until time.Time) error {
	if err := pool.QueryRow(ctx, "SELECT to_regclass('cloud.members') IS NULL").Scan(&o.bare); err != nil {
		return err
	}
	if done, err := o.settled(ctx, pool); err != nil || done {
		return err
	}
	for _, do := range []func(tx pgx.Tx) error{
		func(tx pgx.Tx) error { return o.endOthers(ctx, tx, 0) },
		func(tx pgx.Tx) error {
			_, err := o.account(ctx, tx, "")
			return err
		},
	} {
		if err := pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
			if err := turn(ctx, tx, claiming, until); err != nil {
				return err
			}
			return do(tx)
		}); err != nil {
			return err
		}
	}
	return nil
}

func (o Owner) settled(ctx context.Context, q querier) (done bool, err error) {
	var others []int64
	err = q.QueryRow(ctx, `WITH a AS (SELECT id, principal = $2 AS named, lower(btrim(email)) = lower(btrim($1)) AS owner, `+o.member()+` AS member FROM cloud.accounts a)
		SELECT NOT EXISTS (SELECT FROM a WHERE named AND NOT owner) AND (NOT EXISTS (SELECT FROM a WHERE owner) OR EXISTS (SELECT FROM a WHERE owner AND named)),
			ARRAY(SELECT id FROM a WHERE NOT owner AND NOT member)`, o.Email, o.Principal).Scan(&done, &others)
	if err != nil || !done || len(others) == 0 {
		return done, err
	}
	err = q.QueryRow(ctx, `SELECT NOT EXISTS (SELECT FROM cloud.sessions WHERE account = ANY($1)) AND NOT EXISTS (SELECT FROM cloud.devices WHERE account = ANY($1))
		AND NOT EXISTS (SELECT FROM cloud.credentials WHERE account = ANY($1)) AND NOT EXISTS (SELECT FROM cloud.keys WHERE account = ANY($1) AND revoked IS NULL)
		AND NOT EXISTS (SELECT FROM cloud.clients WHERE account = ANY($1))`, others).Scan(&done)
	return done, err
}

func (o Owner) endOthers(ctx context.Context, tx pgx.Tx, only int64) error {
	rows, err := tx.Query(ctx, "SELECT id FROM cloud.accounts a WHERE lower(btrim(email)) <> lower(btrim($1)) AND (id = $2::bigint OR $2 = 0 AND NOT "+o.member()+")", o.Email, only)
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
		"UPDATE cloud.keys SET revoked = now() WHERE account = ANY($1) AND revoked IS NULL",
	} {
		if _, err := tx.Exec(ctx, statement, ended); err != nil {
			return err
		}
	}
	if err := endSignIns(ctx, tx, "c.account = ANY($1)", ended); err != nil {
		return err
	}
	_, err = tx.Exec(ctx, "DELETE FROM cloud.clients WHERE account = ANY($1)", ended)
	return err
}

func (o Owner) signedIn(ctx context.Context, tx pgx.Tx, subject, email string) (id int64, err error) {
	if strings.EqualFold(strings.TrimSpace(email), strings.TrimSpace(o.Email)) {
		return o.account(ctx, tx, subject)
	}
	err = tx.QueryRow(ctx, `WITH a AS (SELECT id FROM cloud.accounts
			WHERE (namespace = $1 AND subject = $2 OR lower(btrim(email)) = lower(btrim($3))) AND lower(btrim(email)) <> lower(btrim($4))
			ORDER BY namespace = $1 AND subject = $2 DESC, id LIMIT 1)
		UPDATE cloud.accounts SET namespace = $1, subject = $2, email = $3 FROM a WHERE accounts.id = a.id RETURNING a.id`, o.Namespace, subject, email, o.Email).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		err = tx.QueryRow(ctx, "INSERT INTO cloud.accounts (namespace, subject, email, principal) VALUES ($1, $2, $3, gen_random_uuid()::text) ON CONFLICT DO NOTHING RETURNING id", o.Namespace, subject, email).Scan(&id)
	}
	if err != nil {
		return 0, missing(err)
	}
	var may bool
	if err := tx.QueryRow(ctx, "SELECT "+isMember+" OR "+isGuest+" FROM cloud.accounts a WHERE id = $1", id).Scan(&may); err != nil {
		return 0, err
	}
	if !may {
		return 0, cloud.ErrNotFound
	}
	return id, nil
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
