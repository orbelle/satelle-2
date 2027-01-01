package store

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/staff"
)

const (
	ChallengeLife = time.Minute

	KeysAllowed = "allowed"
	KeysEnded   = "ended"
)

var (
	ErrName  = errors.New("there is a key with that name already")
	ErrSpent = errors.New("the value was not given for it, was used before, or is too old")
	ErrKey   = errors.New("no such key is in use, or it did not sign this")
)

var unused = fmt.Sprintf("k.unconfirmed IS NOT NULL AND k.used <= clock_timestamp() - interval '%d seconds'", int(cloud.KeyLife.Seconds()))

type Holder struct {
	Account
	Factory string
	Host    int64
	Works   bool
}

func (h Holder) reaches(factory string) error {
	if h.Factory != "" && h.Factory != factory {
		return cloud.Refuse(http.StatusForbidden, "this machine is signed in with a key for the factory %s only", h.Factory)
	}
	return nil
}

func (s *Server) manages(ctx context.Context, who Holder, factory string, changes bool, of string) (a Access, err error) {
	if err := who.reaches(factory); err != nil {
		return a, err
	}
	if a, err = s.access(ctx, s.pool, who.ID, factory); err != nil {
		return a, err
	}
	if err := joinedStill(ctx, s.pool, a.id, who.Host); err != nil {
		return a, err
	}
	switch {
	case !a.May(staff.Manage) && a.May(staff.See):
		return a, cloud.Refuse(http.StatusForbidden, "%s has not got the right %s in the factory %s, and nothing was changed", a.Name, staff.Manage, factory)
	case !a.May(staff.Manage):
		return a, cloud.ErrNotFound
	case changes && who.Works:
		return a, cloud.Refuse(http.StatusForbidden, "this machine is signed in for work only, and changes nothing of %s", of)
	}
	return a, nil
}

func (s *Server) Holder(ctx context.Context, token string) (h Holder, err error) {
	err = s.pool.QueryRow(ctx, `SELECT a.id, `+called+`, c.factory, c.id, c.signed = '`+cloud.ByDevice+`' FROM cloud.credentials c JOIN cloud.accounts a ON a.id = c.account
		WHERE c.hash = $1 AND `+live, hash(token)).Scan(&h.ID, &h.Principal, &h.Factory, &h.Host, &h.Works)
	return h, missing(err)
}

func (s *Server) Reads(ctx context.Context, who Holder) (Account, error) {
	return reads(ctx, s.pool, who)
}

func reads(ctx context.Context, q querier, who Holder) (Account, error) {
	a := who.Account
	var all []reach
	if err := q.QueryRow(ctx, "SELECT "+reaching("$1", calledMaker), a.ID).Scan(&all); err != nil {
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

func (s *Server) endUnused(ctx context.Context) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `WITH over AS (SELECT id FROM cloud.keys k WHERE revoked IS NULL AND `+unused+` ORDER BY id FOR NO KEY UPDATE)
			UPDATE cloud.keys SET revoked = now() WHERE id IN (SELECT id FROM over) RETURNING id`)
		if err != nil {
			return err
		}
		ids, err := pgx.CollectRows(rows, pgx.RowTo[int64])
		if err != nil || len(ids) == 0 {
			return err
		}
		return endSignIns(ctx, tx, "c.key = ANY($1)", ids)
	})
}

func (s *Server) AllowKeys(ctx context.Context, account int64, factory string, on bool) error {
	return s.managing(ctx, account, factory, func(tx pgx.Tx, by Access) error {
		changed, err := tx.Exec(ctx, "UPDATE cloud.factories SET keys = $2 WHERE id = $1 AND keys <> $2", by.id, on)
		if err != nil || changed.RowsAffected() == 0 {
			return err
		}
		did := KeysEnded
		if on {
			did = KeysAllowed
		}
		return by.notes(ctx, tx, account, cloud.ActKey, did, "keys for work without a confirmation")
	})
}

func (s *Server) allowed(ctx context.Context, tx pgx.Tx, account int64, factory string) (by Access, yes bool, err error) {
	by, err = s.access(ctx, tx, account, factory)
	if err == nil && by.May(staff.Change) {
		if err = lock(ctx, tx, by.id); err == nil {
			by, err = s.access(ctx, tx, account, factory)
		}
	}
	if errors.Is(err, cloud.ErrNotFound) {
		return by, false, nil
	}
	if err != nil || !by.May(staff.Change) {
		return by, false, err
	}
	err = tx.QueryRow(ctx, "SELECT keys FROM cloud.factories WHERE id = $1", by.id).Scan(&yes)
	return by, yes, err
}

func (a Access) room(ctx context.Context, tx pgx.Tx) error {
	rows, err := tx.Query(ctx, `SELECT k.name || ' of ' || coalesce((SELECT m.name FROM cloud.members m WHERE m.factory = $1 AND m.account = k.account), (SELECT principal FROM cloud.accounts WHERE id = k.account))
		FROM cloud.keys k WHERE unconfirmed = $1 AND revoked IS NULL ORDER BY made, id`, a.id)
	if err != nil {
		return err
	}
	held, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil || len(held) < cloud.KeysUnconfirmed {
		return err
	}
	return refused("The factory %s has %d keys that nobody confirmed, and may have no more: %s. One of them has to be revoked first, by whoever made it, with satelle key revoke NAME.", a.Factory, len(held), strings.Join(held, " and "))
}

func (s *Server) AskKey(ctx context.Context, account int64, k cloud.NewKey, word string) (made bool, err error) {
	if err := s.endUnused(ctx); err != nil {
		return false, err
	}
	if _, err := s.pool.Exec(ctx, "DELETE FROM cloud.keys WHERE made IS NULL AND expires < now()"); err != nil {
		return false, err
	}
	if k.Work {
		if in, err := s.access(ctx, s.pool, account, k.Factory); err == nil && in.May(staff.Change) {
			at, err := s.turns.take(ctx, in.id)
			if err != nil {
				return false, err
			}
			defer at.leave()
		}
	}
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var by Access
		var err error
		if k.Work {
			if by, made, err = s.allowed(ctx, tx, account, k.Factory); err != nil {
				return err
			}
		}
		if err := freeName(ctx, tx, account, k.Name); err != nil {
			return err
		}
		if made {
			return by.makesKey(ctx, tx, account, k)
		}
		_, err = tx.Exec(ctx, `INSERT INTO cloud.keys (account, name, fingerprint, public, factory, machine, word, expires, work)
			VALUES ($1, $2, $3, $4, $5, $6, $7, now() + $8::interval, $9)`,
			account, k.Name, cloud.Fingerprint(k.Public), k.Public, k.Factory, k.Machine, hash(word), DeviceLife, k.Work)
		return err
	})
	return made && err == nil, err
}

func (a Access) makesKey(ctx context.Context, tx pgx.Tx, account int64, k cloud.NewKey) error {
	if err := a.room(ctx, tx); err != nil {
		return err
	}
	key := cloud.Key{Name: k.Name, Fingerprint: cloud.Fingerprint(k.Public), Factory: k.Factory, Work: true, Machine: k.Machine, Unconfirmed: true}
	err := tx.QueryRow(ctx, `INSERT INTO cloud.keys (account, name, fingerprint, public, factory, machine, expires, work, made, used, unconfirmed)
		VALUES ($1, $2, $3, $4, $5, $6, now(), true, now(), now(), $7) RETURNING made`,
		account, key.Name, key.Fingerprint, k.Public, key.Factory, key.Machine, a.id).Scan(&key.Made)
	if err != nil {
		return named(err)
	}
	return a.sends(ctx, tx, account, cloud.Act{What: cloud.ActKey, Key: &key})
}

func freeName(ctx context.Context, tx pgx.Tx, account int64, name string) error {
	var held bool
	if err := tx.QueryRow(ctx, "SELECT EXISTS (SELECT FROM cloud.keys WHERE account = $1 AND name = $2 AND made IS NOT NULL AND revoked IS NULL)", account, name).Scan(&held); err != nil {
		return err
	}
	if held {
		return ErrName
	}
	return nil
}

const undecidedKey = "word = $1 AND account = $2 AND made IS NULL AND NOT refused AND revoked IS NULL AND expires > now()"

func (s *Server) AskingKey(ctx context.Context, word string, account int64) (*cloud.Key, string, error) {
	return askedKey(s.pool.QueryRow(ctx, "SELECT name, fingerprint, factory, work, machine FROM cloud.keys WHERE "+undecidedKey, hash(word), account))
}

func (s *Server) DecideKey(ctx context.Context, word string, account int64, yes bool) (*cloud.Key, string, error) {
	if err := s.endUnused(ctx); err != nil {
		return nil, "", err
	}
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
	if err := s.endUnused(ctx); err != nil {
		return nil, err
	}
	rows, err := s.pool.Query(ctx, `SELECT name, fingerprint, factory, work, machine, unconfirmed IS NOT NULL, made, (SELECT max(at) FROM cloud.key_sign_ins WHERE key = k.id)
		FROM cloud.keys k WHERE account = $1 AND made IS NOT NULL AND revoked IS NULL ORDER BY name`, account)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (k cloud.Key, err error) {
		var used *time.Time
		if err = row.Scan(&k.Name, &k.Fingerprint, &k.Factory, &k.Work, &k.Machine, &k.Unconfirmed, &k.Made, &used); err == nil && used != nil {
			k.Used = *used
		}
		return k, err
	})
}

func (s *Server) RevokeKey(ctx context.Context, account int64, key string) error {
	if err := s.endUnused(ctx); err != nil {
		return err
	}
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
		return endSignIns(ctx, tx, "c.key = ANY($1)", ids)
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

func (s *Server) spend(ctx context.Context, value string) error {
	spent, err := s.pool.Exec(ctx, "DELETE FROM cloud.challenges WHERE value = $1 AND expires > now()", hash(value))
	if err == nil && spent.RowsAffected() == 0 {
		return ErrSpent
	}
	return err
}

func (s *Server) SignInWithKey(ctx context.Context, said cloud.Statement, replaces string, signed func(public []byte) bool) (cloud.Credential, error) {
	c := cloud.Credential{Token: Secret()}
	if err := s.spend(ctx, said.Value); err != nil {
		return c, err
	}
	if err := s.endUnused(ctx); err != nil {
		return c, err
	}
	joined, err := s.hasJoined(ctx, replaces)
	if err != nil {
		return c, err
	}
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var key, account int64
		var factory string
		var public []byte
		err := tx.QueryRow(ctx, `SELECT k.id, k.account, k.name, k.factory, k.work, k.public, `+called+` FROM cloud.keys k JOIN cloud.accounts a ON a.id = k.account
			WHERE k.fingerprint = $1 AND k.made IS NOT NULL AND k.revoked IS NULL FOR NO KEY UPDATE OF k`, said.Key).Scan(&key, &account, &c.Key, &factory, &c.Work, &public, &c.Principal)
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
		if err := s.credit(ctx, tx, c.Token, replaces, signing{account: account, machine: said.Host, signed: as, factory: factory, key: &key, joined: joined}); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "UPDATE cloud.keys SET used = clock_timestamp() WHERE id = $1 AND unconfirmed IS NOT NULL", key); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, "INSERT INTO cloud.key_sign_ins (key, account, machine) VALUES ($1, $2, $3)", key, account, said.Host)
		return err
	})
	return c, err
}
