package store

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/orbelle/satelle/v2/cloud"
)

const ChallengeLife = time.Minute

var (
	ErrName  = errors.New("there is a key with that name already")
	ErrSpent = errors.New("the value was not given for it, was used before, or is too old")
	ErrKey   = errors.New("no such key is in use, or it did not sign this")
)

type Holder struct {
	Account
	Factory string
	Host    int64
}

func (s *Server) Holder(ctx context.Context, token string) (h Holder, err error) {
	err = s.pool.QueryRow(ctx, `SELECT a.id, `+called+`, c.factory, c.id FROM cloud.credentials c JOIN cloud.accounts a ON a.id = c.account
		WHERE c.hash = $1 AND `+live, hash(token)).Scan(&h.ID, &h.Principal, &h.Factory, &h.Host)
	return h, missing(err)
}

func (s *Server) Reads(ctx context.Context, who Holder) (Account, error) {
	a := who.Account
	var all []reach
	if err := s.pool.QueryRow(ctx, "SELECT "+reaching("$1", calledMaker), a.ID).Scan(&all); err != nil {
		return a, err
	}
	a.Access = accesses(all, a.ID)
	if who.Factory != "" {
		a.Access = slices.DeleteFunc(a.Access, func(in Access) bool { return in.Factory != who.Factory })
	}
	return a, nil
}

func named(err error) error {
	var refused *pgconn.PgError
	if errors.As(err, &refused) && refused.Code == "23505" && refused.ConstraintName == "keys_in_use" {
		return ErrName
	}
	return err
}

func (s *Server) AskKey(ctx context.Context, account int64, k cloud.NewKey, word string) error {
	if _, err := s.pool.Exec(ctx, "DELETE FROM cloud.keys WHERE made IS NULL AND expires < now()"); err != nil {
		return err
	}
	var held bool
	if err := s.pool.QueryRow(ctx, "SELECT EXISTS (SELECT FROM cloud.keys WHERE account = $1 AND name = $2 AND made IS NOT NULL AND revoked IS NULL)", account, k.Name).Scan(&held); err != nil {
		return err
	}
	if held {
		return ErrName
	}
	_, err := s.pool.Exec(ctx, `INSERT INTO cloud.keys (account, name, fingerprint, public, factory, machine, word, expires, work)
		VALUES ($1, $2, $3, $4, $5, $6, $7, now() + $8::interval, $9)`,
		account, k.Name, cloud.Fingerprint(k.Public), k.Public, k.Factory, k.Machine, hash(word), DeviceLife, k.Work)
	return err
}

const undecidedKey = "word = $1 AND account = $2 AND made IS NULL AND NOT refused AND revoked IS NULL AND expires > now()"

func (s *Server) AskingKey(ctx context.Context, word string, account int64) (*cloud.Key, string, error) {
	return askedKey(s.pool.QueryRow(ctx, "SELECT name, fingerprint, factory, work, machine FROM cloud.keys WHERE "+undecidedKey, hash(word), account))
}

func (s *Server) DecideKey(ctx context.Context, word string, account int64, yes bool) (*cloud.Key, string, error) {
	return askedKey(s.pool.QueryRow(ctx, "UPDATE cloud.keys SET refused = NOT $3, made = CASE WHEN $3 THEN now() END, word = NULL WHERE "+undecidedKey+
		" RETURNING name, fingerprint, factory, work, machine", hash(word), account, yes))
}

func askedKey(row pgx.Row) (*cloud.Key, string, error) {
	var k cloud.Key
	var machine string
	err := row.Scan(&k.Name, &k.Fingerprint, &k.Factory, &k.Work, &machine)
	return &k, machine, named(missing(err))
}

func (s *Server) KeyMade(ctx context.Context, account int64, fingerprint string) (k cloud.Key, err error) {
	var refused bool
	var made *time.Time
	err = s.pool.QueryRow(ctx, `SELECT name, fingerprint, factory, work, refused, made FROM cloud.keys
		WHERE account = $1 AND fingerprint = $2 AND revoked IS NULL AND (made IS NOT NULL OR expires > now())`,
		account, fingerprint).Scan(&k.Name, &k.Fingerprint, &k.Factory, &k.Work, &refused, &made)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return k, ErrGone
	case err != nil:
		return k, err
	case refused:
		return k, ErrRefused
	case made == nil:
		return k, ErrWaiting
	}
	k.Made = *made
	return k, nil
}

func (s *Server) Keys(ctx context.Context, account int64) ([]cloud.Key, error) {
	rows, err := s.pool.Query(ctx, `SELECT name, fingerprint, factory, work, made, (SELECT max(at) FROM cloud.key_sign_ins WHERE key = k.id)
		FROM cloud.keys k WHERE account = $1 AND made IS NOT NULL AND revoked IS NULL ORDER BY name`, account)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (k cloud.Key, err error) {
		var used *time.Time
		if err = row.Scan(&k.Name, &k.Fingerprint, &k.Factory, &k.Work, &k.Made, &used); err == nil && used != nil {
			k.Used = *used
		}
		return k, err
	})
}

func (s *Server) RevokeKey(ctx context.Context, account int64, key string) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `UPDATE cloud.keys SET revoked = now()
			WHERE account = $1 AND revoked IS NULL AND (fingerprint = $2 OR name = $2 AND made IS NOT NULL) RETURNING id`, account, key)
		if err != nil {
			return err
		}
		ids, err := pgx.CollectRows(rows, pgx.RowTo[int64])
		if err != nil {
			return err
		}
		if len(ids) == 0 {
			return cloud.ErrNotFound
		}
		_, err = tx.Exec(ctx, "DELETE FROM cloud.credentials WHERE key = ANY($1)", ids)
		return err
	})
}

func (s *Server) Challenge(ctx context.Context) (string, error) {
	if _, err := s.pool.Exec(ctx, "DELETE FROM cloud.challenges WHERE expires < now()"); err != nil {
		return "", err
	}
	value := Secret()
	_, err := s.pool.Exec(ctx, "INSERT INTO cloud.challenges (value, expires) VALUES ($1, now() + $2::interval)", hash(value), ChallengeLife)
	return value, err
}

func (s *Server) SignInWithKey(ctx context.Context, said cloud.Statement, replaces string, signed func(public []byte) bool) (cloud.Credential, error) {
	c := cloud.Credential{Token: Secret()}
	spent, err := s.pool.Exec(ctx, "DELETE FROM cloud.challenges WHERE value = $1 AND expires > now()", hash(said.Value))
	if err != nil {
		return c, err
	}
	if spent.RowsAffected() == 0 {
		return c, ErrSpent
	}
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var key, account int64
		var factory string
		var public []byte
		err := tx.QueryRow(ctx, `SELECT k.id, k.account, k.name, k.factory, k.work, k.public, `+called+` FROM cloud.keys k JOIN cloud.accounts a ON a.id = k.account
			WHERE k.fingerprint = $1 AND k.made IS NOT NULL AND k.revoked IS NULL FOR SHARE OF k`, said.Key).Scan(&key, &account, &c.Key, &factory, &c.Work, &public, &c.Principal)
		found := !errors.Is(err, pgx.ErrNoRows)
		if err != nil && found {
			return err
		}
		if !found {
			public = make([]byte, 32)
		}
		if good := signed(public); !good || !found {
			return ErrKey
		}
		c.Factory = factory
		as := cloud.ByKey
		if c.Work {
			as = cloud.ByDevice
		}
		if err := s.credit(ctx, tx, c.Token, replaces, signing{account: account, machine: said.Host, signed: as, factory: factory, key: &key}); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, "INSERT INTO cloud.key_sign_ins (key, account, machine) VALUES ($1, $2, $3)", key, account, said.Host)
		return err
	})
	return c, err
}
