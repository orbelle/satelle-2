package store

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/orbelle/satelle/v2/cloud"
)

const (
	CodeLife   = time.Minute
	AccessLife = time.Hour
	ClientLife = 30 * 24 * time.Hour
	raceLife   = time.Minute
)

type Client struct {
	ID       int64
	Name     string
	Redirect string
	Made     time.Time
	Renewed  time.Time
	Changes  []string
}

type Tokens struct{ Access, Refresh string }

func (s *Server) Allow(ctx context.Context, account int64, name, client, redirect, challenge string) (string, error) {
	if _, err := s.pool.Exec(ctx, "DELETE FROM cloud.clients WHERE until < now()"); err != nil {
		return "", err
	}
	code := Secret()
	_, err := s.pool.Exec(ctx, `INSERT INTO cloud.clients (account, name, client, redirect, challenge, code, expires, until)
		VALUES ($1, $2, $3, $4, $5, $6, now() + $7::interval, now() + $7::interval)`, account, name, client, redirect, challenge, hash(code), CodeLife)
	return code, err
}

func (s *Server) RedeemCode(ctx context.Context, code, client, redirect, challenge string) (Tokens, error) {
	return s.issue(ctx, "code = NULL", "code = $5 AND expires > now() AND redirect = $7 AND challenge = $8", code, client, redirect, challenge)
}

func (s *Server) Renew(ctx context.Context, refresh, client string) (Tokens, error) {
	t, err := s.issue(ctx, "spent = refresh", "refresh = $5 AND until > now()", refresh, client)
	if err != cloud.ErrNotFound {
		return t, err
	}
	if _, err := s.pool.Exec(ctx, "DELETE FROM cloud.clients WHERE spent = $1 AND client = $2 AND renewed < now() - $3::interval", hash(refresh), client, raceLife); err != nil {
		return t, err
	}
	return t, cloud.ErrNotFound
}

func (s *Server) issue(ctx context.Context, spend, held, secret, client string, more ...any) (Tokens, error) {
	t := Tokens{Secret(), Secret()}
	done, err := s.pool.Exec(ctx, "UPDATE cloud.clients SET "+spend+", token = $1, refresh = $2, expires = now() + $3::interval, until = now() + $4::interval, renewed = now() WHERE "+held+" AND client = $6",
		append([]any{hash(t.Access), hash(t.Refresh), AccessLife, ClientLife, hash(secret), client}, more...)...)
	if err == nil && done.RowsAffected() == 0 {
		err = cloud.ErrNotFound
	}
	if err != nil {
		return Tokens{}, err
	}
	return t, nil
}

func (s *Server) Client(ctx context.Context, token string) (c Client, a Account, err error) {
	var all []reach
	err = s.pool.QueryRow(ctx, `SELECT c.id, c.name, a.id, `+called+`, a.email, `+isOwner+`, `+reaching("a.id", calledMaker)+` FROM cloud.clients c JOIN cloud.accounts a ON a.id = c.account
		WHERE c.token = $1 AND c.expires > now() AND (`+isOwner+` OR `+isMember+`)`, hash(token), s.owner.Email).Scan(&c.ID, &c.Name, &a.ID, &a.Principal, &a.Email, &a.Owner, &all)
	a.reach(all)
	return c, a, missing(err)
}

func (s *Server) Clients(ctx context.Context, account int64) ([]Client, error) {
	rows, err := s.pool.Query(ctx, `SELECT id, name, redirect, made, renewed,
		ARRAY(SELECT f.name FROM cloud.client_factories l JOIN cloud.factories f ON f.id = l.factory WHERE l.client = c.id ORDER BY f.name)
		FROM cloud.clients c WHERE account = $1 AND token IS NOT NULL AND until > now() ORDER BY made DESC, id DESC`, account)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Client])
}

func (s *Server) EndClient(ctx context.Context, account, id int64) error {
	_, err := s.pool.Exec(ctx, "DELETE FROM cloud.clients WHERE account = $1 AND id = $2", account, id)
	return err
}

func (s *Server) LetChange(ctx context.Context, account, client int64, factory string, yes bool) error {
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		a, err := s.access(ctx, tx, account, factory)
		if err != nil {
			return err
		}
		if err := lock(ctx, tx, a.id); err != nil {
			return err
		}
		if _, err := s.access(ctx, tx, account, factory); err != nil {
			return err
		}
		statement := "INSERT INTO cloud.client_factories (client, factory) SELECT id, $3::bigint FROM cloud.clients WHERE account = $1 AND id = $2 ON CONFLICT DO NOTHING"
		if !yes {
			statement = "DELETE FROM cloud.client_factories l USING cloud.clients c WHERE l.client = c.id AND c.account = $1 AND c.id = $2 AND l.factory = $3"
		}
		_, err = tx.Exec(ctx, statement, account, client, a.id)
		return err
	})
	if errors.Is(err, cloud.ErrNotFound) {
		return nil
	}
	return err
}
