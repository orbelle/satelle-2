package store

import (
	"context"

	"github.com/jackc/pgx/v5"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/staff"
)

const (
	issueOf = `json_build_object('Factory', i.factory, 'ID', i.id, 'Key', i.key, 'Kind', i.kind, 'Place', i.place, 'Words', i.words, 'Level', i.level, 'Began', i.began, 'Ended', i.ended`

	entriesOf = `, 'Entries', (SELECT json_agg(json_build_object('At', e.at, 'What', e.what, 'Level', e.level, 'Who', e.who) ORDER BY e.n) FROM `

	clears = `(SELECT coalesce(json_agg(json_build_object('Factory', c.factory, 'Event', c.key::bigint) ORDER BY c.key), '[]') FROM cloud.cleared c WHERE c.account = a.id AND c.key ~ '^[0-9]+$')`

	dropIssues = "DELETE FROM cloud.issues WHERE ended <= clock_timestamp() - $1::interval"
)

type clearedIn struct {
	Factory int64
	Event   uint64
}

func (a *Account) clears(all []clearedIn) {
	for i := range a.Access {
		for _, c := range all {
			if c.Factory == a.Access[i].id && a.Access[i].May(staff.See) {
				a.Access[i].Cleared = append(a.Access[i].Cleared, c.Event)
			}
		}
	}
}

func (s *Server) sees(ctx context.Context, account int64, factory string) (Access, error) {
	a, err := s.access(ctx, s.pool, account, factory)
	if err == nil && !a.May(staff.See) {
		err = cloud.ErrNotFound
	}
	return a, err
}

func (s *Server) Clear(ctx context.Context, account int64, factory string, event uint64) error {
	a, err := s.sees(ctx, account, factory)
	if err != nil {
		return err
	}
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "INSERT INTO cloud.cleared (factory, account, key, level) VALUES ($1, $2, $3::bigint::text, 1) ON CONFLICT DO NOTHING", a.id, account, int64(event)); err != nil {
			return err
		}
		return raises(ctx, tx, a.id, 0, "active", "menu", "needs")
	})
}

func (s *Server) Issue(ctx context.Context, account int64, factory, id string) (i cloud.Issue, err error) {
	a, err := s.sees(ctx, account, factory)
	if err != nil {
		return i, err
	}
	err = s.pool.QueryRow(ctx, "SELECT "+issueOf+entriesOf+`cloud.issue_entries e WHERE e.factory = i.factory AND e.issue = i.id)) FROM cloud.issues i
		WHERE i.factory = $1 AND i.id = $2 AND (i.ended IS NULL OR i.ended > clock_timestamp() - $3::interval)`, a.id, id, cloud.IssueLife).Scan(&i)
	return i, missing(err)
}
