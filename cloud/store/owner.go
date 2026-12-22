package store

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
)

type Owner struct {
	Namespace string
	Email     string
	Principal string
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
