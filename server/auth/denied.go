package auth

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/hub/hubtoken"
)

// DeniedChannel is the Postgres notification channel on which a revoked
// grant's id is announced to every app (sto_3491dfaf AC7).
const DeniedChannel = "satelle_auth_denied"

// deniedKeep is how long a revocation stays in the store: well past the
// life of any signed token, for a reconcile that runs late.
const deniedKeep = 24 * time.Hour

func (p *pg) denyGrant(id string, at time.Time) error {
	ctx, cancel := p.ctx()
	defer cancel()
	tx, err := p.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `INSERT INTO auth_denied_grants (grant_id, revoked) VALUES ($1, $2)
		ON CONFLICT (grant_id) DO UPDATE SET revoked = excluded.revoked`, id, ts(at)); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `DELETE FROM auth_denied_grants WHERE revoked < $1`, ts(at.Add(-deniedKeep))); err != nil {
		return err
	}
	// Delivered to every listener when the transaction commits.
	if _, err := tx.Exec(ctx, `SELECT pg_notify($1, $2)`, DeniedChannel, id+" "+at.UTC().Format(time.RFC3339Nano)); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (p *pg) deniedSince(t time.Time) ([]Denied, error) {
	ctx, cancel := p.ctx()
	defer cancel()
	rows, err := p.pool.Query(ctx, `SELECT grant_id, revoked FROM auth_denied_grants WHERE revoked >= $1 ORDER BY revoked`, ts(t))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Denied
	for rows.Next() {
		var d Denied
		if err := rows.Scan(&d.Grant, &d.Revoked); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// listenDenied holds one connection listening on DeniedChannel until ctx
// ends, adding each announced revocation; it listens anew after a dropped
// connection (the minute's reconcile covers the gap).
func (p *pg) listenDenied(ctx context.Context, add func(id string, at time.Time), logf func(string, ...any)) {
	for ctx.Err() == nil {
		err := p.listenOnce(ctx, add)
		if ctx.Err() != nil {
			return
		}
		logf("deny list: listening for revocations: %v", err)
		select {
		case <-ctx.Done():
			return
		case <-time.After(5 * time.Second):
		}
	}
}

func (p *pg) listenOnce(ctx context.Context, add func(id string, at time.Time)) error {
	pooled, err := p.pool.Acquire(ctx)
	if err != nil {
		return err
	}
	// The connection is LISTENing: it never goes back to the pool.
	conn := pooled.Hijack()
	defer conn.Close(context.Background())
	if _, err := conn.Exec(ctx, "LISTEN "+DeniedChannel); err != nil {
		return err
	}
	for {
		n, err := conn.WaitForNotification(ctx)
		if err != nil {
			return err
		}
		id, when, _ := strings.Cut(n.Payload, " ")
		at, err := time.Parse(time.RFC3339Nano, when)
		if err != nil {
			at = time.Now()
		}
		add(id, at)
	}
}

func (f *files) denyGrant(id string, at time.Time) error {
	if err := os.MkdirAll(filepath.Join(f.dir, "denied"), 0o700); err != nil {
		return err
	}
	return f.write(filepath.Join(f.dir, "denied", id+".json"), Denied{Grant: id, Revoked: at.UTC()})
}

func (f *files) deniedSince(t time.Time) ([]Denied, error) {
	names, all, err := readAll[Denied](f.dir, "denied")
	if err != nil {
		return nil, err
	}
	var out []Denied
	for i, d := range all {
		switch {
		case !d.Revoked.Before(t):
			out = append(out, d)
		case d.Revoked.Before(t.Add(hubtoken.TTL - deniedKeep)):
			_ = os.Remove(filepath.Join(f.dir, "denied", names[i]))
		}
	}
	return out, nil
}
