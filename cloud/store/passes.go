package store

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/orbelle/satelle/v2/cloud"
)

const PassLife = 10 * time.Minute

var ErrPass = errors.New("the pass is not in use here, was used, is too old, or is for another remote")

const prime = `WITH prime AS (SELECT f.id AS factory, c.id, c.machine FROM cloud.credentials c JOIN cloud.factories f ON f.account = c.account AND f.name = $2 AND c.factory IN ('', f.name)
	JOIN cloud.primes p ON p.factory = f.id AND p.host = c.id AND p.until > clock_timestamp() WHERE c.hash = $1 AND ` + live + ") "

func (s *Server) GivePass(ctx context.Context, token, factory, remote string, life time.Duration) (string, error) {
	pass := Secret()
	given, err := s.pool.Exec(ctx, prime+`INSERT INTO cloud.passes (hash, factory, remote, host, machine, expires, ends)
		SELECT $3, factory, $4, id, machine, now() + least($5::interval, $6::interval), now() + $6::interval FROM prime`,
		hash(token), factory, hash(pass), remote, PassLife, life)
	if err != nil {
		return "", err
	}
	if given.RowsAffected() == 0 {
		return "", ErrNotPrime
	}
	return pass, nil
}

func (s *Server) SignInWithPass(ctx context.Context, pass, remote, machine, replaces string) (cloud.Credential, error) {
	c := cloud.Credential{Token: Secret(), Work: true}
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		g := signing{machine: machine, signed: cloud.ByDevice}
		err := tx.QueryRow(ctx, `UPDATE cloud.passes p SET used = clock_timestamp()
			FROM cloud.credentials c, cloud.factories f JOIN cloud.accounts a ON a.id = f.account
			WHERE p.hash = $1 AND p.remote = $2 AND p.used IS NULL AND p.ended IS NULL AND p.expires > clock_timestamp()
				AND f.id = p.factory AND c.id = p.host AND `+live+`
			RETURNING p.id, p.ends, f.account, f.name, a.principal`, hash(pass), remote).Scan(&g.pass, &g.expires, &g.account, &g.factory, &c.Principal)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrPass
		}
		if err != nil {
			return err
		}
		return credit(ctx, tx, c.Token, replaces, g)
	})
	return c, err
}

func (s *Server) EndRemote(ctx context.Context, token, factory, remote string) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var id int64
		err := tx.QueryRow(ctx, prime+"SELECT factory FROM prime", hash(token), factory).Scan(&id)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotPrime
		}
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "UPDATE cloud.passes SET ended = clock_timestamp() WHERE factory = $1 AND remote = $2 AND ended IS NULL", id, remote); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `UPDATE cloud.credentials SET expires = clock_timestamp() WHERE expires > clock_timestamp()
			AND pass IN (SELECT id FROM cloud.passes WHERE factory = $1 AND remote = $2)`, id, remote)
		return err
	})
}
