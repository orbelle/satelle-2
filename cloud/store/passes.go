package store

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/staff"
)

const PassLife = 10 * time.Minute

var ErrPass = errors.New("the pass is not in use here, was used, is too old, or is for another remote")

const prime = `WITH prime AS (SELECT f.id AS factory, c.id, c.machine FROM cloud.credentials c JOIN cloud.factories f ON f.id = $2 AND c.factory IN ('', f.name)
	JOIN cloud.primes p ON p.factory = f.id AND p.host = c.id AND p.until > clock_timestamp() WHERE c.hash = $1 AND ` + live + ") "

func (s *Server) primeIn(ctx context.Context, q querier, token, factory string) (id int64, err error) {
	var account int64
	err = q.QueryRow(ctx, "SELECT account FROM cloud.credentials c WHERE hash = $1 AND "+live, hash(token)).Scan(&account)
	if err == nil {
		var in Access
		in, err = machineIn(ctx, q, account, factory)
		if id = in.id; err == nil && !in.May(staff.Needs(staff.Lead)) {
			err = ErrNotPrime
		}
	}
	if errors.Is(missing(err), cloud.ErrNotFound) {
		err = ErrNotPrime
	}
	return id, err
}

func (s *Server) GivePass(ctx context.Context, token, factory, remote string, life time.Duration) (string, error) {
	in, err := s.primeIn(ctx, s.pool, token, factory)
	if err != nil {
		return "", err
	}
	pass := Secret()
	given, err := s.pool.Exec(ctx, prime+`INSERT INTO cloud.passes (hash, factory, remote, host, machine, expires, ends)
		SELECT $3, factory, $4, id, machine, now() + least($5::interval, $6::interval), now() + $6::interval FROM prime`,
		hash(token), in, hash(pass), remote, PassLife, life)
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
			FROM cloud.credentials c, cloud.factories f, cloud.accounts a
			WHERE p.hash = $1 AND p.remote = $2 AND p.used IS NULL AND p.ended IS NULL AND p.expires > clock_timestamp()
				AND f.id = p.factory AND c.id = p.host AND a.id = c.account AND `+live+`
			RETURNING p.id, p.ends, a.id, f.name, `+called, hash(pass), remote).Scan(&g.pass, &g.expires, &g.account, &g.factory, &c.Principal)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrPass
		}
		if err != nil {
			return err
		}
		c.Factory = g.factory
		return s.credit(ctx, tx, c.Token, replaces, g)
	})
	if errors.Is(err, ErrPass) {
		if _, fault := s.pool.Exec(ctx, `UPDATE cloud.passes SET refused = clock_timestamp()
			WHERE ended IS NULL AND refused IS NULL AND (hash = $1 OR remote = $2 AND used IS NULL)`, hash(pass), remote); fault != nil {
			return c, fault
		}
	}
	return c, err
}

func (s *Server) PassRefused(ctx context.Context, token, factory, remote string) (refused bool, err error) {
	in, err := s.primeIn(ctx, s.pool, token, factory)
	if err != nil {
		return false, err
	}
	err = s.pool.QueryRow(ctx, prime+`SELECT EXISTS (SELECT FROM cloud.passes p WHERE p.factory = prime.factory AND p.remote = $3 AND p.refused IS NOT NULL) FROM prime`,
		hash(token), in, remote).Scan(&refused)
	if errors.Is(err, pgx.ErrNoRows) {
		err = ErrNotPrime
	}
	return refused, err
}

func (s *Server) EndRemote(ctx context.Context, token, factory, remote string) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		in, err := s.primeIn(ctx, tx, token, factory)
		if err != nil {
			return err
		}
		var id int64
		err = tx.QueryRow(ctx, prime+"SELECT factory FROM prime", hash(token), in).Scan(&id)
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
