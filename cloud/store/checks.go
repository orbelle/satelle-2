package store

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/orbelle/satelle/v2/cloud"
)

const aCheck = "a check"

var ErrNoFactory = errors.New("no factory, or more than one, has the name that the keys of checks open")

func checkOf(factory int64) int64 { return -factory }

func (s Setup) checks(ctx context.Context, pool *pgxpool.Pool) error {
	prints, publics := []string{}, [][]byte{}
	for _, public := range s.Checks {
		prints, publics = append(prints, cloud.Fingerprint(public)), append(publics, public)
	}
	return pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		if err := lock(ctx, tx, settingUp); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "DELETE FROM cloud.checks WHERE fingerprint <> ALL($1) OR factory <> $2", prints, s.CheckFactory); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, "INSERT INTO cloud.checks (fingerprint, public, factory) SELECT p.*, $3 FROM unnest($1::text[], $2::bytea[]) p ON CONFLICT DO NOTHING", prints, publics, s.CheckFactory)
		return err
	})
}

func (s *Server) SignInCheck(ctx context.Context, said cloud.Statement, signed func(public []byte) bool) (secret, factory string, err error) {
	if err := s.spend(ctx, said.Value); err != nil {
		return "", "", err
	}
	if _, err := s.pool.Exec(ctx, "DELETE FROM cloud.check_sessions WHERE expires < now()"); err != nil {
		return "", "", err
	}
	secret = Secret()
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var public []byte
		err := tx.QueryRow(ctx, "SELECT public, factory FROM cloud.checks WHERE fingerprint = $1 FOR KEY SHARE", said.Key).Scan(&public, &factory)
		if errors.Is(err, pgx.ErrNoRows) || err == nil && !signed(public) {
			return ErrKey
		}
		if err != nil {
			return err
		}
		made, err := tx.Exec(ctx, `INSERT INTO cloud.check_sessions (hash, key, factory, expires)
			SELECT $1, $2, min(id), now() + $4::interval FROM cloud.factories WHERE name = $3 HAVING count(*) = 1`, hash(secret), said.Key, factory, ReadingLife)
		if err == nil && made.RowsAffected() == 0 {
			return ErrNoFactory
		}
		return err
	})
	return secret, factory, err
}

func (s *Server) Checking(ctx context.Context, secret string) (Account, error) {
	a := Account{Principal: aCheck}
	var factory int64
	var all []reach
	err := s.pool.QueryRow(ctx, "SELECT s.factory, "+reaching("-s.factory", calledMaker, standing)+" FROM cloud.check_sessions s WHERE s.hash = $1 AND s.expires > now()", hash(secret)).Scan(&factory, &all)
	a.ID = checkOf(factory)
	a.Access = accesses(all, a.ID)
	return a, missing(err)
}
