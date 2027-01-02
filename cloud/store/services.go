package store

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/staff"
)

const (
	StartsAnHour = 20
	ReadingLife  = time.Hour

	alive     = "m.key = $1 AND NOT m.reader AND m.ended IS NULL"
	placedAt  = "coalesce(e.event::json->>'Subject', a.subject)"
	landed    = "LEFT JOIN cloud.events e ON e.factory = a.factory AND e.sequence = a.event"
	isStart   = "a.act->'alert'->>'fresh' = a.subject AND a.act->'alert'->'notice' IS NULL"
	isWord    = "a.act->>'what' = '" + cloud.ActWord + "'"
	ofTheHour = "a.made > clock_timestamp() - interval '1 hour'"
)

type Service struct {
	Account
	Factory string
	key     string
}

func (a Access) posts(role string) error {
	if !staff.Gives(a.crew.Roles[role], staff.Ask) {
		return refused("The role %s does not give the right ask, and a service needs it to post.", role)
	}
	return nil
}

func (a Access) serves(role string) error {
	if len(a.crew.Described()) == 0 {
		if role != "" {
			return refused("The settings of this factory describe no role, so a service is added without one.")
		}
		return nil
	}
	if err := a.takes(role); err != nil {
		return err
	}
	return a.posts(role)
}

func (s *Server) AddService(ctx context.Context, account int64, factory, name, role string) (string, error) {
	return s.addKeyed(ctx, account, factory, staff.Member{Name: name, Role: role, Service: true})
}

func (s *Server) AddReader(ctx context.Context, account int64, factory, name string) (string, error) {
	return s.addKeyed(ctx, account, factory, staff.Member{Name: name, Service: true, Reader: true})
}

func (s *Server) addKeyed(ctx context.Context, account int64, factory string, m staff.Member) (string, error) {
	m.Name = strings.TrimSpace(m.Name)
	key := Secret()
	return key, s.managing(ctx, account, factory, func(tx pgx.Tx, by Access) error {
		if !m.Reader {
			if err := by.serves(m.Role); err != nil {
				return err
			}
		}
		if err := by.names(m.Name); err != nil {
			return err
		}
		var held, service, reader, ended, open bool
		err := tx.QueryRow(ctx, `SELECT m.name IS NOT NULL, coalesce(m.service, false), coalesce(m.reader, false), m.ended IS NOT NULL, EXISTS (SELECT FROM cloud.invitations i WHERE i.factory = $1 AND i.name = $2 AND `+openInvite+`)
			FROM (SELECT) one LEFT JOIN cloud.members m ON m.factory = $1 AND m.name = $2`, by.id, m.Name).Scan(&held, &service, &reader, &ended, &open)
		switch {
		case err != nil:
			return err
		case service && reader == m.Reader && !ended:
			return refused("There is a member %s already. Replace its key, or give another name.", m.Name)
		case held && (!service || reader != m.Reader) || m.Name == by.maker():
			return refused("Another member has or had the name %s in this factory, and what they did goes by it. Give another name.", m.Name)
		case open:
			return refused("An invitation for that name is open. Take it back first.")
		case held:
			_, err = tx.Exec(ctx, "UPDATE cloud.members SET role = $3, key = $4, joined = clock_timestamp(), ended = NULL WHERE factory = $1 AND name = $2", by.id, m.Name, m.Role, hash(key))
		default:
			_, err = tx.Exec(ctx, `WITH a AS (INSERT INTO cloud.accounts (namespace, subject, email, principal) VALUES ('service', gen_random_uuid()::text, gen_random_uuid()::text, gen_random_uuid()::text) RETURNING id)
				INSERT INTO cloud.members (factory, account, name, role, service, key, reader) SELECT $1, id, $2, $3, true, $4, $5 FROM a`, by.id, m.Name, m.Role, hash(key), m.Reader)
		}
		if err != nil {
			return err
		}
		return by.records(ctx, tx, account, by.Name, staff.Joined, m, "")
	})
}

func (s *Server) Rekey(ctx context.Context, account int64, factory, name string) (string, error) {
	key := Secret()
	return key, s.managing(ctx, account, factory, func(tx pgx.Tx, by Access) error {
		m := staff.Member{Name: name, Service: true}
		err := tx.QueryRow(ctx, "UPDATE cloud.members SET key = $3 WHERE factory = $1 AND name = $2 AND key IS NOT NULL AND ended IS NULL RETURNING role, reader", by.id, name, hash(key)).Scan(&m.Role, &m.Reader)
		if errors.Is(err, pgx.ErrNoRows) {
			return refused("There is no service or reader %s with a key.", name)
		}
		if err != nil {
			return err
		}
		return by.records(ctx, tx, account, by.Name, staff.Rekeyed, m, "")
	})
}

func (s *Server) Read(ctx context.Context, key string) (secret, factory string, err error) {
	secret = Secret()
	if _, err := s.pool.Exec(ctx, "DELETE FROM cloud.readings WHERE expires < now()"); err != nil {
		return "", "", err
	}
	err = s.pool.QueryRow(ctx, `WITH m AS (SELECT m.key, f.name FROM cloud.members m JOIN cloud.factories f ON f.id = m.factory WHERE m.key = $1 AND m.reader AND m.ended IS NULL),
		r AS (INSERT INTO cloud.readings (hash, key, expires) SELECT $2, m.key, now() + $3::interval FROM m) SELECT m.name FROM m`, hash(key), hash(secret), ReadingLife).Scan(&factory)
	return secret, factory, missing(err)
}

func (s *Server) Reading(ctx context.Context, secret string) (a Account, err error) {
	var all []reach
	err = s.pool.QueryRow(ctx, "SELECT m.account, m.name, "+reaching("m.account", calledMaker)+` FROM cloud.readings r JOIN cloud.members m ON m.key = r.key AND m.reader AND m.ended IS NULL
		WHERE r.hash = $1 AND r.expires > now()`, hash(secret)).Scan(&a.ID, &a.Principal, &all)
	a.Access = accesses(all, a.ID)
	return a, missing(err)
}

func (s *Server) Service(ctx context.Context, key string) (of Service, err error) {
	var all []reach
	of.key = key
	err = s.pool.QueryRow(ctx, "SELECT m.account, m.name, f.name, "+reaching("m.account", untoldMaker)+" FROM cloud.members m JOIN cloud.factories f ON f.id = m.factory WHERE "+alive,
		hash(key)).Scan(&of.ID, &of.Principal, &of.Factory, &all)
	of.Access = accesses(all, of.ID)
	return of, missing(err)
}

type Place func(held []cloud.Act, notice bool) (cloud.Act, error)

func (s *Server) posting(ctx context.Context, by Service, do func(tx pgx.Tx, factory int64) error) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended('service', $1))", by.ID); err != nil {
			return err
		}
		var factory int64
		if err := tx.QueryRow(ctx, "SELECT m.factory FROM cloud.members m WHERE "+alive+" FOR SHARE", hash(by.key)).Scan(&factory); err != nil {
			return missing(err)
		}
		if _, err := tx.Exec(ctx, visited, factory, by.ID); err != nil {
			return err
		}
		return do(tx, factory)
	})
}

func full(ctx context.Context, tx pgx.Tx, factory int64, by Service) (wait time.Duration, err error) {
	var left float64
	err = tx.QueryRow(ctx, "SELECT extract(epoch FROM a.made + interval '1 hour' - clock_timestamp()) FROM cloud.acts a WHERE a.factory = $1 AND a.account = $2 AND "+ofTheHour+" AND ("+isStart+" OR "+isWord+
		") ORDER BY a.made DESC OFFSET $3 LIMIT 1", factory, by.ID, StartsAnHour-1).Scan(&left)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, nil
	}
	return max(time.Duration(left*float64(time.Second)), 1), err
}

func (s *Server) Post(ctx context.Context, by Service, head uint64, place Place) (request string, wait time.Duration, err error) {
	err = s.posting(ctx, by, func(tx pgx.Tx, factory int64) error {
		rows, err := tx.Query(ctx, "SELECT "+actColumns+", "+placedAt+" FROM cloud.acts a "+landed+`
			WHERE a.factory = $1 AND a.account = $2 AND (a.event IS NULL OR a.event > $3 AND e.event::json->>'Operation' <> $4)`, factory, by.ID, int64(head), cloud.OpRefused)
		held, err := collectActs(rows, err, func(a *cloud.Act) any { return &a.About })
		if err != nil {
			return err
		}
		a, err := place(held, false)
		if err != nil {
			return err
		}
		if a.ID == "" {
			request = a.About
			return nil
		}
		if a.About == a.Alert.Fresh {
			if wait, err = full(ctx, tx, factory, by); err != nil {
				return err
			}
			if wait != 0 {
				if a, err = place(held, true); err != nil {
					return err
				}
				err = tx.QueryRow(ctx, `UPDATE cloud.acts a SET act = jsonb_set(a.act, '{alert,count}', to_jsonb((a.act->'alert'->>'count')::integer + 1))
					WHERE a.factory = $1 AND a.account = $2 AND a.event IS NULL AND NOT a.handed AND a.act->'alert'->'notice' IS NOT NULL RETURNING a.subject`, factory, by.ID).Scan(&request)
				if err == nil {
					return raisesAll(ctx, tx, factory)
				}
				if !errors.Is(err, pgx.ErrNoRows) {
					return err
				}
			}
		}
		request = a.About
		text, err := json.Marshal(a)
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, "INSERT INTO cloud.acts (factory, id, account, principal, subject, act) VALUES ($1, $2, $3, $4, $5, $6)", factory, a.ID, by.ID, by.Principal, a.About, string(text))
		if err != nil {
			return err
		}
		return raisesAll(ctx, tx, factory)
	})
	return request, wait, err
}

func (s *Server) Word(ctx context.Context, by Service, a cloud.Act) (wait time.Duration, err error) {
	text, err := json.Marshal(a)
	if err != nil {
		return 0, err
	}
	err = s.posting(ctx, by, func(tx pgx.Tx, factory int64) error {
		var taken bool
		if err := tx.QueryRow(ctx, "SELECT EXISTS (SELECT FROM cloud.acts WHERE factory = $1 AND id = $2)", factory, a.ID).Scan(&taken); err != nil || taken {
			return err
		}
		if wait, err = full(ctx, tx, factory, by); err != nil || wait != 0 {
			return err
		}
		if _, err := tx.Exec(ctx, "INSERT INTO cloud.acts (factory, id, account, principal, subject, act) VALUES ($1, $2, $3, $4, '', $5)", factory, a.ID, by.ID, by.Principal, string(text)); err != nil {
			return err
		}
		return raisesAll(ctx, tx, factory)
	})
	return wait, err
}

func (s *Server) Posts(ctx context.Context, by Service, request string) ([]cloud.Act, error) {
	rows, err := s.pool.Query(ctx, "SELECT "+actColumns+" FROM cloud.acts a JOIN cloud.members m ON m.factory = a.factory AND m.account = a.account WHERE "+alive+" AND a.subject = $2", hash(by.key), request)
	return collectActs(rows, err)
}
