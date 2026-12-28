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

	alive     = "m.key = $1 AND m.ended IS NULL"
	placedAt  = "coalesce(e.event::json->>'Subject', a.subject)"
	landed    = "LEFT JOIN cloud.events e ON e.factory = a.factory AND e.sequence = a.event"
	isStart   = "a.act->'alert'->>'fresh' = a.subject AND a.act->'alert'->'notice' IS NULL"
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
	name = strings.TrimSpace(name)
	key := Secret()
	return key, s.managing(ctx, account, factory, func(tx pgx.Tx, by Access) error {
		if err := by.serves(role); err != nil {
			return err
		}
		if err := by.names(name); err != nil {
			return err
		}
		var held, service, ended, open bool
		err := tx.QueryRow(ctx, `SELECT m.name IS NOT NULL, coalesce(m.service, false), m.ended IS NOT NULL, EXISTS (SELECT FROM cloud.invitations i WHERE i.factory = $1 AND i.name = $2 AND `+openInvite+`)
			FROM (SELECT) one LEFT JOIN cloud.members m ON m.factory = $1 AND m.name = $2`, by.id, name).Scan(&held, &service, &ended, &open)
		switch {
		case err != nil:
			return err
		case service && !ended:
			return refused("There is a service %s already. Replace its key, or give another name.", name)
		case held && !service || name == by.maker():
			return refused("A person has or had the name %s in this factory, and what they raised goes by it. Give another name.", name)
		case open:
			return refused("An invitation for that name is open. Take it back first.")
		case held:
			_, err = tx.Exec(ctx, "UPDATE cloud.members SET role = $3, key = $4, joined = clock_timestamp(), ended = NULL WHERE factory = $1 AND name = $2", by.id, name, role, hash(key))
		default:
			_, err = tx.Exec(ctx, `WITH a AS (INSERT INTO cloud.accounts (namespace, subject, email, principal) VALUES ('service', gen_random_uuid()::text, gen_random_uuid()::text, gen_random_uuid()::text) RETURNING id)
				INSERT INTO cloud.members (factory, account, name, role, service, key) SELECT $1, id, $2, $3, true, $4 FROM a`, by.id, name, role, hash(key))
		}
		if err != nil {
			return err
		}
		return by.records(ctx, tx, account, by.Name, staff.Joined, staff.Member{Name: name, Role: role, Service: true}, "")
	})
}

func (s *Server) Rekey(ctx context.Context, account int64, factory, name string) (string, error) {
	key := Secret()
	return key, s.managing(ctx, account, factory, func(tx pgx.Tx, by Access) error {
		var role string
		err := tx.QueryRow(ctx, "UPDATE cloud.members SET key = $3 WHERE factory = $1 AND name = $2 AND key IS NOT NULL AND ended IS NULL RETURNING role", by.id, name, hash(key)).Scan(&role)
		if errors.Is(err, pgx.ErrNoRows) {
			return refused("There is no service %s with a key.", name)
		}
		if err != nil {
			return err
		}
		return by.records(ctx, tx, account, by.Name, staff.Rekeyed, staff.Member{Name: name, Role: role, Service: true}, "")
	})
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

func (s *Server) Post(ctx context.Context, by Service, head uint64, place Place) (request string, wait time.Duration, err error) {
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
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
			var left float64
			err := tx.QueryRow(ctx, "SELECT extract(epoch FROM a.made + interval '1 hour' - clock_timestamp()) FROM cloud.acts a WHERE a.factory = $1 AND a.account = $2 AND "+ofTheHour+" AND "+isStart+
				" ORDER BY a.made DESC OFFSET $3 LIMIT 1", factory, by.ID, StartsAnHour-1).Scan(&left)
			switch {
			case err == nil:
				wait = time.Duration(left * float64(time.Second))
				if a, err = place(held, true); err != nil {
					return err
				}
				err = tx.QueryRow(ctx, `UPDATE cloud.acts a SET act = jsonb_set(a.act, '{alert,count}', to_jsonb((a.act->'alert'->>'count')::integer + 1))
					WHERE a.factory = $1 AND a.account = $2 AND a.event IS NULL AND NOT a.handed AND a.act->'alert'->'notice' IS NOT NULL RETURNING a.subject`, factory, by.ID).Scan(&request)
				if err == nil {
					return nil
				}
				if !errors.Is(err, pgx.ErrNoRows) {
					return err
				}
			case !errors.Is(err, pgx.ErrNoRows):
				return err
			}
		}
		request = a.About
		text, err := json.Marshal(a)
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, "INSERT INTO cloud.acts (factory, id, account, principal, subject, act) VALUES ($1, $2, $3, $4, $5, $6)", factory, a.ID, by.ID, by.Principal, a.About, string(text))
		return err
	})
	return request, wait, err
}

func (s *Server) Posts(ctx context.Context, by Service, request string) ([]cloud.Act, error) {
	rows, err := s.pool.Query(ctx, "SELECT "+actColumns+" FROM cloud.acts a JOIN cloud.members m ON m.factory = a.factory AND m.account = a.account WHERE "+alive+" AND a.subject = $2", hash(by.key), request)
	return collectActs(rows, err)
}
