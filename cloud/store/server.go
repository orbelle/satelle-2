package store

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"log"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/ledger"
)

const (
	SessionLife = 7 * 24 * time.Hour
	DeviceLife  = 10 * time.Minute
	page        = 500
)

var (
	ErrWaiting = errors.New("nobody has confirmed the code yet")
	ErrRefused = errors.New("the sign-in was refused")
	ErrGone    = errors.New("the code is no longer good")
)

func Secret() string {
	var b [32]byte
	rand.Read(b[:])
	return base64.RawURLEncoding.EncodeToString(b[:])
}

func hash(secret string) []byte {
	sum := sha256.Sum256([]byte(secret))
	return sum[:]
}

type Server struct {
	pool  *pgxpool.Pool
	owner Owner
}

var _ cloud.Reader = (*Server)(nil)

func OpenServer(ctx context.Context, s Setup, tracer pgx.QueryTracer, log *log.Logger) (*Server, error) {
	pool, err := Schema.SetUp(ctx, s, tracer, log)
	if err != nil {
		return nil, err
	}
	return &Server{pool, s.Owner}, nil
}

func (s *Server) Close() { s.pool.Close() }

func (s *Server) Known(ctx context.Context) (int, error) { return known(ctx, s.pool) }

func (s *Server) SignIn(ctx context.Context, subject string) (string, error) {
	session := Secret()
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if err := lock(ctx, tx, claiming); err != nil {
			return err
		}
		account, err := s.owner.account(ctx, tx, subject)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "DELETE FROM cloud.sessions WHERE expires < now()"); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, "INSERT INTO cloud.sessions (hash, account, expires) VALUES ($1, $2, now() + $3::interval)", hash(session), account, SessionLife)
		return err
	})
	return session, err
}

type Account struct {
	ID        int64
	Principal string
	Email     string
}

func (s *Server) Session(ctx context.Context, session string) (Account, error) {
	var a Account
	err := s.pool.QueryRow(ctx, `SELECT a.id, a.principal, a.email FROM cloud.sessions s JOIN cloud.accounts a ON a.id = s.account
		WHERE s.hash = $1 AND s.expires > now() AND lower(btrim(a.email)) = lower(btrim($2))`, hash(session), s.owner.Email).Scan(&a.ID, &a.Principal, &a.Email)
	return a, missing(err)
}

func missing(err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return cloud.ErrNotFound
	}
	return err
}

func (s *Server) SignOut(ctx context.Context, session string) error {
	_, err := s.pool.Exec(ctx, "DELETE FROM cloud.sessions WHERE hash = $1", hash(session))
	return err
}

func (s *Server) Ask(ctx context.Context, code, word, machine, signed string) error {
	if _, err := s.pool.Exec(ctx, "DELETE FROM cloud.devices WHERE expires < now()"); err != nil {
		return err
	}
	_, err := s.pool.Exec(ctx, "INSERT INTO cloud.devices (code, word, machine, signed, expires) VALUES ($1, $2, $3, $4, now() + $5::interval)",
		hash(code), hash(word), machine, signed, DeviceLife)
	return err
}

const undecided = "word = $1 AND account IS NULL AND NOT refused AND expires > now()"

func (s *Server) Asking(ctx context.Context, word string) (machine, signed string, err error) {
	err = s.pool.QueryRow(ctx, "SELECT machine, signed FROM cloud.devices WHERE "+undecided, hash(word)).Scan(&machine, &signed)
	return machine, signed, missing(err)
}

func (s *Server) Decide(ctx context.Context, word string, account int64, yes bool) (string, error) {
	var machine string
	err := s.pool.QueryRow(ctx, "UPDATE cloud.devices SET refused = NOT $3, account = CASE WHEN $3 THEN $2::bigint END WHERE "+undecided+" RETURNING machine",
		hash(word), account, yes).Scan(&machine)
	return machine, missing(err)
}

func (s *Server) Redeem(ctx context.Context, code, replaces string) (token, principal string, err error) {
	token = Secret()
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var account *int64
		var refused bool
		var machine, signed string
		err := tx.QueryRow(ctx, "SELECT account, refused, machine, signed FROM cloud.devices WHERE code = $1 AND expires > now() FOR UPDATE", hash(code)).Scan(&account, &refused, &machine, &signed)
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			return ErrGone
		case err != nil:
			return err
		case refused:
			return ErrRefused
		case account == nil:
			return ErrWaiting
		}
		if _, err := tx.Exec(ctx, "DELETE FROM cloud.devices WHERE code = $1", hash(code)); err != nil {
			return err
		}
		if err := credit(ctx, tx, token, replaces, signing{account: *account, machine: machine, signed: signed}); err != nil {
			return err
		}
		return tx.QueryRow(ctx, "SELECT principal FROM cloud.accounts WHERE id = $1", *account).Scan(&principal)
	})
	return token, principal, err
}

type signing struct {
	account int64
	machine string
	signed  string
	factory string
	key     *int64
	pass    *int64
	expires *time.Time
}

const live = "(c.expires IS NULL OR c.expires > clock_timestamp())"

func credit(ctx context.Context, tx pgx.Tx, token, replaces string, g signing) error {
	same, err := tx.Exec(ctx, `UPDATE cloud.credentials SET hash = $1, machine = $3, signed = $4, key = $5, factory = $6, pass = $7, expires = $8, made = now()
		WHERE hash = $9 AND account = $2`, hash(token), g.account, g.machine, g.signed, g.key, g.factory, g.pass, g.expires, hash(replaces))
	if err != nil || same.RowsAffected() != 0 {
		return err
	}
	if _, err := tx.Exec(ctx, "DELETE FROM cloud.credentials WHERE hash = $1", hash(replaces)); err != nil {
		return err
	}
	_, err = tx.Exec(ctx, "INSERT INTO cloud.credentials (hash, account, machine, signed, key, factory, pass, expires) VALUES ($1, $2, $3, $4, $5, $6, $7, $8)",
		hash(token), g.account, g.machine, g.signed, g.key, g.factory, g.pass, g.expires)
	return err
}

func (s *Server) Revoke(ctx context.Context, token string) error {
	_, err := s.pool.Exec(ctx, "DELETE FROM cloud.credentials WHERE hash = $1", hash(token))
	return err
}

func (s *Server) Factories(ctx context.Context, account int64) ([]cloud.Factory, error) {
	rows, err := s.pool.Query(ctx, `SELECT f.name, e.sequence, e.at FROM cloud.factories f CROSS JOIN LATERAL
		(SELECT sequence, event::json->>'At' AS at FROM cloud.events WHERE factory = f.id ORDER BY sequence DESC LIMIT 1) e
		WHERE f.account = $1 ORDER BY f.name`, account)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (cloud.Factory, error) {
		var f cloud.Factory
		var at *string
		if err := row.Scan(&f.Name, &f.Events, &at); err != nil {
			return f, err
		}
		if at != nil {
			f.Last, _ = time.Parse(time.RFC3339Nano, *at)
		}
		return f, nil
	})
}

func (s *Server) Events(ctx context.Context, account int64, factory string, after uint64) ([]ledger.Event, error) {
	return events(ctx, s.pool, account, factory, after)
}

func (s *Server) Follow(ctx context.Context, account int64, factory string, after uint64, each func(ledger.Event) error) error {
	id, err := factoryID(ctx, s.pool, account, factory)
	if err != nil {
		return err
	}
	rows, err := s.pool.Query(ctx, "SELECT event FROM cloud.events WHERE factory = $1 AND sequence > $2 ORDER BY sequence", id, int64(min(after, 1<<62)))
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		e, err := event(rows)
		if err != nil {
			return err
		}
		if err := each(e); err != nil {
			return err
		}
	}
	return rows.Err()
}

func (s *Server) Head(ctx context.Context, account int64, factory string) (cloud.Head, error) {
	id, err := factoryID(ctx, s.pool, account, factory)
	if err != nil {
		return cloud.Head{}, err
	}
	return headOf(ctx, s.pool, id)
}

func (s *Server) Hosts(ctx context.Context, account int64, factory string) ([]cloud.Host, error) {
	return hosts(ctx, s.pool, account, factory, 0, signedInBy)
}

func events(ctx context.Context, q querier, account int64, factory string, after uint64) ([]ledger.Event, error) {
	id, err := factoryID(ctx, q, account, factory)
	if err != nil {
		return nil, err
	}
	rows, err := q.Query(ctx, "SELECT event FROM cloud.events WHERE factory = $1 AND sequence > $2 ORDER BY sequence LIMIT $3", id, int64(min(after, 1<<62)), page)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, event)
}

func event(row pgx.CollectableRow) (e ledger.Event, err error) {
	var text string
	if err = row.Scan(&text); err == nil {
		err = json.Unmarshal([]byte(text), &e)
	}
	return e, err
}

func factoryID(ctx context.Context, q querier, account int64, name string) (id int64, err error) {
	err = q.QueryRow(ctx, "SELECT id FROM cloud.factories WHERE account = $1 AND name = $2", account, name).Scan(&id)
	return id, missing(err)
}
